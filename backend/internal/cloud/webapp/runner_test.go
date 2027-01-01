package webapp

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/storage"
)

type entry struct {
	name, body, link string
}

func tarball(w io.Writer, entries []entry) {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: "me-shop-abc/" + e.name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(e.body))}
		if e.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		}
		_ = tw.WriteHeader(h)
		_, _ = io.WriteString(tw, e.body)
	}
	_ = tw.Close()
	_ = gz.Close()
}

func TestFetch(t *testing.T) {
	entries := []entry{{name: "package.json", body: "{}"}, {name: "src/a b.ts", body: "x"}}
	auth := ""
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.URL.Path + " " + r.Header.Get("Authorization")
		tarball(w, entries)
	}))
	defer gh.Close()
	dir := filepath.Join(t.TempDir(), "src")
	c := FetchConfig{API: gh.URL, Codeload: gh.URL, Repository: "me/shop", Commit: "abc", Dir: dir}
	if err := Fetch(context.Background(), c); err != nil || auth != "/me/shop/tar.gz/abc " {
		t.Fatalf("%v %q", err, auth)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src/a b.ts")); string(b) != "x" {
		t.Fatalf("%q", b)
	}
	c.Token, c.Dir = "tok", t.TempDir()
	if err := Fetch(context.Background(), c); err != nil || auth != "/repos/me/shop/tarball/abc Bearer tok" {
		t.Fatalf("%v %q", err, auth)
	}
	// 作業場の外には書けない（.. も、外を指すリンクの先も）
	outside := t.TempDir()
	for _, bad := range [][]entry{{{name: "../../evil", body: "x"}}, {{name: "link", link: outside}, {name: "link/evil", body: "x"}}} {
		entries, c.Dir = bad, t.TempDir()
		if Fetch(context.Background(), c) == nil {
			t.Errorf("通ってしまう: %+v", bad)
		}
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatal("外に書いてしまった")
	}
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublish(t *testing.T) {
	store, err := storage.New(t.TempDir(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Reconcile([]string{"webapp-shop"}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	puts := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		puts[strings.TrimPrefix(r.URL.Path, "/b/webapp-shop/sites/b1/")] = true
		mu.Unlock()
		store.Handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	app := t.TempDir()
	write(t, app, map[string]string{"package.json": "{}", "dist/index.html": "hi", "dist/empty.txt": "", "dist/日本 語/a#b.js": "x",
		"dist/.env": "SECRET", "dist/.git/config": "x", "dist/node_modules/x.js": "x", "dist/.well-known/a.json": "{}"})
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte("token"), 0o644)
	_ = os.Symlink(secret, filepath.Join(app, "dist/leak.txt"))
	c := PublishConfig{Dir: app, URL: srv.URL + "/b/webapp-shop/sites/b1", Token: storage.Token([]byte("0123456789abcdef0123456789abcdef"), "webapp-shop")}
	files, _, err := Publish(context.Background(), c)
	if err != nil || files != 4 {
		t.Fatalf("%d %v %v", files, err, puts)
	}
	for _, want := range []string{"index.html", "empty.txt", "日本 語/a#b.js", ".well-known/a.json"} {
		if !puts[want] {
			t.Errorf("%s がない: %v", want, puts)
		}
	}
	if puts["leak.txt"] || puts[".env"] {
		t.Fatalf("配ってはいけないもの: %v", puts)
	}
	// 出力先そのものが外を指すリンクでも読まない
	_ = os.Symlink(filepath.Dir(secret), filepath.Join(app, "escape"))
	c.OutputDir = "escape"
	if _, _, err := Publish(context.Background(), c); err == nil {
		t.Fatal("作業場の外を配ってしまう")
	}
	c.OutputDir, c.Token = "dist", "bad"
	if _, _, err := Publish(context.Background(), c); err == nil || !strings.Contains(err.Error(), "401") && !strings.Contains(err.Error(), "403") {
		t.Fatalf("トークン違い: %v", err)
	}
	// 出力先が見つからないときは、理由を言う。package.json がなければ一番上を配る
	plain := t.TempDir()
	write(t, plain, map[string]string{"package.json": "{}", "index.html": "src"})
	c = PublishConfig{Dir: plain, URL: c.URL, Token: c.Token}
	if _, _, err := Publish(context.Background(), c); err == nil || !strings.Contains(err.Error(), "出力先") {
		t.Fatalf("%v", err)
	}
}
