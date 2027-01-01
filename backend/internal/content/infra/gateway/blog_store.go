package gateway

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/gateway"
)

type blogStore struct {
	base   *url.URL
	tokens map[string]string
}

// NewBlogStore の base は taramanji cloud のストレージ（http://cloud-storage.taramanji-cloud.svc.cluster.local:8080）。
// tokens はバケットごとのトークンで、ここにないバケットには触れない
func NewBlogStore(base string, tokens map[string]string) (gateway.BlogStore, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("BLOG_STORAGE_URL is not a URL")
	}
	return &blogStore{base: u, tokens: tokens}, nil
}

func (s *blogStore) Proxy(w http.ResponseWriter, r *http.Request, bucket, key string) {
	token := s.tokens[bucket]
	if token == "" {
		http.Error(w, "unknown bucket", http.StatusNotFound)
		return
	}
	target := *s.base
	target.Path = "/b/" + bucket
	if key != "" {
		target.Path += "/" + key
	}
	(&httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &target
			pr.Out.Host = target.Host
			// 管理者のセッション（Cookie）はストレージに渡さない
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Set("Authorization", "Bearer "+token)
		},
		ModifyResponse: func(res *http.Response) error {
			// トークンが合わないのは設定の間違い。401 のまま返すと、画面がログイン切れと見分けられない
			if res.StatusCode == http.StatusUnauthorized {
				return fmt.Errorf("storage rejected the token of %s", bucket)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.ErrorContext(r.Context(), "blog storage failed", "error", err)
			http.Error(w, "storage is unavailable", http.StatusBadGateway)
		},
	}).ServeHTTP(w, r)
}
