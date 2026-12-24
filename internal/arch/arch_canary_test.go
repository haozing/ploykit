package arch

import (
	"reflect"
	"sort"
	"testing"
)

const canaryMod = "example.com/canary"

func pkg(rel string, imports ...string) *pkgInfo {
	full := make([]string, len(imports))
	for i, imp := range imports {
		full[i] = canaryMod + "/" + imp
	}
	return &pkgInfo{ImportPath: canaryMod + "/" + rel, Imports: full}
}

func testPkg(rel string, imports, testImports []string) *pkgInfo {
	p := pkg(rel, imports...)
	for _, imp := range testImports {
		p.TestImports = append(p.TestImports, canaryMod+"/"+imp)
	}
	return p
}

func canaryGraph(pkgs []*pkgInfo) *graph { return buildGraph(canaryMod, pkgs) }

func ruleByID(id string) ruleSpec {
	for _, r := range rules {
		if r.id == id {
			return r
		}
	}
	return ruleSpec{}
}

func TestRulesCatchSyntheticViolations(t *testing.T) {
	g := canaryGraph([]*pkgInfo{
		pkg("identity/app"),
		pkg("workspace/app"),
		pkg("billing/app", "workspace/app"),
		pkg("quota/app", "identity/app"),
		pkg("audit"),
		pkg("platform/pg", "workspace/app"),
		pkg("platform/logx", "platform/pg"),
		pkg("platform/applet", "app"),
		pkg("schedule", "app"),
		pkg("internal/foo", "billing/app", "app"),
		pkg("authz", "workspace/app", "app"),
		pkg("authorization", "authz"),
		pkg("app"),
	})
	want := map[string][]string{
		"A1": {"platform/pg -> workspace", "platform/logx -> workspace"},
		"A2": {"quota -> identity"},
		"A3": {"billing -> workspace", "quota -> identity"},
		"A4": {"internal/foo -> billing", "internal/foo -> workspace", "internal/foo -> app"},
		"A5": {"authz -> workspace", "authz -> app"},
		"A6": {"authorization -> authz", "authorization -> workspace", "authorization -> app"},
		"A7": {"platform/applet -> app", "schedule -> app", "internal/foo -> app", "authz -> app"},
	}

	known := map[string]bool{}
	for _, r := range rules {
		known[r.id] = true
	}
	for id := range want {
		if !known[id] {
			t.Errorf("规则表缺少金样要求的规则 %s——新规则必须与金样同步落地", id)
		}
	}

	got := map[string][]string{}
	for _, r := range rules {
		if _, ok := want[r.id]; !ok {
			t.Errorf("规则 %s 未登记金样期望——新规则必须同步补金样，防止守护者静默失效", r.id)
			continue
		}
		for _, v := range violationsOf(r, g, g.adj) {
			got[r.id] = append(got[r.id], v.arrow)
		}
	}
	for id, wantArrows := range want {
		sort.Strings(wantArrows)
		gotArrows := append([]string(nil), got[id]...)
		sort.Strings(gotArrows)
		if !reflect.DeepEqual(gotArrows, wantArrows) {
			t.Errorf("[%s] 合成图违规检出与金样不符：\n  got  %v\n  want %v", id, gotArrows, wantArrows)
		}
	}
}

func TestRulesCleanOnHealthyGraph(t *testing.T) {
	g := canaryGraph([]*pkgInfo{
		pkg("identity/app", "platform/pg", "authz"),
		pkg("platform/pg"),
		pkg("authz", "platform/webx"),
		pkg("platform/webx", "internal/foo"),
		pkg("internal/foo"),
		pkg("authorization"),
	})
	for _, r := range rules {
		for _, v := range violationsOf(r, g, g.adj) {
			t.Errorf("[%s] 健康图上误报：%s  %s  |  %s", v.id, v.loc, v.arrow, r.desc)
		}
	}
}

func TestExemptGraphAppliesOnlyToA2A3(t *testing.T) {
	g := canaryGraph([]*pkgInfo{
		pkg("admin/adapters/bridge", "identity/app"),
		pkg("quota/app", "identity/app"),
		pkg("identity/app"),
		pkg("internal/foo", "billing/app"),
		pkg("billing/app"),
	})
	allow := []allowEntry{
		{from: "admin/adapters/bridge", to: "identity/app", reason: "ADR 0004", adr: "0004"},
		// Not eligible for A2: only the ADR 0004 bridge edge may waive A2.
		{from: "quota/app", to: "identity/app", reason: "ADR 0002", adr: "0002"},
	}
	testAllow := []testAllowEntry{{from: "internal/foo", to: "billing/app", reason: "test fixture"}}
	a2 := ruleByID("A2")
	arrows := map[string]bool{}
	for _, v := range violationsOf(a2, g, edgesForRule(a2, g, allow, testAllow)) {
		arrows[v.arrow] = true
	}
	if arrows["admin -> identity"] {
		t.Error("[A2] ADR 0004 bridge -> identity/app 应被豁免")
	}
	if !arrows["quota -> identity"] {
		t.Error("[A2] 非 bridge 的 quota/app -> identity/app 不得被豁免 A2")
	}
	a4 := ruleByID("A4")
	if vs := violationsOf(a4, g, edgesForRule(a4, g, allow, testAllow)); len(vs) == 0 {
		t.Error("[A4] 豁免不得对 A2/A3 之外的规则生效：internal/foo -> billing 应照常报违规")
	}
}

func TestExemptEdgeMachinery(t *testing.T) {
	g := canaryGraph([]*pkgInfo{
		pkg("admin/app", "audit"),
		pkg("admin/app2", "audit"),
		pkg("audit"),
		pkg("notify"),
	})
	valid := allowEntry{from: "admin", to: "audit"}
	if !g.hasCoveredEdge(valid) {
		t.Error("hasCoveredEdge：现存边未被识别为已覆盖")
	}
	if g.hasCoveredEdge(allowEntry{from: "admin", to: "notify"}) {
		t.Error("hasCoveredEdge：图中不存在的边不应判为已覆盖（陈旧检测依赖此语义）")
	}

	exempt := map[string]bool{
		edgeKey("admin/app", "audit"):  true,
		edgeKey("admin/app2", "audit"): true,
	}
	if reduced := g.reducedAdj(exempt); len(reduced["admin/app"]) != 0 || len(reduced["admin/app2"]) != 0 {
		t.Error("reducedAdj：豁免边应从图中移除")
	}
}

func TestTestImportsEnterGraphAndExactTestAllowlist(t *testing.T) {
	g := canaryGraph([]*pkgInfo{
		pkg("identity/app"),
		pkg("identity/adapters/pgrepo"),
		pkg("workspace/domain"),
		testPkg("admin/adapters/http", nil, []string{"identity/adapters/pgrepo"}),
		testPkg("workspace/domain", nil, []string{"identity/app"}),
	})
	if len(g.adj["admin/adapters/http"]) != 0 {
		t.Fatal("测试 import 不应进入生产边集合")
	}
	if g.testAdj["admin/adapters/http"][0] != "identity/adapters/pgrepo" {
		t.Fatalf("测试 import 未进入 testAdj: %v", g.testAdj)
	}
	a2 := ruleByID("A2")
	// Without test exemptions both test edges violate A2.
	if vs := violationsOf(a2, g, edgesForRule(a2, g, nil, nil)); len(vs) == 0 {
		t.Fatal("测试 import 违反 A2 必须被发现")
	}
	// Exact test allowlist entry exempts the admin test edge but not the other.
	testAllow := []testAllowEntry{{from: "admin/adapters/http", to: "identity/adapters/pgrepo", reason: "fixture"}}
	arrows := map[string]bool{}
	for _, v := range violationsOf(a2, g, edgesForRule(a2, g, nil, testAllow)) {
		arrows[v.arrow] = true
	}
	if arrows["admin -> identity"] {
		t.Error("精确测试豁免应覆盖 admin/adapters/http -> identity/adapters/pgrepo")
	}
	if !arrows["workspace -> identity"] {
		t.Error("未被测试豁免的 workspace/domain -> identity/app 仍应报 A2")
	}
	// Production allowlist entries never match test-only edges.
	prodAllow := []allowEntry{{from: "admin/adapters/http", to: "identity/adapters/pgrepo", reason: "ADR 0004", adr: "0004"}}
	if vs := violationsOf(a2, g, edgesForRule(a2, g, prodAllow, nil)); len(vs) == 0 {
		t.Error("生产 allowlist 不应豁免 test-only 边")
	}
}

func TestBuildGraphRecordsUnresolvedModuleImports(t *testing.T) {
	mod := "example.com/canary"
	g := buildGraph(mod, []*pkgInfo{{
		ImportPath: mod + "/a",
		Imports:    []string{mod + "/hidden_pkg", mod + "/b"},
	}, {
		ImportPath: mod + "/b",
	}})
	if len(g.unresolved) != 1 || g.unresolved[0] != "a -> hidden_pkg" {
		t.Fatalf("unresolved = %v, want [a -> hidden_pkg]", g.unresolved)
	}
}

func TestA2Eligibility(t *testing.T) {
	cases := []struct {
		e    allowEntry
		want bool
	}{
		{allowEntry{from: "admin/adapters/bridge", to: "identity/app", adr: "0004"}, true},
		{allowEntry{from: "admin/adapters/bridge", to: "identity/app", adr: "0002"}, false},
		{allowEntry{from: "admin/adapters/http", to: "identity/app", adr: "0004"}, false},
		{allowEntry{from: "admin/adapters/bridge", to: "identity", adr: "0004"}, false},
		{allowEntry{from: "billing/app", to: "identity/app", adr: "0004"}, false},
	}
	for _, c := range cases {
		if got := c.e.a2Eligible(); got != c.want {
			t.Errorf("a2Eligible(%+v) = %v, want %v", c.e, got, c.want)
		}
	}
}

func TestDomainOfInTreeSegmentMatching(t *testing.T) {
	for _, c := range []struct{ rel, want string }{
		{"identity", "identity"},
		{"identity/app", "identity"},
		{"workspaces", ""},
		{"workspace2/app", ""},
		{"platform/pg", ""},
		{"authorization", ""},
		{"authz", ""},
		{"", ""},
	} {
		if got := domainOf(c.rel); got != c.want {
			t.Errorf("domainOf(%q) = %q, want %q", c.rel, got, c.want)
		}
	}
	for _, c := range []struct {
		rel, prefix string
		want        bool
	}{
		{"admin", "admin", true},
		{"admin/app", "admin", true},
		{"administrator", "admin", false},
		{"adminx/app", "admin", false},
		{"authorization", "authz", false},
	} {
		if got := inTree(c.rel, c.prefix); got != c.want {
			t.Errorf("inTree(%q, %q) = %v, want %v", c.rel, c.prefix, got, c.want)
		}
	}
}

func TestAllowlistEntryLegitimacy(t *testing.T) {
	entries := []allowEntry{
		{from: "admin", to: "audit"},
		{from: "admin/app", to: "audit/app"},
		{from: "identity", to: "platform/pg"},
		{from: "platform/pg", to: "audit"},
		{from: "authorization", to: "authz"},
	}
	want := []allowEntry{entries[2], entries[3], entries[4]}
	got := nonBusinessAllowEntries(entries)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nonBusinessAllowEntries 检出与金样不符：\n  got  %+v\n  want %+v", got, want)
	}
}
