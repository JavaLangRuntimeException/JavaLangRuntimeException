package service

import (
	"net/url"
	"regexp"
	"strings"
)

// UserPoolSpec はユーザープール（AWS の Cognito にあたる）。アプリの利用者を登録させ、ログインさせて、JWT を出す。
// 利用者そのもの（メールアドレス・パスワードのハッシュ）は git に置かない（cloud-core のデータベースだけ）
type UserPoolSpec struct {
	// SelfSignUp なら誰でも登録できる。しないなら、コンソールで作った利用者だけ
	SelfSignUp        bool             `yaml:"selfSignUp" json:"selfSignUp"`
	PasswordMinLength int32            `yaml:"passwordMinLength" json:"passwordMinLength"`
	AccessMinutes     int32            `yaml:"accessMinutes" json:"accessMinutes"`
	RefreshDays       int32            `yaml:"refreshDays" json:"refreshDays"`
	Groups            []string         `yaml:"groups,omitempty" json:"groups,omitempty"`
	Clients           []UserPoolClient `yaml:"clients,omitempty" json:"clients,omitempty"`
}

// UserPoolClient はログインを使うアプリ。秘密は持たせず、PKCE を必ず求める（ブラウザのアプリでも、サーバーでも同じ）
type UserPoolClient struct {
	ID           string   `yaml:"id" json:"id"`
	CallbackURLs []string `yaml:"callbackUrls" json:"callbackUrls"`
	LogoutURLs   []string `yaml:"logoutUrls,omitempty" json:"logoutUrls,omitempty"`
}

const (
	// UserPoolHostLabel はログインの画面と JWKS を出すホスト名（auth-cloud.taramanji.com/<プール>/）
	UserPoolHostLabel = "auth"
	MaxPoolClients    = 10
)

var groupRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// UserPoolIssuer は JWT の iss
func UserPoolIssuer(hostSuffix, pool string) string {
	return "https://" + UserPoolHostLabel + hostSuffix + "/" + pool
}

func (s UserPoolSpec) Normalize() UserPoolSpec {
	if s.PasswordMinLength == 0 {
		s.PasswordMinLength = 10
	}
	if s.AccessMinutes == 0 {
		s.AccessMinutes = 60
	}
	if s.RefreshDays == 0 {
		s.RefreshDays = 30
	}
	trim := func(in []string) []string {
		var out []string
		for _, v := range in {
			if v = strings.TrimSpace(v); v != "" && !containsString(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	s.Groups = trim(s.Groups)
	var clients []UserPoolClient
	for _, c := range s.Clients {
		clients = append(clients, UserPoolClient{ID: strings.TrimSpace(c.ID), CallbackURLs: trim(c.CallbackURLs), LogoutURLs: trim(c.LogoutURLs)})
	}
	s.Clients = clients
	return s
}

// validRedirect は https か、手元の開発用の http://localhost。# は付けられない
func validRedirect(v string) bool {
	u, err := url.Parse(v)
	if err != nil || len(v) > 500 || u.Host == "" || u.User != nil || strings.Contains(v, "#") || strings.ContainsAny(v, "\r\n\\ ") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))
}

func (s UserPoolSpec) Validate(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if s.PasswordMinLength < 8 || s.PasswordMinLength > 64 {
		return fieldErr("passwordMinLength", "パスワードの長さは 8〜64 文字から決めてください")
	}
	if s.AccessMinutes < 5 || s.AccessMinutes > 1440 || s.RefreshDays < 1 || s.RefreshDays > 365 {
		return fieldErr("accessMinutes", "トークンの長さは 5 分〜1 日、ログインが続く長さは 1〜365 日です")
	}
	if len(s.Groups) > 20 {
		return fieldErr("groups", "グループは 20 個までです")
	}
	for _, g := range s.Groups {
		if !groupRe.MatchString(g) {
			return fieldErr("groups", "グループの名前 %q は、英数字と _ - で 64 文字までにしてください", g)
		}
	}
	if len(s.Clients) > MaxPoolClients {
		return fieldErr("clients", "アプリは %d 個までです", MaxPoolClients)
	}
	seen := map[string]bool{}
	for _, c := range s.Clients {
		if !ValidName(c.ID) || seen[c.ID] {
			return fieldErr("clients", "アプリの名前 %q は英小文字・数字・ハイフンにし、重ならないようにしてください", c.ID)
		}
		seen[c.ID] = true
		if len(c.CallbackURLs) == 0 || len(c.CallbackURLs) > 10 || len(c.LogoutURLs) > 10 {
			return fieldErr("clients", "アプリ %q の戻り先の URL を 1〜10 個書いてください", c.ID)
		}
		for _, u := range append(append([]string{}, c.CallbackURLs...), c.LogoutURLs...) {
			if !validRedirect(u) {
				return fieldErr("clients", "戻り先 %q は https:// で始まる URL にしてください（手元の開発だけ http://localhost）", u)
			}
		}
	}
	return nil
}

func (s UserPoolSpec) Client(id string) (UserPoolClient, bool) {
	for _, c := range s.Clients {
		if c.ID == id {
			return c, true
		}
	}
	return UserPoolClient{}, false
}
