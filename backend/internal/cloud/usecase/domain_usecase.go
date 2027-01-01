package usecase

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

// サブドメイン: <ラベル>.taramanji.com を、CDN・API・Web アプリ・公開バケットに向ける。
// 公開しないものは、Cloudflare Access に登録できてから保存する（登録し忘れて公開されることがないように）

// domainZone はサブドメインに使えるゾーン。DNS を登録できない環境では使えない
func (u *ConsoleUsecaseImpl) domainZone() string {
	if u.d.DNS == nil {
		return ""
	}
	return u.d.APITarget.AliasZone
}

// domainSpecs はリポジトリのサブドメインのうち、読めるものの定義
func (u *ConsoleUsecaseImpl) domainSpecs(ctx context.Context) ([]service.DomainSpec, error) {
	files, err := u.d.Apps.List(ctx, gateway.KindDomains)
	if err != nil {
		return nil, err
	}
	out := []service.DomainSpec{}
	for _, f := range files {
		if s, err := service.ParseDomainYAML(f.Name, f.YAML, u.d.APITarget); err == nil {
			out = append(out, s)
		}
	}
	return out, nil
}

// loginDomains は、ログインで守るサブドメインのホスト名（except 以外）。
// 読めない YAML のものも入れる（守りを外してよいかがわからないので、外さない）
func (u *ConsoleUsecaseImpl) loginDomains(ctx context.Context, except string) ([]string, error) {
	files, err := u.d.Apps.List(ctx, gateway.KindDomains)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, f := range files {
		if f.Name == except || !service.ValidName(f.Name) {
			continue
		}
		if s, err := service.ParseDomainYAML(f.Name, f.YAML, u.d.APITarget); err != nil || !s.Public {
			out = append(out, f.Name+"."+u.d.APITarget.AliasZone)
		}
	}
	return out, nil
}

// withDomains は hosts に、それらに向けたサブドメインのホスト名を足す（キャッシュを消すときに使う）
func (u *ConsoleUsecaseImpl) withDomains(ctx context.Context, hosts []string) []string {
	if u.d.APITarget.AliasZone == "" || len(hosts) == 0 {
		return hosts
	}
	specs, err := u.domainSpecs(ctx)
	if err != nil {
		return hosts
	}
	out := slices.Clone(hosts)
	for _, s := range specs {
		if h := s.Host(u.d.APITarget); slices.Contains(hosts, s.TargetHost(u.d.APITarget)) && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// checkDomains は、向けているサブドメインがあるのに、消そう・公開をやめようとしていないかを確かめる。
// stays は変えたあとも（その公開の状態で）残っているか
func (u *ConsoleUsecaseImpl) checkDomains(ctx context.Context, targetType, target string, stays func(service.DomainSpec) bool) error {
	specs, err := u.domainSpecs(ctx)
	if err != nil {
		return storeErr(err)
	}
	used := []string{}
	for _, s := range specs {
		if s.TargetType == targetType && s.Target == target && !stays(s) {
			used = append(used, s.Host(u.d.APITarget))
		}
	}
	if len(used) > 0 {
		sort.Strings(used)
		return errs.New(errs.ErrorTypeBadRequest, fmt.Sprintf("サブドメイン %s がここに向いています。先に、向き先か公開の設定を変えてください", strings.Join(used, "・"))).WithCode("domain_in_use")
	}
	return nil
}

func noneStays(service.DomainSpec) bool { return false }

// publicStays は、公開の設定が public になったあとも成り立つサブドメインか（公開のサブドメインは、公開したものにだけ向けられる）
func publicStays(public bool) func(service.DomainSpec) bool {
	return func(s service.DomainSpec) bool { return public || !s.Public }
}

// checkDomainTarget は向ける先があり、公開のサブドメインなら、向ける先も公開しているかを確かめる
func (u *ConsoleUsecaseImpl) checkDomainTarget(ctx context.Context, store gateway.ResourceStore, s service.DomainSpec) error {
	kind := map[string]string{service.TargetCDN: gateway.KindCDN, service.TargetAPI: gateway.KindAPIs, service.TargetWebApp: gateway.KindWebApps, service.TargetBucket: gateway.KindBuckets}[s.TargetType]
	files, err := store.List(ctx, kind)
	if err != nil {
		return storeErr(err)
	}
	i := slices.IndexFunc(files, func(f gateway.ResourceFile) bool { return f.Name == s.Target })
	if i < 0 {
		return errs.NewValidationError("target", fmt.Sprintf("%q がありません", s.Target)).WithCode("invalid")
	}
	public := false
	switch y := files[i].YAML; s.TargetType {
	case service.TargetCDN:
		p, err := service.ParseDistributionYAML(s.Target, y, u.d.APITarget)
		if err != nil {
			return invalid(err)
		}
		public = p.Spec.Public
	case service.TargetAPI:
		p, err := service.ParseAPIYAML(s.Target, y, u.d.APITarget)
		if err != nil {
			return invalid(err)
		}
		public = p.Spec.Public
	case service.TargetWebApp:
		p, err := service.ParseWebAppYAML(s.Target, y)
		if err != nil {
			return invalid(err)
		}
		b, ok := p.Branch(s.Branch)
		if !ok {
			return errs.NewValidationError("branch", fmt.Sprintf("ブランチ %q は配っていません", s.Branch)).WithCode("invalid")
		}
		public = p.Branches[b].Public
	case service.TargetBucket:
		p, err := service.ParseBucketYAML(s.Target, y, u.d.APITarget)
		if err != nil {
			return invalid(err)
		}
		if !p.Public {
			return errs.NewValidationError("target", "公開していないバケットには向けられません。CDN の元にして、CDN に向けてください").WithCode("invalid")
		}
		public = true
	}
	if s.Public && !public {
		return errs.NewValidationError("public", "向ける先が公開されていません。先に向ける先を公開するか、ログインありにしてください").WithCode("invalid")
	}
	return nil
}

func (u *ConsoleUsecaseImpl) domainOf(f gateway.ResourceFile) *Domain {
	d := &Domain{Spec: &DomainSpec{Name: f.Name}, Host: f.Name + "." + u.d.APITarget.AliasZone,
		Source: &Source{Yaml: f.YAML, Revision: f.Revision, URL: u.d.Apps.URL(gateway.KindDomains, f.Name)}}
	s, err := service.ParseDomainYAML(f.Name, f.YAML, u.d.APITarget)
	if err != nil {
		d.Source.Problem = err.Error()
		return d
	}
	d.Spec, d.Source.FormEditable = &DomainSpec{Name: s.Name, TargetType: s.TargetType, Target: s.Target, Branch: s.Branch, Public: s.Public}, true
	return d
}

func (u *ConsoleUsecaseImpl) ListDomains(ctx context.Context, _ ListDomainsInput) (*ListDomainsOutput, error) {
	store, err := u.store()
	if err != nil {
		return nil, err
	}
	files, err := store.List(ctx, gateway.KindDomains)
	if err != nil {
		return nil, storeErr(err)
	}
	out := &ListDomainsOutput{Domains: []*Domain{}}
	for _, f := range files {
		out.Domains = append(out.Domains, u.domainOf(f))
	}
	sort.Slice(out.Domains, func(i, j int) bool { return out.Domains[i].Spec.Name < out.Domains[j].Spec.Name })
	return out, nil
}

// cdnAliases は CDN に直接付けた独自ドメイン → その CDN
func (u *ConsoleUsecaseImpl) cdnAliases(ctx context.Context) (map[string]string, error) {
	files, err := u.d.Apps.List(ctx, gateway.KindCDN)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, f := range files {
		for _, a := range service.AliasesInYAML(f.YAML, u.d.APITarget.AliasZone) {
			out[a] = f.Name
		}
	}
	return out, nil
}

// protectDomains は Access の守るホスト名を、CDN の独自ドメイン・ログインありのサブドメイン（except 以外）・extra にそろえる
func (u *ConsoleUsecaseImpl) protectDomains(ctx context.Context, except string, extra ...string) error {
	if u.d.Access == nil {
		return nil
	}
	aliases, err := u.cdnAliases(ctx)
	if err != nil {
		return err
	}
	hosts, err := u.loginDomains(ctx, except)
	if err != nil {
		return err
	}
	for a := range aliases {
		hosts = append(hosts, a)
	}
	hosts = append(hosts, extra...)
	slices.Sort(hosts)
	return u.d.Access.SetHosts(ctx, slices.Compact(hosts))
}

func (u *ConsoleUsecaseImpl) ApplyDomain(ctx context.Context, in ApplyDomainInput) (*ApplyDomainOutput, error) {
	store, err := u.store()
	if err != nil {
		return nil, err
	}
	if u.domainZone() == "" {
		return nil, errs.NewValidationError("name", "この環境ではサブドメインを使えません（DNS のトークンが要ります）").WithCode("invalid")
	}
	if in.Spec == nil {
		in.Spec = &DomainSpec{}
	}
	s := service.DomainSpec{Name: in.Spec.Name, TargetType: in.Spec.TargetType, Target: in.Spec.Target, Branch: in.Spec.Branch, Public: in.Spec.Public}.Normalize()
	if err := s.Validate(u.d.APITarget); err != nil {
		return nil, invalid(err)
	}
	if !s.Public && u.d.Access == nil {
		return nil, errs.NewValidationError("public", "この環境では、ログインありのサブドメインを作れません（Cloudflare Access のトークンが要ります）").WithCode("invalid")
	}
	if err := u.checkDomainTarget(ctx, store, s); err != nil {
		return nil, err
	}
	host := s.Host(u.d.APITarget)
	aliases, err := u.cdnAliases(ctx)
	if err != nil {
		return nil, storeErr(err)
	}
	if cdn, ok := aliases[host]; ok {
		return nil, errs.New(errs.ErrorTypeDuplicate, fmt.Sprintf("%s は CDN %s の独自ドメインです。先に CDN から外してください", host, cdn)).WithCode("host_taken")
	}
	y, err := service.RenderDomainYAML(s, u.d.APITarget)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	if in.Revision == "" {
		// もうあるなら、Access を触る前に断る（公開しているものを、作り直しのつもりで閉じてしまわないように）
		if _, err := store.Get(ctx, gateway.KindDomains, s.Name); err == nil {
			return nil, storeErr(gateway.ErrResourceConflict)
		}
	}
	if !s.Public {
		if err := u.protectDomains(ctx, s.Name, host); err != nil {
			return nil, errs.New(errs.ErrorTypeInternal, "Cloudflare Access に登録できなかったので、保存していません: "+err.Error()).WithCode("access_failed")
		}
	}
	rev, err := store.Put(ctx, gateway.KindDomains, s.Name, y, in.Revision, u.commitMessage(ctx, verbOf(in.Revision), "domain", s.Name))
	if err != nil {
		return nil, storeErr(err)
	}
	problems := []string{}
	if s.Public {
		if err := u.protectDomains(ctx, s.Name); err != nil {
			problems = append(problems, "Access から外せませんでした（ログインは要るままです）: "+err.Error())
		}
	}
	if p := u.ensureDNS(ctx, host); p != "" {
		problems = append(problems, p)
	}
	out := &ApplyDomainOutput{Domain: u.domainOf(gateway.ResourceFile{Name: s.Name, YAML: y, Revision: rev}), DnsProblem: strings.Join(problems, "・")}
	if in.Revision != "" {
		out.CacheProblem = u.purgeHosts(ctx, []string{host})
	}
	return out, nil
}

func (u *ConsoleUsecaseImpl) DeleteDomain(ctx context.Context, in DeleteDomainInput) (*DeleteDomainOutput, error) {
	store, err := u.store()
	if err != nil {
		return nil, err
	}
	if !service.ValidName(in.Name) {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	if err := store.Delete(ctx, gateway.KindDomains, in.Name, in.Revision, u.commitMessage(ctx, "delete", "domain", in.Name)); err != nil {
		return nil, storeErr(err)
	}
	host, out := in.Name+"."+u.d.APITarget.AliasZone, &DeleteDomainOutput{}
	// DNS を消せたときだけ Access から外す（DNS が残っているのに、ログインだけ外さない）
	if out.DnsProblem = u.removeDNS(ctx, host); out.DnsProblem == "" {
		if err := u.protectDomains(ctx, in.Name); err != nil {
			out.DnsProblem = "Access から外せませんでした（ログインは要るままです）: " + err.Error()
		}
	}
	out.CacheProblem = u.purgeHosts(ctx, []string{host})
	return out, nil
}
