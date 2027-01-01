package handler_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cloudstorage "github.com/javalangruntimeexception/taramanji/backend/internal/cloud/storage"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/handler"
	infragw "github.com/javalangruntimeexception/taramanji/backend/internal/content/infra/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/auth"
)

const (
	admin  = "admin@example.com"
	origin = "https://blogs.taramanji.com"
)

// 本物のストレージ（taramanji cloud）の前に置いて、口を通しで確かめる
func newBlog(t *testing.T) (http.Handler, *cloudstorage.Store) {
	t.Helper()
	t.Setenv("AUTH_SECRET", strings.Repeat("s", 40))
	t.Setenv("ADMIN_EMAIL", admin)
	key := []byte(strings.Repeat("k", 32))
	store, err := cloudstorage.New(t.TempDir(), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Reconcile([]string{"blog", "blog-drafts", "other"}); err != nil {
		t.Fatal(err)
	}
	upstream := store.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("管理者の Cookie がストレージに渡っている")
		}
		upstream.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	gw, err := infragw.NewBlogStore(srv.URL, map[string]string{"blog": cloudstorage.Token(key, "blog"), "blog-drafts": "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	return mount(gw), store
}

func mount(gw gateway.BlogStore) http.Handler {
	mux := http.NewServeMux()
	handler.NewBlogHandler(gw).Register(mux)
	return mux
}

func call(t *testing.T, h http.Handler, method, path, body, email string, header ...string) *http.Response {
	t.Helper()
	r := httptest.NewRequest(method, origin+"/api/blog/objects/"+path, strings.NewReader(body))
	if email != "" {
		token, err := auth.Sign(auth.User{Email: email}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(auth.SessionCookie(token, true))
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func TestBlogReadWrite(t *testing.T) {
	h, _ := newBlog(t)
	if res := call(t, h, "GET", "blog/posts/index.json", "", admin); res.StatusCode != 404 || res.Header.Get("X-Blog-Object") != "missing" {
		t.Fatalf("ない: %d %q", res.StatusCode, res.Header.Get("X-Blog-Object"))
	}
	if res := call(t, h, "PUT", "blog/posts/index.json", "[]", admin, "Origin", origin); res.StatusCode != 204 {
		t.Fatalf("置く: %d", res.StatusCode)
	}
	res := call(t, h, "GET", "blog/posts/index.json", "", admin)
	if b, _ := io.ReadAll(res.Body); string(b) != "[]" || res.Header.Get("Content-Security-Policy") != "sandbox" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("取り出す: %q %v", b, res.Header)
	}
	res = call(t, h, "GET", "blog", "", admin)
	if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), `"key":"posts/index.json"`) {
		t.Fatalf("一覧: %q", b)
	}
	if res := call(t, h, "DELETE", "blog/posts/index.json", "", admin); res.StatusCode != 204 {
		t.Fatalf("消す: %d", res.StatusCode)
	}
}

func TestBlogRejects(t *testing.T) {
	h, _ := newBlog(t)
	for _, c := range []struct {
		name, method, path, email string
		header                    []string
		want                      int
	}{
		{"未ログイン", "GET", "blog/a", "", nil, 401},
		{"未ログインの書き込み", "PUT", "blog/a", "", nil, 401},
		{"許可していない人", "PUT", "blog/a", "other@example.com", nil, 403},
		{"ほかのサイトから", "PUT", "blog/a", admin, []string{"Origin", "https://evil.example"}, 403},
		{"同じドメインの別のホストから", "DELETE", "blog/a", admin, []string{"Sec-Fetch-Site", "same-site"}, 403},
		{"ブログのほかのバケット", "GET", "other/a", admin, nil, 404},
		{"別のバケットへ抜ける", "PUT", "blog/%2e%2e/other/a", admin, nil, 400},
		{"POST", "POST", "blog/a", admin, nil, 405},
		{"トークンの間違いはログイン切れにしない", "GET", "blog-drafts/a", admin, nil, 502},
	} {
		if res := call(t, h, c.method, c.path, "x", c.email, c.header...); res.StatusCode != c.want {
			t.Errorf("%s: %d（期待は %d）", c.name, res.StatusCode, c.want)
		}
	}
	if res := call(t, mount(nil), "GET", "blog", "", admin); res.StatusCode != 503 {
		t.Errorf("バケットのない環境: %d", res.StatusCode)
	}
	if res := call(t, mount(nil), "GET", "blog", "", ""); res.StatusCode != 401 {
		t.Errorf("バケットのない環境でも、先にログインを確かめる: %d", res.StatusCode)
	}
}

func TestBlogTooLarge(t *testing.T) {
	h, _ := newBlog(t)
	if res := call(t, h, "PUT", "blog/a.png", strings.Repeat("x", 25<<20+1), admin); res.StatusCode != 413 {
		t.Fatalf("大きすぎる: %d", res.StatusCode)
	}
}

func TestResourceName(t *testing.T) {
	if got := handler.ResourceName(httptest.NewRequest("PUT", "/api/blog/objects/blog/a/b.png", nil)); got != "PUT /api/blog/objects/*" {
		t.Error(got)
	}
	if got := handler.ResourceName(httptest.NewRequest("POST", "/taramanji.content.v1.ContentService/X", nil)); got != "POST /taramanji.content.v1.ContentService/X" {
		t.Error(got)
	}
}
