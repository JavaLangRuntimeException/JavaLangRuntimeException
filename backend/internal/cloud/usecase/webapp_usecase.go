package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

// Web アプリ: 定義（WebApp の YAML）をコミットし、オペレーターが書いた様子を読む。
// もう一度ビルドする・ロールバックするのも、定義を変えるコミット（コンソールはクラスターに書かない）

// 画面に出すログの上限
const maxBuildLog = 4 << 20

func (u *ConsoleUsecaseImpl) webApps() (gateway.ResourceStore, service.WebAppReader, error) {
	store, err := u.store()
	if err != nil {
		return nil, nil, err
	}
	if u.d.WebApps == nil {
		return nil, nil, errs.New(errs.ErrorTypeBadRequest, "この環境では Web アプリを使えません").WithCode("webapps_disabled")
	}
	return store, u.d.WebApps, nil
}

type namedWebApp struct {
	name string
	spec service.WebAppSpec
}

// webAppSpecs はリポジトリの Web アプリのうち、読めるものの定義
func (u *ConsoleUsecaseImpl) webAppSpecs(ctx context.Context) ([]namedWebApp, error) {
	files, err := u.d.Apps.List(ctx, gateway.KindWebApps)
	if err != nil {
		return nil, err
	}
	out := []namedWebApp{}
	for _, f := range files {
		if spec, err := service.ParseWebAppYAML(f.Name, f.YAML); err == nil {
			out = append(out, namedWebApp{f.Name, spec})
		}
	}
	return out, nil
}

// webAppsUsing は使っているもの（シークレット・API）の名前 → それを使っている Web アプリの名前
func webAppsUsing(apps []namedWebApp, uses func(service.WebAppSpec) []string) map[string][]string {
	out := map[string][]string{}
	for _, a := range apps {
		for _, n := range uses(a.spec) {
			out[n] = append(out[n], a.name)
		}
	}
	for _, names := range out {
		sort.Strings(names)
	}
	return out
}

func webAppSpecOf(s *WebAppSpec) service.WebAppSpec {
	if s == nil {
		return service.WebAppSpec{}
	}
	out := service.WebAppSpec{Repository: s.Repository, TokenSecret: s.TokenSecret, AppRoot: s.AppRoot, NodeVersion: s.NodeVersion,
		InstallCommand: s.InstallCommand, BuildCommand: s.BuildCommand, OutputDir: s.OutputDir, SPA: s.Spa,
		SSR: s.Ssr, StartCommand: s.StartCommand, InstanceType: s.InstanceType, Databases: s.Databases, Buckets: s.Buckets, Queues: s.Queues}
	for _, e := range s.Env {
		if e != nil {
			out.Env = append(out.Env, service.WebAppEnv{Name: e.Name, Value: e.Value})
		}
	}
	for _, r := range s.Secrets {
		if r != nil {
			out.Secrets = append(out.Secrets, service.WebAppSecret{Name: r.Name, Secret: r.Secret})
		}
	}
	for _, a := range s.Apis {
		if a != nil {
			out.APIs = append(out.APIs, service.WebAppAPI{Path: a.Path, API: a.API})
		}
	}
	for _, b := range s.Branches {
		if b != nil {
			out.Branches = append(out.Branches, service.WebAppBranch{Name: strings.TrimSpace(b.Name), Public: b.Public, AutoBuild: b.AutoBuild})
		}
	}
	return out.Normalize()
}

func webAppSpecOut(name string, s service.WebAppSpec) *WebAppSpec {
	out := &WebAppSpec{Name: name, Repository: s.Repository, TokenSecret: s.TokenSecret, AppRoot: s.AppRoot, NodeVersion: s.NodeVersion,
		InstallCommand: s.InstallCommand, BuildCommand: s.BuildCommand, OutputDir: s.OutputDir, Spa: s.SPA,
		Ssr: s.SSR, StartCommand: s.StartCommand, InstanceType: s.InstanceType, Databases: append([]string{}, s.Databases...), Buckets: append([]string{}, s.Buckets...), Queues: append([]string{}, s.Queues...),
		Env: []*EnvVar{}, Secrets: []*SecretEnv{}, Apis: []*WebAppApi{}, Branches: []*WebAppBranch{}}
	for _, e := range s.Env {
		out.Env = append(out.Env, &EnvVar{Name: e.Name, Value: e.Value})
	}
	for _, r := range s.Secrets {
		out.Secrets = append(out.Secrets, &SecretEnv{Name: r.Name, Secret: r.Secret})
	}
	for _, a := range s.APIs {
		out.Apis = append(out.Apis, &WebAppApi{Path: a.Path, API: a.API})
	}
	for _, b := range s.Branches {
		out.Branches = append(out.Branches, &WebAppBranch{Name: b.Name, Public: b.Public, AutoBuild: b.AutoBuild, Pin: b.Pin})
	}
	return out
}

// webAppState はオペレーターが書いた様子。読めなくても、定義は出す
func (u *ConsoleUsecaseImpl) webAppState(ctx context.Context) (map[string]service.WebAppObject, map[string]service.WebAppBuildObject) {
	apps, builds := map[string]service.WebAppObject{}, map[string]service.WebAppBuildObject{}
	if list, err := u.d.WebApps.WebApps(ctx); err == nil {
		for _, a := range list {
			apps[a.Name] = a
		}
	}
	if list, err := u.d.WebApps.WebAppBuilds(ctx); err == nil {
		for _, b := range list {
			builds[b.Name] = b
		}
	}
	return apps, builds
}

func (u *ConsoleUsecaseImpl) webAppOf(f gateway.ResourceFile, apps map[string]service.WebAppObject, builds map[string]service.WebAppBuildObject) *WebApp {
	w := &WebApp{Spec: &WebAppSpec{Name: f.Name}, Branches: []*WebAppBranchState{},
		Source: &Source{Yaml: f.YAML, Revision: f.Revision, URL: u.d.Apps.URL(gateway.KindWebApps, f.Name)}}
	spec, err := service.ParseWebAppYAML(f.Name, f.YAML)
	if err != nil {
		w.Source.Problem = err.Error()
		return w
	}
	// 決められた項目だけの YAML なので、いつでもフォームで編集できる
	w.Spec, w.Source.FormEditable = webAppSpecOut(f.Name, spec), true
	status := apps[f.Name].Status
	w.Problem = status.Message
	for _, b := range spec.Branches {
		// ホスト名は定義から決める（公開を切り替えた直後に、前のホスト名を出さない）
		st := &WebAppBranchState{Name: b.Name, Host: service.WebAppHost(f.Name, b, u.d.APITarget)}
		if i := slices.IndexFunc(status.Branches, func(x service.WebAppBranchStatus) bool { return x.Name == b.Name }); i >= 0 {
			x := status.Branches[i]
			st.Head, st.Latest, st.Active = x.Head, x.Latest, x.Active
			if x.Latest != "" {
				st.LatestPhase = phaseOf(builds[x.Latest])
			}
		}
		w.Branches = append(w.Branches, st)
	}
	return w
}

func phaseOf(b service.WebAppBuildObject) string {
	if b.Status.Phase == "" {
		return service.BuildQueued
	}
	return b.Status.Phase
}

func (u *ConsoleUsecaseImpl) ListWebApps(ctx context.Context, _ ListWebAppsInput) (*ListWebAppsOutput, error) {
	store, _, err := u.webApps()
	if err != nil {
		return nil, err
	}
	files, err := store.List(ctx, gateway.KindWebApps)
	if err != nil {
		return nil, storeErr(err)
	}
	apps, builds := u.webAppState(ctx)
	out := &ListWebAppsOutput{WebApps: []*WebApp{}}
	for _, f := range files {
		out.WebApps = append(out.WebApps, u.webAppOf(f, apps, builds))
	}
	sort.Slice(out.WebApps, func(i, j int) bool { return out.WebApps[i].Spec.Name < out.WebApps[j].Spec.Name })
	return out, nil
}

func (u *ConsoleUsecaseImpl) PreviewWebApp(_ context.Context, in PreviewWebAppInput) (*PreviewWebAppOutput, error) {
	spec := webAppSpecOf(in.Spec)
	name := ""
	if in.Spec != nil {
		name = in.Spec.Name
	}
	if err := spec.Validate(name); err != nil {
		return nil, invalid(err)
	}
	y, err := service.RenderWebAppYAML(name, spec)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	return &PreviewWebAppOutput{Yaml: y}, nil
}

func (u *ConsoleUsecaseImpl) ApplyWebApp(ctx context.Context, in ApplyWebAppInput) (*ApplyWebAppOutput, error) {
	store, _, err := u.webApps()
	if err != nil {
		return nil, err
	}
	if in.Spec == nil || !service.ValidWebAppName(in.Spec.Name) {
		return nil, invalid(service.WebAppSpec{}.Validate(""))
	}
	name, y := in.Spec.Name, in.Yaml
	// 今の定義（フォームは固定とビルドのし直しを送らないので残す。やめたホスト名の片付けにも使う）
	var old service.WebAppSpec
	if in.Revision != "" {
		if cur, err := store.Get(ctx, gateway.KindWebApps, name); err == nil {
			old, _ = service.ParseWebAppYAML(name, cur.YAML)
		}
	}
	var spec service.WebAppSpec
	if y == "" {
		spec = webAppSpecOf(in.Spec)
		for i, b := range spec.Branches {
			if j, ok := old.Branch(b.Name); ok {
				spec.Branches[i].Pin, spec.Branches[i].Rebuild = old.Branches[j].Pin, old.Branches[j].Rebuild
			}
		}
		if err := spec.Validate(name); err != nil {
			return nil, invalid(err)
		}
		if y, err = service.RenderWebAppYAML(name, spec); err != nil {
			return nil, errs.NewInternalError(err)
		}
	} else if spec, err = service.ParseWebAppYAML(name, y); err != nil {
		return nil, invalid(err)
	}
	if err := u.checkWebAppUses(ctx, store, spec); err != nil {
		return nil, err
	}
	if err := u.checkDomains(ctx, service.TargetWebApp, name, func(d service.DomainSpec) bool {
		i, ok := spec.Branch(d.Branch)
		return ok && publicStays(spec.Branches[i].Public)(d)
	}); err != nil {
		return nil, err
	}
	rev, err := store.Put(ctx, gateway.KindWebApps, name, y, in.Revision, u.commitMessage(ctx, verbOf(in.Revision), "webapp", name))
	if err != nil {
		return nil, storeErr(err)
	}
	apps, builds := u.webAppState(ctx)
	out := &ApplyWebAppOutput{WebApp: u.webAppOf(gateway.ResourceFile{Name: name, YAML: y, Revision: rev}, apps, builds)}
	hosts, problems := spec.Hosts(name, u.d.APITarget), []string{}
	for _, h := range hosts {
		if p := u.ensureDNS(ctx, h); p != "" {
			problems = append(problems, p)
		}
	}
	// 外したブランチと、公開を切り替えたブランチの前のホスト名
	gone := slices.DeleteFunc(old.Hosts(name, u.d.APITarget), func(h string) bool { return slices.Contains(hosts, h) })
	for _, h := range gone {
		if p := u.removeDNS(ctx, h); p != "" {
			problems = append(problems, p)
		}
	}
	out.DnsProblem, out.CacheProblem = strings.Join(problems, "・"), u.purgeHosts(ctx, gone)
	return out, nil
}

// checkWebAppUses は、使うもの（シークレット・API・データベース・バケット・キュー）があるか確かめる
func (u *ConsoleUsecaseImpl) checkWebAppUses(ctx context.Context, store gateway.ResourceStore, spec service.WebAppSpec) error {
	for _, c := range []struct {
		names              []string
		kind, field, label string
	}{
		{spec.SecretNames(), gateway.KindSecrets, "secrets", "シークレット"}, {spec.APINames(), gateway.KindAPIs, "apis", "API"},
		{spec.DatabaseNames(), gateway.KindDatabases, "databases", "データベース"}, {spec.BucketNames(), gateway.KindBuckets, "buckets", "バケット"},
		{spec.QueueNames(), gateway.KindQueues, "queues", "キュー"},
	} {
		if len(c.names) == 0 {
			continue
		}
		files, err := store.List(ctx, c.kind)
		if err != nil {
			return storeErr(err)
		}
		for _, n := range c.names {
			if !slices.ContainsFunc(files, func(f gateway.ResourceFile) bool { return f.Name == n }) {
				field := c.field
				if n == spec.TokenSecret {
					field = "token_secret"
				}
				return errs.NewValidationError(field, fmt.Sprintf("%s %q がありません", c.label, n)).WithCode("invalid")
			}
		}
	}
	return nil
}

func (u *ConsoleUsecaseImpl) DeleteWebApp(ctx context.Context, in DeleteWebAppInput) (*DeleteWebAppOutput, error) {
	store, _, err := u.webApps()
	if err != nil {
		return nil, err
	}
	if !service.ValidWebAppName(in.Name) {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	var old service.WebAppSpec
	if cur, err := store.Get(ctx, gateway.KindWebApps, in.Name); err == nil {
		old, _ = service.ParseWebAppYAML(in.Name, cur.YAML)
	}
	if err := u.checkDomains(ctx, service.TargetWebApp, in.Name, noneStays); err != nil {
		return nil, err
	}
	if err := store.Delete(ctx, gateway.KindWebApps, in.Name, in.Revision, u.commitMessage(ctx, "delete", "webapp", in.Name)); err != nil {
		return nil, storeErr(err)
	}
	hosts, problems := old.Hosts(in.Name, u.d.APITarget), []string{}
	for _, h := range hosts {
		if p := u.removeDNS(ctx, h); p != "" {
			problems = append(problems, p)
		}
	}
	return &DeleteWebAppOutput{DnsProblem: strings.Join(problems, "・"), CacheProblem: u.purgeHosts(ctx, hosts)}, nil
}

func msOf(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.UnixMilli()
}

func (u *ConsoleUsecaseImpl) ListWebAppBuilds(ctx context.Context, in ListWebAppBuildsInput) (*ListWebAppBuildsOutput, error) {
	_, reader, err := u.webApps()
	if err != nil {
		return nil, err
	}
	apps, err := reader.WebApps(ctx)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	list, err := reader.WebAppBuilds(ctx)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	active := map[string]bool{}
	for _, a := range apps {
		if a.Name == in.Name {
			for _, b := range a.Status.Branches {
				active[b.Active] = true
			}
		}
	}
	out := &ListWebAppBuildsOutput{Builds: []*WebAppBuild{}}
	for _, b := range list {
		if b.Spec.WebApp == in.Name {
			out.Builds = append(out.Builds, &WebAppBuild{Name: b.Name, Branch: b.Spec.Branch, Commit: b.Spec.Commit, Phase: phaseOf(b), Message: b.Status.Message,
				CreatedMs: b.CreatedAt.UnixMilli(), StartedMs: msOf(b.Status.StartedAt), FinishedMs: msOf(b.Status.FinishedAt), Active: active[b.Name]})
		}
	}
	sort.SliceStable(out.Builds, func(i, j int) bool { return out.Builds[i].CreatedMs > out.Builds[j].CreatedMs })
	return out, nil
}

// GetWebAppBuildLog は動いているあいだは Pod から、終わったらバケットから読む
func (u *ConsoleUsecaseImpl) GetWebAppBuildLog(ctx context.Context, in GetWebAppBuildLogInput) (*GetWebAppBuildLogOutput, error) {
	_, reader, err := u.webApps()
	if err != nil {
		return nil, err
	}
	builds, err := reader.WebAppBuilds(ctx)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	i := slices.IndexFunc(builds, func(b service.WebAppBuildObject) bool { return b.Name == in.Build && b.Spec.WebApp == in.Name })
	if i < 0 {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	if in.Server {
		text, err := reader.ServerLogs(ctx, in.Build)
		if err != nil {
			return nil, errs.NewInternalError(err)
		}
		return &GetWebAppBuildLogOutput{Log: text}, nil
	}
	if builds[i].Done() && u.d.Objects != nil {
		b, err := u.d.Objects.Get(ctx, service.WebAppBucket(in.Name), service.WebAppLogKey(in.Build), maxBuildLog)
		if err == nil {
			return &GetWebAppBuildLogOutput{Log: strings.ToValidUTF8(string(b), "?")}, nil
		}
		if !errors.Is(err, gateway.ErrObjectNotFound) {
			return nil, objectErr(err)
		}
	}
	text, err := reader.BuildLogs(ctx, in.Build)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	return &GetWebAppBuildLogOutput{Log: text}, nil
}

// editWebAppBranch は今の定義のブランチを 1 つ変えて保存する
func (u *ConsoleUsecaseImpl) editWebAppBranch(ctx context.Context, name, branch, verb string, edit func(*service.WebAppBranch)) (*WebApp, error) {
	store, _, err := u.webApps()
	if err != nil {
		return nil, err
	}
	if !service.ValidWebAppName(name) {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	cur, err := store.Get(ctx, gateway.KindWebApps, name)
	if err != nil {
		return nil, storeErr(err)
	}
	spec, err := service.ParseWebAppYAML(name, cur.YAML)
	if err != nil {
		return nil, invalid(err)
	}
	i, ok := spec.Branch(branch)
	if !ok {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	edit(&spec.Branches[i])
	if err := spec.Validate(name); err != nil {
		return nil, invalid(err)
	}
	y, err := service.RenderWebAppYAML(name, spec)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	rev, err := store.Put(ctx, gateway.KindWebApps, name, y, cur.Revision, u.commitMessage(ctx, verb, "webapp", name))
	if err != nil {
		return nil, storeErr(err)
	}
	apps, builds := u.webAppState(ctx)
	return u.webAppOf(gateway.ResourceFile{Name: name, YAML: y, Revision: rev}, apps, builds), nil
}

func (u *ConsoleUsecaseImpl) RebuildWebApp(ctx context.Context, in RebuildWebAppInput) (*RebuildWebAppOutput, error) {
	w, err := u.editWebAppBranch(ctx, in.Name, in.Branch, "rebuild", func(b *service.WebAppBranch) {
		b.Rebuild = u.d.Clock().UTC().Format(time.RFC3339)
	})
	if err != nil {
		return nil, err
	}
	return &RebuildWebAppOutput{WebApp: w}, nil
}

func (u *ConsoleUsecaseImpl) PinWebAppBuild(ctx context.Context, in PinWebAppBuildInput) (*PinWebAppBuildOutput, error) {
	_, reader, err := u.webApps()
	if err != nil {
		return nil, err
	}
	verb := "unpin"
	if in.Build != "" {
		verb = "pin"
		builds, err := reader.WebAppBuilds(ctx)
		if err != nil {
			return nil, errs.NewInternalError(err)
		}
		if !slices.ContainsFunc(builds, func(b service.WebAppBuildObject) bool {
			return b.Name == in.Build && b.Spec.WebApp == in.Name && b.Spec.Branch == in.Branch && b.Status.Phase == service.BuildSucceeded
		}) {
			return nil, errs.NewValidationError("build", "このブランチの成功したビルドを選んでください").WithCode("invalid")
		}
	}
	w, err := u.editWebAppBranch(ctx, in.Name, in.Branch, verb, func(b *service.WebAppBranch) { b.Pin = in.Build })
	if err != nil {
		return nil, err
	}
	return &PinWebAppBuildOutput{WebApp: w}, nil
}
