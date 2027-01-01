package webapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

type fakeCluster struct {
	now      func() time.Time
	apps     map[string]*service.WebAppObject
	builds   map[string]*service.WebAppBuildObject
	jobs     map[string]*JobState
	specs    map[string]string
	routes   map[string]string
	secrets  map[string]map[string]string
	caches   map[string]bool
	shared   map[string]string
	applyEr  error
	seq      int
	servers  map[string]*ServerState
	srvObjs  map[string]string
	srvSec   map[string]map[string]string
	crashed  bool
	sharedDB map[string]map[string]string
}

func (f *fakeCluster) WebApps(context.Context) ([]service.WebAppObject, error) {
	out := []service.WebAppObject{}
	for _, a := range f.apps {
		out = append(out, *a)
	}
	return out, nil
}

func (f *fakeCluster) WebAppBuilds(context.Context) ([]service.WebAppBuildObject, error) {
	out := []service.WebAppBuildObject{}
	for _, b := range f.builds {
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b service.WebAppBuildObject) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
func (f *fakeCluster) BuildLogs(_ context.Context, b string) (string, error) {
	return "log of " + b, nil
}
func (f *fakeCluster) SetWebAppFinalizer(_ context.Context, name string, on bool) error {
	f.apps[name].Finalizer = on
	if !on && f.apps[name].Deleting {
		delete(f.apps, name)
	}
	return nil
}
func (f *fakeCluster) PutWebAppStatus(_ context.Context, name string, st service.WebAppStatus) error {
	f.apps[name].Status = st
	return nil
}
func (f *fakeCluster) CreateWebAppBuild(_ context.Context, _ service.WebAppObject, name string, _ map[string]string, spec service.WebAppBuildSpec) error {
	f.seq++
	f.builds[name] = &service.WebAppBuildObject{Name: name, CreatedAt: f.now().Add(time.Duration(f.seq) * time.Millisecond), Spec: spec}
	return nil
}
func (f *fakeCluster) PutWebAppBuildStatus(_ context.Context, name string, st service.WebAppBuildStatus) error {
	f.builds[name].Status = st
	return nil
}
func (f *fakeCluster) DeleteWebAppBuild(_ context.Context, name string) error {
	delete(f.builds, name)
	return nil
}
func (f *fakeCluster) ApplyOwned(_ context.Context, _ service.WebAppObject, obj map[string]any) error {
	if obj["kind"] != "HTTPRoute" {
		return nil
	}
	if f.applyEr != nil {
		return f.applyEr
	}
	b, _ := json.Marshal(obj)
	f.routes[obj["metadata"].(map[string]any)["name"].(string)] = string(b)
	return nil
}
func (f *fakeCluster) WebAppRoutes(_ context.Context, app string) ([]string, error) {
	out := []string{}
	for n := range f.routes {
		if strings.HasPrefix(n, "webapp."+app+".") {
			out = append(out, n)
		}
	}
	return out, nil
}
func (f *fakeCluster) DeleteWebAppRoute(_ context.Context, name string) error {
	delete(f.routes, name)
	return nil
}
func (f *fakeCluster) BuildJobs(context.Context) ([]JobState, error) {
	out := []JobState{}
	for _, j := range f.jobs {
		out = append(out, *j)
	}
	return out, nil
}
func (f *fakeCluster) CreateBuildJob(_ context.Context, job map[string]any) error {
	name := job["metadata"].(map[string]any)["name"].(string)
	b, err := json.Marshal(job)
	f.jobs[name], f.specs[name] = &JobState{Name: name}, string(b)
	return err
}
func (f *fakeCluster) DeleteBuildJob(_ context.Context, name string) error {
	delete(f.jobs, name)
	return nil
}
func (f *fakeCluster) BuildFailure(context.Context, string) (string, string, error) {
	return "build", "tsc: error", nil
}
func (f *fakeCluster) PutBuildSecret(_ context.Context, name string, _, data map[string]string) error {
	f.secrets[name] = data
	return nil
}
func (f *fakeCluster) DeleteBuildSecret(_ context.Context, name string) error {
	delete(f.secrets, name)
	return nil
}
func (f *fakeCluster) EnsureBuildCache(_ context.Context, name string, _ map[string]string) error {
	f.caches[name] = true
	return nil
}
func (f *fakeCluster) DeleteBuildCache(_ context.Context, name string) error {
	delete(f.caches, name)
	return nil
}
func (f *fakeCluster) Servers(context.Context) ([]ServerState, error) {
	out := []ServerState{}
	for _, s := range f.servers {
		out = append(out, *s)
	}
	return out, nil
}
func (f *fakeCluster) ApplyServer(_ context.Context, obj map[string]any) error {
	meta := obj["metadata"].(map[string]any)
	name := meta["name"].(string)
	if obj["kind"] == "Deployment" {
		b, _ := json.Marshal(obj)
		f.srvObjs[name] = string(b)
		if f.servers[name] == nil {
			f.servers[name] = &ServerState{Name: name, WebApp: meta["labels"].(map[string]string)[service.LabelWebApp], Replicas: 1}
		}
	}
	return nil
}
func (f *fakeCluster) DeleteServer(_ context.Context, name string) error {
	delete(f.servers, name)
	return nil
}
func (f *fakeCluster) ServerCrash(context.Context, string) (bool, string, error) {
	return f.crashed, "Error: boom", nil
}
func (f *fakeCluster) ServerLogs(context.Context, string) (string, error) { return "server log", nil }
func (f *fakeCluster) PutServerSecret(_ context.Context, name string, _, data map[string]string) error {
	f.srvSec[name] = data
	return nil
}
func (f *fakeCluster) DeleteServerSecret(_ context.Context, name string) error {
	delete(f.srvSec, name)
	return nil
}
func (f *fakeCluster) SharedSecrets(_ context.Context, label string) ([]gateway.LabeledObject, error) {
	out := []gateway.LabeledObject{}
	if label == service.LabelDatabase {
		for n, d := range f.sharedDB {
			out = append(out, gateway.LabeledObject{Name: service.DatabaseObjectName(n), Labels: map[string]string{label: n}, Data: d})
		}
	}
	if label != service.LabelSecret {
		return out, nil
	}
	for n, v := range f.shared {
		out = append(out, gateway.LabeledObject{Name: service.SecretObjectName(n), Labels: map[string]string{service.LabelSecret: n}, Data: map[string]string{service.SecretValueKey: v}})
	}
	return out, nil
}

type fakeRepos struct {
	heads map[string]string
	err   error
	token string
}

func (f *fakeRepos) Heads(_ context.Context, _, token string) (map[string]string, error) {
	f.token = token
	return f.heads, f.err
}

type fakeObjects struct{ keys map[string]bool }

func (f *fakeObjects) Buckets(context.Context) ([]gateway.BucketUsage, error) { return nil, nil }
func (f *fakeObjects) List(_ context.Context, bucket, prefix string) ([]gateway.StoredObject, bool, error) {
	out := []gateway.StoredObject{}
	for k := range f.keys {
		if strings.HasPrefix(k, bucket+"/"+prefix) {
			out = append(out, gateway.StoredObject{Key: strings.TrimPrefix(k, bucket+"/")})
		}
	}
	return out, false, nil
}
func (f *fakeObjects) Delete(_ context.Context, bucket, key string) error {
	delete(f.keys, bucket+"/"+key)
	return nil
}
func (f *fakeObjects) Put(_ context.Context, bucket, key string, _ []byte) error {
	f.keys[bucket+"/"+key] = true
	return nil
}
func (f *fakeObjects) Get(context.Context, string, string, int64) ([]byte, error) { return nil, nil }
func (f *fakeObjects) Proxy(http.ResponseWriter, *http.Request, string, string)   {}

type world struct {
	t    *testing.T
	op   *Operator
	c    *fakeCluster
	repo *fakeRepos
	objs *fakeObjects
	now  time.Time
}

func sha(n int) string { return fmt.Sprintf("%040x", n) }

func setup(t *testing.T) *world {
	w := &world{t: t, now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), repo: &fakeRepos{heads: map[string]string{"main": sha(1)}}, objs: &fakeObjects{keys: map[string]bool{}}}
	clock := func() time.Time { return w.now }
	w.c = &fakeCluster{now: clock, apps: map[string]*service.WebAppObject{}, builds: map[string]*service.WebAppBuildObject{}, jobs: map[string]*JobState{}, specs: map[string]string{},
		routes: map[string]string{}, secrets: map[string]map[string]string{}, caches: map[string]bool{}, shared: map[string]string{},
		servers: map[string]*ServerState{}, srvObjs: map[string]string{}, srvSec: map[string]map[string]string{}, sharedDB: map[string]map[string]string{}}
	w.c.apps["shop"] = &service.WebAppObject{Name: "shop", UID: "u1", Spec: service.WebAppSpec{Repository: "me/shop", Branches: []service.WebAppBranch{{Name: "main", AutoBuild: true}}}.Normalize()}
	w.op = New(Config{Cluster: w.c, Repos: w.repo, Objects: w.objs, Target: service.APITarget{HostSuffix: "-cloud.taramanji.com", InvokerNamespace: "taramanji-cloud"},
		RunnerImage: "cloud:v1", StorageURL: "http://storage:8080", BucketToken: func(b string) string { return "tok-" + b }, Clock: clock})
	return w
}

// step は 1 分進めて 1 回そろえる
func (w *world) step() {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	if err := w.op.Reconcile(context.Background()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) name(n int) string {
	return service.WebAppBuildName("shop", "main", sha(n), w.c.apps["shop"].Spec.Branches[0].Rebuild, w.c.apps["shop"].Spec.SSR)
}
func (w *world) phase(n string) string {
	if b := w.c.builds[n]; b != nil {
		return b.Status.Phase
	}
	return "(ない)"
}
func (w *world) serving() string {
	r := w.c.routes["webapp.shop.main"]
	_, rest, _ := strings.Cut(r, "webapp-shop/sites/")
	b, _, _ := strings.Cut(rest, `"`)
	return b
}

// publish は commit n を push し、ビルドを成功させて配る
func (w *world) publish(n int) string {
	w.repo.heads["main"] = sha(n)
	w.step()
	b := w.name(n)
	if w.phase(b) != service.BuildRunning {
		w.t.Fatalf("%s: %s", b, w.phase(b))
	}
	w.c.jobs[b].Succeeded = true
	w.objs.keys["webapp-shop/sites/"+b+"/index.html"] = true
	w.step()
	return b
}

func TestBuildsAndSwitches(t *testing.T) {
	w := setup(t)
	w.repo.heads["main"] = sha(1)
	w.step()
	b1 := w.name(1)
	if w.phase(b1) != service.BuildRunning || w.serving() != "" || !w.c.apps["shop"].Finalizer {
		t.Fatalf("始まる: %s %q", w.phase(b1), w.serving())
	}
	w.c.jobs[b1].Succeeded = true
	w.step()
	if w.phase(b1) != service.BuildSucceeded || w.serving() != b1 || !w.objs.keys["webapp-shop/logs/"+b1+".log"] {
		t.Fatalf("配る: %s %q %v", w.phase(b1), w.serving(), w.objs.keys)
	}
	// 失敗したら前のまま
	w.repo.heads["main"] = sha(2)
	w.step()
	b2 := w.name(2)
	w.c.jobs[b2].Failed = true
	w.step()
	if w.phase(b2) != service.BuildFailed || !strings.Contains(w.c.builds[b2].Status.Message, "tsc: error") || w.serving() != b1 {
		t.Fatalf("失敗: %+v %q", w.c.builds[b2].Status, w.serving())
	}
	// 失敗したものは、押すまでやり直さない
	w.step()
	if len(w.c.builds) != 2 {
		t.Fatalf("勝手にやり直した: %v", w.c.builds)
	}
	w.c.apps["shop"].Spec.Branches[0].Rebuild = "again"
	w.step()
	if b := w.name(2); b == b2 || w.phase(b) != service.BuildRunning {
		t.Fatalf("やり直し: %s", w.phase(b))
	}
}

func TestOneBuildAtATimeAndSupersede(t *testing.T) {
	w := setup(t)
	w.step()
	w.repo.heads["main"] = sha(2)
	w.step()
	w.repo.heads["main"] = sha(3)
	w.step()
	if w.phase(w.name(1)) != service.BuildRunning || w.phase(w.name(2)) != service.BuildSuperseded || w.phase(w.name(3)) != "" || len(w.c.jobs) != 1 {
		t.Fatalf("%s %s %s jobs=%d", w.phase(w.name(1)), w.phase(w.name(2)), w.phase(w.name(3)), len(w.c.jobs))
	}
	w.c.jobs[w.name(1)].Succeeded = true
	w.step()
	if w.phase(w.name(3)) != service.BuildRunning || w.serving() != w.name(1) {
		t.Fatalf("次: %s %q", w.phase(w.name(3)), w.serving())
	}
}

func TestPinAndPrune(t *testing.T) {
	w := setup(t)
	first := w.publish(1)
	second := w.publish(2)
	if w.serving() != second {
		t.Fatalf("%q", w.serving())
	}
	w.c.apps["shop"].Spec.Branches[0].Pin = first
	w.step()
	if w.serving() != first {
		t.Fatalf("ロールバック: %q", w.serving())
	}
	// 固定しているあいだもビルドはするが、切り替えない。固定したものは、古くなっても消さない
	for n := 3; n < 16; n++ {
		w.publish(n)
	}
	if w.serving() != first || w.phase(first) != service.BuildSucceeded || !w.objs.keys["webapp-shop/sites/"+first+"/index.html"] {
		t.Fatalf("固定: %q %s", w.serving(), w.phase(first))
	}
	if w.phase(second) != "(ない)" || w.objs.keys["webapp-shop/sites/"+second+"/index.html"] || len(w.c.builds) != keepBuilds+1 {
		t.Fatalf("古いもの: %s %d", w.phase(second), len(w.c.builds))
	}
	w.c.apps["shop"].Spec.Branches[0].Pin = ""
	w.step()
	if w.serving() != w.name(15) {
		t.Fatalf("固定をやめる: %q", w.serving())
	}
}

// 切り替えに失敗したら、様子にも前のビルドを出し、配っているファイルを消さない
func TestRouteFailureKeepsServing(t *testing.T) {
	w := setup(t)
	first := w.publish(1)
	w.c.applyEr = errors.New("boom")
	w.publish(2)
	if got := w.c.apps["shop"].Status.Branches[0].Active; got != first || w.serving() != first {
		t.Fatalf("%q %q", got, w.serving())
	}
	w.c.applyEr = nil
	w.step()
	if w.serving() != w.name(2) {
		t.Fatalf("やり直し: %q", w.serving())
	}
}

func TestManualBranch(t *testing.T) {
	w := setup(t)
	w.c.apps["shop"].Spec.Branches[0].AutoBuild = false
	first := w.publish(1)
	w.repo.heads["main"] = sha(2)
	w.step()
	if len(w.c.builds) != 1 || w.serving() != first {
		t.Fatalf("push だけでビルドした: %d", len(w.c.builds))
	}
	w.c.apps["shop"].Spec.Branches[0].Rebuild = "1"
	w.step()
	if w.phase(w.name(2)) != service.BuildRunning {
		t.Fatalf("押したらビルドする: %s", w.phase(w.name(2)))
	}
}

func TestSecretsGoOnlyToTheirStep(t *testing.T) {
	w := setup(t)
	a := w.c.apps["shop"]
	a.Spec.TokenSecret, a.Spec.Secrets = "gh", []service.WebAppSecret{{Name: "CMS_KEY", Secret: "cms"}}
	w.step()
	if !strings.Contains(a.Status.Message, "gh") || len(w.c.builds) != 0 {
		t.Fatalf("トークンがない: %+v", a.Status)
	}
	w.c.shared["gh"] = "ghp_x\n"
	w.step()
	if b := w.name(1); w.repo.token != "ghp_x" || w.phase(b) != service.BuildFailed || len(w.c.jobs) != 0 {
		t.Fatalf("シークレットがない: %s", w.phase(b))
	}
	w.c.shared["cms"] = "k"
	a.Spec.Branches[0].Rebuild = "1"
	w.step()
	if got := w.c.secrets["webapp-shop"]; got["git-token"] != "ghp_x" || got["env.cms"] != "k" || got["upload-token"] != "tok-webapp-shop" {
		t.Fatalf("%v", got)
	}
	var job struct {
		Spec struct {
			Template struct {
				Spec struct {
					AutomountServiceAccountToken bool
					InitContainers, Containers   []struct {
						Name string
						Env  []struct {
							Name      string
							ValueFrom struct{ SecretKeyRef struct{ Key string } }
						}
					}
				}
			}
		}
	}
	src := w.c.specs[w.name(1)]
	if err := json.Unmarshal([]byte(src), &job); err != nil {
		t.Fatal(err)
	}
	keys := map[string][]string{}
	p := job.Spec.Template.Spec
	for _, c := range append(p.InitContainers, p.Containers...) {
		for _, e := range c.Env {
			if k := e.ValueFrom.SecretKeyRef.Key; k != "" {
				keys[c.Name] = append(keys[c.Name], k)
			}
		}
	}
	// 利用者のコマンドが動く build には、リポジトリと置き場のトークンを渡さない
	if fmt.Sprint(keys) != "map[build:[env.cms] fetch:[git-token] publish:[upload-token]]" || p.AutomountServiceAccountToken {
		t.Fatalf("%v", keys)
	}
	if strings.Contains(src, "ghp_x") || strings.Contains(src, "tok-webapp") {
		t.Fatal("Job に値が書いてある")
	}
}

func TestFinalize(t *testing.T) {
	w := setup(t)
	w.publish(1)
	w.objs.keys["other/keep"] = true
	w.c.apps["shop"].Deleting = true
	w.step()
	if len(w.c.apps) != 0 || len(w.c.routes) != 0 || len(w.c.jobs) != 0 || len(w.c.secrets) != 0 || len(w.c.caches) != 0 || len(w.objs.keys) != 1 {
		t.Fatalf("残り: %+v %v", w.c, w.objs.keys)
	}
}

func TestRepositoryErrorKeepsServing(t *testing.T) {
	w := setup(t)
	first := w.publish(1)
	w.repo.err = errors.New("読めません")
	w.step()
	if w.serving() != first || w.c.apps["shop"].Status.Message != "読めません" || w.c.apps["shop"].Status.Branches[0].Active != first {
		t.Fatalf("%q %+v", w.serving(), w.c.apps["shop"].Status)
	}
}

// ssr は SSR の Web アプリで、commit n のビルドの Job を成功させる（サーバーはまだ起きていない）
func (w *world) ssr(n int) string {
	w.repo.heads["main"] = sha(n)
	w.step()
	b := w.name(n)
	w.c.jobs[b].Succeeded = true
	w.step()
	return b
}

func TestServerSwitchesOnlyAfterItListens(t *testing.T) {
	w := setup(t)
	w.c.shared["cms"], w.c.sharedDB["main"] = "s3cret", map[string]string{"URL": "postgres://x"}
	w.c.apps["shop"].Spec.SSR = true
	w.c.apps["shop"].Spec.Databases = []string{"main"}
	w.c.apps["shop"].Spec.Secrets = []service.WebAppSecret{{Name: "CMS", Secret: "cms"}}
	route := func() string { return w.c.routes["webapp.shop.main"] }

	b1 := w.ssr(1)
	if w.phase(b1) != service.BuildRunning || route() != "" {
		t.Fatalf("起動を確かめる前に配っている: %s %s", w.phase(b1), route())
	}
	w.c.servers[b1].Ready = true
	w.step()
	if w.phase(b1) != service.BuildSucceeded || !strings.Contains(route(), `"webapp:`+b1+`"`) {
		t.Fatalf("%s %s", w.phase(b1), route())
	}
	dep := w.c.srvObjs[b1]
	if strings.Contains(dep, "s3cret") || strings.Contains(dep, "postgres://") || strings.Contains(dep, "tok-") || strings.Contains(dep, `"replicas"`) {
		t.Fatalf("値か台数が Deployment に入っている: %s", dep)
	}
	sec := w.c.srvSec["webapp-shop"]
	if sec["env.CMS"] != "s3cret" || sec["env.DB_MAIN_URL"] != "postgres://x" || !strings.Contains(dep, `"key":"env.DB_MAIN_URL"`) {
		t.Fatalf("%v", sec)
	}
	// バケットのトークンは、利用者のコードが動くコンテナには渡らない
	_, server, _ := strings.Cut(dep, `"containers"`)
	server, _, _ = strings.Cut(server, `"initContainers"`)
	if strings.Contains(server, serverBundleToken) {
		t.Fatalf("トークンがサーバーに見えている: %s", server)
	}

	// 起動しないビルドは失敗になり、前のサーバーのまま
	w.c.crashed = true
	b2 := w.ssr(2)
	w.step()
	if w.phase(b2) != service.BuildFailed || !strings.Contains(w.c.builds[b2].Status.Message, "boom") || !strings.Contains(route(), b1) || w.c.servers[b2] != nil {
		t.Fatalf("%+v %s", w.c.builds[b2].Status, route())
	}

	// 次が起動したら切り替え、前のサーバーは 0 台になってから消す
	w.c.crashed = false
	b3 := w.ssr(3)
	w.c.servers[b3].Ready = true
	w.step()
	w.step()
	if !strings.Contains(route(), b3) || w.c.servers[b1] == nil {
		t.Fatalf("%s %v", route(), w.c.servers)
	}
	w.c.servers[b1].Replicas = 0
	w.step()
	if w.c.servers[b1] != nil || w.c.servers[b3] == nil {
		t.Fatalf("%v", w.c.servers)
	}

	// 前のビルドに戻すと、サーバーを作り直して向ける
	w.c.apps["shop"].Spec.Branches[0].Pin = b1
	w.step()
	if !strings.Contains(route(), b1) || w.c.servers[b1] == nil {
		t.Fatalf("%s", route())
	}

	// 値が変わると Pod テンプレートが変わる
	before := w.c.srvObjs[b1]
	w.c.shared["cms"] = "rotated"
	w.step()
	if w.c.srvObjs[b1] == before {
		t.Fatal("シークレットを変えても、サーバーが入れ替わらない")
	}

	w.c.apps["shop"].Deleting = true
	w.step()
	if len(w.c.servers) != 0 || len(w.c.srvSec) != 0 || w.c.apps["shop"] != nil {
		t.Fatalf("片付いていない: %v", w.c.servers)
	}
}

func TestServerWaitsForMemory(t *testing.T) {
	w := setup(t)
	fits := false
	w.op.c.Fits = func(context.Context, int64) (bool, error) { return fits, nil }
	w.c.apps["shop"].Spec.SSR = true
	b := w.ssr(1)
	if len(w.c.servers) != 0 || w.phase(b) != service.BuildRunning {
		t.Fatalf("枠を超えて起こした: %v", w.c.servers)
	}
	fits = true
	w.step()
	if w.c.servers[b] == nil {
		t.Fatal("空いても起こさない")
	}
}

func TestStaticToServerRebuilds(t *testing.T) {
	w := setup(t)
	b1 := w.publish(1)
	w.c.apps["shop"].Spec.SSR = true
	w.step()
	if w.name(1) == b1 || w.phase(w.name(1)) != service.BuildRunning || w.serving() != b1 {
		t.Fatalf("%s %s", w.phase(w.name(1)), w.serving())
	}
}
