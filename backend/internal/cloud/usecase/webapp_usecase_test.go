package usecase

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

type fakeWebApps struct {
	apps   []service.WebAppObject
	builds []service.WebAppBuildObject
}

func (f *fakeWebApps) WebApps(context.Context) ([]service.WebAppObject, error) { return f.apps, nil }
func (f *fakeWebApps) WebAppBuilds(context.Context) ([]service.WebAppBuildObject, error) {
	return f.builds, nil
}
func (f *fakeWebApps) ServerLogs(context.Context, string) (string, error)    { return "server", nil }
func (f *fakeWebApps) BuildLogs(_ context.Context, b string) (string, error) { return "live " + b, nil }

func TestWebApps(t *testing.T) {
	uc, store, _ := newComputeUC()
	ctx := context.Background()
	spec := func(public bool) *WebAppSpec {
		return &WebAppSpec{Name: "shop", Repository: "me/shop", Spa: true, Branches: []*WebAppBranch{{Name: "main", Public: public, AutoBuild: true}}}
	}
	if _, err := uc.ListWebApps(ctx, ListWebAppsInput{}); code(err) != "webapps_disabled" {
		t.Fatalf("%v", err)
	}
	fw, dns := &fakeWebApps{}, &fakeDNS{hosts: map[string]bool{}}
	uc.d.WebApps, uc.d.DNS = fw, dns
	uc.d.Objects = &fakeObjects{objects: map[string][]gateway.StoredObject{"webapp-shop": {{Key: "logs/shop-main-old.log"}}}}
	const private, public = "main--shop-cdn-cloud.taramanji.com", "main--shop-web-cloud.taramanji.com"

	// 既定は非公開
	made, err := uc.ApplyWebApp(ctx, ApplyWebAppInput{Spec: spec(false)})
	if err != nil || made.WebApp.Branches[0].Host != private || !dns.hosts[private] || dns.hosts[public] {
		t.Fatalf("%+v %v %v", made, err, dns.hosts)
	}
	// 固定とやり直しは、フォームの保存で消えない
	old := service.WebAppBuildObject{Name: "shop-main-old", CreatedAt: time.Unix(1, 0), Spec: service.WebAppBuildSpec{WebApp: "shop", Branch: "main"}, Status: service.WebAppBuildStatus{Phase: service.BuildSucceeded}}
	run := service.WebAppBuildObject{Name: "shop-main-run", CreatedAt: time.Unix(2, 0), Spec: old.Spec, Status: service.WebAppBuildStatus{Phase: service.BuildRunning}}
	fw.builds = []service.WebAppBuildObject{old, run}
	if _, err := uc.PinWebAppBuild(ctx, PinWebAppBuildInput{Name: "shop", Branch: "main", Build: "shop-main-run"}); code(err) != "invalid" {
		t.Fatalf("成功していないビルド: %v", err)
	}
	if _, err := uc.PinWebAppBuild(ctx, PinWebAppBuildInput{Name: "shop", Branch: "main", Build: "shop-main-old"}); err != nil {
		t.Fatal(err)
	}
	re, err := uc.RebuildWebApp(ctx, RebuildWebAppInput{Name: "shop", Branch: "main"})
	if err != nil || !strings.Contains(re.WebApp.Source.Yaml, "rebuild:") {
		t.Fatalf("%+v %v", re, err)
	}
	// 公開に切り替えると、前のホスト名の DNS を消す
	pub, err := uc.ApplyWebApp(ctx, ApplyWebAppInput{Spec: spec(true), Revision: re.WebApp.Source.Revision})
	if err != nil || pub.WebApp.Branches[0].Host != public || !dns.hosts[public] || !dns.hosts[private] ||
		pub.WebApp.Spec.Branches[0].Pin != "shop-main-old" || !strings.Contains(pub.WebApp.Source.Yaml, "rebuild:") {
		t.Fatalf("%+v %v %v", pub, err, dns.hosts)
	}

	// ビルドは新しい順。ログは終わったらバケット、動いているあいだは Pod から。ほかのアプリのものは見せない
	builds, err := uc.ListWebAppBuilds(ctx, ListWebAppBuildsInput{Name: "shop"})
	if err != nil || len(builds.Builds) != 2 || builds.Builds[0].Name != "shop-main-run" {
		t.Fatalf("%+v %v", builds, err)
	}
	for b, want := range map[string]string{"shop-main-old": "saved logs/shop-main-old.log", "shop-main-run": "live shop-main-run"} {
		if l, err := uc.GetWebAppBuildLog(ctx, GetWebAppBuildLogInput{Name: "shop", Build: b}); err != nil || l.Log != want {
			t.Fatalf("%+v %v", l, err)
		}
	}
	if _, err := uc.GetWebAppBuildLog(ctx, GetWebAppBuildLogInput{Name: "other", Build: "shop-main-old"}); code(err) != "not_found" {
		t.Fatalf("%v", err)
	}

	// ない API・シークレットは使えない。使われている API は消せない
	with := spec(true)
	with.Apis = []*WebAppApi{{Path: "/api", API: "shop"}}
	if _, err := uc.ApplyWebApp(ctx, ApplyWebAppInput{Spec: with, Revision: pub.WebApp.Source.Revision}); code(err) != "invalid" {
		t.Fatalf("%v", err)
	}
	if _, err := uc.ApplyFunction(ctx, ApplyFunctionInput{Spec: blogSpec()}); err != nil {
		t.Fatal(err)
	}
	api, err := uc.ApplyApi(ctx, ApplyApiInput{Spec: &ApiSpec{Name: "shop", Routes: []*ApiRoute{{Path: "/", Function: "blog"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.ApplyWebApp(ctx, ApplyWebAppInput{Spec: with, Revision: pub.WebApp.Source.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.DeleteApi(ctx, DeleteApiInput{Name: "shop", Revision: api.API.Source.Revision}); code(err) != "api_in_use" {
		t.Fatalf("%v", err)
	}
	// Web アプリが使う名前は取れない
	if _, err := uc.CreateBucket(ctx, CreateBucketInput{Name: "webapp-x"}); code(err) != "invalid" {
		t.Fatalf("%v", err)
	}
	if _, err := uc.DeleteWebApp(ctx, DeleteWebAppInput{Name: "shop", Revision: store.files["webapps/shop"].Revision}); err != nil || dns.hosts[public] || dns.hosts[private] {
		t.Fatalf("%v %v", err, dns.hosts)
	}
}
