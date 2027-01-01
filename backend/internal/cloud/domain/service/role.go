package service

import (
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ロール（AWS の IAM ロールにあたるもの）。「何を・どれに」してよいかを書き、関数に付ける。
//   - 定義は IAMRole（CRD）。<環境>/roles/<名前>.yaml が正
//   - 関数は、自分の Pod の ServiceAccount のトークンを cloud-core の STS で短命な認証情報に替える（EKS の IRSA と同じ流れ）。
//     パスワードや鍵は、関数にも git にも置かない
//   - 判定は AWS と同じ: 書いていなければ断る。Deny は Allow より強い
const (
	KindRole  = "role"
	LabelRole = "cloud.taramanji.com/role"

	EffectAllow = "Allow"
	EffectDeny  = "Deny"

	MaxRoleStatements = 20
	// STSAudience は、関数の ServiceAccount のトークンの宛先（Kubernetes の API にも、ほかのものにも使えない）
	STSAudience = "sts.cloud.taramanji.com"
	// RoleSecretName は、関数の namespace に置く接続先（AWS_ENDPOINT_URL・AWS_REGION。秘密は入っていない）
	RoleSecretName = "iam-role"
	RoleRegion     = "ap-northeast-1"
	// 関数に入る環境変数。AWS の SDK が、この名前を見て自分で認証情報を取りに行く
	EnvRoleARN       = "AWS_ROLE_ARN"
	EnvRoleTokenFile = "AWS_WEB_IDENTITY_TOKEN_FILE"

	roleTokenDir  = "/var/run/secrets/cloud.taramanji.com/role"
	roleTokenName = "token"
	// RoleARNPrefix の後ろがロールの名前。アカウントは 1 つしかないので番号は 0
	RoleARNPrefix = "arn:aws:iam::000000000000:role/"
)

// 許可を書けるリソースの種類（「種類/名前」の種類）
const (
	ResourceTable    = "table"
	ResourceBucket   = "bucket"
	ResourceQueue    = "queue"
	ResourceDatabase = "database"
	ResourceLogGroup = "log-group"
	ResourceStream   = "stream"
)

var (
	// roleServices はサービス → そのサービスの操作が対象にするリソースの種類。
	// cloud-core が受けられるものだけを書く（書けるのに使えない許可を作らせない）
	roleServices = map[string]string{"dynamodb": ResourceTable, "s3": ResourceBucket, "sqs": ResourceQueue, "rds-db": ResourceDatabase, "logs": ResourceLogGroup, "firehose": ResourceStream}

	roleActionRe   = regexp.MustCompile(`^([a-z0-9-]+):([A-Za-z]*\*?)$`)
	roleResourceRe = regexp.MustCompile(`^([a-z-]+)/([A-Za-z0-9._/*-]{1,300})$`)
)

// RoleStatement は許可（か拒否）1 つ
type RoleStatement struct {
	Effect string `yaml:"effect" json:"effect"`
	// Actions は dynamodb:GetItem・dynamodb:* など
	Actions []string `yaml:"actions" json:"actions"`
	// Resources は table/orders・bucket/site/img/*・* など
	Resources []string `yaml:"resources" json:"resources"`
}

type RoleSpec struct {
	Description string          `yaml:"description,omitempty" json:"description,omitempty"`
	Statements  []RoleStatement `yaml:"statements" json:"statements"`
}

// RoleObject はクラスターの IAMRole
type RoleObject struct {
	Name string
	Spec RoleSpec
}

func RoleARN(name string) string { return RoleARNPrefix + name }

// RoleNameOf は ARN からロールの名前を取り出す
func RoleNameOf(arn string) (string, bool) {
	name, ok := strings.CutPrefix(arn, RoleARNPrefix)
	return name, ok && ValidName(name)
}

// globMatch は * だけを「0 文字以上の何か」として比べる（ほかの文字はそのまま）
func globMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

func (st RoleStatement) matches(action, resource string) bool {
	return slices.ContainsFunc(st.Actions, func(p string) bool { return globMatch(p, action) }) &&
		slices.ContainsFunc(st.Resources, func(p string) bool { return globMatch(p, resource) })
}

// Allows は、このロールで resource に action をしてよいか
func (s RoleSpec) Allows(action, resource string) bool {
	allowed := false
	for _, st := range s.Statements {
		if !st.matches(action, resource) {
			continue
		}
		// 知らない effect は Validate が弾く。万一入っていても、許可にはしない
		if st.Effect != EffectAllow {
			return false
		}
		allowed = true
	}
	return allowed
}

func (s RoleSpec) Normalize() RoleSpec {
	s.Description = strings.TrimSpace(s.Description)
	trim := func(in []string) []string {
		out := []string{}
		for _, v := range in {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	statements := make([]RoleStatement, 0, len(s.Statements))
	for _, st := range s.Statements {
		if st.Effect == "" {
			st.Effect = EffectAllow
		}
		st.Actions, st.Resources = trim(st.Actions), trim(st.Resources)
		statements = append(statements, st)
	}
	s.Statements = statements
	return s
}

func (s RoleSpec) Validate(name string) error {
	if !ValidName(name) {
		return fieldErr("name", "名前は英小文字で始め、英小文字・数字・ハイフンで 40 文字までにしてください")
	}
	if len([]rune(s.Description)) > 200 {
		return fieldErr("description", "説明は 200 文字までです")
	}
	if len(s.Statements) > MaxRoleStatements {
		return fieldErr("statements", "許可は %d 個までです", MaxRoleStatements)
	}
	for _, st := range s.Statements {
		if st.Effect != EffectAllow && st.Effect != EffectDeny {
			return fieldErr("statements", "effect は %s か %s です", EffectAllow, EffectDeny)
		}
		if len(st.Actions) == 0 || len(st.Actions) > 50 || len(st.Resources) == 0 || len(st.Resources) > 50 {
			return fieldErr("statements", "操作とリソースは、それぞれ 1〜50 個書いてください")
		}
		kinds := map[string]bool{}
		for _, a := range st.Actions {
			m := roleActionRe.FindStringSubmatch(a)
			if m == nil || m[2] == "" || roleServices[m[1]] == "" {
				return fieldErr("statements", "操作 %q は dynamodb:GetItem や s3:* の形で書いてください", a)
			}
			kinds[roleServices[m[1]]] = true
		}
		for _, r := range st.Resources {
			if r == "*" {
				continue
			}
			m := roleResourceRe.FindStringSubmatch(r)
			if m == nil {
				return fieldErr("statements", "リソース %q は table/orders や bucket/site/* の形で書いてください", r)
			}
			// 種類が合わない組み合わせは、永遠に当たらない。書き間違いなので、保存のときに教える
			if !kinds[m[1]] {
				return fieldErr("statements", "リソース %q に使える操作が、この許可にありません", r)
			}
		}
	}
	return nil
}

type k8sRole struct {
	typeMeta `yaml:",inline"`
	Metadata objectMeta `yaml:"metadata"`
	Spec     RoleSpec   `yaml:"spec"`
}

// RenderRoleYAML は定義を Kubernetes の YAML（IAMRole 1 つ）にする
func RenderRoleYAML(name string, s RoleSpec) (string, error) {
	var r k8sRole
	r.APIVersion, r.Kind = WebAppAPIVersion, "IAMRole"
	r.Metadata = objectMeta{Name: name, Labels: map[string]string{LabelKind: KindRole, LabelRole: name}}
	r.Spec = s
	return encodeDocs(r)
}

// ParseRoleYAML は IAMRole 1 つの YAML を確かめて読む。知らない項目があれば断る
func ParseRoleYAML(name, src string) (RoleSpec, error) {
	var zero RoleSpec
	if len(src) > MaxYAMLBytes {
		return zero, fieldErr("yaml", "YAML が大きすぎます（%d KB まで）", MaxYAMLBytes>>10)
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	var r k8sRole
	if err := dec.Decode(&r); err != nil {
		return zero, fieldErr("yaml", "IAMRole として読めません: %v", err)
	}
	if err := dec.Decode(&k8sRole{}); !errors.Is(err, io.EOF) {
		return zero, fieldErr("yaml", "IAMRole を 1 つだけ書いてください")
	}
	if r.APIVersion != WebAppAPIVersion || r.Kind != "IAMRole" || r.Metadata.Name != name || r.Metadata.Namespace != "" {
		return zero, fieldErr("yaml", "%s の IAMRole %q（namespace なし）にしてください", WebAppAPIVersion, name)
	}
	spec := r.Spec.Normalize()
	if err := spec.Validate(name); err != nil {
		return zero, fieldErr("yaml", "%v", err)
	}
	return spec, nil
}
