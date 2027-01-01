package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Web アプリ（AWS の Amplify Hosting にあたるもの）: GitHub のリポジトリのブランチを、push のたびにビルドして配る。
//   - 定義は WebApp（CRD）。ほかのリソースと同じく、アプリ用のリポジトリの <環境>/webapps/<名前>.yaml が正
//   - 1 回分のビルドは WebAppBuild（CRD）。コントローラー（cloud-ctl の webapp.Operator）が作り、Job で動かす
//   - できたファイルは、アプリごとのバケット webapp-<名前> の sites/<ビルド>/ に置く。
//     どのビルドを配るかは HTTPRoute が X-Cloud-Bucket: webapp-<名前>/sites/<ビルド> で決めるので、切り替えもロールバックも一度に終わる
const (
	KindWebApp         = "webapp"
	WebAppGroup        = "cloud.taramanji.com"
	WebAppVersion      = "v1alpha1"
	WebAppAPIVersion   = WebAppGroup + "/" + WebAppVersion
	LabelWebApp        = "cloud.taramanji.com/webapp"
	LabelWebAppBranch  = "cloud.taramanji.com/webapp-branch"
	LabelWebAppBuild   = "cloud.taramanji.com/webapp-build"
	WebAppBucketPrefix = "webapp-"
	// HostWeb は公開（ログインなし）のブランチのホスト名の印。Access は *-cdn-cloud と *-apigw-cloud だけを守る。
	// 公開しないブランチは HostCDN（もう Access が守っている印）を使うので、Access の設定を足し忘れて公開されることがない
	HostWeb = "web"
	// PublicOriginPrefix は X-Cloud-Api の値の頭。ログインのない入口から API に渡すことを cloud-gw に伝える
	// （CDN のログイン済みの署名を付けない。付けると、だれでも API キーなしで呼べてしまう）
	PublicOriginPrefix = "public:"

	maxWebAppName       = 28
	maxBranchSlug       = 18
	MaxWebAppBranches   = 10
	MaxWebAppAPIs       = MaxRoutes - 1
	DefaultNodeVersion  = "24"
	maxWebAppCommandLen = 1000
)

// NodeVersions はビルドに使える Node.js の版
var NodeVersions = []string{"24", "22"}

var (
	repositoryRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)
	branchRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	relPathRe    = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._/-]{0,199}$`)
	buildNameRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	commitRe     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// WebAppEnv はビルドのときの環境変数
type WebAppEnv struct {
	Name  string `yaml:"name" json:"name"`
	Value string `yaml:"value" json:"value"`
}

// WebAppSecret はビルドのときの環境変数 Name に、シークレット Secret の値を入れる
type WebAppSecret struct {
	Name   string `yaml:"name" json:"name"`
	Secret string `yaml:"secret" json:"secret"`
}

// WebAppAPI は同じホスト名のパスを、API Gateway の API に渡す
type WebAppAPI struct {
	Path string `yaml:"path" json:"path"`
	API  string `yaml:"api" json:"api"`
}

// WebAppBranch は配るブランチ
type WebAppBranch struct {
	Name string `yaml:"name" json:"name"`
	// Public ならログインなしでだれでも見られる。既定は自分だけ（Cloudflare Access）
	Public bool `yaml:"public" json:"public"`
	// AutoBuild なら push のたびにビルドする
	AutoBuild bool `yaml:"autoBuild" json:"autoBuild"`
	// Rebuild は値が変わると、同じコミットでももう一度ビルドする（押した時刻）
	Rebuild string `yaml:"rebuild,omitempty" json:"rebuild,omitempty"`
	// Pin があれば、そのビルドを配り続ける（ロールバック）。新しいビルドは作るが、切り替えない
	Pin string `yaml:"pin,omitempty" json:"pin,omitempty"`
}

// WebAppSpec は WebApp の spec（git の YAML と Kubernetes のオブジェクトで同じ形）
type WebAppSpec struct {
	Repository string `yaml:"repository" json:"repository"`
	// TokenSecret は非公開のリポジトリを読むトークンのシークレットの名前
	TokenSecret    string         `yaml:"tokenSecret,omitempty" json:"tokenSecret,omitempty"`
	AppRoot        string         `yaml:"appRoot,omitempty" json:"appRoot,omitempty"`
	NodeVersion    string         `yaml:"nodeVersion" json:"nodeVersion"`
	InstallCommand string         `yaml:"installCommand,omitempty" json:"installCommand,omitempty"`
	BuildCommand   string         `yaml:"buildCommand,omitempty" json:"buildCommand,omitempty"`
	OutputDir      string         `yaml:"outputDir,omitempty" json:"outputDir,omitempty"`
	SPA            bool           `yaml:"spa" json:"spa"`
	Env            []WebAppEnv    `yaml:"env,omitempty" json:"env,omitempty"`
	Secrets        []WebAppSecret `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	APIs           []WebAppAPI    `yaml:"apis,omitempty" json:"apis,omitempty"`
	// SSR なら、ビルドしたものを Node.js のサーバーとして動かす（リクエストが来ないあいだは 0 台）。下の 4 つは SSR のときだけ使う
	SSR bool `yaml:"ssr,omitempty" json:"ssr,omitempty"`
	// StartCommand は起動のコマンド。空なら、ビルドしたものから決める（webapp/server.go）
	StartCommand string `yaml:"startCommand,omitempty" json:"startCommand,omitempty"`
	// InstanceType は大きさ（関数と同じ型。メモリ 256 MiB 以上）
	InstanceType string `yaml:"instanceType,omitempty" json:"instanceType,omitempty"`
	// Databases・Buckets・Queues の接続先は、関数と同じ名前の環境変数（DB_<名前>_URL など）で、動いているサーバーにだけ入る（ビルドには入らない）
	Databases []string       `yaml:"databases,omitempty" json:"databases,omitempty"`
	Buckets   []string       `yaml:"buckets,omitempty" json:"buckets,omitempty"`
	Queues    []string       `yaml:"queues,omitempty" json:"queues,omitempty"`
	Branches  []WebAppBranch `yaml:"branches" json:"branches"`
}

// WebAppBranchStatus はブランチの今（コントローラーが書く）
type WebAppBranchStatus struct {
	Name string `json:"name"`
	Host string `json:"host"`
	// Head はブランチの先頭のコミット、Latest は今の設定で出すべきビルド、Active は配っているビルド
	Head   string `json:"head,omitempty"`
	Latest string `json:"latest,omitempty"`
	Active string `json:"active,omitempty"`
}

type WebAppStatus struct {
	// Message は今こまっていること（リポジトリを読めないなど）。空なら問題なし
	Message  string               `json:"message,omitempty"`
	Branches []WebAppBranchStatus `json:"branches,omitempty"`
}

// WebAppObject はクラスターの WebApp
type WebAppObject struct {
	Name      string
	UID       string
	Spec      WebAppSpec
	Status    WebAppStatus
	Finalizer bool
	Deleting  bool
}

// WebAppBuildSpec は作ったあと変わらない（CRD の CEL が変更を断る）
type WebAppBuildSpec struct {
	WebApp  string `json:"webApp"`
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	Rebuild string `json:"rebuild,omitempty"`
	// SSR・NodeVersion は、作ったときの設定（戻したビルドを、そのときと同じ動かし方で配る）
	SSR         bool   `json:"ssr,omitempty"`
	NodeVersion string `json:"nodeVersion,omitempty"`
}

// ビルドの段階
const (
	BuildQueued     = "Queued"
	BuildRunning    = "Running"
	BuildSucceeded  = "Succeeded"
	BuildFailed     = "Failed"
	BuildSuperseded = "Superseded"
)

type WebAppBuildStatus struct {
	Phase      string     `json:"phase,omitempty"`
	Message    string     `json:"message,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// WebAppBuildObject はクラスターの WebAppBuild
type WebAppBuildObject struct {
	Name      string
	CreatedAt time.Time
	Spec      WebAppBuildSpec
	Status    WebAppBuildStatus
}

// Done はもう動かないか
func (b WebAppBuildObject) Done() bool {
	return b.Status.Phase == BuildSucceeded || b.Status.Phase == BuildFailed || b.Status.Phase == BuildSuperseded
}

// WebAppReader はコンソールが、ビルドの様子とログを読む口（読むだけ）
type WebAppReader interface {
	WebApps(ctx context.Context) ([]WebAppObject, error)
	WebAppBuilds(ctx context.Context) ([]WebAppBuildObject, error)
	// BuildLogs は Job の Pod のログ（まだ Pod がなければ空）
	BuildLogs(ctx context.Context, build string) (string, error)
	// ServerLogs は SSR のサーバーの今のログ（0 台なら空）
	ServerLogs(ctx context.Context, build string) (string, error)
}

// ValidWebAppName はホスト名（<ブランチ>--<名前>-web-cloud）が DNS のラベル（63 文字）に収まる名前か
func ValidWebAppName(name string) bool {
	return ValidName(name) && len(name) <= maxWebAppName && !strings.Contains(name, "--")
}

// ValidBuildName はビルドの名前の形か
func ValidBuildName(name string) bool { return buildNameRe.MatchString(name) }

// ValidCommit は git のコミットの SHA か
func ValidCommit(sha string) bool { return commitRe.MatchString(sha) }

// BranchSlug はブランチの名前を、ホスト名とオブジェクトの名前に使える形にする（feat/New_UI → feat-new-ui）
func BranchSlug(branch string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(branch) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if s := b.String(); s != "" && !strings.HasSuffix(s, "-") {
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) > maxBranchSlug {
		s = s[:maxBranchSlug]
	}
	return strings.Trim(s, "-")
}

// WebAppHost はブランチの、人に見せるホスト名（Amplify と同じく、ブランチが先）。公開なら公開用、そうでなければログインの要るもの
func WebAppHost(app string, b WebAppBranch, t APITarget) string {
	kind := HostCDN
	if b.Public {
		kind = HostWeb
	}
	return t.Host(kind, BranchSlug(b.Name)+"--"+app)
}

// WebAppHosts はブランチのホスト名の全部。ログインの要るもの（-cdn-cloud）はいつもあり、公開すると公開用（-web-cloud）が増える。
// 切り替えても前の URL が変わらず、サブドメインの割り当て（domain.go）の先も変わらない
func WebAppHosts(app string, b WebAppBranch, t APITarget) []string {
	private := b
	private.Public = false
	hosts := []string{WebAppHost(app, private, t)}
	if b.Public {
		hosts = append(hosts, WebAppHost(app, b, t))
	}
	return hosts
}

// Hosts はこのアプリの全ブランチのホスト名
func (s WebAppSpec) Hosts(app string, t APITarget) []string {
	out := make([]string, 0, len(s.Branches))
	for _, b := range s.Branches {
		out = append(out, WebAppHosts(app, b, t)...)
	}
	return out
}

func WebAppBucket(app string) string       { return WebAppBucketPrefix + app }
func WebAppSitePrefix(build string) string { return "sites/" + build }
func WebAppLogKey(build string) string     { return "logs/" + build + ".log" }

// WebAppServerKey は SSR のビルドの、サーバーの一式（動かす Pod が起動のときに取る）
func WebAppServerKey(build string) string { return "servers/" + build + ".tar.gz" }

// ServerPrefix は X-Cloud-Function の値の頭。関数ではなく、Web アプリの SSR のサーバー（ビルドの名前）を指す。
// : は関数の名前に使えないので、ぶつからない
const ServerPrefix = "webapp:"

// SplitServer は X-Cloud-Function の値が Web アプリのサーバーなら、そのビルドの名前を返す
func SplitServer(v string) (build string, ok bool) {
	build, ok = strings.CutPrefix(v, ServerPrefix)
	return build, ok && ValidBuildName(build)
}

// WebAppServerPort はサーバーが待ち受けるポート（PORT で渡す）
const WebAppServerPort = 3000

// DefaultServerType は SSR の既定の大きさ。Node.js のサーバーが無理なく動く大きさにする
const DefaultServerType = "t1.large"

// minServerMemory より小さい型では、フレームワークの起動でメモリが足りなくなる
const minServerMemory = 256 * mib

// ServerTypes は SSR に選べる型の名前
func ServerTypes() []string {
	out := []string{}
	for _, t := range InstanceTypes {
		if t.MemoryBytes >= minServerMemory {
			out = append(out, t.Name)
		}
	}
	return out
}

// WebAppRouteName は HTTPRoute の名前（. で区切るので、API・CDN の HTTPRoute とぶつからない）
func WebAppRouteName(app, branch string) string { return "webapp." + app + "." + BranchSlug(branch) }

// WebAppBuildName はビルドの名前。同じブランチ・コミット・Rebuild なら同じ名前になるので、二重には作られない
// SSR を切り替えたときも、作り直しになる
func WebAppBuildName(app, branch, commit, rebuild string, ssr bool) string {
	key := branch + "\n" + commit + "\n" + rebuild
	if ssr {
		key += "\nssr"
	}
	sum := sha256.Sum256([]byte(key))
	return app + "-" + BranchSlug(branch) + "-" + hex.EncodeToString(sum[:])[:8]
}

// Normalize は前後の空白を落とし、既定の値を入れる
func (s WebAppSpec) Normalize() WebAppSpec {
	s.Repository = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s.Repository), "https://github.com/"), ".git")
	s.Repository = strings.TrimRight(s.Repository, "/")
	s.TokenSecret = strings.TrimSpace(s.TokenSecret)
	s.AppRoot, s.OutputDir = relPath(s.AppRoot), relPath(s.OutputDir)
	s.InstallCommand, s.BuildCommand = strings.TrimSpace(s.InstallCommand), strings.TrimSpace(s.BuildCommand)
	if s.NodeVersion == "" {
		s.NodeVersion = DefaultNodeVersion
	}
	s.StartCommand = strings.TrimSpace(s.StartCommand)
	s.Databases, s.Buckets, s.Queues = connections(s.Databases), connections(s.Buckets), connections(s.Queues)
	if s.SSR && s.InstanceType == "" {
		s.InstanceType = DefaultServerType
	}
	if !s.SSR {
		// 静的なサイトでは使わないので残さない
		s.StartCommand, s.InstanceType, s.Databases, s.Buckets, s.Queues = "", "", nil, nil, nil
	}
	if len(s.Databases) == 0 {
		s.Databases = nil
	}
	if len(s.Buckets) == 0 {
		s.Buckets = nil
	}
	if len(s.Queues) == 0 {
		s.Queues = nil
	}
	apis := slices.Clone(s.APIs)
	for i, a := range apis {
		p := strings.TrimSpace(a.Path)
		if len(p) > 1 {
			p = strings.TrimRight(p, "/")
		}
		apis[i] = WebAppAPI{Path: p, API: strings.TrimSpace(a.API)}
	}
	sort.SliceStable(apis, func(i, j int) bool {
		if len(apis[i].Path) != len(apis[j].Path) {
			return len(apis[i].Path) > len(apis[j].Path)
		}
		return apis[i].Path < apis[j].Path
	})
	s.APIs = apis
	return s
}

func relPath(p string) string {
	p = strings.TrimRight(strings.TrimPrefix(strings.TrimSpace(p), "./"), "/")
	if p == "." {
		return ""
	}
	return p
}

func validRelPath(p string) bool {
	return p == "" || (relPathRe.MatchString(p) && !slices.Contains(strings.Split(p, "/"), "..") && !strings.Contains(p, "//"))
}

// ビルドと SSR のサーバーで使う環境変数（利用者には決めさせない）
func reservedBuildEnv(name string) bool {
	return name == "HOME" || name == "PATH" || name == "PORT" || name == "HOST" || name == "HOSTNAME" || strings.HasPrefix(name, "CLOUD_")
}

// Validate は Normalize 済みの定義を確かめる
func (s WebAppSpec) Validate(name string) error {
	if !ValidWebAppName(name) {
		return fieldErr("name", "名前は英小文字で始め、英小文字・数字・ハイフンで %d 文字まで（-- は使えません）にしてください", maxWebAppName)
	}
	if !repositoryRe.MatchString(s.Repository) {
		return fieldErr("repository", "リポジトリは GitHub の owner/name で指定してください")
	}
	if s.TokenSecret != "" && !ValidName(s.TokenSecret) {
		return fieldErr("token_secret", "シークレット %q の名前が正しくありません", s.TokenSecret)
	}
	if !slices.Contains(NodeVersions, s.NodeVersion) {
		return fieldErr("node_version", "Node.js は %s から選んでください", strings.Join(NodeVersions, "・"))
	}
	if !validRelPath(s.AppRoot) {
		return fieldErr("app_root", "アプリの場所は、リポジトリの中の相対パスにしてください")
	}
	if !validRelPath(s.OutputDir) {
		return fieldErr("output_dir", "出力先は、アプリの場所からの相対パスにしてください")
	}
	if len(s.InstallCommand) > maxWebAppCommandLen {
		return fieldErr("install_command", "コマンドは %d 文字までです", maxWebAppCommandLen)
	}
	if len(s.BuildCommand) > maxWebAppCommandLen {
		return fieldErr("build_command", "コマンドは %d 文字までです", maxWebAppCommandLen)
	}
	seen := map[string]bool{}
	for _, e := range s.Env {
		if !envNameRe.MatchString(e.Name) || seen[e.Name] || reservedBuildEnv(e.Name) {
			return fieldErr("env", "環境変数の名前 %q が正しくないか、重複しているか、予約されています", e.Name)
		}
		seen[e.Name] = true
	}
	if len(s.Secrets) > MaxFunctionSecrets {
		return fieldErr("secrets", "シークレットは %d 個までです", MaxFunctionSecrets)
	}
	for _, r := range s.Secrets {
		if !envNameRe.MatchString(r.Name) || seen[r.Name] || reservedBuildEnv(r.Name) {
			return fieldErr("secrets", "環境変数の名前 %q が正しくないか、重複しているか、予約されています", r.Name)
		}
		seen[r.Name] = true
		if !ValidName(r.Secret) {
			return fieldErr("secrets", "シークレット %q の名前が正しくありません", r.Secret)
		}
	}
	if len(s.StartCommand) > maxWebAppCommandLen {
		return fieldErr("start_command", "コマンドは %d 文字までです", maxWebAppCommandLen)
	}
	if s.SSR && !slices.Contains(ServerTypes(), s.InstanceType) {
		return fieldErr("instance_type", "大きさは %s から選んでください", strings.Join(ServerTypes(), "・"))
	}
	for field, names := range map[string][]string{"databases": s.Databases, "buckets": s.Buckets, "queues": s.Queues} {
		if len(names) > MaxFunctionSecrets {
			return fieldErr(field, "%d 個までです", MaxFunctionSecrets)
		}
		for _, n := range names {
			if !ValidName(n) {
				return fieldErr(field, "%q の名前が正しくありません", n)
			}
		}
	}
	if len(s.APIs) > MaxWebAppAPIs {
		return fieldErr("apis", "API に渡すパスは %d 個までです", MaxWebAppAPIs)
	}
	paths := map[string]bool{}
	for _, a := range s.APIs {
		if a.Path == "/" || !pathRe.MatchString(a.Path) || strings.Contains(a.Path, "//") || strings.Contains(a.Path, "..") || paths[a.Path] {
			return fieldErr("apis", "パス %q は / で始まる英数字（/ そのものは使えません）で、重複しないようにしてください", a.Path)
		}
		paths[a.Path] = true
		if !ValidName(a.API) {
			return fieldErr("apis", "パス %q の渡し先の API を選んでください", a.Path)
		}
	}
	if len(s.Branches) == 0 || len(s.Branches) > MaxWebAppBranches {
		return fieldErr("branches", "ブランチは 1〜%d 個です", MaxWebAppBranches)
	}
	slugs := map[string]string{}
	for _, b := range s.Branches {
		slug := BranchSlug(b.Name)
		if !branchRe.MatchString(b.Name) || strings.Contains(b.Name, "..") || slug == "" {
			return fieldErr("branches", "ブランチの名前 %q が正しくありません", b.Name)
		}
		if other, ok := slugs[slug]; ok {
			return fieldErr("branches", "ブランチ %s と %s は、ホスト名にすると同じ %s になります", other, b.Name, slug)
		}
		slugs[slug] = b.Name
		if b.Pin != "" && (!ValidBuildName(b.Pin) || !strings.HasPrefix(b.Pin, name+"-"+slug+"-")) {
			return fieldErr("branches", "ブランチ %s に固定するビルド %q は、このブランチのものではありません", b.Name, b.Pin)
		}
		if len(b.Rebuild) > 64 {
			return fieldErr("branches", "rebuild は 64 文字までです")
		}
	}
	return nil
}

// SecretNames は使っているシークレット（ビルドの環境変数とリポジトリのトークン。重複なし）
func (s WebAppSpec) SecretNames() []string {
	names := []string{}
	if s.TokenSecret != "" {
		names = append(names, s.TokenSecret)
	}
	for _, r := range s.Secrets {
		names = append(names, r.Secret)
	}
	return connections(names)
}

// APINames は使っている API（重複なし）
func (s WebAppSpec) APINames() []string {
	names := []string{}
	for _, a := range s.APIs {
		names = append(names, a.API)
	}
	return connections(names)
}

// DatabaseNames・BucketNames は、つないでいるもの（消してよいかを確かめるのに使う）
func (s WebAppSpec) DatabaseNames() []string { return s.Databases }
func (s WebAppSpec) BucketNames() []string   { return s.Buckets }
func (s WebAppSpec) QueueNames() []string    { return s.Queues }

// Branch は名前で引く
func (s WebAppSpec) Branch(name string) (int, bool) {
	i := slices.IndexFunc(s.Branches, func(b WebAppBranch) bool { return b.Name == name })
	return i, i >= 0
}

type k8sWebApp struct {
	typeMeta `yaml:",inline"`
	Metadata objectMeta `yaml:"metadata"`
	Spec     WebAppSpec `yaml:"spec"`
}

// RenderWebAppYAML は定義を Kubernetes の YAML（WebApp 1 つ）にする
func RenderWebAppYAML(name string, s WebAppSpec) (string, error) {
	var w k8sWebApp
	w.APIVersion, w.Kind = WebAppAPIVersion, "WebApp"
	w.Metadata = objectMeta{Name: name, Labels: map[string]string{LabelKind: KindWebApp, LabelWebApp: name}}
	w.Spec = s
	return encodeDocs(w)
}

// ParseWebAppYAML は WebApp 1 つの YAML を確かめて読む。知らない項目があれば断る（フォームで保存したときに黙って消えないように）
func ParseWebAppYAML(name, src string) (WebAppSpec, error) {
	var zero WebAppSpec
	if len(src) > MaxYAMLBytes {
		return zero, fieldErr("yaml", "YAML が大きすぎます（%d KB まで）", MaxYAMLBytes>>10)
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	var w k8sWebApp
	if err := dec.Decode(&w); err != nil {
		return zero, fieldErr("yaml", "WebApp として読めません: %v", err)
	}
	if err := dec.Decode(&k8sWebApp{}); !errors.Is(err, io.EOF) {
		return zero, fieldErr("yaml", "WebApp を 1 つだけ書いてください")
	}
	if w.APIVersion != WebAppAPIVersion || w.Kind != "WebApp" || w.Metadata.Name != name || w.Metadata.Namespace != "" {
		return zero, fieldErr("yaml", "%s の WebApp %q（namespace なし）にしてください", WebAppAPIVersion, name)
	}
	spec := w.Spec.Normalize()
	if err := spec.Validate(name); err != nil {
		return zero, fieldErr("yaml", "%v", err)
	}
	return spec, nil
}

// WebAppRoute はブランチの HTTPRoute。build のファイルを配るか（ssr なら build のサーバーに渡し）、APIs のパスは API Gateway に渡す
func WebAppRoute(app string, s WebAppSpec, b WebAppBranch, build string, ssr bool, t APITarget) (map[string]any, error) {
	var r k8sHTTPRoute
	r.APIVersion, r.Kind = "gateway.networking.k8s.io/v1", "HTTPRoute"
	r.Metadata = objectMeta{Name: WebAppRouteName(app, b.Name),
		Labels: map[string]string{LabelKind: KindWebApp, LabelWebApp: app, LabelWebAppBranch: BranchSlug(b.Name)}}
	r.Spec.ParentRefs = append(r.Spec.ParentRefs, struct {
		Name        string `yaml:"name"`
		Namespace   string `yaml:"namespace"`
		SectionName string `yaml:"sectionName"`
	}{Name: gatewayName, Namespace: gatewayNamespace, SectionName: gatewayListener})
	r.Spec.Hostnames = WebAppHosts(app, b, t)
	add := func(path string, set ...headerValue) {
		var rule routeRule
		var m routeMatch
		m.Path.Type, m.Path.Value = "PathPrefix", path
		rule.Matches = []routeMatch{m}
		f := routeFilter{Type: "RequestHeaderModifier"}
		f.RequestHeaderModifier.Set = set
		f.RequestHeaderModifier.Remove = removeOthers(set)
		rule.Filters = []routeFilter{f}
		rule.BackendRefs = []backendRef{{Name: InvokerService, Namespace: t.InvokerNamespace, Port: InvokerPort}}
		r.Spec.Rules = append(r.Spec.Rules, rule)
	}
	for _, a := range s.APIs {
		origin := a.API
		if b.Public {
			origin = PublicOriginPrefix + origin
		}
		add(a.Path, headerValue{Name: HeaderAPIOrigin, Value: origin}, headerValue{Name: HeaderCacheTTL, Value: "0"})
	}
	if ssr {
		add("/", headerValue{Name: HeaderFunction, Value: ServerPrefix + build})
	} else {
		add("/", headerValue{Name: HeaderBucket, Value: WebAppBucket(app) + "/" + WebAppSitePrefix(build)},
			headerValue{Name: HeaderSPA, Value: strconv.FormatBool(s.SPA)})
	}
	src, err := encodeDocs(r)
	if err != nil {
		return nil, err
	}
	docs, err := splitDocs(src)
	if err != nil {
		return nil, err
	}
	return docs[0], nil
}

// SplitSite は X-Cloud-Bucket の値を、バケットと（Web アプリなら）ビルドの置き場に分ける
func SplitSite(v string) (bucket, prefix string) {
	bucket, prefix, _ = strings.Cut(v, "/")
	return bucket, prefix
}
