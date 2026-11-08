package works

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- visibility 状态机纯函数（表驱动；docs/12 §5.2 状态集）----

func TestCanTransition(t *testing.T) {
	cases := []struct {
		from, to string
		ok       bool
		note     string
	}{
		{VisibilityPrivate, VisibilityInReview, true, "提交审核"},
		{VisibilityInReview, VisibilityPrivate, true, "撤回"},
		{VisibilityInReview, VisibilityPublic, true, "审核通过【仅审核角色，端点 V2】"},
		{VisibilityInReview, VisibilityRejected, true, "审核驳回【仅审核角色】"},
		{VisibilityInReview, VisibilityRemoved, true, "审核下架【仅审核角色】"},
		{VisibilityPublic, VisibilityPrivate, true, "public→private 随时"},
		{VisibilityPublic, VisibilityRemoved, true, "运营下架【仅审核角色】"},
		{VisibilityRejected, VisibilityPrivate, true, "作者知悉驳回"},
		{VisibilityRejected, VisibilityInReview, true, "重新提交"},
		// 非法迁移：
		{VisibilityPrivate, VisibilityPublic, false, "跳过审核直发被拒（先审后发红线）"},
		{VisibilityPrivate, VisibilityRejected, false, "private→rejected 非法"},
		{VisibilityPrivate, VisibilityRemoved, false, "private→removed 非法"},
		{VisibilityPublic, VisibilityInReview, false, "public→in_review 非法（先 private）"},
		{VisibilityPublic, VisibilityRejected, false, "public→rejected 非法"},
		{VisibilityRejected, VisibilityPublic, false, "rejected→public 直发被拒"},
		{VisibilityRejected, VisibilityRemoved, false, "rejected→removed 非法"},
		{VisibilityRemoved, VisibilityPrivate, false, "removed 是运营终态"},
		{VisibilityRemoved, VisibilityPublic, false, "removed 是运营终态"},
		{VisibilityRemoved, VisibilityInReview, false, "removed 是运营终态"},
		{"draft", VisibilityPublic, false, "未知态一律拒绝"},
		{VisibilityPrivate, "draft", false, "未知目标一律拒绝"},
	}
	for _, c := range cases {
		assert.Equal(t, c.ok, canTransition(c.from, c.to), "%s→%s: %s", c.from, c.to, c.note)
	}
	// 同态 no-op 一律合法（PUT 语义：重复提交不报错）。
	for _, v := range []string{VisibilityPrivate, VisibilityInReview, VisibilityPublic, VisibilityRejected, VisibilityRemoved} {
		assert.True(t, canTransition(v, v), "self transition %s", v)
	}
}

func TestResolveVisibility(t *testing.T) {
	cases := []struct {
		name       string
		current    string
		requested  string
		want       string
		wantErr    bool
	}{
		{"空请求不改", VisibilityPublic, "", VisibilityPublic, false},
		{"同态不改", VisibilityPrivate, VisibilityPrivate, VisibilityPrivate, false},
		{"private 请求 public 强制送审", VisibilityPrivate, VisibilityPublic, VisibilityInReview, false},
		{"rejected 请求 public 强制送审", VisibilityRejected, VisibilityPublic, VisibilityInReview, false},
		{"in_review 重复请求 public 维持在审", VisibilityInReview, VisibilityPublic, VisibilityInReview, false},
		{"private 直发 rejected 拒绝", VisibilityPrivate, VisibilityRejected, "", true},
		{"private 请求 removed 拒绝（运营专用）", VisibilityPrivate, VisibilityRemoved, "", true},
		{"in_review 撤回 private", VisibilityInReview, VisibilityPrivate, VisibilityPrivate, false},
		{"public 取消公开", VisibilityPublic, VisibilityPrivate, VisibilityPrivate, false},
		{"public 请求 in_review 拒绝", VisibilityPublic, VisibilityInReview, "", true},
		{"rejected 重新提交", VisibilityRejected, VisibilityInReview, VisibilityInReview, false},
		{"removed 一切请求拒绝", VisibilityRemoved, VisibilityPrivate, "", true},
		{"未知取值拒绝", VisibilityPrivate, "draft", "", true},
		{"未知当前态拒绝", "draft", VisibilityPrivate, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveVisibility(c.current, c.requested)
			if c.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrInvalidTransition)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

// ---- 限频器（注入时钟，无 sleep）----

func TestRateLimiterFixedWindow(t *testing.T) {
	now := time.Unix(1700000000, 0)
	clock := func() time.Time { return now }
	l := newRateLimiter(clock)

	require.True(t, l.allow("k", time.Minute), "首次放行")
	assert.False(t, l.allow("k", time.Minute), "窗口内拒绝")

	now = now.Add(59 * time.Second)
	assert.False(t, l.allow("k", time.Minute), "窗口尾仍拒绝")

	now = now.Add(2 * time.Second)
	assert.True(t, l.allow("k", time.Minute), "窗口外重新放行")

	// 不同 key 互不影响。
	assert.True(t, l.allow("other", time.Minute))
	// 过期条目被惰性清理（压阈值后扫描）。
	now = now.Add(10 * time.Minute)
	for i := 0; i < 5000; i++ {
		l.allow(string(rune('a'+i%26))+"-"+string(rune('a'+i/26%26)), time.Minute)
	}
	assert.LessOrEqual(t, len(l.hit), 5000, "惰性清理生效，旧条目被清除")
}

func TestRateLimiterNilClockFallsBackToWallClock(t *testing.T) {
	l := newRateLimiter(nil)
	require.True(t, l.allow("k", time.Hour))
	assert.False(t, l.allow("k", time.Hour))
}

// ---- 纯辅助函数 ----

func TestRemixTitle(t *testing.T) {
	assert.Equal(t, "改自 暖色小屋", remixTitle("暖色小屋"))
	long := make([]rune, titleMaxRunes)
	for i := range long {
		long[i] = '屋'
	}
	got := remixTitle(string(long))
	assert.Len(t, []rune(got), titleMaxRunes, "超长截到 120 字")
	assert.True(t, len([]rune(got)) == titleMaxRunes && got[:len(remixPrefix)] == remixPrefix)
}

func TestAuthorDisplayStableAndMasked(t *testing.T) {
	a := authorDisplayFor("8a2f6c1e-90ab-4c3e-a1b2-3c4d5e6f7a8b")
	b := authorDisplayFor("8a2f6c1e-90ab-4c3e-a1b2-3c4d5e6f7a8b")
	c := authorDisplayFor("other-user")
	assert.Equal(t, a, b, "同一用户稳定")
	assert.NotEqual(t, a, c, "不同用户不同署名")
	assert.Regexp(t, `^小屋玩家#[0-9a-f]{4}$`, a, "后 4 位 hex，不绑真实身份")
}

func TestDecodeTagsContract(t *testing.T) {
	assert.Equal(t, []string{"a", "b"}, decodeTags([]byte(`["a","b"]`)))
	assert.Equal(t, []string{}, decodeTags(nil), "空列回退空数组（tags 永远是数组）")
	assert.Equal(t, []string{}, decodeTags([]byte(`not-json`)), "坏值回退空数组")
}

func TestAssetIDsFromManifest(t *testing.T) {
	ids := assetIDsFromManifest([]byte(`{"stickers":[{"id":"left-01"},{"id":"rug-02"},{}]}`))
	var got []string
	require.NoError(t, json.Unmarshal(ids, &got))
	assert.Equal(t, []string{"left-01", "rug-02"}, got, "空 id 槽位剔除")
	assert.Equal(t, []string{}, decodeTags(assetIDsFromManifest(nil)), "空 manifest → []")
}

func TestGalleryPageQuery(t *testing.T) {
	req := func(q string) *http.Request { return httptest.NewRequest("GET", "/api/v1/gallery"+q, nil) }
	page, limit, ok := galleryPageQuery(req(""))
	require.True(t, ok)
	assert.Equal(t, 1, page)
	assert.Equal(t, galleryDefaultLimit, limit)

	page, limit, ok = galleryPageQuery(req("?page=3&limit=99"))
	require.True(t, ok)
	assert.Equal(t, 3, page)
	assert.Equal(t, galleryMaxLimit, limit, "cap 50")

	for _, bad := range []string{"?page=0", "?page=-1", "?page=abc", "?limit=0", "?limit=-5", "?limit=x"} {
		_, _, ok := galleryPageQuery(req(bad))
		assert.False(t, ok, "bad query %s must be rejected", bad)
	}
}

// testLog 静音日志（断言走返回值，与 worksindex_test 同款）。
var testLog = slog.New(slog.NewTextHandler(io.Discard, nil))
