package invoker

import (
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// フレームワークが、中身が変わると名前も変わるファイルだけを置くディレクトリ（Next.js・Astro・SvelteKit・Nuxt）
var immutableDirs = []string{"_next/static/", "_astro/", "_app/immutable/", "_nuxt/"}

// Vite は assets/<名前>-<8 文字のハッシュ>.<拡張子>。assets/ は手で書いたサイトもよく使うので、名前も見る
var viteHashRe = regexp.MustCompile(`^assets/(?:.*[-.])?([A-Za-z0-9_-]{8})\.[a-z0-9]+$`)

const immutableCache = "public, max-age=31536000, immutable"

// serveSite は Web アプリのビルド 1 つ（bucket の prefix の下）を配る（GET と HEAD だけ）。
//   - /about は about・about.html・about/index.html の順に探す
//   - spa なら、拡張子のないパスにファイルがないとき index.html を返す。拡張子のあるもの（消えた JS など）は 404 にする
//   - それでもなければ、404.html があれば 404 で返す
//   - ビルドを切り替えたらすぐ変わるように、毎回確かめさせる（no-cache）。ハッシュの付いたファイルだけ 1 年持たせる
func (i *Invoker) serveSite(w http.ResponseWriter, r *http.Request, bucket, prefix string, spa bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if i.c.StorageURL == nil || !service.ValidName(bucket) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// 頭に / を付けて Clean するので、.. を重ねても prefix の外（ほかのビルド・ログ）には出られない
	key := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	candidates := []string{key}
	if key == "" || strings.HasSuffix(r.URL.Path, "/") {
		candidates = []string{path.Join(key, "index.html")}
	} else if path.Ext(key) == "" {
		candidates = append(candidates, key+".html", key+"/index.html")
	}
	if spa && path.Ext(key) == "" {
		candidates = append(candidates, "index.html")
	}
	for _, k := range candidates {
		if i.sendSiteFile(w, r, bucket, prefix, k, http.StatusOK) {
			return
		}
	}
	// 404.html は中身をそのまま返す（Range や If-None-Match に答えると 206・304 になってしまう）
	plain := r.Clone(r.Context())
	for _, h := range []string{"Range", "If-None-Match", "If-Modified-Since", "If-Range"} {
		plain.Header.Del(h)
	}
	if i.sendSiteFile(w, plain, bucket, prefix, "404.html", http.StatusNotFound) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "not found", http.StatusNotFound)
}

// sendSiteFile はファイルがあれば返して true。ok は見つかったときの状態コード（404.html だけ 404）
func (i *Invoker) sendSiteFile(w http.ResponseWriter, r *http.Request, bucket, prefix, key string, ok int) bool {
	res, err := i.fetchObject(r, bucket, prefix+"/"+key)
	if err != nil {
		i.c.Log.Warn("storage failed", "bucket", bucket, "error", err)
		http.Error(w, "storage did not respond", http.StatusBadGateway)
		return true
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return false
	}
	for _, h := range objectHeaders {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	status := res.StatusCode
	switch {
	case ok != http.StatusOK:
		status = ok
		w.Header().Set("Cache-Control", "no-store")
	case status >= 400:
		w.Header().Set("Cache-Control", "no-store")
	case immutable(key):
		w.Header().Set("Cache-Control", immutableCache)
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(status)
	_, _ = io.Copy(w, res.Body)
	return true
}

func immutable(key string) bool {
	if strings.HasSuffix(key, ".html") {
		return false
	}
	for _, d := range immutableDirs {
		if strings.HasPrefix(key, d) {
			return true
		}
	}
	m := viteHashRe.FindStringSubmatch(key)
	return m != nil && looksHashed(m[1])
}

// looksHashed はふつうの単語や番号（Portrait・20240101・photo001）をハッシュと間違えない。
// 本物のハッシュを見落としても、毎回確かめさせるだけで、古いものは出ない
func looksHashed(s string) bool {
	if strings.ContainsFunc(s[1:], unicode.IsUpper) {
		return strings.ToUpper(s) != s
	}
	head := strings.TrimRight(s, "0123456789")
	return strings.ContainsFunc(head, unicode.IsDigit) && strings.ContainsFunc(s, unicode.IsLetter)
}
