package service

import (
	"reflect"
	"strings"
)

// サブドメインの割り当て（AWS の Route 53 の ALIAS レコードにあたるもの）: <ラベル>.taramanji.com を、CDN・API・Web アプリ・公開バケットに向ける。
// YAML は HTTPRoute 1 つ（<環境>/domains/<ラベル>.yaml）。cloud-gw に「このホスト名として渡し直す」とだけ伝えるので、
// 向けた先の設定（元・キャッシュ・認証・配っているビルド）を変えても、こちらは変えなくてよい
const (
	KindDomain = "domain"
	// 向ける先の種類
	TargetCDN    = "cdn"
	TargetAPI    = "api"
	TargetWebApp = "webapp"
	TargetBucket = "bucket"

	annotationTargetType   = "cloud.taramanji.com/target-type"
	annotationTarget       = "cloud.taramanji.com/target"
	annotationTargetBranch = "cloud.taramanji.com/target-branch"

	// HostOriginPrefix は X-Cloud-Api-Origin の値の頭（public: があれば、そのあと）。API の名前ではなく、taramanji cloud のホスト名を指す
	HostOriginPrefix = "host:"
)

// DomainSpec はサブドメイン 1 つ
type DomainSpec struct {
	// Name はラベル（shop.taramanji.com なら shop）
	Name       string
	TargetType string
	Target     string
	// Branch は Web アプリのブランチ
	Branch string
	// Public ならログインなし。そうでなければ Cloudflare Access に登録する（自分だけ）
	Public bool
}

// DomainRouteName は HTTPRoute の名前（. で区切るので、ほかの HTTPRoute とぶつからない）
func DomainRouteName(name string) string { return "domain." + name }

func (s DomainSpec) Normalize() DomainSpec {
	s.Name, s.Target, s.Branch = strings.ToLower(strings.TrimSpace(s.Name)), strings.TrimSpace(s.Target), strings.TrimSpace(s.Branch)
	if s.TargetType != TargetWebApp {
		s.Branch = ""
	}
	return s
}

func (s DomainSpec) Validate(t APITarget) error {
	if t.AliasZone == "" {
		return fieldErr("name", "この環境ではサブドメインを使えません")
	}
	if err := validSubdomain("name", s.Name, t); err != nil {
		return err
	}
	ok := ValidName(s.Target)
	switch s.TargetType {
	case TargetCDN, TargetAPI, TargetBucket:
	case TargetWebApp:
		ok = ValidWebAppName(s.Target)
		if ok && (!branchRe.MatchString(s.Branch) || BranchSlug(s.Branch) == "") {
			return fieldErr("branch", "ブランチを選んでください")
		}
	default:
		return fieldErr("target_type", "向ける先は CDN・API・Web アプリ・公開バケットから選んでください")
	}
	if !ok {
		return fieldErr("target", "向ける先を選んでください")
	}
	return nil
}

// Host は割り当てるホスト名
func (s DomainSpec) Host(t APITarget) string { return s.Name + "." + t.AliasZone }

// TargetHost は向ける先のホスト名（ログインの要るほう。いつもあり、公開を切り替えても変わらない。バケットは公開のものだけ）
func (s DomainSpec) TargetHost(t APITarget) string {
	switch s.TargetType {
	case TargetCDN:
		return t.Host(HostCDN, s.Target)
	case TargetAPI:
		return t.Host(HostAPI, s.Target)
	case TargetWebApp:
		return WebAppHost(s.Target, WebAppBranch{Name: s.Branch}, t)
	}
	return t.Host(HostStorage, s.Target)
}

// RenderDomainYAML は割り当てを Kubernetes の YAML（HTTPRoute 1 つ）にする
func RenderDomainYAML(s DomainSpec, t APITarget) (string, error) {
	var r k8sHTTPRoute
	r.APIVersion, r.Kind = "gateway.networking.k8s.io/v1", "HTTPRoute"
	r.Metadata = objectMeta{Name: DomainRouteName(s.Name), Labels: map[string]string{LabelKind: KindDomain},
		Annotations: map[string]string{annotationTargetType: s.TargetType, annotationTarget: s.Target}}
	if s.Branch != "" {
		r.Metadata.Annotations[annotationTargetBranch] = s.Branch
	}
	r.Spec.ParentRefs = append(r.Spec.ParentRefs, struct {
		Name        string `yaml:"name"`
		Namespace   string `yaml:"namespace"`
		SectionName string `yaml:"sectionName"`
	}{Name: gatewayName, Namespace: gatewayNamespace, SectionName: gatewayListener})
	r.Spec.Hostnames = []string{s.Host(t)}
	origin := HostOriginPrefix + s.TargetHost(t)
	if s.Public {
		origin = PublicOriginPrefix + origin
	}
	var rule routeRule
	var m routeMatch
	m.Path.Type, m.Path.Value = "PathPrefix", "/"
	rule.Matches = []routeMatch{m}
	f := routeFilter{Type: "RequestHeaderModifier"}
	f.RequestHeaderModifier.Set = []headerValue{{Name: HeaderAPIOrigin, Value: origin}, {Name: HeaderCacheTTL, Value: "0"}}
	f.RequestHeaderModifier.Remove = removeOthers(f.RequestHeaderModifier.Set)
	rule.Filters = []routeFilter{f}
	rule.BackendRefs = []backendRef{{Name: InvokerService, Namespace: t.InvokerNamespace, Port: InvokerPort}}
	r.Spec.Rules = []routeRule{rule}
	return encodeDocs(r)
}

// ParseDomainYAML は割り当ての YAML を読む。形が決まっているので、作り直した YAML と同じものだけを通す
func ParseDomainYAML(name, src string, t APITarget) (DomainSpec, error) {
	docs, err := parseDocs(src)
	if err != nil {
		return DomainSpec{}, err
	}
	var r k8sHTTPRoute
	if n, err := decodeKind(src, "HTTPRoute", &r); err != nil || n != 1 {
		return DomainSpec{}, fieldErr("yaml", "HTTPRoute を 1 つだけ書いてください")
	}
	a := r.Metadata.Annotations
	s := DomainSpec{Name: name, TargetType: a[annotationTargetType], Target: a[annotationTarget], Branch: a[annotationTargetBranch]}
	if len(r.Spec.Rules) == 1 && len(r.Spec.Rules[0].Filters) == 1 {
		for _, h := range r.Spec.Rules[0].Filters[0].RequestHeaderModifier.Set {
			if h.Name == HeaderAPIOrigin {
				s.Public = strings.HasPrefix(h.Value, PublicOriginPrefix)
			}
		}
	}
	if err := s.Validate(t); err != nil {
		return DomainSpec{}, fieldErr("yaml", "%v", err)
	}
	again, err := RenderDomainYAML(s, t)
	if err != nil {
		return DomainSpec{}, err
	}
	if want, _ := splitDocs(again); !reflect.DeepEqual(docs, want) {
		return DomainSpec{}, fieldErr("yaml", "サブドメインの YAML は、コンソールが作る形（%s を %s に渡す HTTPRoute）から変えられません", s.Host(t), s.TargetHost(t))
	}
	return s, nil
}
