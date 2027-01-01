// Package webapp は Web アプリ（AWS の Amplify Hosting にあたるもの）のオペレーター（cloud-ctl の中で動く）と、ビルドの Job の中身。
//
//   - WebApp（CRD。デプロイヤーが git から入れる）の各ブランチの先頭を見て、新しいコミットがあれば WebAppBuild（CRD）を作る
//   - 待っているビルドを、ビルド用の namespace の Job にして 1 つずつ動かす
//   - 終わったら、HTTPRoute の向き先をそのビルドに替える（一度に切り替わる。失敗したら前のまま）
//   - WebApp が消えるときは、finalizer で、別の namespace とストレージにあるもの（Job・キャッシュ・ファイル）を片付けてから消す。
//     同じ namespace のもの（ビルド・HTTPRoute・バケットの定義）は ownerReferences で Kubernetes が消す
package webapp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// JobState はビルドの Job の今
type JobState struct {
	Name      string
	Succeeded bool
	Failed    bool
	// Reason は失敗の理由（DeadlineExceeded など）
	Reason string
}

// Cluster はオペレーターが使う Kubernetes API。WebApp・WebAppBuild・HTTPRoute・バケットの定義は環境の共有の namespace、
// Job・Secret・PVC はビルド用の namespace
type Cluster interface {
	service.WebAppReader
	SetWebAppFinalizer(ctx context.Context, name string, on bool) error
	PutWebAppStatus(ctx context.Context, name string, st service.WebAppStatus) error
	// CreateWebAppBuild は既にあれば何もしない。owner は WebApp
	CreateWebAppBuild(ctx context.Context, owner service.WebAppObject, name string, labels map[string]string, spec service.WebAppBuildSpec) error
	PutWebAppBuildStatus(ctx context.Context, name string, st service.WebAppBuildStatus) error
	DeleteWebAppBuild(ctx context.Context, name string) error
	// ApplyOwned は owner（WebApp）の持ち物として、server-side apply で入れる
	ApplyOwned(ctx context.Context, owner service.WebAppObject, obj map[string]any) error
	// WebAppRoutes はこのアプリの HTTPRoute の名前
	WebAppRoutes(ctx context.Context, app string) ([]string, error)
	DeleteWebAppRoute(ctx context.Context, name string) error

	BuildJobs(ctx context.Context) ([]JobState, error)
	// CreateBuildJob は既にあれば何もしない
	CreateBuildJob(ctx context.Context, job map[string]any) error
	DeleteBuildJob(ctx context.Context, name string) error
	// BuildFailure は失敗したコンテナの名前と、最後の言葉
	BuildFailure(ctx context.Context, build string) (container, message string, err error)
	PutBuildSecret(ctx context.Context, name string, labels, data map[string]string) error
	DeleteBuildSecret(ctx context.Context, name string) error
	// EnsureBuildCache は依存のキャッシュの PVC（なければ作る）
	EnsureBuildCache(ctx context.Context, name string, labels map[string]string) error
	DeleteBuildCache(ctx context.Context, name string) error
	SharedSecrets(ctx context.Context, labelKey string) ([]gateway.LabeledObject, error)

	// SSR のサーバー（サーバー用の namespace。server.go）
	Servers(ctx context.Context) ([]ServerState, error)
	ApplyServer(ctx context.Context, obj map[string]any) error
	DeleteServer(ctx context.Context, build string) error
	// ServerCrash は、起動してもすぐ落ちるのをくり返しているか
	ServerCrash(ctx context.Context, build string) (crashed bool, message string, err error)
	PutServerSecret(ctx context.Context, name string, labels, data map[string]string) error
	DeleteServerSecret(ctx context.Context, name string) error
}

// Repositories はブランチの先頭を読む（ブランチの名前 → コミット）
type Repositories interface {
	Heads(ctx context.Context, repository, token string) (map[string]string, error)
}

// 1 つのブランチに残すビルドの数（ロールバックできる数）
const keepBuilds = 10

type Config struct {
	Cluster Cluster
	Repos   Repositories
	Objects gateway.ObjectStore
	Target  service.APITarget
	// RunnerImage は fetch と publish を動かすイメージ（cloud 自身）
	RunnerImage string
	// StorageURL は Job から見たストレージ（http://cloud-storage.<namespace>.svc.cluster.local:8080）
	StorageURL string
	// BucketToken はバケットのトークン
	BucketToken func(bucket string) string
	// PollEvery はリポジトリを見に行く間隔
	PollEvery time.Duration
	// MaxRunning は同時に動かすビルドの数（Mac mini のメモリを taramanji.com と分け合うので 1）
	MaxRunning int
	// Fits は、あと memory バイトの Pod を起こしても、環境の関数のメモリの枠に収まるか。nil なら確かめない
	Fits  func(ctx context.Context, memory int64) (bool, error)
	Clock func() time.Time
	Log   *slog.Logger
}

type polled struct {
	at    time.Time
	key   string
	heads map[string]string
	err   error
}

type applied struct {
	at  time.Time
	obj map[string]any
}

type Operator struct {
	c      Config
	polls  map[string]polled
	routes map[string]applied
	// servers は入れた SSR のサーバー（ビルドの名前 → Deployment）
	servers map[string]applied
}

func New(c Config) *Operator {
	if c.PollEvery == 0 {
		c.PollEvery = 30 * time.Second
	}
	if c.MaxRunning == 0 {
		c.MaxRunning = 1
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	return &Operator{c: c, polls: map[string]polled{}, routes: map[string]applied{}, servers: map[string]applied{}}
}

// objectName はビルド用の namespace の、アプリごとの Secret と PVC の名前
func objectName(app string) string { return "webapp-" + app }

// Run は changed（Kubernetes の watch）が来るか、every が過ぎるたびにそろえる
func (o *Operator) Run(ctx context.Context, changed <-chan struct{}, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := o.Reconcile(ctx); err != nil && ctx.Err() == nil {
			o.c.Log.Warn("webapp reconcile failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-changed:
			// 続けて来る変更を 1 回にまとめる
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
}

// Reconcile は 1 回そろえる。1 つのアプリの失敗で、ほかを止めない
func (o *Operator) Reconcile(ctx context.Context) error {
	apps, err := o.c.Cluster.WebApps(ctx)
	if err != nil {
		return err
	}
	if len(apps) == 0 {
		return nil
	}
	builds, err := o.c.Cluster.WebAppBuilds(ctx)
	if err != nil {
		return err
	}
	jobs, err := o.c.Cluster.BuildJobs(ctx)
	if err != nil {
		return err
	}
	shared, err := o.shared(ctx)
	if err != nil {
		return err
	}
	secrets := shared.secrets
	servers, err := o.c.Cluster.Servers(ctx)
	if err != nil {
		return err
	}

	byApp := map[string]service.WebAppObject{}
	for _, a := range apps {
		byApp[a.Name] = a
	}
	// 1. 動いているビルドの結果を見る
	running := 0
	for i := range builds {
		b := &builds[i]
		if b.Status.Phase != service.BuildRunning {
			continue
		}
		if err := o.observe(ctx, byApp, b, jobs, servers, shared); err != nil {
			o.c.Log.Warn("build observe failed", "build", b.Name, "error", err)
		}
		if b.Status.Phase == service.BuildRunning {
			running++
		}
	}
	// 2. アプリごと: 新しいビルドを作り、配るものを決める
	for _, a := range apps {
		own := []service.WebAppBuildObject{}
		for _, b := range builds {
			if b.Spec.WebApp == a.Name {
				own = append(own, b)
			}
		}
		if a.Deleting {
			if err := o.finalize(ctx, a, own, servers); err != nil {
				o.c.Log.Warn("webapp finalize failed", "webapp", a.Name, "error", err)
			}
			continue
		}
		if err := o.ensureApp(ctx, a, own, servers, shared); err != nil {
			o.c.Log.Warn("webapp failed", "webapp", a.Name, "error", err)
		}
	}
	// 3. 待っているビルドを古い順に始める
	builds, err = o.c.Cluster.WebAppBuilds(ctx)
	if err != nil {
		return err
	}
	slices.SortStableFunc(builds, func(a, b service.WebAppBuildObject) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, b := range builds {
		if running >= o.c.MaxRunning {
			break
		}
		a, ok := byApp[b.Spec.WebApp]
		if !ok || a.Deleting || (b.Status.Phase != "" && b.Status.Phase != service.BuildQueued) {
			continue
		}
		started, err := o.start(ctx, a, b, secrets)
		if err != nil {
			o.c.Log.Warn("build start failed", "build", b.Name, "error", err)
			continue
		}
		if started {
			running++
		}
	}
	return nil
}

func (o *Operator) finish(ctx context.Context, b *service.WebAppBuildObject, phase, message string) error {
	now := o.c.Clock().UTC().Truncate(time.Second)
	st := b.Status
	st.Phase, st.Message, st.FinishedAt = phase, clip(message, 1000), &now
	if err := o.c.Cluster.PutWebAppBuildStatus(ctx, b.Name, st); err != nil {
		return err
	}
	b.Status = st
	o.c.Log.Info("build finished", "build", b.Name, "phase", phase, "message", st.Message)
	return nil
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return string(r)
}

// observe は Job の結果を WebAppBuild に写す。ログは Pod が消える前にバケットへ置く
func (o *Operator) observe(ctx context.Context, apps map[string]service.WebAppObject, b *service.WebAppBuildObject, jobs []JobState, servers []ServerState, shared sharedValues) error {
	job, ok := find(jobs, func(j JobState) bool { return j.Name == b.Name })
	if !ok {
		return o.finish(ctx, b, service.BuildFailed, "ビルドの Job が消えました。もう一度ビルドしてください")
	}
	if !job.Succeeded && !job.Failed {
		return nil
	}
	// SSR は、起動するのを確かめるまで「動いている」のまま。ログは 1 回だけ写す（サーバーを作る前）
	a, alive := apps[b.Spec.WebApp]
	ssr := job.Succeeded && b.Spec.SSR && alive && !a.Deleting
	if _, started := find(servers, func(s ServerState) bool { return s.Name == b.Name }); !ssr || !started {
		o.saveLogs(ctx, *b, "")
	}
	if ssr {
		return o.startServer(ctx, a, b, servers, shared)
	}
	if job.Succeeded {
		return o.finish(ctx, b, service.BuildSucceeded, "")
	}
	message := "ビルドに失敗しました"
	if job.Reason == "DeadlineExceeded" {
		message = fmt.Sprintf("ビルドが %d 分で終わらなかったので止めました", jobDeadlineSeconds/60)
	} else if c, m, err := o.c.Cluster.BuildFailure(ctx, b.Name); err == nil && c != "" {
		step := map[string]string{"fetch": "リポジトリの取得", "build": "ビルドのコマンド", "publish": "ファイルの配置"}[c]
		message = step + "に失敗しました: " + clip(m, 800)
	}
	return o.finish(ctx, b, service.BuildFailed, message)
}

// saveLogs はビルドのログ（と、あれば続き）をバケットに写す
func (o *Operator) saveLogs(ctx context.Context, b service.WebAppBuildObject, more string) {
	logs, err := o.c.Cluster.BuildLogs(ctx, b.Name)
	if err != nil {
		o.c.Log.Warn("build logs failed", "build", b.Name, "error", err)
	}
	if logs += more; logs == "" {
		return
	}
	if err := o.c.Objects.Put(ctx, service.WebAppBucket(b.Spec.WebApp), service.WebAppLogKey(b.Name), []byte(logs)); err != nil {
		o.c.Log.Warn("build log save failed", "build", b.Name, "error", err)
	}
}

func (o *Operator) heads(ctx context.Context, a service.WebAppObject, s service.WebAppSpec, secrets map[string]string) (map[string]string, error) {
	token := ""
	if s.TokenSecret != "" {
		v, ok := secrets[s.TokenSecret]
		if !ok {
			return nil, fmt.Errorf("リポジトリのトークンのシークレット %s がまだ使えません", s.TokenSecret)
		}
		token = strings.TrimSpace(v)
	}
	now, key := o.c.Clock(), s.Repository+"\n"+token
	if p, ok := o.polls[a.Name]; ok && p.key == key && now.Sub(p.at) < o.c.PollEvery {
		return p.heads, p.err
	}
	heads, err := o.c.Repos.Heads(ctx, s.Repository, token)
	o.polls[a.Name] = polled{at: now, key: key, heads: heads, err: err}
	return heads, err
}

func (o *Operator) ensureApp(ctx context.Context, a service.WebAppObject, builds []service.WebAppBuildObject, servers []ServerState, shared sharedValues) error {
	s := a.Spec.Normalize()
	// CRD の検査を通っても、コンソールと同じ決まりでもう一度確かめる
	if err := s.Validate(a.Name); err != nil {
		return o.putStatus(ctx, a, service.WebAppStatus{Message: err.Error(), Branches: a.Status.Branches})
	}
	if !a.Finalizer {
		if err := o.c.Cluster.SetWebAppFinalizer(ctx, a.Name, true); err != nil {
			return err
		}
	}
	bucket := service.WebAppBucket(a.Name)
	if err := o.c.Cluster.ApplyOwned(ctx, a, map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{
		"name": service.BucketObjectName(bucket), "labels": map[string]string{service.LabelKind: service.KindBucket, service.LabelBucket: bucket, service.LabelWebApp: a.Name}}}); err != nil {
		return err
	}

	st := service.WebAppStatus{}
	heads, headErr := o.heads(ctx, a, s, shared.secrets)
	if headErr != nil {
		st.Message = headErr.Error()
	}
	slices.SortStableFunc(builds, func(x, y service.WebAppBuildObject) int { return y.CreatedAt.Compare(x.CreatedAt) })
	keep := map[string]bool{}
	wantRoutes := map[string]bool{}
	wantServers := map[string]bool{}
	problems := []error{}
	for _, br := range s.Branches {
		own := []service.WebAppBuildObject{}
		for _, b := range builds {
			if b.Spec.Branch == br.Name {
				own = append(own, b)
			}
		}
		prev, _ := find(a.Status.Branches, func(x service.WebAppBranchStatus) bool { return x.Name == br.Name })
		cur := service.WebAppBranchStatus{Name: br.Name, Host: service.WebAppHost(a.Name, br, o.c.Target), Head: prev.Head, Latest: prev.Latest}
		if headErr == nil {
			cur.Head = heads[br.Name]
			if cur.Head == "" {
				st.Message = strings.TrimSpace(st.Message + " ブランチ " + br.Name + " がリポジトリにありません。")
			} else if latest, create := wanted(a.Name, br, cur.Head, s.SSR, own); latest != "" {
				cur.Latest = latest
				if create {
					if err := o.queue(ctx, a, br, latest, cur.Head, own); err != nil {
						problems = append(problems, err)
					}
				}
			}
		}
		cur.Active = activeBuild(br, cur.Latest, prev.Active, own)
		if br.Pin != "" && cur.Active != br.Pin {
			st.Message = strings.TrimSpace(st.Message + " ブランチ " + br.Name + " に固定したビルド " + br.Pin + " がもうありません。")
		}
		if cur.Active != "" {
			name := service.WebAppRouteName(a.Name, br.Name)
			wantRoutes[name] = true
			active, _ := find(own, func(b service.WebAppBuildObject) bool { return b.Name == cur.Active })
			var err error
			if active.Spec.SSR {
				err = o.ensureServer(ctx, a, active, shared)
				wantServers[cur.Active] = true
			}
			if err == nil {
				err = o.route(ctx, a, s, br, cur.Active, active.Spec.SSR)
			}
			if err != nil {
				problems = append(problems, err)
				// 切り替えられていないので、配っているのは前のビルドのまま
				cur.Active = prev.Active
				wantServers[prev.Active] = true
				keep[prev.Active] = true
			}
		}
		keep[cur.Active], keep[cur.Latest] = true, true
		for i, b := range own {
			if i < keepBuilds || b.Status.Phase == service.BuildRunning {
				keep[b.Name] = true
			}
			if b.Status.Phase == service.BuildRunning {
				wantServers[b.Name] = true
			}
		}
		st.Branches = append(st.Branches, cur)
	}
	// 外したブランチの HTTPRoute
	routes, err := o.c.Cluster.WebAppRoutes(ctx, a.Name)
	if err != nil {
		return err
	}
	for _, r := range routes {
		if !wantRoutes[r] {
			problems = append(problems, o.c.Cluster.DeleteWebAppRoute(ctx, r))
			delete(o.routes, r)
		}
	}
	// 状態を書いてから、古いビルドを消す（配っているビルドのファイルを先に消さない）
	if err := o.putStatus(ctx, a, st); err != nil {
		return err
	}
	problems = append(problems, o.pruneServers(ctx, a.Name, servers, wantServers, false))
	for _, b := range builds {
		if !keep[b.Name] {
			problems = append(problems, o.deleteBuild(ctx, a.Name, b.Name))
		}
	}
	return errors.Join(problems...)
}

// wanted は今の設定で出すべきビルドと、それを作るか。
// push のたびにビルドしないブランチは、最初の 1 回と、「ビルドする」を押したとき（Rebuild が変わったとき）だけ
func wanted(app string, br service.WebAppBranch, head string, ssr bool, own []service.WebAppBuildObject) (name string, create bool) {
	name = service.WebAppBuildName(app, br.Name, head, br.Rebuild, ssr)
	if _, ok := find(own, func(b service.WebAppBuildObject) bool { return b.Name == name }); ok {
		return name, false
	}
	if !br.AutoBuild {
		if b, ok := find(own, func(b service.WebAppBuildObject) bool { return b.Spec.Rebuild == br.Rebuild }); ok {
			return b.Name, false
		}
	}
	return name, true
}

// queue はビルドを作る。まだ始めていない古いものは、もう要らないので飛ばす
func (o *Operator) queue(ctx context.Context, a service.WebAppObject, br service.WebAppBranch, name, commit string, own []service.WebAppBuildObject) error {
	l := labels(a.Name, "")
	l[service.LabelWebAppBranch] = service.BranchSlug(br.Name)
	if err := o.c.Cluster.CreateWebAppBuild(ctx, a, name, l, service.WebAppBuildSpec{WebApp: a.Name, Branch: br.Name, Commit: commit, Rebuild: br.Rebuild,
		SSR: a.Spec.SSR, NodeVersion: a.Spec.Normalize().NodeVersion}); err != nil {
		return err
	}
	o.c.Log.Info("build queued", "build", name, "commit", commit)
	for _, b := range own {
		if b.Status.Phase == "" || b.Status.Phase == service.BuildQueued {
			if err := o.finish(ctx, &b, service.BuildSuperseded, "始める前に新しいコミットが来たので、飛ばしました"); err != nil {
				return err
			}
		}
	}
	return nil
}

// activeBuild は配るビルド: 固定したもの → 今のコミットのもの → 前から配っているもの → いちばん新しい成功。
// 固定したビルドがなければ、今のものを変えない（勝手に新しいものへ切り替えない）
func activeBuild(br service.WebAppBranch, latest, prev string, own []service.WebAppBuildObject) string {
	ok := func(name string) bool {
		b, found := find(own, func(b service.WebAppBuildObject) bool { return b.Name == name })
		return found && b.Status.Phase == service.BuildSucceeded
	}
	order := []string{latest, prev}
	if br.Pin != "" {
		order = []string{br.Pin, prev}
	}
	for _, n := range order {
		if n != "" && ok(n) {
			return n
		}
	}
	b, _ := find(own, func(b service.WebAppBuildObject) bool { return b.Status.Phase == service.BuildSucceeded })
	return b.Name
}

// route は HTTPRoute をこのビルドに向ける。変わっていなければ書かない（5 分ごとには入れ直し、手で消されたものを戻す）
func (o *Operator) route(ctx context.Context, a service.WebAppObject, s service.WebAppSpec, br service.WebAppBranch, build string, ssr bool) error {
	obj, err := service.WebAppRoute(a.Name, s, br, build, ssr, o.c.Target)
	if err != nil {
		return err
	}
	name, now := service.WebAppRouteName(a.Name, br.Name), o.c.Clock()
	if last, ok := o.routes[name]; ok && now.Sub(last.at) < 5*time.Minute && reflect.DeepEqual(last.obj, obj) {
		return nil
	}
	if err := o.c.Cluster.ApplyOwned(ctx, a, obj); err != nil {
		return err
	}
	o.routes[name] = applied{at: now, obj: obj}
	return nil
}

func (o *Operator) putStatus(ctx context.Context, a service.WebAppObject, st service.WebAppStatus) error {
	if reflect.DeepEqual(a.Status, st) {
		return nil
	}
	return o.c.Cluster.PutWebAppStatus(ctx, a.Name, st)
}

// start は Job を作る。シークレットがそろっていなければ、失敗にして理由を残す
func (o *Operator) start(ctx context.Context, a service.WebAppObject, b service.WebAppBuildObject, secrets map[string]string) (bool, error) {
	s := a.Spec.Normalize()
	if s.Validate(a.Name) != nil {
		return false, nil
	}
	data := map[string]string{secretUpload: o.c.BucketToken(service.WebAppBucket(a.Name))}
	for _, n := range s.SecretNames() {
		v, ok := secrets[n]
		if !ok {
			return false, o.finish(ctx, &b, service.BuildFailed, "シークレット "+n+" がまだ使えません。Secrets Manager で確かめてから、もう一度ビルドしてください")
		}
		if n == s.TokenSecret {
			data[secretGit] = strings.TrimSpace(v)
		}
		if slices.ContainsFunc(s.Secrets, func(r service.WebAppSecret) bool { return r.Secret == n }) {
			data[secretEnv+n] = v
		}
	}
	name := objectName(a.Name)
	if err := o.c.Cluster.PutBuildSecret(ctx, name, labels(a.Name, ""), data); err != nil {
		return false, err
	}
	if err := o.c.Cluster.EnsureBuildCache(ctx, name, labels(a.Name, "")); err != nil {
		return false, err
	}
	if err := o.c.Cluster.CreateBuildJob(ctx, o.buildJob(a, b)); err != nil {
		return false, err
	}
	now := o.c.Clock().UTC().Truncate(time.Second)
	o.c.Log.Info("build started", "build", b.Name)
	return true, o.c.Cluster.PutWebAppBuildStatus(ctx, b.Name, service.WebAppBuildStatus{Phase: service.BuildRunning, StartedAt: &now})
}

// deleteBuild は Job → ファイル → WebAppBuild の順に消す（途中で失敗しても、WebAppBuild が残っていれば次にやり直せる）
func (o *Operator) deleteBuild(ctx context.Context, app, build string) error {
	if err := o.c.Cluster.DeleteBuildJob(ctx, build); err != nil {
		return err
	}
	for _, prefix := range []string{service.WebAppSitePrefix(build) + "/", service.WebAppServerKey(build), service.WebAppLogKey(build)} {
		if err := o.deleteObjects(ctx, service.WebAppBucket(app), prefix); err != nil {
			return err
		}
	}
	return o.c.Cluster.DeleteWebAppBuild(ctx, build)
}

func (o *Operator) deleteObjects(ctx context.Context, bucket, prefix string) error {
	for {
		objs, more, err := o.c.Objects.List(ctx, bucket, prefix)
		if errors.Is(err, gateway.ErrObjectNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, obj := range objs {
			if err := o.c.Objects.Delete(ctx, bucket, obj.Key); err != nil && !errors.Is(err, gateway.ErrObjectNotFound) {
				return err
			}
		}
		if !more {
			return nil
		}
	}
}

// finalize は、ownerReferences では消えないもの（別の namespace・ストレージ）を片付けてから、finalizer を外す
func (o *Operator) finalize(ctx context.Context, a service.WebAppObject, builds []service.WebAppBuildObject, servers []ServerState) error {
	if !a.Finalizer {
		return nil
	}
	// 先に公開をやめる
	routes, err := o.c.Cluster.WebAppRoutes(ctx, a.Name)
	if err != nil {
		return err
	}
	for _, r := range routes {
		if err := o.c.Cluster.DeleteWebAppRoute(ctx, r); err != nil {
			return err
		}
		delete(o.routes, r)
	}
	for _, b := range builds {
		if err := o.c.Cluster.DeleteBuildJob(ctx, b.Name); err != nil {
			return err
		}
	}
	if err := o.pruneServers(ctx, a.Name, servers, nil, true); err != nil {
		return err
	}
	name := objectName(a.Name)
	if err := cmp.Or(o.c.Cluster.DeleteServerSecret(ctx, name), o.c.Cluster.DeleteBuildSecret(ctx, name), o.c.Cluster.DeleteBuildCache(ctx, name), o.deleteObjects(ctx, service.WebAppBucket(a.Name), "")); err != nil {
		return err
	}
	delete(o.polls, a.Name)
	return o.c.Cluster.SetWebAppFinalizer(ctx, a.Name, false)
}
