package pgmigrate

import (
	"context"
	"embed"
	"os"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
)

//go:embed testdata
var testFS embed.FS

func TestVersionLessNumeric(t *testing.T) {
	assert.True(t, versionLess("999", "1001"), "数值序 999<1001（词典序恰反，本行是修复锚）")
	assert.True(t, versionLess("0999", "1001"), "审计锚：0999<1001")
	assert.False(t, versionLess("1001", "0999"))
	assert.True(t, versionLess("042", "999"))
	assert.True(t, versionLess("999", "1000"))

	assert.True(t, versionLess("0999", "999"), "等值 tiebreak：0999 先于 999")
	assert.False(t, versionLess("999", "0999"))
	assert.False(t, versionLess("999", "999"))

	assert.True(t, versionLess("abc", "001"))
}

func TestScanSortsNumerically(t *testing.T) {
	m := New(nil, testFS, "testdata")
	_, _, versions, err := m.scan()
	require.NoError(t, err)
	// 版本键是完整 stem（veilgateai issue 1 修复）：排序仍按数字前缀。
	assert.Equal(t, []string{"002_users", "500_notx", "999_legacy", "1001_product"}, versions)
}

func TestScanDuplicateDownRejected(t *testing.T) {
	m := New(nil, testFS, "testdata/dupdown")
	_, _, _, err := m.scan()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `duplicate down version prefix "002"`)
}

func TestScanAcceptsNonEmbedFS(t *testing.T) {
	// os.DirFS 而非 embed.FS：New/scan 只依赖 fs.FS 接口（外部迁移目录、fstest.MapFS 同理可用）
	m := New(nil, os.DirFS("testdata"), ".")
	_, _, versions, err := m.scan()
	require.NoError(t, err)
	assert.Equal(t, []string{"002_users", "500_notx", "999_legacy", "1001_product"}, versions)

	m = New(nil, os.DirFS("testdata"), "dupdown")
	_, _, _, err = m.scan()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `duplicate down version prefix "002"`)
}

// veilgateai issue 1 回归：两套迁移 FS 数字前缀相同时，第二套必须执行而不是
// 静默跳过（修复前第二套 Up 返回 applied=[]、err=nil，表从未创建）。
func TestScanKeysByFullStem_CrossFSDistinctPrefixesCollide(t *testing.T) {
	fsa := fstest.MapFS{"001_a.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE a_t()")}}
	fsb := fstest.MapFS{"001_b.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE b_t()")}}
	ma := New(nil, fsa, ".")
	_, _, versionsA, err := ma.scan()
	require.NoError(t, err)
	_, _, versionsB, err := New(nil, fsb, ".").scan()
	require.NoError(t, err)
	// 同一数字前缀、不同 stem：两套的身份键必须可区分。
	assert.Equal(t, []string{"001_a"}, versionsA)
	assert.Equal(t, []string{"001_b"}, versionsB)
	assert.True(t, appliedMatch("001_a", "001_a"), "stem 行精确匹配")
	assert.True(t, appliedMatch("001", "001_a"), "legacy 数字行按前缀匹配")
	assert.False(t, appliedMatch("001_b", "001_a"), "他树 stem 行不得命中")
}

// 框架迁移全量过一遍 scan：文件名合法、数字前缀不撞、无内嵌 BEGIN/COMMIT
// （issue 5 守卫对所有真实框架迁移常驻生效；example 产品迁移的同款守卫在
// example 模块内测）。
func TestScanFrameworkMigrationsClean(t *testing.T) {
	_, _, versions, err := New(nil, migrations.FS, ".").scan()
	require.NoError(t, err, "framework migrations must pass scan guards")
	seen := map[string]bool{}
	for _, v := range versions {
		d := legacyDigits(v)
		assert.False(t, seen[d], "duplicate numeric prefix %s", d)
		seen[d] = true
	}
}

// veilgateai issue 5 回归：迁移文件自带 BEGIN/COMMIT 在 scan 阶段拒绝。
func TestScanRejectsEmbeddedTransactionBoundaries(t *testing.T) {
	cases := []struct {
		name, file, data string
		wantErr          string
	}{
		{"首 BEGIN", "001_begin.up.sql", "BEGIN;\nCREATE TABLE x();\nCOMMIT;", "starts with its own BEGIN"},
		{"注释后首 BEGIN", "001_begin2.up.sql", "-- leading comment\nBEGIN;\nSELECT 1;", "starts with its own BEGIN"},
		{"尾 COMMIT", "001_commit.up.sql", "CREATE TABLE x();\nCOMMIT;", "ends with its own COMMIT"},
		{"尾 COMMIT 带注释", "001_commit2.up.sql", "CREATE TABLE x();\nCOMMIT;\n-- done", "ends with its own COMMIT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, err := New(nil, fstest.MapFS{c.file: &fstest.MapFile{Data: []byte(c.data)}}, ".").scan()
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.wantErr)
		})
	}
	// no-transaction 文件自带边界是语义本身，不拒绝。
	_, _, _, err := New(nil, fstest.MapFS{
		"001_ok.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE x();")},
		"002_notx.up.sql": &fstest.MapFile{Data: []byte(
			"-- migrate:no-transaction\nBEGIN;\nDO $$ BEGIN END $$;\nCOMMIT;")},
	}, ".").scan()
	require.NoError(t, err)
	// DO $$ BEGIN ... END $$ 块是合法 SQL，不得误报。
	_, _, _, err = New(nil, fstest.MapFS{
		"003_doblock.up.sql": &fstest.MapFile{Data: []byte(
			"DO $$\nBEGIN\n  EXECUTE 'SELECT 1';\nEND $$;")},
	}, ".").scan()
	require.NoError(t, err)
}

func TestDownRejectsZeroLimit(t *testing.T) {
	m := New(nil, embed.FS{}, ".")
	_, err := m.Down(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "拒绝执行")
	assert.Contains(t, err.Error(), "负数", "错误信息必须指明全量回滚的 opt-in 路径")
}

func TestHasNoTxMarker(t *testing.T) {
	cases := []struct {
		name string
		data string
		want bool
	}{
		{"规范形", "-- migrate:no-transaction\nCREATE INDEX CONCURRENTLY i ON t(c);", true},
		{"BOM 前缀", "\uFEFF-- migrate:no-transaction\nCREATE INDEX i ON t(c);", true},
		{"大小写变体", "-- MIGRATE:NO-TRANSACTION\nSELECT 1;", true},
		{"BOM+空白+大小写", "\uFEFF\n  -- Migrate:No-Transaction\nSELECT 1;", true},
		{"标记不在开头", "SELECT 1;\n-- migrate:no-transaction", false},
		{"普通注释", "-- migrate:transaction\nSELECT 1;", false},
		{"普通 DDL", "CREATE TABLE t(id int);", false},
		{"空", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, hasNoTxMarker(c.data))
		})
	}
}
