package arch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestArchitectureBoundaries(t *testing.T) {
	root := findModuleRoot(t)
	modPath := modulePath(t, root)
	g := buildGraph(modPath, goListPackages(t, root))
	allow := loadAllowlist(t)
	testAllow := loadTestAllowlist(t, root)

	t.Run("AllowlistFreshness", func(t *testing.T) {
		for _, e := range allow {
			if !g.hasCoveredEdge(e) {
				t.Errorf("[allowlist] %s  %s -> %s  |  陈旧豁免：当前生产 import 图中不存在此直接依赖（from 按子树匹配，to 须为精确包路径）  |  修复指引：该直接 import 已被移除，请删除本条豁免，防止清单静默累积（docs/adr/0002）",
					e.loc, e.from, e.to)
			}
		}
	})

	t.Run("TestAllowlistFreshness", func(t *testing.T) {
		for _, e := range testAllow {
			if len(g.matchingTestEdges(e)) == 0 {
				t.Errorf("[test_allowlist] %s  %s -> %s  |  陈旧豁免：当前测试 import 图中不存在该 test-only 直接依赖  |  修复指引：测试已不再跨域组装请删除此条；生产依赖请改用 allowlist.txt（带 ADR 理由）",
					e.loc, e.from, e.to)
			}
		}
	})

	t.Run("AllowlistLegitimacy", func(t *testing.T) {
		for _, e := range nonBusinessAllowEntries(allow) {
			t.Errorf("[allowlist] %s  %s -> %s  |  无效豁免：A2/A3 是豁免清单的消费方，只接受业务域 -> 业务域的边  |  修复指引：非跨域依赖不需要豁免；违反 A1/A4-A7 的依赖请直接修复依赖本身，不得登记豁免",
				e.loc, e.from, e.to)
		}
	})

	t.Run("AllowlistA2Scope", func(t *testing.T) {
		for _, e := range allow {
			if domainOf(e.to) == "identity" && !e.a2Eligible() {
				t.Errorf("[allowlist] %s  %s -> %s  |  A2 豁免越权：业务域不得 import identity，唯一例外是 ADR 0004 的 admin/adapters/bridge -> identity/app  |  修复指引：其他跨 identity 依赖必须解耦（webx.Principal / MemberCheck / RoleOf 闭包）",
					e.loc, e.from, e.to)
			}
		}
	})

	t.Run("UnresolvedModuleImports", func(t *testing.T) {
		for _, edge := range g.unresolved {
			if !allowedUnresolvedModuleImports[edge] {
				t.Errorf("[graph] 模块内 import %s 的目标包不在 go list ./... 节点中（静默丢边会绕过 A1-A7）  |  修复指引：若为 _ 目录/pack 生成包，显式登记到 allowedUnresolvedModuleImports 并说明原因", edge)
			}
		}
	})

	for _, r := range rules {
		checkRule(t, r, g, edgesForRule(r, g, allow, testAllow))
	}
}

// allowedUnresolvedModuleImports lists module-internal imports whose target is
// not returned by `go list ./...` (Go skips _-prefixed directories). Any new
// entry must explain why the target is outside A1-A7's reach.
var allowedUnresolvedModuleImports = map[string]bool{
	"templates -> templates/_embedded": true, // //go:embed helper package inside templates/_embedded (Go skips _ dirs)
}

var domainNames = []string{
	"identity", "workspace", "billing", "quota",
	"admin", "notify", "audit", "analytics", "webhooks",

	"schedule", "settings", "content", "legal",
}

// nonBusinessTopLevelDirs is the explicit complement of domainNames: every
// other top-level package in the module must be a business domain so a new
// domain cannot silently escape A1-A7 again (legal did — finding 66-01).
var nonBusinessTopLevelDirs = map[string]bool{
	"app":           true, // top-level composition layer (ADR 0018)
	"authorization": true, // self-contained strict-authorization profile (A6)
	"authz":         true, // cross-cutting shared layer
	"cmd":           true,
	"internal":      true,
	"migrations":    true,
	"platform":      true,
	"provisioning":  true, // composition package, ADR 0016
	"templates":     true,
	"versions":      true,
}

// TestDomainNamesCoverTopLevelDirs complements TestArchitectureBoundaries by
// pinning the business-domain set to the actual module layout: every
// top-level package directory must be either in domainNames or explicitly
// listed as non-business.
func TestDomainNamesCoverTopLevelDirs(t *testing.T) {
	root := findModuleRoot(t)
	modPath := modulePath(t, root)
	known := map[string]bool{}
	for _, d := range domainNames {
		known[d] = true
	}
	seen := map[string]bool{}
	for _, p := range goListPackages(t, root) {
		rel := strings.TrimPrefix(p.ImportPath, modPath+"/")
		if rel == p.ImportPath {
			continue // module root package
		}
		top := rel
		if i := strings.IndexByte(rel, '/'); i >= 0 {
			top = rel[:i]
		}
		seen[top] = true
	}
	for dir := range seen {
		if !known[dir] && !nonBusinessTopLevelDirs[dir] {
			t.Errorf("顶层包目录 %q 既不在 domainNames 也不在 nonBusinessTopLevelDirs：新业务域必须加入 domainNames（A1-A7 管辖），非业务目录必须显式登记原因", dir)
		}
		if known[dir] && nonBusinessTopLevelDirs[dir] {
			t.Errorf("顶层包目录 %q 同时出现在 domainNames 与 nonBusinessTopLevelDirs", dir)
		}
	}
	for _, d := range domainNames {
		if !seen[d] {
			t.Errorf("domainNames 含 %q 但模块中没有该顶层包目录（陈旧条目）", d)
		}
	}
	for d := range nonBusinessTopLevelDirs {
		if !seen[d] {
			t.Errorf("nonBusinessTopLevelDirs 含 %q 但模块中没有该顶层包目录（陈旧条目）", d)
		}
	}
}

func domainOf(rel string) string {
	first := rel
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		first = rel[:i]
	}
	for _, d := range domainNames {
		if first == d {
			return d
		}
	}
	return ""
}

func isBusiness(rel string) bool { return domainOf(rel) != "" }

func inTree(rel, prefix string) bool {
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

type ruleSpec struct {
	id        string
	desc      string
	fix       string
	inScope   func(rel string) bool
	forbidden func(src, tgt string) bool
}

var rules = []ruleSpec{
	{
		id:        "A1",
		desc:      "platform/* 不得到达业务域",
		fix:       "platform 零业务依赖（docs/architecture.md §2.1）",
		inScope:   func(rel string) bool { return inTree(rel, "platform") },
		forbidden: func(src, tgt string) bool { return isBusiness(tgt) },
	},
	{
		id:        "A2",
		desc:      "业务域不得 import identity",
		fix:       "identity 解耦三手段：webx.Principal / MemberCheck / RoleOf 闭包注入（docs/architecture.md §4.2）",
		inScope:   func(rel string) bool { return isBusiness(rel) && domainOf(rel) != "identity" },
		forbidden: func(src, tgt string) bool { return domainOf(tgt) == "identity" },
	},
	{
		id:      "A3",
		desc:    "业务域之间不得横向 import",
		fix:     "组合只发生在产品组合根（example/cmd/app/main.go）；admin→audit 只读豁免见 docs/adr/0002",
		inScope: func(rel string) bool { return isBusiness(rel) },
		forbidden: func(src, tgt string) bool {
			return isBusiness(tgt) && domainOf(tgt) != domainOf(src)
		},
	},
	{
		id:   "A4",
		desc: "internal/*（arch 边界测试自身除外）不得到达业务域、platform/* 或 app",
		fix:  "internal 是最底层实现细节，不得反向依赖；跨层常量比对只允许出现在 internal/arch 的测试里",
		// internal/arch is the architecture test harness itself: its tests
		// assemble cross-layer imports on purpose (e.g. pat_prefix_parity_test
		// reads constants from identity/platform), so the rule covers every
		// other internal package.
		inScope: func(rel string) bool {
			return inTree(rel, "internal") && !inTree(rel, "internal/arch")
		},
		forbidden: func(src, tgt string) bool {
			return isBusiness(tgt) || inTree(tgt, "platform") || inTree(tgt, "app")
		},
	},
	{
		id:      "A5",
		desc:    "authz 不得到达业务域、app、组合层或 authorization",
		fix:     "authz 是横切共享层，只可依赖 platform（docs/agent-native.md §4.2）",
		inScope: func(rel string) bool { return inTree(rel, "authz") },
		forbidden: func(src, tgt string) bool {
			return isBusiness(tgt) || inTree(tgt, "app") || inTree(tgt, "provisioning") ||
				inTree(tgt, "authorization")
		},
	},
	{
		id:      "A6",
		desc:    "authorization 不得 import 本 module 任何其他包",
		fix:     "authorization 承诺自包含（authorization/README.md：不 import 框架其他包，含 authz）；需要的事实与规则由调用方注入",
		inScope: func(rel string) bool { return inTree(rel, "authorization") },
		forbidden: func(src, tgt string) bool {
			return !inTree(tgt, "authorization")
		},
	},
	{
		id:   "A7",
		desc: "platform/*、业务域、authz 与 internal 不得 import app 或 provisioning（顶层组合层）",
		fix:  "app 可依赖 platform/* 与业务域，反向 import 会形成环；组合层不是豁免对象（docs/adr/0018）",
		inScope: func(rel string) bool {
			return inTree(rel, "platform") || isBusiness(rel) || inTree(rel, "authz") || inTree(rel, "internal")
		},
		forbidden: func(src, tgt string) bool {
			return inTree(tgt, "app") || inTree(tgt, "provisioning")
		},
	},
}

func checkRule(t *testing.T, r ruleSpec, g *graph, adj map[string][]string) {
	t.Helper()
	t.Run(r.id, func(t *testing.T) {
		for _, v := range violationsOf(r, g, adj) {
			if v.via == "" {
				t.Errorf("[%s] %s  %s  |  %s  |  修复指引：%s",
					v.id, v.loc, v.arrow, r.desc, r.fix)
				continue
			}
			t.Errorf("[%s] %s  %s  (传递: %s)  |  %s  |  修复指引：%s",
				v.id, v.loc, v.arrow, v.via, r.desc, r.fix)
		}
	})
}

func violationsOf(r ruleSpec, g *graph, adj map[string][]string) []violation {
	var srcs []string
	for rel := range g.nodes {
		if r.inScope(rel) {
			srcs = append(srcs, rel)
		}
	}
	sort.Strings(srcs)
	var out []violation
	for _, src := range srcs {
		dist := map[string]int{src: 0}
		parent := map[string]string{}
		queue := []string{src}
		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			for _, nxt := range adj[cur] {
				if _, seen := dist[nxt]; seen {
					continue
				}
				dist[nxt] = dist[cur] + 1
				parent[nxt] = cur
				queue = append(queue, nxt)
			}
		}
		var targets []string
		for tgt, d := range dist {
			if d > 0 && r.forbidden(src, tgt) {
				targets = append(targets, tgt)
			}
		}
		sort.Strings(targets)
		for _, tgt := range targets {
			v := violation{id: r.id, arrow: zoneOf(src) + " -> " + zoneOf(tgt)}
			if dist[tgt] == 1 {
				v.loc = g.importLoc(src, tgt)
			} else {
				v.loc = src + "/ (目录级定位：无直接 import 行)"
				v.via = pathString(parent, src, tgt)
			}
			out = append(out, v)
		}
	}
	return out
}

func zoneOf(rel string) string {
	if d := domainOf(rel); d != "" {
		return d
	}
	return rel
}

func pathString(parent map[string]string, src, tgt string) string {
	hops := []string{tgt}
	for cur := tgt; cur != src; {
		cur = parent[cur]
		hops = append([]string{cur}, hops...)
	}
	return strings.Join(hops, " -> ")
}

type violation struct {
	id, loc, arrow, via string
}

type pkgInfo struct {
	ImportPath   string
	Dir          string
	GoFiles      []string
	TestGoFiles  []string
	XTestGoFiles []string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

type graph struct {
	modPath    string
	nodes      map[string]*pkgInfo
	adj        map[string][]string // production (non-test) direct edges
	testAdj    map[string][]string // test-only direct edges (absent from adj)
	unresolved []string            // in-module imports whose target is not a go list node
}

func buildGraph(modPath string, pkgs []*pkgInfo) *graph {
	g := &graph{
		modPath: modPath,
		nodes:   make(map[string]*pkgInfo, len(pkgs)),
		adj:     make(map[string][]string, len(pkgs)),
		testAdj: make(map[string][]string, len(pkgs)),
	}
	for _, p := range pkgs {
		g.nodes[strings.TrimPrefix(p.ImportPath, modPath+"/")] = p
	}
	addEdges := func(rel string, imports []string, dst map[string][]string, seen map[string]bool) {
		for _, imp := range imports {
			if !strings.HasPrefix(imp, modPath+"/") {
				continue
			}
			irel := strings.TrimPrefix(imp, modPath+"/")
			if _, ok := g.nodes[irel]; !ok {
				edge := rel + " -> " + irel
				dup := false
				for _, u := range g.unresolved {
					if u == edge {
						dup = true
						break
					}
				}
				if !dup {
					g.unresolved = append(g.unresolved, edge)
				}
				continue
			}
			if seen[irel] {
				continue
			}
			seen[irel] = true
			dst[rel] = append(dst[rel], irel)
		}
	}
	for rel, p := range g.nodes {
		addEdges(rel, p.Imports, g.adj, map[string]bool{})
		sort.Strings(g.adj[rel])

		prod := make(map[string]bool, len(g.adj[rel]))
		for _, to := range g.adj[rel] {
			prod[to] = true
		}
		tseen := map[string]bool{}
		for _, imports := range [][]string{p.TestImports, p.XTestImports} {
			// Only record edges that are absent from the production graph; a
			// production edge is governed by allowlist.txt freshness, never by
			// the test-only allowlist.
			filtered := imports[:0:0]
			for _, imp := range imports {
				irel := strings.TrimPrefix(imp, modPath+"/")
				if prod[irel] {
					continue
				}
				filtered = append(filtered, imp)
			}
			addEdges(rel, filtered, g.testAdj, tseen)
		}
		sort.Strings(g.testAdj[rel])
	}
	sort.Strings(g.unresolved)
	return g
}

// allAdj merges production and test-only direct edges for rules A1/A4-A7.
func (g *graph) allAdj() map[string][]string {
	adj := make(map[string][]string, len(g.adj)+len(g.testAdj))
	for from, targets := range g.adj {
		adj[from] = append(adj[from], targets...)
	}
	for from, targets := range g.testAdj {
		adj[from] = append(adj[from], targets...)
		sort.Strings(adj[from])
	}
	return adj
}

func (g *graph) importLoc(srcRel, tgtRel string) string {
	p := g.nodes[srcRel]
	needle := "\"" + g.modPath + "/" + tgtRel + "\""
	files := append(append(append([]string{}, p.GoFiles...), p.TestGoFiles...), p.XTestGoFiles...)
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(p.Dir, f))
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, needle) {
				return fmt.Sprintf("%s:%d", filepath.ToSlash(filepath.Join(srcRel, f)), i+1)
			}
		}
	}
	return srcRel + "/ (目录级定位：未找到直接 import 行)"
}

func edgeKey(from, to string) string { return from + " -> " + to }

func (e allowEntry) coveredBy(from, to string) bool {
	return inTree(from, e.from) && to == e.to
}

func (g *graph) hasCoveredEdge(e allowEntry) bool { return len(g.matchingEdges(e)) > 0 }

func (g *graph) matchingEdges(e allowEntry) [][2]string {
	var out [][2]string
	for from, targets := range g.adj {
		for _, to := range targets {
			if e.coveredBy(from, to) {
				out = append(out, [2]string{from, to})
			}
		}
	}
	return out
}

func (g *graph) matchingTestEdges(e testAllowEntry) [][2]string {
	if e.from == "" || e.to == "" {
		return nil
	}
	var out [][2]string
	for _, to := range g.testAdj[e.from] {
		if to == e.to {
			out = append(out, [2]string{e.from, to})
		}
	}
	return out
}

func testExemptEdgeSet(g *graph, allow []testAllowEntry) map[string]bool {
	exempt := map[string]bool{}
	for _, e := range allow {
		for _, edge := range g.matchingTestEdges(e) {
			exempt[edgeKey(edge[0], edge[1])] = true
		}
	}
	return exempt
}

func (g *graph) reducedAdj(exempt map[string]bool) map[string][]string {
	adj := make(map[string][]string, len(g.adj)+len(g.testAdj))
	add := func(from, to string) {
		if exempt[edgeKey(from, to)] {
			return
		}
		adj[from] = append(adj[from], to)
	}
	for from, targets := range g.adj {
		for _, to := range targets {
			add(from, to)
		}
	}
	for from, targets := range g.testAdj {
		for _, to := range targets {
			add(from, to)
		}
		sort.Strings(adj[from])
	}
	return adj
}

func edgesForRule(r ruleSpec, g *graph, allow []allowEntry, testAllow []testAllowEntry) map[string][]string {
	if r.id != "A2" && r.id != "A3" {
		return g.allAdj()
	}
	exempt := map[string]bool{}
	for _, e := range allow {
		if r.id == "A2" && !e.a2Eligible() {
			continue // A2's only approved exemption is the ADR 0004 bridge edge
		}
		for _, edge := range g.matchingEdges(e) {
			exempt[edgeKey(edge[0], edge[1])] = true
		}
	}
	for k, v := range testExemptEdgeSet(g, testAllow) {
		if v {
			exempt[k] = true
		}
	}
	if len(exempt) == 0 {
		return g.allAdj()
	}
	return g.reducedAdj(exempt)
}

type allowEntry struct {
	from, to string
	reason   string
	adr      string
	loc      string
}

// a2Eligible reports whether an allowlist entry may exempt A2 (business domain
// -> identity). ADR 0004 broadened the exemption mechanism to A2+A3 solely for
// admin/adapters/bridge -> identity/app; keeping that predicate here stops a
// generic line from silently waiving the identity boundary.
func (e allowEntry) a2Eligible() bool {
	return e.adr == "0004" && inTree(e.from, "admin/adapters/bridge") && e.to == "identity/app"
}

var allowLineRe = regexp.MustCompile(`^(\S+)\s*->\s*(\S+)\s*#\s*(.+)$`)
var adrRefRe = regexp.MustCompile(`\bADR\s+(\d{4})\b`)

func loadAllowlist(t *testing.T) []allowEntry {
	t.Helper()
	root := findModuleRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "internal", "arch", "allowlist.txt"))
	if err != nil {
		t.Fatalf("读取豁免清单失败（跨域豁免必须显式登记，不得静默豁免）: %v", err)
	}
	var entries []allowEntry
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		loc := fmt.Sprintf("internal/arch/allowlist.txt:%d", i+1)
		m := allowLineRe.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("[allowlist] %s  %q  |  格式非法  |  修复指引：每行须为 `from -> to # 理由（须引用 ADR）`，from/to 为相对包路径",
				loc, line)
			continue
		}
		reason := strings.TrimSpace(m[3])
		adrMatch := adrRefRe.FindStringSubmatch(reason)
		if adrMatch == nil {
			t.Errorf("[allowlist] %s  %s -> %s  |  理由未引用 ADR  |  修复指引：在 # 后写明 `ADR NNNN` 并在 docs/adr/ 登记该决定",
				loc, m[1], m[2])
			continue
		}
		adrNum := adrMatch[1]
		matches, _ := filepath.Glob(filepath.Join(root, "docs", "adr", adrNum+"-*.md"))
		if len(matches) == 0 {
			t.Errorf("[allowlist] %s  %s -> %s  |  引用的 ADR %s 不存在  |  修复指引：创建 docs/adr/%s-*.md 或修正编号",
				loc, m[1], m[2], adrNum, adrNum)
			continue
		}
		entries = append(entries, allowEntry{
			from:   m[1],
			to:     m[2],
			reason: reason,
			adr:    adrNum,
			loc:    loc,
		})
	}
	for i := range entries {
		for j := i + 1; j < len(entries); j++ {
			a, b := entries[i], entries[j]
			if a.from == b.from && a.to == b.to {
				t.Errorf("[allowlist] %s 与 %s 重复：%s -> %s", a.loc, b.loc, a.from, a.to)
			} else if a.to == b.to && (inTree(a.from, b.from) || inTree(b.from, a.from)) {
				t.Errorf("[allowlist] %s 与 %s 重叠：%s -> %s 与 %s -> %s（同一 to 的父子子树豁免）", a.loc, b.loc, a.from, a.to, b.from, b.to)
			}
		}
	}
	return entries
}

type testAllowEntry struct {
	from, to string
	reason   string
	loc      string
}

func loadTestAllowlist(t *testing.T, root string) []testAllowEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "internal", "arch", "test_allowlist.txt"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("读取测试豁免清单失败: %v", err)
	}
	var entries []testAllowEntry
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		loc := fmt.Sprintf("internal/arch/test_allowlist.txt:%d", i+1)
		m := allowLineRe.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("[test_allowlist] %s  %q  |  格式非法  |  修复指引：每行须为 `from -> to # 理由`（精确包对）", loc, line)
			continue
		}
		entries = append(entries, testAllowEntry{
			from:   m[1],
			to:     m[2],
			reason: strings.TrimSpace(m[3]),
			loc:    loc,
		})
	}
	for i := range entries {
		for j := i + 1; j < len(entries); j++ {
			if entries[i].from == entries[j].from && entries[i].to == entries[j].to {
				t.Errorf("[test_allowlist] %s 与 %s 重复：%s -> %s", entries[i].loc, entries[j].loc, entries[i].from, entries[i].to)
			}
		}
	}
	return entries
}

func nonBusinessAllowEntries(entries []allowEntry) []allowEntry {
	var bad []allowEntry
	for _, e := range entries {
		if domainOf(e.from) == "" || domainOf(e.to) == "" {
			bad = append(bad, e)
		}
	}
	return bad
}

func findModuleRoot(t *testing.T) string {
	t.Helper()
	start, err := os.Getwd()
	if err != nil {
		t.Fatalf("无法获取当前工作目录: %v", err)
	}
	dir := start
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("未找到 go.mod（从 cwd %s 向上查找）", start)
		}
		dir = parent
	}
}

func modulePath(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("读取 go.mod 失败: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if mod, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(mod)
		}
	}
	t.Fatal("go.mod 中未找到 module 声明")
	return ""
}

func goListPackages(t *testing.T, root string) []*pkgInfo {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-json", "./...")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list -json ./... 失败: %v\nstderr:\n%s", err, stderr.String())
	}
	dec := json.NewDecoder(&stdout)
	var pkgs []*pkgInfo
	for {
		var p pkgInfo
		if err := dec.Decode(&p); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("解析 go list JSON 输出失败: %v", err)
		}
		pkgs = append(pkgs, &p)
	}
	if len(pkgs) == 0 {
		t.Fatal("go list 未返回任何包")
	}
	return pkgs
}
