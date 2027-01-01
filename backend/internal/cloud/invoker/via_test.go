package invoker

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// サブドメイン → CDN → API と渡し直しても、途中に 1 つでもログインのない入口があれば、API キーを求める。
// 関数には、利用者が見ているホスト名が届く
func TestAliasChain(t *testing.T) {
	_, meta, _ := service.NewAPIKey("ci")
	var inv *Invoker
	secret := []byte("0123456789abcdef0123456789abcdef")
	fn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("X-Forwarded-Host") + " " + r.Header.Get(HeaderEvent)))
	}))
	defer fn.Close()
	// 本物の Envoy と同じく、ホスト名ごとの HTTPRoute のヘッダーを付ける
	cdnOrigin := "shop"
	envoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "shop-cdn-cloud.taramanji.com":
			r.Header.Set(service.HeaderAPIOrigin, cdnOrigin)
		case "shop-apigw-cloud.taramanji.com":
			r.Header.Del(service.HeaderAPIOrigin)
			r.Header.Set(service.HeaderFunction, "fn")
			r.Header.Set(service.HeaderAuth, service.AuthAPIKey)
			r.Header.Set(service.HeaderAPIKeys, "ci="+meta.Hash)
		}
		inv.ServeHTTP(w, r)
	}))
	defer envoy.Close()
	eu, _ := url.Parse(envoy.URL)
	fu, _ := url.Parse(fn.URL)
	inv = New(Config{Scaler: &fakeScaler{fns: map[string]*gateway.FunctionState{"fn": {Name: "fn", Replicas: 1, Ready: 1}}}, Upstream: func(string) *url.URL { return fu },
		IdleTimeout: time.Minute, ColdStartTimeout: time.Second, GatewayURL: eu, APIHost: func(n string) string { return n + "-apigw-cloud.taramanji.com" },
		CloudHost: func(h string) bool { return strings.HasSuffix(h, "-cloud.taramanji.com") }, InternalSecret: secret})
	send := func(origin string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "https://shop.taramanji.com/x", nil)
		req.Header.Set(service.HeaderAPIOrigin, origin)
		// 外から、キューからの呼び出しを名乗っても届かない
		req.Header.Set(HeaderEvent, "queue")
		rec := httptest.NewRecorder()
		inv.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := send("host:shop-cdn-cloud.taramanji.com"); code != 200 || body != "shop.taramanji.com " {
		t.Fatalf("ログインあり: %d %q", code, body)
	}
	if code, _ := send("public:host:shop-cdn-cloud.taramanji.com"); code != http.StatusUnauthorized {
		t.Fatalf("公開のサブドメインから、キーなしで呼べた: %d", code)
	}
	cdnOrigin = "public:shop"
	if code, _ := send("host:shop-cdn-cloud.taramanji.com"); code != http.StatusUnauthorized {
		t.Fatalf("公開の CDN から、キーなしで呼べた: %d", code)
	}
	for _, bad := range []string{"host:evil.example.com", "host:", "public:host:evil.example.com"} {
		if code, _ := send(bad); code != http.StatusNotFound {
			t.Errorf("%s: %d", bad, code)
		}
	}
}
