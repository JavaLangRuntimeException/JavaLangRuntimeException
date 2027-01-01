package invoker

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

func TestServeSite(t *testing.T) {
	files := map[string]string{
		"/webapp-shop/sites/b1/index.html": "home", "/webapp-shop/sites/b1/about.html": "about", "/webapp-shop/sites/b1/docs/index.html": "docs",
		"/webapp-shop/sites/b1/assets/index-CmdHr-Em.js": "js", "/webapp-shop/logs/b1.log": "secret log", "/webapp-shop/sites/b2/index.html": "old",
	}
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := files[r.URL.Path]; ok {
			_, _ = io.WriteString(w, body)
			return
		}
		http.NotFound(w, r)
	}))
	defer store.Close()
	inv, _, _ := setup(t)
	inv.c.StorageURL, _ = url.Parse(store.URL)
	check := func(path, spa string, code int, body, cache string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://main--shop-web-cloud.taramanji.com"+path, nil)
		req.Header.Set(service.HeaderBucket, "webapp-shop/sites/b1")
		req.Header.Set(service.HeaderSPA, spa)
		rec := httptest.NewRecorder()
		inv.ServeHTTP(rec, req)
		if rec.Code != code || (body != "" && rec.Body.String() != body) || rec.Header().Get("Cache-Control") != cache {
			t.Errorf("%s (spa=%s): %d %q %q", path, spa, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
	}
	check("/", "false", 200, "home", "no-cache")
	check("/about", "false", 200, "about", "no-cache")
	check("/docs", "false", 200, "docs", "no-cache")
	check("/docs/", "false", 200, "docs", "no-cache")
	check("/assets/index-CmdHr-Em.js", "true", 200, "js", immutableCache)
	check("/users/1", "true", 200, "home", "no-cache")
	check("/users/1", "false", 404, "", "no-store")
	// 消えた JS に index.html を返さない（1 年持たされると直らない）
	check("/assets/gone.js", "true", 404, "", "no-store")
	// ビルドの外（ログ・ほかのビルド）には出られない
	check("/../../logs/b1.log", "false", 404, "", "no-store")
	check("/%2e%2e/%2e%2e/logs/b1.log", "false", 404, "", "no-store")
	check("/../b2/index.html", "false", 404, "", "no-store")
	files["/webapp-shop/sites/b1/404.html"] = "sorry"
	check("/none", "false", 404, "sorry", "no-store")
}

// 公開した Web アプリから API へは、ログイン済みとしては渡さない（渡すと、だれでも API キーなしで呼べる）
func TestPublicOriginIsNotSigned(t *testing.T) {
	got := make(chan string, 1)
	envoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Host + " " + r.Header.Get(HeaderVia) }))
	defer envoy.Close()
	u, _ := url.Parse(envoy.URL)
	inv := New(Config{Scaler: &fakeScaler{fns: map[string]*gateway.FunctionState{}}, Upstream: func(string) *url.URL { return u }, IdleTimeout: time.Minute,
		ColdStartTimeout: time.Second, GatewayURL: u, APIHost: func(name string) string { return name + "-apigw-cloud.taramanji.com" },
		InternalSecret: []byte("0123456789abcdef0123456789abcdef")})
	send := func(origin string) string {
		req := httptest.NewRequest(http.MethodGet, "https://main--shop-web-cloud.taramanji.com/api", nil)
		req.Header.Set(service.HeaderAPIOrigin, origin)
		// 外から偽の署名を付けて来ても、そのまま渡さない
		req.Header.Set(HeaderVia, "forged")
		inv.ServeHTTP(httptest.NewRecorder(), req)
		return <-got
	}
	for origin, kind := range map[string]string{"public:shop": ViaPublic, "shop": ViaLogin} {
		host, sig, _ := strings.Cut(send(origin), " ")
		if v, ok := Verify(inv.c.InternalSecret, sig, host, time.Now()); host != "shop-apigw-cloud.taramanji.com" || !ok || v.Kind != kind || v.Host != "main--shop-web-cloud.taramanji.com" {
			t.Fatalf("%s: %q %+v", origin, host, v)
		}
	}
}

// 名前が変わらないファイルを 1 年持たせると、直しても利用者に届かない
func TestImmutable(t *testing.T) {
	for key, want := range map[string]bool{
		"assets/index-CmdHr-Em.js": true, "assets/index-DEm2-gV0.css": true, "assets/a-a1b2c3d4.js": true, "_astro/x.css": true, "_next/static/chunks/main.js": true,
		"assets/css/main.css": false, "assets/hero-Portrait.jpg": false, "assets/img-20240101.jpg": false, "assets/img-photo001.jpg": false,
		"assets/main-overview.css": false, "assets/js/jquery.min.js": false, "index.html": false, "_astro/x.html": false, "app.js": false,
	} {
		if immutable(key) != want {
			t.Errorf("%s: %v", key, !want)
		}
	}
}
