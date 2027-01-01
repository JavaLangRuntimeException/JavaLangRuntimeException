package handler

import (
	"net/http"
	"path"
	"strings"

	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/auth"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

// BlogPath は技術ブログの管理画面（blogs.taramanji.com/admin）が、記事のファイルを読み書きする口
const BlogPath = "/api/blog/objects/"

const (
	// 画像 1 枚の上限（画面は 20 MB まで）より少し大きくする
	maxBlogObjectBytes = 25 << 20
	// この口が「ファイルがない」と答えた印。経路の途中（入れ替え中の古い版など）が返した 404 を、
	// 画面が「一覧がまだない」と取り違えて、公開中の一覧を空で上書きしないため
	missingHeader = "X-Blog-Object"
)

// BlogHandler は管理者だけに、ブログのバケットの読み書きを通す。
//
//	GET    /api/blog/objects/{bucket}        一覧
//	GET    /api/blog/objects/{bucket}/{key}  取り出す
//	PUT    /api/blog/objects/{bucket}/{key}  置く
//	DELETE /api/blog/objects/{bucket}/{key}  消す
type BlogHandler struct {
	// store が nil なら、この環境にはバケットがない（本番だけにある）
	store gateway.BlogStore
}

func NewBlogHandler(store gateway.BlogStore) *BlogHandler { return &BlogHandler{store: store} }

func (h *BlogHandler) Register(mux *http.ServeMux) {
	guard := http.NewCrossOriginProtection()
	mux.Handle("GET "+BlogPath+"{bucket}", h.admin(h.object))
	mux.Handle(BlogPath+"{bucket}/{key...}", guard.Handler(h.admin(h.object)))
}

func (h *BlogHandler) admin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if _, err := auth.CheckAdmin(r.Header); err != nil {
			errs.NewErrorWriter().WriteError(w, r, err)
			return
		}
		if h.store == nil {
			http.Error(w, "blog storage is not configured", http.StatusServiceUnavailable)
			return
		}
		next(w, r)
	})
}

func (h *BlogHandler) object(w http.ResponseWriter, r *http.Request) {
	bucket, key := r.PathValue("bucket"), r.PathValue("key")
	if key != "" && path.Clean("/"+key) != "/"+key {
		http.Error(w, "invalid key", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// 置いた HTML を、管理画面と同じオリジンで動かさない
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Security-Policy", "sandbox")
		w = &missingWriter{ResponseWriter: w}
	case http.MethodPut, http.MethodDelete:
		if key == "" {
			http.Error(w, "key is required", http.StatusBadRequest)
			return
		}
		if r.ContentLength > maxBlogObjectBytes {
			http.Error(w, "object is too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBlogObjectBytes)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.store.Proxy(w, r, bucket, key)
}

// missingWriter は、ストレージの 404 に印を付ける
type missingWriter struct{ http.ResponseWriter }

func (w *missingWriter) WriteHeader(status int) {
	if status == http.StatusNotFound {
		w.Header().Set(missingHeader, "missing")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *missingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ResourceName は APM のリソース名。キーは記事や画像ごとに違うので、名前に入れない
func ResourceName(r *http.Request) string {
	if strings.HasPrefix(r.URL.Path, BlogPath) {
		return r.Method + " " + BlogPath + "*"
	}
	return r.Method + " " + r.URL.Path
}
