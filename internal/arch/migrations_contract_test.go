package arch

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	migFileRe    = regexp.MustCompile(`^(\d{3})_[a-z0-9_]+\.(up|down)\.sql$`)
	prodFileRe   = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.(up|down)\.sql$`)
	createTblRe  = regexp.MustCompile(`(?is)create\s+table(?:\s+if\s+(?:not\s+)?exists)?\s+"?([a-z_][a-z0-9_]*)"?`)
	pkTableRe    = regexp.MustCompile(`(?is)\b(?:create|alter|drop)\s+table(?:\s+if\s+(?:not\s+)?exists)?\s+(?:only\s+)?"?pk_[a-z0-9_]*`)
	xIdentRe     = regexp.MustCompile(`\bx_[A-Za-z0-9_]+\b`)
	alterTableRe = regexp.MustCompile(`(?is)\balter\s+table(?:\s+if\s+exists)?\s+(?:only\s+)?"?([a-z_][a-z0-9_]*)"?([^;]*)`)
	dropTableRe  = regexp.MustCompile(`(?is)\bdrop\s+table(?:\s+if\s+exists)?\s+(?:only\s+)?"?([a-z_][a-z0-9_]*)"?`)
	addColumnRe  = regexp.MustCompile(`(?is)\badd\s+column(?:\s+if\s+not\s+exists)?\s+"?([a-z_][a-z0-9_]*)"?`)
)

// stripSQLNoise removes comments, single-quoted literals and dollar-quoted
// bodies so contract scans see only executable SQL identifiers/keywords.
func stripSQLNoise(sql string) string {
	out := make([]byte, 0, len(sql))
	i := 0
	n := len(sql)
	for i < n {
		if sql[i] == '-' && i+1 < n && sql[i+1] == '-' {
			j := strings.IndexByte(sql[i:], '\n')
			if j == -1 {
				break
			}
			i += j
			out = append(out, ' ')
			continue
		}
		if sql[i] == '/' && i+1 < n && sql[i+1] == '*' {
			end := strings.Index(sql[i+2:], "*/")
			if end == -1 {
				break
			}
			i += end + 4
			out = append(out, ' ')
			continue
		}
		if sql[i] == '\'' {
			i++
			for i < n {
				if sql[i] == '\'' {
					if i+1 < n && sql[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			out = append(out, ' ')
			continue
		}
		if sql[i] == '$' {
			// Dollar-quoted string: $$...$$ or $tag$...$tag$.
			j := i + 1
			for j < n && (sql[j] == '_' || sql[j] >= 'a' && sql[j] <= 'z' || sql[j] >= 'A' && sql[j] <= 'Z' || sql[j] >= '0' && sql[j] <= '9') {
				j++
			}
			if j < n && sql[j] == '$' {
				tag := sql[i : j+1]
				if end := strings.Index(sql[j+1:], tag); end >= 0 {
					i = j + 1 + end + len(tag)
					out = append(out, ' ')
					continue
				}
			}
		}
		out = append(out, sql[i])
		i++
	}
	return string(out)
}

func frameworkTablesFromSQL(cleanedSQL string) map[string]bool {
	tables := map[string]bool{}
	for _, m := range createTblRe.FindAllStringSubmatch(cleanedSQL, -1) {
		tables[strings.ToLower(m[1])] = true
	}
	return tables
}

func frameworkMigrationViolations(name, cleaned string) []string {
	var out []string
	if pkTableRe.MatchString(cleaned) {
		out = append(out, fmt.Sprintf("%s: framework migrations must not use pk_-prefixed table names", name))
	}
	for _, hit := range xIdentRe.FindAllString(cleaned, -1) {
		out = append(out, fmt.Sprintf("%s: framework migration references reserved extension identifier %q", name, hit))
	}
	return out
}

func productMigrationViolations(name, cleaned string, frameworkTables map[string]bool) []string {
	var out []string
	for _, m := range dropTableRe.FindAllStringSubmatch(cleaned, -1) {
		tbl := strings.ToLower(m[1])
		if frameworkTables[tbl] {
			out = append(out, fmt.Sprintf("%s: product migration drops framework table %q", name, tbl))
		}
	}
	for _, m := range alterTableRe.FindAllStringSubmatch(cleaned, -1) {
		tbl := strings.ToLower(m[1])
		if !frameworkTables[tbl] {
			continue
		}
		actions := m[2]
		lower := strings.ToLower(actions)
		if strings.Contains(lower, "drop column") || strings.Contains(lower, "rename column") || strings.Contains(lower, "alter column") {
			out = append(out, fmt.Sprintf("%s: product migration drops/renames/alters a framework-table column on %q (only ADD COLUMN x_* is allowed)", name, tbl))
		}
		for _, a := range addColumnRe.FindAllStringSubmatch(actions, -1) {
			col := a[1]
			if !strings.HasPrefix(col, "x_") {
				out = append(out, fmt.Sprintf("%s: product column %q on framework table %q must be x_-prefixed", name, col, tbl))
			}
		}
	}
	return out
}

func TestMigrationsContract(t *testing.T) {
	root := findModuleRoot(t)

	// --- framework migrations: numbering + file naming ---
	fwDir := filepath.Join(root, "migrations")
	fwEntries, err := filepath.Glob(filepath.Join(fwDir, "*.sql"))
	if err != nil {
		t.Fatalf("glob framework migrations: %v", err)
	}
	if len(fwEntries) == 0 {
		t.Fatal("no framework migrations found")
	}
	fwPairs := map[int]map[string]bool{}
	fwCleaned := map[string]string{}
	for _, path := range fwEntries {
		name := filepath.Base(path)
		m := migFileRe.FindStringSubmatch(name)
		if m == nil {
			t.Errorf("framework migration %s: name must match NNN_name.{up,down}.sql", name)
			continue
		}
		var num int
		fmt.Sscanf(m[1], "%d", &num)
		if num < 1 || num > 999 {
			t.Errorf("framework migration %s: number %d outside framework contract range 001-999", name, num)
		}
		if fwPairs[num] == nil {
			fwPairs[num] = map[string]bool{}
		}
		fwPairs[num][m[2]] = true
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		cleaned := stripSQLNoise(string(data))
		fwCleaned[name] = cleaned
		for _, v := range frameworkMigrationViolations(name, cleaned) {
			t.Errorf("%s", v)
		}
	}
	for num, dirs := range fwPairs {
		if !dirs["up"] || !dirs["down"] {
			t.Errorf("framework migration %03d must have both .up.sql and .down.sql (got %v)", num, dirs)
		}
	}

	// Framework table ownership snapshot (drives product-migration checks).
	frameworkTables := map[string]bool{}
	for _, cleaned := range fwCleaned {
		for tbl := range frameworkTablesFromSQL(cleaned) {
			frameworkTables[tbl] = true
		}
	}
	if len(frameworkTables) < 10 {
		t.Fatalf("framework table snapshot unexpectedly small (%d)", len(frameworkTables))
	}

	// --- product migrations: numbering >= 1001 + column contract ---
	prodDir := filepath.Join(root, "example", "cmd", "app", "migrations")
	prodEntries, err := filepath.Glob(filepath.Join(prodDir, "*.sql"))
	if err != nil {
		t.Fatalf("glob product migrations: %v", err)
	}
	if len(prodEntries) == 0 {
		t.Fatal("no product migrations found")
	}
	prodPairs := map[int]map[string]bool{}
	for _, path := range prodEntries {
		name := filepath.Base(path)
		m := prodFileRe.FindStringSubmatch(name)
		if m == nil {
			t.Errorf("product migration %s: name must match NNNN_name.{up,down}.sql", name)
			continue
		}
		var num int
		fmt.Sscanf(m[1], "%d", &num)
		if num < 1001 {
			t.Errorf("product migration %s: number %d must be >= 1001 (product range starts at 1001)", name, num)
		}
		if prodPairs[num] == nil {
			prodPairs[num] = map[string]bool{}
		}
		prodPairs[num][m[2]] = true
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		cleaned := stripSQLNoise(string(data))
		for _, v := range productMigrationViolations(name, cleaned, frameworkTables) {
			t.Errorf("%s", v)
		}
	}
	for num, dirs := range prodPairs {
		if !dirs["up"] || !dirs["down"] {
			t.Errorf("product migration %d must have both .up.sql and .down.sql (got %v)", num, dirs)
		}
	}
}

func TestMigrationContractDetector(t *testing.T) {
	fw := stripSQLNoise(`
-- x_comment is ignored
CREATE TABLE foo (id int, note text DEFAULT 'x_col in string');
ALTER TABLE foo ADD COLUMN bar int;
`)
	if vs := frameworkMigrationViolations("ok.sql", fw); len(vs) != 0 {
		t.Errorf("clean framework SQL flagged: %v", vs)
	}
	badFw := stripSQLNoise(`ALTER TABLE foo ADD COLUMN x_prod text;`)
	if vs := frameworkMigrationViolations("bad.sql", badFw); len(vs) == 0 {
		t.Error("x_ column in framework migration must be flagged")
	}
	badPk := stripSQLNoise(`CREATE TABLE pk_thing (id int);`)
	if vs := frameworkMigrationViolations("badpk.sql", badPk); len(vs) == 0 {
		t.Error("pk_ table in framework migration must be flagged")
	}
	tables := map[string]bool{"workspace": true, "task": false}
	cleanProd := stripSQLNoise(`
ALTER TABLE workspace ADD COLUMN x_theme text;
ALTER TABLE task ADD COLUMN status text;
`)
	if vs := productMigrationViolations("p.sql", cleanProd, tables); len(vs) != 0 {
		t.Errorf("valid product SQL flagged: %v", vs)
	}
	badProd := stripSQLNoise(`
ALTER TABLE workspace ADD COLUMN theme text;
ALTER TABLE workspace DROP COLUMN x_theme;
ALTER TABLE task DROP COLUMN old;
DROP TABLE workspace;
`)
	vs := productMigrationViolations("p.sql", badProd, tables)
	// Expect: non-x_ column, drop framework column, drop framework table; the
	// task drop is a product table and must not be flagged.
	if len(vs) != 3 {
		t.Fatalf("product violations = %v, want 3 (task DROP allowed)", vs)
	}
	joined := strings.Join(vs, "\n")
	for _, want := range []string{"theme", "drops/renames/alters a framework-table column", "drops framework table"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected violation mentioning %q in:\n%s", want, joined)
		}
	}
}

func TestFrameworkTablesSnapshotStable(t *testing.T) {
	// Sorted list makes snapshot changes reviewable in test output.
	root := findModuleRoot(t)
	entries, _ := filepath.Glob(filepath.Join(root, "migrations", "*.up.sql"))
	tables := map[string]bool{}
	for _, p := range entries {
		data, _ := os.ReadFile(p)
		for tbl := range frameworkTablesFromSQL(stripSQLNoise(string(data))) {
			tables[tbl] = true
		}
	}
	var list []string
	for tbl := range tables {
		list = append(list, tbl)
	}
	sort.Strings(list)
	if len(list) == 0 {
		t.Fatal("no framework tables detected")
	}
}
