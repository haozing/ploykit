package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
)

func TestPrerenderBaseURL(t *testing.T) {
	// P1-8（2026-11-07）：未设置/非法值从「静默 no-op」改为返回错误（main 据此
	// exit 1 大声失败，--allow-relative-og 逃生阀放行）——分享卡全废必须构建期拦。
	cases := []struct {
		in   string
		want string
		err  bool
		note string
	}{
		{"", "", true, "未设置 = 硬失败"},
		{"   ", "", true, "空白 = 硬失败"},
		{"https://example.test", "https://example.test", false, "正例"},
		{"https://example.test/", "https://example.test", false, "尾斜杠剥除"},
		{" http://127.0.0.1:8030 ", "http://127.0.0.1:8030", false, "trim + 端口"},
		{"example.test", "", true, "漏 scheme = 硬失败"},
		{"/foo", "", true, "相对路径 = 硬失败"},
	}
	for _, c := range cases {
		got, err := prerenderBaseURL(c.in)
		if c.err {
			assert.Error(t, err, c.note)
			assert.Equal(t, "", got, c.note)
		} else {
			require.NoError(t, err, c.note)
			assert.Equal(t, c.want, got, c.note)
		}
	}
}

// 接线守卫：web/dist 的真实壳能被 ParseShellHead 提取出 favicon link，且
// viewport/charset 被排除（兜底与 charset 行由框架负责）。dist 未构建时
// skip——产物级断言由构建后的预渲染产物 grep 承担。
func TestShellParsedFromRealDist(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "web", "dist", "index.html"))
	if err != nil {
		t.Skip("web/dist 未构建，真实壳提取由构建链验证")
	}
	shell := renderx.ParseShellHead(string(data))
	require.NotEmpty(t, shell.HeadTags, "真实壳应至少提取出 favicon link")

	var icons int
	for _, e := range shell.HeadTags {
		blob := e.Tag
		for k, v := range e.Attrs {
			blob += " " + k + "=" + v
		}
		if strings.Contains(blob, "rel=icon") {
			icons++
		}
		if strings.Contains(blob, "viewport") || strings.Contains(blob, "charset") {
			t.Errorf("viewport/charset 应由排除规则拦下: %+v", e)
		}
	}
	assert.GreaterOrEqual(t, icons, 1, "example 壳应带 favicon link（web/index.html）")
}
