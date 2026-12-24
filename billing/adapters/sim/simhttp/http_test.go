package simhttp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/adapters/sim"
	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/platform/webx"
)

// DEV-ONLY 兜底:Production=true 必须拒绝挂载(panic——伪造支付 webhook 的
// 接口绝不能进生产,接线侧双重门控之外的最后防线)。
func TestMountPanicsInProduction(t *testing.T) {
	defer func() {
		r := recover()
		require.NotNil(t, r, "Production=true 必须拒绝挂载(panic 兜底)")
		assert.Contains(t, fmtString(r), "DEV-ONLY")
	}()
	Mount(http.NewServeMux(), Deps{Production: true})
}

func fmtString(v any) string { b, _ := json.Marshal(v); return string(b) }

func simStripeChannel(t *testing.T) app.PaymentChannel {
	t.Helper()
	factories := sim.Factories(func(string) string { return "" })
	ch, err := factories[sim.NameStripe](nil)
	require.NoError(t, err)
	return ch
}

// serve runs a request against mux in-process so the principal attached to
// the request context is preserved (a real network hop would drop it).
func serve(mux *http.ServeMux, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func reqWithPrincipal(method, target string, body []byte, p *webx.Principal) *http.Request {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if p != nil {
		req = req.WithContext(webx.WithPrincipal(req.Context(), p))
	}
	return req
}

var adminPrincipal = &webx.Principal{UserID: "usr_admin", IsPlatformAdmin: true}

// 所有路由都要求已认证的平台管理员:匿名 401、普通会话 403。
func TestMount_RequiresPlatformAdmin(t *testing.T) {
	reg := app.NewChannelRegistry()
	reg.Register(simStripeChannel(t))
	mux := http.NewServeMux()
	Mount(mux, Deps{Channels: reg})

	member := &webx.Principal{UserID: "u1", WorkspaceID: "ws_1"}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/dev/billing-sim/" + sim.NameStripe + "/event"},
		{http.MethodPost, "/dev/billing-sim/" + sim.NameStripe + "/checkout"},
		{http.MethodGet, "/dev/billing-sim/" + sim.NameStripe + "/approve?order=x"},
	} {
		body := []byte(`{"event_type":"x"}`)
		w := serve(mux, reqWithPrincipal(tc.method, tc.path, body, nil))
		assert.Equal(t, http.StatusUnauthorized, w.Code, "anonymous: "+tc.path)

		w = serve(mux, reqWithPrincipal(tc.method, tc.path, body, member))
		assert.Equal(t, http.StatusForbidden, w.Code, "non-admin: "+tc.path)
	}
}

// 未知渠道/非 sim 渠道一律 404(管理员身份下才进入渠道校验)。
func TestHandleEvent_RejectsUnknownChannel(t *testing.T) {
	reg := app.NewChannelRegistry()
	deps := Deps{Channels: reg}
	mux := http.NewServeMux()
	Mount(mux, deps)

	for _, channel := range []string{"waffo", "stripe", "paypal", "manual", "nope"} {
		w := serve(mux, reqWithPrincipal(http.MethodPost, "/dev/billing-sim/"+channel+"/event",
			[]byte(`{"event_type":"x"}`), adminPrincipal))
		assert.Equal(t, http.StatusNotFound, w.Code, "真渠道名/未知名都不是 sim 渠道: "+channel)
	}
}

// repeat 有上限:单请求不能把事件投递循环放大成百万次 DB 写入。
func TestHandleEvent_RepeatCapped(t *testing.T) {
	reg := app.NewChannelRegistry()
	reg.Register(simStripeChannel(t))
	mux := http.NewServeMux()
	Mount(mux, Deps{Channels: reg})

	w := serve(mux, reqWithPrincipal(http.MethodPost, "/dev/billing-sim/"+sim.NameStripe+"/event",
		[]byte(`{"event_type":"checkout.session.completed","order_id":"x","repeat":100000}`), adminPrincipal))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// 守卫在 handler 内、Guard 只是可选外层。
func TestAuthorizeRunsInjectedGuard(t *testing.T) {
	called := false
	mux := http.NewServeMux()
	Mount(mux, Deps{Guard: func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusTeapot)
		})
	}})
	w := serve(mux, reqWithPrincipal(http.MethodGet, "/dev/billing-sim/simstripe/approve?order=x", nil, adminPrincipal))
	assert.True(t, called)
	assert.Equal(t, http.StatusTeapot, w.Code)
}
