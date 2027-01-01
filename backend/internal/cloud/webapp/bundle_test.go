package webapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/storage"
)

func TestBundle(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	store, err := storage.New(t.TempDir(), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Reconcile([]string{"webapp-shop"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(store.Handler().ServeHTTP))
	defer srv.Close()
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte("TOKEN"), 0o600)

	for name, c := range map[string]struct {
		files         map[string]string
		root, command string
		start         string
		want, absent  []string
	}{
		"Next.js": {files: map[string]string{".next/standalone/server.js": "s", ".next/standalone/node_modules/a/i.js": "a", ".next/static/x.js": "x", "public/logo.svg": "l", "src/page.tsx": "p"},
			start: "node server.js", want: []string{"app/server.js", "app/node_modules/a/i.js", "app/.next/static/x.js", "app/public/logo.svg"}, absent: []string{"app/src/page.tsx"}},
		"Next.js のモノレポ": {root: "apps/web", files: map[string]string{"apps/web/.next/standalone/apps/web/server.js": "s", "apps/web/.next/standalone/node_modules/a.js": "a", "apps/web/.next/static/x.js": "x"},
			start: "cd '/server/app/apps/web'", want: []string{"app/apps/web/server.js", "app/node_modules/a.js", "app/apps/web/.next/static/x.js"}},
		"Nuxt": {files: map[string]string{".output/server/index.mjs": "s", ".output/public/x.js": "x", "node_modules/big.js": "b"},
			start: "node .output/server/index.mjs", want: []string{"app/.output/server/index.mjs", "app/.output/public/x.js"}, absent: []string{"app/node_modules/big.js"}},
		"start スクリプト": {root: "web", files: map[string]string{"web/package.json": `{"scripts":{"start":"node s.js"}}`, "node_modules/a.js": "a", "web/.next/cache/big": "b"},
			start: "npm start", want: []string{"app/web/package.json", "app/node_modules/a.js"}, absent: []string{"app/web/.next/cache/big"}},
		"自分で決めたコマンド": {command: "node my.js", files: map[string]string{"my.js": "m"}, start: "node my.js", want: []string{"app/my.js"}},
	} {
		t.Run(name, func(t *testing.T) {
			src, out := t.TempDir(), t.TempDir()
			write(t, src, c.files)
			// 外を指すリンクは、中身を読まずにリンクのまま入る
			_ = os.Symlink(secret, filepath.Join(src, "leak"))
			u, token := srv.URL+"/b/webapp-shop/servers/b1.tar.gz", storage.Token(key, "webapp-shop")
			if _, _, _, err := Bundle(context.Background(), BundleConfig{Dir: src, AppRoot: c.root, StartCommand: c.command, URL: u, Token: token}); err != nil {
				t.Fatal(err)
			}
			if err := Unpack(context.Background(), u, token, out); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(filepath.Join(out, "start.sh")); !strings.Contains(string(b), c.start) {
				t.Errorf("start.sh: %s", b)
			}
			for _, f := range c.want {
				if _, err := os.Stat(filepath.Join(out, f)); err != nil {
					t.Error(err)
				}
			}
			for _, f := range c.absent {
				if _, err := os.Stat(filepath.Join(out, f)); err == nil {
					t.Errorf("要らないものが入っている: %s", f)
				}
			}
			if st, err := os.Lstat(filepath.Join(out, "app/leak")); err == nil && st.Mode().IsRegular() {
				t.Error("外のファイルの中身が入った")
			}
			if err := Unpack(context.Background(), u, "bad", t.TempDir()); err == nil {
				t.Error("トークンが違っても取れる")
			}
		})
	}
	empty := t.TempDir()
	write(t, empty, map[string]string{"package.json": "{}"})
	if _, _, _, err := Bundle(context.Background(), BundleConfig{Dir: empty, URL: srv.URL}); err == nil || !strings.Contains(err.Error(), "起動") {
		t.Fatalf("%v", err)
	}
}
