// cloud は taramanji cloud（個人用の小さなクラウド）のマネジメントコンソールの API。
// cloud.taramanji.com の Cloudflare Access の JWT だけを信じ、taramanji.com のセッション（AUTH_SECRET）は持たない。
package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/argoview"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/backup"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/controller"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/core"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/deployer"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/di"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/dynamo"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/firehose"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/iam"
	infragw "github.com/javalangruntimeexception/taramanji/backend/internal/cloud/infra/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/invoker"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/queue"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/scheduler"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/storage"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/usecase"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/userpool"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/webapp"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/cfaccess"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/env"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/logger"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/observability"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/server"
)

const serviceName = "cloud-api"

func main() {
	// Web アプリのビルドの Job の中の段。短く終わり、ログは利用者が読むので、計測も JSON のログも使わない
	switch env.Optional("CLOUD_MODE", "api") {
	case "webapp-fetch":
		runWebAppFetch()
		return
	case "webapp-publish":
		runWebAppPublish()
		return
	case "webapp-unpack":
		runWebAppUnpack()
		return
	case "install":
		// 自分自身を INSTALL_TO に写す（PostgreSQL の道具のあるイメージの中で動かすため。cloud-backup の initContainer）
		if err := install(env.Required("INSTALL_TO")); err != nil {
			log.Fatal(err)
		}
		return
	}
	logger.Init()
	_, stop := observability.Init(serviceName)
	defer stop()

	// 同じイメージを役割ごとに動かす: コンソールの API（既定）・関数と CDN のデータプレーン（gateway）・
	// オブジェクトストレージ（storage）・データベースと接続先のコントローラー（controller）
	switch env.Optional("CLOUD_MODE", "api") {
	case "gateway":
		runGateway()
		return
	case "storage":
		runStorage()
		return
	case "controller":
		runController()
		return
	case "queue":
		runQueue()
		return
	case "core":
		runCore()
		return
	case "backup":
		runBackup()
		return
	}

	verifier, err := cfaccess.New(cfaccess.Config{
		TeamDomain: env.Required("CF_ACCESS_TEAM_DOMAIN"),
		AUD:        env.Required("CF_ACCESS_AUD"),
		Email:      env.Required("ADMIN_EMAIL"),
		Origins:    []string{env.Required("CONSOLE_ORIGIN")},
	})
	if err != nil {
		log.Fatal(err)
	}
	namespace := env.Required("POD_NAMESPACE")
	kube, err := infragw.NewInClusterKube(namespace, env.Required("APPS_NAMESPACE"))
	if err != nil {
		log.Fatal(err)
	}
	kube.WithFunctions(env.Required("CLOUD_ENV"), functionCaps())
	reserveMiB, err := strconv.Atoi(env.Optional("CAPACITY_RESERVE_MIB", "2048"))
	if err != nil || reserveMiB < 0 {
		log.Fatal("CAPACITY_RESERVE_MIB must be a non-negative integer")
	}
	// メトリクスは本番だけ（キーを渡したときだけ）。dev / stg は Datadog が集めていない
	var metrics gateway.Metrics
	var monitors gateway.Monitors
	if key := env.Optional("DD_METRICS_API_KEY", ""); key != "" {
		site, appKey := env.Optional("DD_METRICS_SITE", "https://api.us5.datadoghq.com"), env.Required("DD_METRICS_APP_KEY")
		metrics = infragw.NewDatadog(site, key, appKey)
		// アプリの監視（Datadog のモニター）。アプリケーションキーに monitors_read・monitors_write を足したときだけ有効にする
		if env.Optional("ALERTS_ENABLED", "") == "true" {
			monitors = infragw.NewDatadogMonitors(site, key, appKey)
		}
	}
	cloudEnv := env.Required("CLOUD_ENV")
	// アプリの YAML の置き場（アプリ専用のリポジトリ）。トークンがなければホスティングは使えない（容量・メトリクスは動く）
	var apps gateway.ResourceStore
	appsRepo := env.Optional("APPS_REPO", "")
	if token := env.Optional("APPS_REPO_TOKEN", ""); token != "" && appsRepo != "" {
		if apps, err = infragw.NewGitHubResourceStore(infragw.GitHubConfig{Repo: appsRepo, Branch: env.Optional("APPS_REPO_BRANCH", "main"), Dir: cloudEnv, Token: token}); err != nil {
			log.Fatal(err)
		}
	}
	cluster := env.Optional("METRICS_CLUSTER", "taramanji-kind")
	hostSuffix := env.Required("HOST_SUFFIX")
	// オブジェクトストレージ（cloud-storage）。マスターキーがなければバケットの中身は扱えない
	var objects gateway.ObjectStore
	if key := secretEnv("STORAGE_MASTER_KEY", false); key != "" {
		if objects, err = infragw.NewObjectStore(env.Optional("STORAGE_URL", "http://cloud-storage:8080"), storage.Token([]byte(key), "*")); err != nil {
			log.Fatal(err)
		}
	}
	// CDN の独自ドメインに使えるゾーン（本番だけ。taramanji.com）
	aliasZone := env.Optional("CUSTOM_DOMAIN_ZONE", "")
	// 公開ホスト名の DNS の自動登録（Cloudflare）。トークンがなければ手で登録する
	var dns gateway.DNS
	if token := env.Optional("CF_DNS_API_TOKEN", ""); token != "" {
		if dns, err = infragw.NewCloudflareDNS(infragw.CloudflareDNSConfig{Token: token, ZoneID: env.Required("CF_ZONE_ID"),
			TunnelID: env.Required("CF_TUNNEL_ID"), HostSuffix: hostSuffix, AliasZone: aliasZone}); err != nil {
			log.Fatal(err)
		}
	}
	// Cloudflare のエッジのキャッシュの消去（Cache Purge の権限のトークン。CF_PURGE_API_TOKEN がなければ DNS のトークンを使う）
	purger := cachePurger(hostSuffix, aliasZone)
	// CDN の独自ドメインを Cloudflare Access で守る（Access: Apps and Policies の編集のトークン）。なければ独自ドメインは足せない
	var access gateway.AccessHosts
	if token := secretEnv("CF_ACCESS_API_TOKEN", false); token != "" && aliasZone != "" {
		if access, err = infragw.NewCloudflareAccess(infragw.CloudflareAccessConfig{Token: token, AccountID: env.Required("CF_ACCOUNT_ID")}); err != nil {
			log.Fatal(err)
		}
	}

	// Web アプリ（ビルド用の namespace があるときだけ）。コンソールは様子とビルドのログを読むだけ
	var webApps service.WebAppReader
	if ns := env.Optional("BUILDS_NAMESPACE", ""); ns != "" {
		webApps = kube.WithBuilds(ns).WithServers(env.Optional("SERVERS_NAMESPACE", ""))
	}

	// キュー（cloud-queue が動いている環境だけ）
	var queues gateway.QueueAdmin
	if base, key := env.Optional("QUEUE_URL", ""), secretEnv("STORAGE_MASTER_KEY", false); base != "" && key != "" {
		queues = infragw.NewQueueAdmin(base, storage.Token([]byte(key), queue.AdminScope))
	}

	// ロールとテーブル（cloud-core が動いている環境だけ）
	var coreAdmin gateway.CoreAdmin
	if base, key := env.Optional("CORE_URL", ""), secretEnv("STORAGE_MASTER_KEY", false); base != "" && key != "" {
		coreAdmin = infragw.NewCoreAdmin(base, storage.Token([]byte(key), core.AdminScope))
	}

	var snapshots gateway.Snapshots
	if base, key := env.Optional("BACKUP_URL", ""), secretEnv("STORAGE_MASTER_KEY", false); base != "" && key != "" {
		snapshots = infragw.NewSnapshots(base, storage.Token([]byte(key), backup.AdminScope))
	}

	uc := usecase.NewConsoleUsecase(usecase.Deps{
		Snapshots:   snapshots,
		Core:        coreAdmin,
		Queues:      queues,
		WebApps:     webApps,
		Environment: cloudEnv,
		Cluster:     kube,
		Capacity:    kube,
		// taramanji.com・gws の伸びしろ（既定 2 GiB）。アプリの「あと何個」はこれを除いた空きで数える
		MemoryReserve:  int64(reserveMiB) << 20,
		Metrics:        metrics,
		Apps:           apps,
		AppsRepository: appsRepo,
		Monitors:       monitors,
		AlertScope: service.AlertScope{Environment: cloudEnv, Cluster: cluster, Namespace: env.Required("APPS_NAMESPACE"),
			APMEnv: env.Optional("DD_ENV", "prod"), InvokerService: gatewayServiceName},
		APITarget: service.APITarget{HostSuffix: hostSuffix, InvokerNamespace: namespace, AliasZone: aliasZone},
		Objects:   objects,
		State:     kube,
		// シークレットの値は、クラスターの Sealed Secrets の公開鍵で暗号化してからリポジトリに置く
		Sealer: kube,
		// 共有の PostgreSQL / Redis とコントローラー（cloud-ctl）を、この環境に入れてあるか
		DatabasesEnabled: env.Optional("DATABASES_ENABLED", "") == "true",
		DNS:              dns,
		Access:           access,
		Purger:           purger,
		IdleTimeout:      idleTimeout(),
		MetricsScope: service.MetricsScope{
			Cluster:     cluster,
			Namespaces:  strings.Split(env.Optional("METRICS_NAMESPACES", namespace), ","),
			Gateway:     "cloud",
			APMEnv:      env.Optional("DD_ENV", "prod"),
			APMServices: []string{serviceName},
		},
	})
	handlers := di.NewHandlers(uc)
	if err := server.Run(serviceName, func(mux *http.ServeMux) {
		handlers.Register(mux, connect.WithInterceptors(verifier.Interceptor()))
		if objects != nil {
			mux.Handle("/_objects/{bucket}/{key...}", verifier.Middleware(objectHandler(objects)))
		}
	}); err != nil {
		log.Fatal(err)
	}
}

const gatewayServiceName = "cloud-gw"

// runGateway は API Gateway（データプレーン）。cloud の Envoy から来たリクエストを関数に渡し、
// 0 台なら起こし、しばらく来なければ 0 台に戻す。利用者の認証はしない（公開する API をそのまま通す）
func runGateway() {
	appsNamespace := env.Required("APPS_NAMESPACE")
	kube, err := infragw.NewInClusterKube(env.Required("POD_NAMESPACE"), appsNamespace)
	if err != nil {
		log.Fatal(err)
	}
	cloudEnv, caps := env.Required("CLOUD_ENV"), functionCaps()
	servers := env.Optional("SERVERS_NAMESPACE", "")
	kube.WithFunctions(cloudEnv, caps).WithServers(servers)
	idle := idleTimeout()
	// バケットを元にした CDN が読む、ストレージの読むだけのポート
	storageURL, err := url.Parse(env.Optional("STORAGE_PUBLIC_URL", "http://cloud-storage:8081"))
	if err != nil {
		log.Fatal(err)
	}
	gatewayURL, err := url.Parse(env.Optional("GATEWAY_URL", "http://taramanji-cloud-gateway.envoy-gateway-system.svc.cluster.local"))
	if err != nil || gatewayURL.Host == "" {
		log.Fatal("GATEWAY_URL must be a URL")
	}
	apiTarget := service.APITarget{HostSuffix: env.Required("HOST_SUFFIX")}
	inv := invoker.New(invoker.Config{
		StorageURL: storageURL,
		Scaler:     kube,
		// 関数は自分の namespace（taramanji-cloud-fn-<名前> など）の、関数と同じ名前の Service
		Upstream: func(name string) *url.URL {
			if build, ok := service.SplitServer(name); ok {
				return &url.URL{Scheme: "http", Host: build + "." + servers + ".svc.cluster.local"}
			}
			return &url.URL{Scheme: "http", Host: name + "." + service.FunctionNamespace(cloudEnv, name) + ".svc.cluster.local"}
		},
		MemoryCap:        caps.MemoryBytes,
		IdleTimeout:      idle,
		ColdStartTimeout: 60 * time.Second,
		Log:              logger.L(),
		// CDN の元が API のとき、その API のホスト名で cloud の Envoy に渡し直す
		GatewayURL: gatewayURL,
		APIHost:    func(name string) string { return apiTarget.Host(service.HostAPI, name) },
		CloudHost: func(host string) bool {
			label, ok := strings.CutSuffix(host, apiTarget.HostSuffix)
			return ok && label != "" && !strings.ContainsAny(label, "./:*")
		},
		// CDN（ログイン済み）から API に渡し直したリクエストの署名の鍵。なければ署名せず、API キーを求める
		InternalSecret: []byte(secretEnv("GATEWAY_INTERNAL_SECRET", false)),
		// ユーザープールのトークンの公開鍵（cloud-core の、外に出す口と同じポート）。なければ、ログインを求める API は全部断る
		Auth: invoker.NewJWTVerifier(env.Optional("USER_POOL_URL", ""), func(pool string) string { return service.UserPoolIssuer(apiTarget.HostSuffix, pool) }),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go inv.Run(ctx, 30*time.Second)
	// パスは関数しだいなので、APM のリソース名は関数名にする
	name := func(r *http.Request) string {
		if b, _ := service.SplitSite(r.Header.Get(service.HeaderBucket)); service.ValidName(b) {
			return "bucket " + b
		}
		fn := r.Header.Get(service.HeaderFunction)
		if build, ok := service.SplitServer(fn); ok {
			return "webapp " + build
		}
		if service.ValidName(fn) {
			return fn
		}
		return "unrouted"
	}
	// ログインなしの入口（*-apigw-cloud・*-storage-cloud）を大量に叩かれても、関数と Mac mini を守る。利用者（IP）ごとに、
	// 1 秒に GATEWAY_RATE_PER_SEC 回（既定 20）・続けて GATEWAY_RATE_BURST 回（既定 60）まで。Pod ごとに数える（2 台なら最大で 2 倍）
	perSec, burst := envInt("GATEWAY_RATE_PER_SEC", 20), envInt("GATEWAY_RATE_BURST", 60)
	handler := invoker.Limit(invoker.RateLimit{PerSecond: perSec, Burst: burst}, inv, inv.Internal)
	if err := server.RunNamed(gatewayServiceName, name, func(mux *http.ServeMux) { mux.Handle("/", handler) }); err != nil {
		log.Fatal(err)
	}
}

// cachePurger はキャッシュを消す。トークンに Cache Purge の権限がなければ nil（起動のときに、何も持っていない URL を 1 つ消して確かめる）
func cachePurger(hostSuffix, aliasZone string) gateway.CachePurger {
	token := secretEnv("CF_PURGE_API_TOKEN", false)
	if token == "" {
		token = env.Optional("CF_DNS_API_TOKEN", "")
	}
	if token == "" {
		return nil
	}
	p, err := infragw.NewCloudflarePurge(infragw.CloudflarePurgeConfig{Token: token, ZoneID: env.Required("CF_ZONE_ID"), HostSuffix: hostSuffix, AliasZone: aliasZone})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := p.PurgeURLs(ctx, []string{"https://purge-check" + hostSuffix + "/"}); err != nil {
		logger.L().Warn("cache purge is disabled", "error", err)
		return nil
	}
	return p
}

// envInt は正の整数の環境変数（なければ def）
func envInt(name string, def int) int {
	v, err := strconv.Atoi(env.Optional(name, strconv.Itoa(def)))
	if err != nil || v <= 0 {
		log.Fatalf("%s must be a positive integer", name)
	}
	return v
}

// idleTimeout はリクエストが来なくなってから関数を 0 台に戻すまでの時間（コンソールの表示と API Gateway で同じ値を使う）
func idleTimeout() time.Duration {
	idle, err := time.ParseDuration(env.Optional("FUNCTION_IDLE_TIMEOUT", "5m"))
	if err != nil || idle < time.Minute {
		log.Fatal("FUNCTION_IDLE_TIMEOUT must be a duration of at least 1m")
	}
	return idle
}

// objectHandler はコンソールからのアップロード（PUT）とダウンロード（GET）を、ストレージにそのまま渡す。
// ダウンロードは必ずファイルとして保存させる（アップロードした HTML が、コンソールのオリジンでスクリプトとして動かないように）
func objectHandler(objects gateway.ObjectStore) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bucket, key := r.PathValue("bucket"), r.PathValue("key")
		if !service.ValidName(bucket) || !storage.ValidKey(key) {
			http.Error(w, "invalid bucket or key", http.StatusBadRequest)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			w.Header().Set("Content-Disposition", "attachment")
			w.Header().Set("Content-Security-Policy", "sandbox")
		case http.MethodPut:
		default:
			w.Header().Set("Allow", "GET, HEAD, PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		objects.Proxy(w, r, bucket, key)
	})
}

const storageServiceName = "cloud-storage"

// runStorage はオブジェクトストレージ。読み書き（トークンが要る）を PORT で、読むだけ（CDN 用）を STORAGE_PUBLIC_PORT で開く。
// バケットは、アプリ用 namespace の ConfigMap（ラベル cloud.taramanji.com/bucket）に合わせて作る
func runStorage() {
	kube, err := infragw.NewInClusterKube(env.Required("POD_NAMESPACE"), env.Required("APPS_NAMESPACE"))
	if err != nil {
		log.Fatal(err)
	}
	store, err := storage.New(env.Optional("STORAGE_DIR", "/data"), []byte(secretEnv("STORAGE_MASTER_KEY", true)))
	if err != nil {
		log.Fatal(err)
	}
	reconcile := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		names, err := kube.LabeledConfigMaps(ctx, service.LabelBucket)
		if err == nil {
			err = store.Reconcile(names)
		}
		if err != nil {
			logger.L().Warn("bucket reconcile failed", "error", err)
		}
	}
	// バケットの変更を、キューに知らせる（QUEUE_URL があるときだけ）
	if base := env.Optional("QUEUE_URL", ""); base != "" {
		token := storage.Token([]byte(secretEnv("STORAGE_MASTER_KEY", true)), queue.AdminScope)
		if err := store.EnableEvents(context.Background(), storage.SendEvents(&http.Client{Timeout: 10 * time.Second}, base, token)); err != nil {
			log.Fatal(err)
		}
	}
	reconcile()
	go func() {
		for range time.Tick(15 * time.Second) {
			reconcile()
		}
	}()
	go func() {
		srv := &http.Server{Addr: env.Optional("STORAGE_PUBLIC_PORT", ":8081"), Handler: store.PublicHandler(), ReadHeaderTimeout: 10 * time.Second}
		log.Fatal(srv.ListenAndServe())
	}()
	// キーは利用者しだいなので、APM のリソース名はメソッドだけにする
	name := func(r *http.Request) string { return r.Method + " object" }
	if err := server.RunNamed(storageServiceName, name, func(mux *http.ServeMux) { mux.Handle("/b/", store.Handler()) }); err != nil {
		log.Fatal(err)
	}
}

const controllerServiceName = "cloud-ctl"

// runController はコントローラー。データベース・バケットの定義（アプリ用 namespace の ConfigMap）に合わせて、
// 共有の PostgreSQL / Redis からデータベースを切り出し、接続先の Secret を作る
func runController() {
	namespace := env.Required("POD_NAMESPACE")
	kube, err := infragw.NewInClusterKube(namespace, env.Required("APPS_NAMESPACE"))
	if err != nil {
		log.Fatal(err)
	}
	svc := func(name string) string { return name + "." + namespace + ".svc.cluster.local" }
	pg, err := infragw.NewPostgresEngine((&url.URL{Scheme: "postgres", User: url.UserPassword("postgres", secretEnv("POSTGRES_ADMIN_PASSWORD", true)),
		Host: svc("cloud-postgres") + ":5432", Path: "/postgres", RawQuery: "sslmode=disable"}).String())
	if err != nil {
		log.Fatal(err)
	}
	// キュー（cloud-queue）・cloud-core が動いている環境だけ。それぞれのデータベースもここで切り出す
	queueURL, coreURL := env.Optional("QUEUE_URL", ""), env.Optional("CORE_URL", "")
	for name, url := range map[string]string{service.QueueDatabase: queueURL, service.CoreDatabase: coreURL} {
		if url == "" {
			continue
		}
		go func() {
			key := []byte(secretEnv("STORAGE_MASTER_KEY", true))
			for {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				err := pg.Ensure(ctx, name, service.DatabasePassword(key, service.EnginePostgres, name))
				cancel()
				wait := 10 * time.Minute
				if err != nil {
					logger.L().Warn("internal database failed", "database", name, "error", err)
					wait = 5 * time.Second
				}
				time.Sleep(wait)
			}
		}()
	}
	ctl := controller.New(controller.Config{
		Cluster:   kube,
		MasterKey: []byte(secretEnv("STORAGE_MASTER_KEY", true)),
		Engines: map[string]gateway.DatabaseEngine{
			service.EnginePostgres: pg,
			service.EngineRedis:    infragw.NewRedisEngine(svc("cloud-redis")+":6379", secretEnv("REDIS_ADMIN_PASSWORD", true)),
		},
		Endpoints: map[string]controller.Endpoint{
			service.EnginePostgres: {Host: svc("cloud-postgres"), Port: 5432},
			service.EngineRedis:    {Host: svc("cloud-redis"), Port: 6379},
		},
		StorageURL: "http://" + svc("cloud-storage") + ":8080",
		QueueURL:   queueURL,
		CoreURL:    coreURL,
		// 非公開のイメージ（GHCR・Docker Hub）を読む認証情報。なければ公開のイメージだけ
		PullSecret:       secretEnv("REGISTRY_DOCKERCONFIG", false),
		Env:              env.Required("CLOUD_ENV"),
		Registry:         env.Required("APPS_NAMESPACE"),
		ConsoleNamespace: namespace,
		Log:              logger.L(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cloudEnv, registry := env.Required("CLOUD_ENV"), env.Required("APPS_NAMESPACE")
	// デプロイヤー: アプリ用のリポジトリの YAML を、Argo CD を使わずに入れる。トークンがなければ、コントローラーだけ動かす
	if token, repo := secretEnv("APPS_REPO_TOKEN", false), env.Optional("APPS_REPO", ""); token != "" && repo != "" {
		src, err := infragw.NewGitHubResourceStore(infragw.GitHubConfig{Repo: repo, Branch: env.Optional("APPS_REPO_BRANCH", "main"), Dir: cloudEnv, Token: token})
		if err != nil {
			log.Fatal(err)
		}
		dep := deployer.New(deployer.Config{
			Source: src, Applier: kube, Env: cloudEnv, Registry: registry,
			Target:    service.APITarget{HostSuffix: env.Required("HOST_SUFFIX"), InvokerNamespace: namespace, AliasZone: env.Optional("CUSTOM_DOMAIN_ZONE", "")},
			Reconcile: ctl.Reconcile,
			Log:       logger.L(),
		})
		// 前の様子（再起動の前に書いたもの）を読み戻して、履歴を続ける
		if cms, err := kube.ConfigMaps(ctx, service.LabelDeployStatus); err == nil {
			for _, cm := range cms {
				if cm.Name == service.DeployStatusConfigMap {
					dep.LoadStatuses(cm.Data)
				}
			}
		}
		go dep.Run(ctx, 15*time.Second)
	} else {
		go ctl.Run(ctx, 20*time.Second)
	}
	// Web アプリのオペレーター。Kubernetes の変更ですぐ動き、リポジトリは 30 秒ごとに見る
	if ns := env.Optional("BUILDS_NAMESPACE", ""); ns != "" {
		key := []byte(secretEnv("STORAGE_MASTER_KEY", true))
		objects, err := infragw.NewObjectStore("http://"+svc("cloud-storage")+":8080", storage.Token(key, "*"))
		if err != nil {
			log.Fatal(err)
		}
		caps := functionCaps()
		kube.WithBuilds(ns).WithServers(env.Optional("SERVERS_NAMESPACE", "")).WithFunctions(cloudEnv, caps)
		op := webapp.New(webapp.Config{
			// SSR のサーバーは、関数と同じメモリの枠の中で起こす（起きたあとは cloud-gw が確かめる）
			Fits: func(ctx context.Context, memory int64) (bool, error) {
				running, err := kube.Running(ctx)
				for _, r := range running {
					memory += r.MemoryBytes * int64(r.Replicas)
				}
				return memory <= caps.MemoryBytes, err
			},
			Cluster: kube, Repos: infragw.NewGitHubHeads(""), Objects: objects,
			Target:      service.APITarget{HostSuffix: env.Required("HOST_SUFFIX"), InvokerNamespace: namespace},
			RunnerImage: env.Required("WEBAPP_RUNNER_IMAGE"), StorageURL: "http://" + svc("cloud-storage") + ":8080",
			BucketToken: func(bucket string) string { return storage.Token(key, bucket) },
			Log:         logger.L(),
		})
		go op.Run(ctx, kube.WatchWebApps(ctx), 15*time.Second)
	}
	// Argo CD の画面で関数の Pod を見るため、ApplicationSet の plugin ジェネレーターに関数の名前を返す（トークンがあるときだけ。本番だけ）
	pluginToken := secretEnv("ARGOCD_PLUGIN_TOKEN", false)
	if err := server.Run(controllerServiceName, func(mux *http.ServeMux) {
		if pluginToken == "" {
			return
		}
		mux.Handle(argoview.Path, argoview.Handler(pluginToken, func(ctx context.Context) ([]string, error) {
			cms, err := kube.ConfigMaps(ctx, service.LabelFunction)
			if err != nil {
				return nil, err
			}
			names := make([]string, 0, len(cms))
			for _, cm := range cms {
				if n := cm.Labels[service.LabelFunction]; service.ValidName(n) && cm.Name == service.FunctionRegistrationName(n) {
					names = append(names, n)
				}
			}
			return names, nil
		}))
	}); err != nil {
		log.Fatal(err)
	}
}

const queueServiceName = "cloud-queue"

// runQueue はキュー。メッセージは共有の PostgreSQL に置き、関数は API Gateway（cloud-gw）を通して呼ぶ
func runQueue() {
	namespace := env.Required("POD_NAMESPACE")
	kube, err := infragw.NewInClusterKube(namespace, env.Required("APPS_NAMESPACE"))
	if err != nil {
		log.Fatal(err)
	}
	key := []byte(secretEnv("STORAGE_MASTER_KEY", true))
	// 管理者のパスワードは使わない。コントローラーが切り出した、キュー専用のユーザーでつなぐ
	store, err := queue.NewStore(internalDSN(key, namespace, service.QueueDatabase))
	if err != nil {
		log.Fatal(err)
	}
	gatewayURL, err := url.Parse(env.Optional("GATEWAY_URL", "http://cloud-gw:8080"))
	if err != nil || gatewayURL.Host == "" {
		log.Fatal("GATEWAY_URL must be a URL")
	}
	// リダイレクトは追わない（関数の答えをそのまま見る）
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	svc := queue.New(queue.Config{Store: store, Queues: kube.QueueObjects, Token: func(scope string) string { return storage.Token(key, scope) },
		Invoke: queue.GatewayInvoker(gatewayURL, []byte(secretEnv("GATEWAY_INTERNAL_SECRET", true)), client), Log: logger.L()})
	// 初めて入れたときは、コントローラーがデータベースを作るまで待つ（待ち受けないので、Ready にならない）
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := cmp.Or(store.Migrate(ctx), svc.Refresh(ctx))
		cancel()
		if err == nil {
			break
		}
		logger.L().Warn("queue is not ready", "error", err)
		time.Sleep(3 * time.Second)
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { defer close(finished); svc.Run(ctx) }()
	name := func(r *http.Request) string { return r.Method + " queue" }
	if err := server.RunNamed(queueServiceName, name, func(mux *http.ServeMux) {
		mux.Handle("/q/", svc.Handler())
		mux.Handle("/admin/", svc.Handler())
	}); err != nil {
		log.Fatal(err)
	}
	// 新しく取り出すのをやめ、呼んでいる途中の関数を待つ
	cancel()
	<-finished
}

// internalDSN は、コントローラーが切り出した taramanji cloud 自身のデータベース（cloud-queue・cloud-core）の接続先
func internalDSN(key []byte, namespace, name string) string {
	user := service.PostgresIdent(name)
	return (&url.URL{Scheme: "postgres", User: url.UserPassword(user, service.DatabasePassword(key, service.EnginePostgres, name)),
		Host: "cloud-postgres." + namespace + ".svc.cluster.local:5432", Path: "/" + user, RawQuery: "sslmode=disable"}).String()
}

const coreServiceName = "cloud-core"

// runCore は AWS の SDK がそのまま話せるサービス（STS・DynamoDB）。データは共有の PostgreSQL に置く
func runCore() {
	namespace := env.Required("POD_NAMESPACE")
	kube, err := infragw.NewInClusterKube(namespace, env.Required("APPS_NAMESPACE"))
	if err != nil {
		log.Fatal(err)
	}
	kube.WithFunctions(env.Required("CLOUD_ENV"), gateway.Resources{})
	key := []byte(secretEnv("STORAGE_MASTER_KEY", true))
	db, err := sql.Open("pgx", internalDSN(key, namespace, service.CoreDatabase))
	if err != nil {
		log.Fatal(err)
	}
	// 共有の PostgreSQL の接続は全部で 50。1 つのサービスで使い切らない
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	store := dynamo.NewStore(db)
	kube.WithServers(env.Optional("SERVERS_NAMESPACE", ""))
	gatewayURL, err := url.Parse(env.Optional("GATEWAY_URL", "http://cloud-gw:8080"))
	if err != nil || gatewayURL.Host == "" {
		log.Fatal("GATEWAY_URL must be a URL")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	logStore, poolStore := logs.NewStore(db), userpool.NewStore(db, key)
	pools := userpool.New(userpool.Config{Store: poolStore, HostSuffix: env.Required("HOST_SUFFIX"), Log: logger.L()})
	var svc *core.Service
	stream := firehose.New(db, func(ctx context.Context, bucket, objectKey string, body []byte) error {
		return svc.PutObject(ctx, bucket, objectKey, body)
	})
	call := queue.GatewayInvoker(gatewayURL, []byte(secretEnv("GATEWAY_INTERNAL_SECRET", true)), client)
	schedule := scheduler.New(db, func(ctx context.Context, name string, s service.ScheduleSpec, run int64, attempt int32) error {
		contentType := "text/plain; charset=utf-8"
		if json.Valid([]byte(s.Input)) {
			contentType = "application/json"
		}
		if s.Queue != "" {
			return svc.SendToQueue(ctx, s.Queue, contentType, s.Input)
		}
		res := call(ctx, service.QueueObject{Name: name, Spec: service.QueueSpec{Trigger: &service.QueueTrigger{Function: s.Function, Path: s.Path}}},
			queue.Message{ID: run, Body: []byte(s.Input), ContentType: contentType, Source: "schedule", Receives: attempt})
		if !res.OK {
			return errors.New(res.Reason)
		}
		return nil
	}, logger.L())
	svc = core.New(core.Config{Issuer: iam.NewIssuer(key, nil), Dynamo: dynamo.New(store), Store: store, Load: kube.CoreDefinitions,
		Review: kube.ReviewToken, AdminToken: storage.Token(key, core.AdminScope), Log: logger.L(), HTTP: client,
		StorageURL: env.Optional("STORAGE_URL", "http://cloud-storage:8080"), StorageToken: storage.Token(key, "*"),
		QueueURL: env.Optional("QUEUE_URL", "http://cloud-queue:8080"), QueueToken: storage.Token(key, queue.AdminScope),
		Logs: logStore, Firehose: stream, Scheduler: schedule, Pools: pools, PoolStore: poolStore, Collector: &logs.Collector{Store: logStore, Source: kube}})
	logStore.OnAppend = func(ctx context.Context, entries []logs.Entry) {
		// 流せなくても、ログそのものは残っている
		if err := stream.FromLogs(ctx, entries); err != nil {
			logger.L().Warn("log delivery failed", "error", err)
		}
	}
	// 初めて入れたときは、コントローラーがデータベースを作るまで待つ（待ち受けないので、Ready にならない）
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := store.Migrate(ctx)
		for _, m := range []func(context.Context) error{logStore.Migrate, stream.Migrate, schedule.Migrate, poolStore.Migrate} {
			if err == nil {
				err = m(ctx)
			}
		}
		if err == nil {
			// 定義が 1 つ壊れていても、ほかのテーブルのために起動する
			if err = svc.Refresh(ctx); err != nil && svc.Ready(ctx) == nil {
				logger.L().Warn("some definitions could not be loaded", "error", err)
				err = nil
			}
		}
		if err == nil {
			err = svc.Count(ctx)
		}
		cancel()
		if err == nil {
			break
		}
		logger.L().Warn("core is not ready", "error", err)
		time.Sleep(3 * time.Second)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	finished := make(chan struct{})
	go func() { defer close(finished); svc.RunServices(ctx) }()
	// ログインの画面（外に出す）は別のポート。管理用の口と AWS の口は、外からの入口（Envoy）からは届かない
	auth := &http.Server{Addr: ":8081", Handler: pools.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	go func() {
		if err := auth.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	defer auth.Close()
	// RDS の IAM 認証の入口
	listener, err := net.Listen("tcp", ":5432")
	if err != nil {
		log.Fatal(err)
	}
	proxy := &core.RDSProxy{Service: svc, DSN: func(n string) string { return internalDSN(key, namespace, n) }}
	go func() {
		if err := proxy.Serve(ctx, listener); err != nil {
			logger.L().Error("rds proxy stopped", "error", err)
		}
	}()
	name := func(r *http.Request) string {
		if t := r.Header.Get("X-Amz-Target"); t != "" && len(t) < 80 {
			return t
		}
		return r.Method + " core"
	}
	if err := server.RunNamed(coreServiceName, name, func(mux *http.ServeMux) { mux.Handle("/", svc.Handler()) }); err != nil {
		log.Fatal(err)
	}
	// 動かしている途中のスケジュール・置いている途中のファイルを待つ
	cancel()
	<-finished
}

const backupServiceName = "cloud-backup"

// runBackup はデータベースのスナップショット。pg_dump のある PostgreSQL のイメージの中で動く（バイナリは initContainer が写す）
func runBackup() {
	namespace := env.Required("POD_NAMESPACE")
	kube, err := infragw.NewInClusterKube(namespace, env.Required("APPS_NAMESPACE"))
	if err != nil {
		log.Fatal(err)
	}
	key := []byte(secretEnv("STORAGE_MASTER_KEY", true))
	svc, err := backup.New(backup.Config{Dir: env.Optional("BACKUP_DIR", "/snapshots"), DSN: func(n string) string { return internalDSN(key, namespace, n) },
		Policies: kube.SnapshotPolicies, AdminToken: storage.Token(key, backup.AdminScope), Log: logger.L()})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	if err := server.Run(backupServiceName, func(mux *http.ServeMux) { mux.Handle("/admin/", svc.Handler()) }); err != nil {
		log.Fatal(err)
	}
}

func install(to string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// runWebAppFetch はビルドの 1 段目。リポジトリの 1 コミットを作業場に開く
func runWebAppFetch() {
	log.SetFlags(0)
	repo, commit := env.Required("REPOSITORY"), env.Required("COMMIT")
	log.Printf("%s @ %s", repo, commit)
	waitIsolated()
	if err := webapp.Fetch(context.Background(), webapp.FetchConfig{Repository: repo, Commit: commit,
		Token: secretEnv("GIT_TOKEN", false), Dir: env.Required("SOURCE_DIR")}); err != nil {
		log.Fatal(err)
	}
}

// waitIsolated は、利用者のコマンドが動く前に、NetworkPolicy が効くのを待つ。
// 同じノードに API サーバーがあると遮断されないので、待ちきれなくても続ける
func waitIsolated() {
	host := env.Optional("KUBERNETES_SERVICE_HOST", "")
	if host != "" && !webapp.WaitIsolated(context.Background(), net.JoinHostPort(host, "443"), 10*time.Second) {
		log.Print("warning: Kubernetes API への通信が遮断されていません")
	}
}

// runWebAppUnpack は SSR のサーバーの Pod の 1 段目。サーバーの一式を取って開く
func runWebAppUnpack() {
	log.SetFlags(0)
	if err := webapp.Unpack(context.Background(), env.Required("BUNDLE_URL"), secretEnv("STORAGE_TOKEN", true), env.Required("APP_DIR")); err != nil {
		log.Fatal(err)
	}
	waitIsolated()
}

// runWebAppPublish はビルドの 3 段目。出力先のファイルをバケットに置く。SSR なら、サーバーの一式を 1 つにして置く
func runWebAppPublish() {
	log.SetFlags(0)
	if env.Optional("SSR", "") == "true" {
		start, files, bytes, err := webapp.Bundle(context.Background(), webapp.BundleConfig{Dir: env.Required("SOURCE_DIR"), AppRoot: env.Optional("APP_ROOT", ""),
			StartCommand: env.Optional("START_COMMAND", ""), URL: env.Required("SERVER_URL"), Token: secretEnv("STORAGE_TOKEN", true), Retry: time.Minute})
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("server: %s\n%d files, %d bytes", start, files, bytes)
		return
	}
	files, bytes, err := webapp.Publish(context.Background(), webapp.PublishConfig{Dir: env.Required("APP_DIR"), OutputDir: env.Optional("OUTPUT_DIR", ""),
		URL: env.Required("SITE_URL"), Token: secretEnv("STORAGE_TOKEN", true), Retry: time.Minute, Log: slog.New(slog.NewTextHandler(os.Stderr, nil))})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%d files, %d bytes", files, bytes)
}

// secretEnv は Secret から入る値を読み、前後の空白と改行を落とす（seal.sh がファイルから作るので、末尾に改行が付く）。
// PostgreSQL は初期化のときにパスワードの改行を落とすので、そろえないとつなげない
func secretEnv(key string, required bool) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" && required {
		log.Fatalf("%s is not set", key)
	}
	return v
}

// functionCaps は環境の関数の合計の枠（本番 2.5 GiB など）。関数は namespace ごとに分かれているので、
// API Gateway が関数を起こすときにこの枠で確かめ、コンソールの「容量」もこの枠で数える
func functionCaps() gateway.Resources {
	num := func(key, def string) int64 {
		v, err := strconv.ParseInt(env.Optional(key, def), 10, 64)
		if err != nil || v < 0 {
			log.Fatalf("%s must be a non-negative integer", key)
		}
		return v
	}
	return gateway.Resources{MemoryBytes: num("FUNCTION_MEMORY_CAP_MIB", "512") << 20, CPUMillis: num("FUNCTION_CPU_CAP_MILLIS", "1000"), Pods: num("FUNCTION_POD_CAP", "10")}
}
