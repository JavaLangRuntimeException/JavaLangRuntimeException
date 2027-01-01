// content は外部の公開情報（Qiita・connpass・ORCID・OGP）を返し、技術ブログの記事のファイルを管理者に読み書きさせるマイクロサービス。
package main

import (
	"log"
	"net/http"

	"github.com/javalangruntimeexception/taramanji/backend/internal/content/di"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/handler"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/infra/cache"
	infragw "github.com/javalangruntimeexception/taramanji/backend/internal/content/infra/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/content/usecase"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/env"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/logger"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/observability"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/redisx"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/server"
)

const serviceName = "content"

func main() {
	logger.Init()
	metrics, stop := observability.Init(serviceName)
	defer stop()

	rdb, err := redisx.New(serviceName)
	if err != nil {
		log.Fatal(err)
	}
	svc := service.NewContentService(
		infragw.NewQiita(env.Optional("QIITA_TOKEN", "")),
		infragw.NewConnpass(), infragw.NewOrcid(), infragw.NewOgpFetcher(),
		cache.NewRedisCache(rdb), nil,
	)
	handlers := di.NewHandlers(usecase.NewContentUsecase(svc, metrics))

	blog := handler.NewBlogHandler(blogStore())

	if err := server.RunNamed(serviceName, handler.ResourceName, func(mux *http.ServeMux) {
		handlers.Register(mux)
		blog.Register(mux)
	}); err != nil {
		log.Fatal(err)
	}
}

// blogStore は技術ブログのバケット（taramanji cloud）。トークンがない環境（本番のほか）では nil
func blogStore() gateway.BlogStore {
	public, drafts := env.Optional("BLOG_TOKEN", ""), env.Optional("BLOG_DRAFTS_TOKEN", "")
	if public == "" || drafts == "" {
		return nil
	}
	store, err := infragw.NewBlogStore(env.Required("BLOG_STORAGE_URL"), map[string]string{"blog": public, "blog-drafts": drafts})
	if err != nil {
		log.Fatal(err)
	}
	return store
}
