package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

type fakeServices struct {
	gateway.CoreAdmin
	calls []string
	reply string
	err   error
}

func (f *fakeServices) Call(_ context.Context, operation string, _ []byte) ([]byte, error) {
	f.calls = append(f.calls, operation)
	return []byte(f.reply), f.err
}

type fakeSnapshots struct {
	list     string
	restored []string
}

func (f *fakeSnapshots) List(context.Context) ([]byte, error) { return []byte(f.list), nil }
func (f *fakeSnapshots) Create(_ context.Context, db string) ([]byte, error) {
	return []byte(`{"id":"` + db + `-1"}`), nil
}
func (f *fakeSnapshots) Delete(context.Context, string) error { return nil }
func (f *fakeSnapshots) Restore(_ context.Context, id, target string) error {
	f.restored = append(f.restored, id+">"+target)
	return nil
}

func newCustomUC(t *testing.T) (*ConsoleUsecaseImpl, *fakeStore, *fakeServices, *fakeSnapshots) {
	t.Helper()
	uc, store, _ := newComputeUC()
	core, snaps := &fakeServices{reply: "{}"}, &fakeSnapshots{list: `{"snapshots":[{"id":"main-1","state":"available"},{"id":"main-2","state":"creating"}]}`}
	uc.d.Core, uc.d.Snapshots = core, snaps
	for name, engine := range map[string]string{"main": service.EnginePostgres, "cache": "redis"} {
		if _, err := uc.CreateDatabase(context.Background(), CreateDatabaseInput{Name: name, Engine: engine}); err != nil {
			t.Fatal(err)
		}
	}
	return uc, store, core, snaps
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	text := fmt.Sprint(err)
	var d *errs.DomainError
	if errors.As(err, &d) {
		text += fmt.Sprint(d.Errors)
	}
	if err == nil || !strings.Contains(text, part) {
		t.Fatalf("error = %s, want %q", text, part)
	}
}

func TestResources(t *testing.T) {
	ctx := context.Background()
	uc, store, _, _ := newCustomUC(t)
	apply := func(kind, name, spec string) (*ApplyResourceOutput, error) {
		return uc.ApplyResource(ctx, ApplyResourceInput{Kind: kind, Name: name, SpecJSON: spec})
	}
	// つなぐ先がなければ作らせない
	_, err := apply("streams", "log", `{"bucket":"nope","bufferSeconds":60,"bufferMiB":1}`)
	wantErr(t, err, "nope")
	_, err = apply("schedules", "daily", `{"expression":"rate(1 day)","timeZone":"Asia/Tokyo","function":"nope","path":"/"}`)
	wantErr(t, err, "nope")
	_, err = apply("snapshots", "cache", `{"hour":3,"retentionDays":7}`)
	wantErr(t, err, "PostgreSQL")
	// 知らない種類と、知らない項目は断る
	_, err = apply("pods", "x", `{}`)
	wantErr(t, err, "種類")
	if _, err = apply("snapshots", "main", `{"hour":3,"retentionDays":7,"extra":1}`); err == nil {
		t.Fatal("unknown field was accepted")
	}
	out, err := apply("snapshots", "main", `{"hour":3,"retentionDays":7}`)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Resource.Source.FormEditable || !strings.Contains(out.Resource.SpecJSON, `"retentionDays":7`) {
		t.Fatalf("resource = %+v", out.Resource)
	}
	// 読めない YAML があっても、ほかは出す
	store.files["snapshots/broken"] = gateway.ResourceFile{Name: "broken", YAML: "kind: Secret", Revision: "r"}
	list, err := uc.ListResources(ctx, ListResourcesInput{Kind: "snapshots"})
	if err != nil || len(list.Resources) != 2 || list.Resources[0].Source.Problem == "" || list.Resources[1].Source.Problem != "" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	p, err := uc.PreviewResource(ctx, PreviewResourceInput{Kind: "schedules", Name: "daily", SpecJSON: `{"expression":"cron(0 9 * * ? *)","timeZone":"Asia/Tokyo","function":"f","path":"/"}`})
	if err != nil || len(p.UpcomingMs) != 5 || p.UpcomingMs[1]-p.UpcomingMs[0] != 86_400_000 {
		t.Fatalf("preview = %+v, %v", p, err)
	}
}

func TestUserPoolDelete(t *testing.T) {
	ctx := context.Background()
	uc, store, core, _ := newCustomUC(t)
	out, err := uc.ApplyResource(ctx, ApplyResourceInput{Kind: "userpools", Name: "members", SpecJSON: `{"selfSignUp":true,"passwordMinLength":10,"accessMinutes":60,"refreshDays":30,"clients":[{"id":"web","callbackUrls":["https://a.example.com/cb"]}]}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.ApplyFunction(ctx, ApplyFunctionInput{Spec: blogSpec()}); err != nil {
		t.Fatal(err)
	}
	api := func(pool string) *ApiSpec {
		return &ApiSpec{Name: "shop", Routes: []*ApiRoute{{Path: "/", Function: "blog"}}, Auth: service.AuthJWT, UserPool: pool}
	}
	_, err = uc.ApplyApi(ctx, ApplyApiInput{Spec: api("nope")})
	wantErr(t, err, "nope")
	if _, err := uc.ApplyApi(ctx, ApplyApiInput{Spec: api("members")}); err != nil {
		t.Fatal(err)
	}
	del := func() error {
		return uc.DeleteResource(ctx, DeleteResourceInput{Kind: "userpools", Name: "members", Revision: out.Resource.Source.Revision})
	}
	wantErr(t, del(), "shop")
	delete(store.files, "apis/shop")
	core.reply = `{"members":2}`
	wantErr(t, del(), "2 人")
	// 数を確かめられないときは、消さない
	core.err = errors.New("down")
	if del() == nil {
		t.Fatal("deleted without knowing the number of users")
	}
	core.reply, core.err = `{}`, nil
	if err := del(); err != nil {
		t.Fatal(err)
	}
}

func TestRunService(t *testing.T) {
	ctx := context.Background()
	uc, store, core, snaps := newCustomUC(t)
	if _, err := uc.RunService(ctx, RunServiceInput{Operation: "logs/groups"}); err != nil || len(core.calls) != 1 {
		t.Fatalf("calls = %v, %v", core.calls, err)
	}
	// 一覧にない操作は cloud-core に渡さない
	if _, err := uc.RunService(ctx, RunServiceInput{Operation: "../tables/purge"}); err == nil || len(core.calls) != 1 {
		t.Fatalf("calls = %v, %v", core.calls, err)
	}
	restore := func(id, target string) error {
		_, err := uc.RunService(ctx, RunServiceInput{Operation: "snapshots/restore", Body: `{"id":"` + id + `","target":"` + target + `"}`})
		return err
	}
	// 使えないスナップショットのために、空のデータベースを残さない
	if restore("main-2", "copy") == nil || store.files["databases/copy"].Name != "" {
		t.Fatal("a database was created for an unusable snapshot")
	}
	// 今あるデータベースには戻さない
	if restore("main-1", "main") == nil || len(snaps.restored) != 0 {
		t.Fatalf("restored into an existing database: %v", snaps.restored)
	}
	if err := restore("main-1", "copy"); err != nil || len(snaps.restored) != 1 || store.files["databases/copy"].Name == "" {
		t.Fatalf("restored = %v, %v", snaps.restored, err)
	}
	_, err := uc.RunService(ctx, RunServiceInput{Operation: "snapshots/create", Body: `{"database":"cache"}`})
	wantErr(t, err, "PostgreSQL")
}
