package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

// 定義が CRD 1 つのリソース（service.CustomKinds）。種類ごとの違いは、つなぐ先があるかの確かめと、消してよいかだけ

func (u *ConsoleUsecaseImpl) custom(kind string) (gateway.ResourceStore, service.CustomKind, error) {
	store, _, err := u.core()
	if err != nil {
		return nil, service.CustomKind{}, err
	}
	k, ok := service.CustomKinds[kind]
	if !ok {
		return nil, k, errs.NewValidationError("kind", "この種類はありません").WithCode("invalid")
	}
	return store, k, nil
}

func (u *ConsoleUsecaseImpl) customOf(k service.CustomKind, kind string, f gateway.ResourceFile) *CustomResource {
	r := &CustomResource{Name: f.Name, Source: &Source{Yaml: f.YAML, Revision: f.Revision, URL: u.d.Apps.URL(kind, f.Name)}}
	spec, err := service.ParseCustomYAML(k, f.Name, f.YAML)
	if err != nil {
		r.Source.Problem = err.Error()
		return r
	}
	b, err := json.Marshal(spec)
	if err != nil {
		r.Source.Problem = err.Error()
		return r
	}
	r.SpecJSON, r.Source.FormEditable = string(b), true
	return r
}

func (u *ConsoleUsecaseImpl) ListResources(ctx context.Context, in ListResourcesInput) (*ListResourcesOutput, error) {
	store, k, err := u.custom(in.Kind)
	if err != nil {
		return nil, err
	}
	files, err := store.List(ctx, in.Kind)
	if err != nil {
		return nil, storeErr(err)
	}
	out := &ListResourcesOutput{Resources: []*CustomResource{}}
	for _, f := range files {
		out.Resources = append(out.Resources, u.customOf(k, in.Kind, f))
	}
	sort.Slice(out.Resources, func(i, j int) bool { return out.Resources[i].Name < out.Resources[j].Name })
	return out, nil
}

// customYAML はフォームの JSON を、知らない項目を断って YAML にする
func customYAML(k service.CustomKind, name, specJSON string) (string, service.CustomSpec, error) {
	spec, err := service.DecodeCustomJSON(k, []byte(specJSON))
	if err != nil {
		return "", nil, invalid(err)
	}
	if err := spec.Validate(name); err != nil {
		return "", nil, invalid(err)
	}
	y, err := service.RenderCustomYAML(k, name, spec)
	if err != nil {
		return "", nil, errs.NewInternalError(err)
	}
	return y, spec, nil
}

func (u *ConsoleUsecaseImpl) PreviewResource(_ context.Context, in PreviewResourceInput) (*PreviewResourceOutput, error) {
	_, k, err := u.custom(in.Kind)
	if err != nil {
		return nil, err
	}
	y, spec, err := customYAML(k, in.Name, in.SpecJSON)
	if err != nil {
		return nil, err
	}
	out := &PreviewResourceOutput{Yaml: y, UpcomingMs: []int64{}}
	if s, ok := spec.(service.ScheduleSpec); ok && !s.Paused {
		p, err := service.ParseSchedule(s.Expression, s.TimeZone)
		if err != nil {
			return nil, invalid(err)
		}
		for _, t := range p.Upcoming(u.d.Clock(), 5) {
			out.UpcomingMs = append(out.UpcomingMs, t.UnixMilli())
		}
	}
	return out, nil
}

// checkTargets は、つなぐ先（バケット・関数・キュー・データベース）があるかを確かめる
func checkTargets(ctx context.Context, store gateway.ResourceStore, name string, spec service.CustomSpec) error {
	type target struct{ kind, label, field, name string }
	var targets []target
	switch s := spec.(type) {
	case service.StreamSpec:
		targets = []target{{gateway.KindBuckets, "バケット", "bucket", s.Bucket}}
	case service.ScheduleSpec:
		targets = []target{{gateway.KindFunctions, "関数", "function", s.Function}, {gateway.KindQueues, "キュー", "queue", s.Queue}}
	case service.SnapshotSpec:
		targets = []target{{gateway.KindDatabases, "データベース", "name", name}}
	}
	for _, t := range targets {
		if t.name == "" {
			continue
		}
		f, err := store.Get(ctx, t.kind, t.name)
		if errors.Is(err, gateway.ErrResourceNotFound) {
			return errs.NewValidationError(t.field, fmt.Sprintf("%s %q がありません", t.label, t.name)).WithCode("invalid")
		}
		if err != nil {
			return storeErr(err)
		}
		if t.kind == gateway.KindDatabases {
			if engine, err := service.ParseDatabaseYAML(f.Name, f.YAML); err != nil || engine != service.EnginePostgres {
				return errs.NewValidationError(t.field, "スナップショットをとれるのは PostgreSQL だけです").WithCode("invalid")
			}
		}
	}
	return nil
}

func (u *ConsoleUsecaseImpl) ApplyResource(ctx context.Context, in ApplyResourceInput) (*ApplyResourceOutput, error) {
	store, k, err := u.custom(in.Kind)
	if err != nil {
		return nil, err
	}
	var spec service.CustomSpec
	y := in.Yaml
	if y == "" || !service.ValidName(in.Name) {
		if y, spec, err = customYAML(k, in.Name, in.SpecJSON); err != nil {
			return nil, err
		}
	} else if spec, err = service.ParseCustomYAML(k, in.Name, y); err != nil {
		return nil, invalid(err)
	}
	if err := checkTargets(ctx, store, in.Name, spec); err != nil {
		return nil, err
	}
	rev, err := store.Put(ctx, in.Kind, in.Name, y, in.Revision, u.commitMessage(ctx, verbOf(in.Revision), k.Label, in.Name))
	if err != nil {
		return nil, storeErr(err)
	}
	out := &ApplyResourceOutput{Resource: u.customOf(k, in.Kind, gateway.ResourceFile{Name: in.Name, YAML: y, Revision: rev})}
	if in.Kind == gateway.KindUserPools {
		// ログインの画面のホスト名は、全部のプールで 1 つ
		out.DnsProblem = u.ensureDNS(ctx, service.UserPoolHostLabel+u.d.APITarget.HostSuffix)
	}
	return out, nil
}

func (u *ConsoleUsecaseImpl) DeleteResource(ctx context.Context, in DeleteResourceInput) error {
	store, k, err := u.custom(in.Kind)
	if err != nil {
		return err
	}
	if !service.ValidName(in.Name) {
		return storeErr(gateway.ErrResourceNotFound)
	}
	if in.Kind == gateway.KindUserPools {
		// 利用者がいるまま消すと、同じ名前で作り直したときに前の利用者が戻ってくる。API の認証も外れる
		files, err := store.List(ctx, gateway.KindAPIs)
		if err != nil {
			return storeErr(err)
		}
		for _, f := range files {
			if api, err := service.ParseAPIYAML(f.Name, f.YAML, u.d.APITarget); err != nil || api.Spec.UserPool == in.Name {
				return errs.New(errs.ErrorTypeBadRequest, fmt.Sprintf("API %q がこのユーザープールを使っています（か、YAML を読めないので確かめられません）。先に外してください", f.Name)).WithCode("user_pool_in_use")
			}
		}
		b, err := u.d.Core.Call(ctx, "userpools/status", nil)
		counts := map[string]int64{}
		if err == nil {
			err = json.Unmarshal(b, &counts)
		}
		if err != nil {
			return coreErr(err)
		}
		if n := counts[in.Name]; n > 0 {
			return errs.New(errs.ErrorTypeBadRequest, fmt.Sprintf("利用者が %d 人残っています。先に消してください", n)).WithCode("user_pool_not_empty")
		}
	}
	if err := store.Delete(ctx, in.Kind, in.Name, in.Revision, u.commitMessage(ctx, "delete", k.Label, in.Name)); err != nil {
		return storeErr(err)
	}
	return nil
}

// serviceOperations はコンソールから呼べる操作（cloud-core の /admin/v1/…）
var serviceOperations = []string{"logs/groups", "logs/search", "logs/delete", "streams/status", "streams/flush", "schedules/status", "schedules/run",
	"userpools/status", "userpools/users", "userpools/create-user", "userpools/reset-password", "userpools/set-groups", "userpools/set-disabled", "userpools/delete-user"}

func (u *ConsoleUsecaseImpl) RunService(ctx context.Context, in RunServiceInput) (*RunServiceOutput, error) {
	if out, ok, err := u.runSnapshots(ctx, in); ok || err != nil {
		return out, err
	}
	_, core, err := u.core()
	if err != nil {
		return nil, err
	}
	if !slices.Contains(serviceOperations, in.Operation) {
		return nil, errs.NewValidationError("operation", "この操作はできません").WithCode("invalid")
	}
	out, err := core.Call(ctx, in.Operation, []byte(in.Body))
	if err != nil {
		return nil, coreErr(err)
	}
	return &RunServiceOutput{Body: string(out)}, nil
}

func (u *ConsoleUsecaseImpl) runSnapshots(ctx context.Context, in RunServiceInput) (*RunServiceOutput, bool, error) {
	if !slices.Contains([]string{"snapshots/list", "snapshots/create", "snapshots/delete", "snapshots/restore"}, in.Operation) {
		return nil, false, nil
	}
	if u.d.Snapshots == nil {
		return nil, true, errs.New(errs.ErrorTypeBadRequest, "この環境ではスナップショットを使えません").WithCode("snapshots_disabled")
	}
	var body struct{ ID, Database, Target string }
	if in.Body != "" {
		if err := json.Unmarshal([]byte(in.Body), &body); err != nil {
			return nil, true, errs.NewValidationError("body", "JSON として読めません").WithCode("invalid")
		}
	}
	out, err := []byte("{}"), error(nil)
	switch in.Operation {
	case "snapshots/list":
		out, err = u.d.Snapshots.List(ctx)
	case "snapshots/create":
		store, serr := u.store()
		if serr != nil {
			return nil, true, serr
		}
		if err := checkTargets(ctx, store, body.Database, service.SnapshotSpec{}); err != nil {
			return nil, true, err
		}
		out, err = u.d.Snapshots.Create(ctx, body.Database)
	case "snapshots/delete":
		err = u.d.Snapshots.Delete(ctx, body.ID)
	case "snapshots/restore":
		// 使えないスナップショットのために、空のデータベースを作ってしまわない
		if err := u.snapshotUsable(ctx, body.ID); err != nil {
			return nil, true, err
		}
		// いつも新しいデータベースに戻す。作るのはコンソールで作るのと同じ道筋（YAML をコミットし、コントローラーが切り出す）
		if _, err := u.CreateDatabase(ctx, CreateDatabaseInput{Name: body.Target, Engine: service.EnginePostgres}); err != nil {
			return nil, true, err
		}
		err = u.d.Snapshots.Restore(ctx, body.ID, body.Target)
	}
	if err != nil {
		var e *gateway.TableRequestError
		if errors.As(err, &e) {
			return nil, true, errs.New(errs.ErrorTypeBadRequest, e.Message).WithCode("snapshot_request")
		}
		return nil, true, errs.New(errs.ErrorTypeUpstream, "スナップショットの係とやり取りできませんでした").WithCode("snapshots_failed").WithCause(err)
	}
	return &RunServiceOutput{Body: string(out)}, true, nil
}

func (u *ConsoleUsecaseImpl) snapshotUsable(ctx context.Context, id string) error {
	b, err := u.d.Snapshots.List(ctx)
	var list struct {
		Snapshots []struct{ ID, State string }
	}
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	if err != nil {
		return errs.New(errs.ErrorTypeUpstream, "スナップショットの係とやり取りできませんでした").WithCode("snapshots_failed").WithCause(err)
	}
	for _, s := range list.Snapshots {
		if s.ID == id && s.State == "available" {
			return nil
		}
	}
	return errs.New(errs.ErrorTypeBadRequest, "このスナップショットは使えません").WithCode("snapshot_request")
}
