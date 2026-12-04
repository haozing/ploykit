package videohttp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Task 12 门禁：Components 未接线 → 503 E_NOT_CONFIGURED（四个路由一致，
// 在触达任何状态之前）；catalog/export 在 nil 表面同样 503。
func TestComponentRoutes_NotConfigured(t *testing.T) {
	d := Deps{Svc: svc(true)}
	paths := []struct {
		name    string
		handler handlerFunc
	}{
		{"catalog", d.handleListComponents},
		{"compile", d.handleCompileComponent},
		{"export", d.handleExportComponent},
		{"import", d.handleImportComponent},
	}
	for _, tc := range paths {
		rec := run(tc.handler, "POST", "/api/video/components", `{}`, principal("ws", true), nil)
		require.Equal(t, 503, rec.Code, "%s must degrade structurally", tc.name)
		require.Contains(t, rec.Body.String(), "E_NOT_CONFIGURED", tc.name)
	}
}

// compile 的入参校验：缺 viewport/fps 是 400（service 已接线但输入非法——
// 用真 repo fake 组一个 Components 面只到校验层）。
func TestComponentRoutes_CompileValidation(t *testing.T) {
	d := Deps{Svc: svc(true), Components: videoapp.NewComponentService(httpFakeRepo{}, nil, nil, nil)}
	rec := run(d.handleCompileComponent, "POST", "/api/video/components/compile",
		`{"source":{"kind":"node"},"style":{}}`, principal("ws", true), nil)
	require.Equal(t, 400, rec.Code)
	require.Contains(t, rec.Body.String(), "required")
}

// httpFakeRepo 是 HTTP 校验层测试的最小仓库假体（入参校验先于任何仓库调用；
// 未实现的读写一律 not-found——合法输入不会走到它们）。
type httpFakeRepo struct{}

func (httpFakeRepo) PutSource(context.Context, *videoapp.ComponentSource) error {
	return errors.New("not implemented")
}

func (httpFakeRepo) Source(context.Context, string, string) (*videoapp.ComponentSource, error) {
	return nil, videoapp.ErrNotFound
}

func (httpFakeRepo) PutVariant(context.Context, *videoapp.ComponentVariant) error {
	return errors.New("not implemented")
}

func (httpFakeRepo) Variant(context.Context, string, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}

func (httpFakeRepo) VariantByHash(context.Context, string, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}

func (httpFakeRepo) ReviewAndPublish(context.Context, string, string, string, json.RawMessage, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}
