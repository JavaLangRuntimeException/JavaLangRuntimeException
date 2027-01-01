package userpool

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

type Config struct {
	Store *Store
	// HostSuffix は "-cloud.taramanji.com"（iss と戻り先に使う）
	HostSuffix string
	Now        func() time.Time
	Log        *slog.Logger
}

type Service struct {
	c     Config
	mu    sync.RWMutex
	pools map[string]service.UserPoolSpec
	tries map[string]*window
}

func New(c Config) *Service {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	return &Service{c: c, pools: map[string]service.UserPoolSpec{}, tries: map[string]*window{}}
}

func (s *Service) SetPools(p map[string]service.UserPoolSpec) {
	s.mu.Lock()
	s.pools = p
	s.mu.Unlock()
}

func (s *Service) Pool(name string) (service.UserPoolSpec, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.pools[name]
	return p, ok
}

// window は IP ごとの、この 10 分の試行の数（パスワードの計算は重いので、数を絞る）
type window struct {
	from time.Time
	n    int
}

const triesPerWindow = 30

func (s *Service) limited(r *http.Request) bool {
	ip := r.Header.Get("Cf-Connecting-Ip")
	now := s.c.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tries) > 10_000 {
		clear(s.tries)
	}
	w, ok := s.tries[ip]
	if !ok || now.Sub(w.from) > 10*time.Minute {
		w = &window{from: now}
		s.tries[ip] = w
	}
	w.n++
	return w.n > triesPerWindow
}

// ---- 画面 ----

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="ja"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}}</title><style>
:root{color-scheme:light dark;--bg:#f2f3f3;--card:#fff;--ink:#16191f;--sub:#545b64;--line:#aab7b8;--accent:#0073bb;--bad:#c7262c}
@media(prefers-color-scheme:dark){:root{--bg:#0f1620;--card:#18212d;--ink:#e9edf1;--sub:#a3b0bd;--line:#4b5a69;--accent:#5fb4ec;--bad:#ff8a8a}}
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:16px;background:var(--bg);color:var(--ink);font:16px/1.6 system-ui,sans-serif}
main{width:100%;max-width:380px;background:var(--card);border:1px solid var(--line);border-radius:12px;padding:28px 24px}
h1{font-size:20px;margin:0 0 4px}p{margin:0 0 16px;color:var(--sub);font-size:14px}label{display:block;font-size:14px;font-weight:600;margin:14px 0 4px}
input{width:100%;min-height:44px;padding:8px 12px;font-size:16px;border:1px solid var(--line);border-radius:8px;background:transparent;color:inherit}
input:focus,button:focus-visible,a:focus-visible{outline:2px solid var(--accent);outline-offset:1px}
button{width:100%;min-height:46px;margin-top:20px;border:0;border-radius:23px;background:#ec7211;color:#16191f;font-size:16px;font-weight:700;cursor:pointer}
.e{color:var(--bad);font-weight:600}a{color:var(--accent)}.n{margin:16px 0 0;text-align:center}
</style></head><body><main><h1>{{.Title}}</h1>{{if .Lead}}<p>{{.Lead}}</p>{{end}}{{if .Error}}<p class="e" role="alert">{{.Error}}</p>{{end}}
{{if .Action}}<form method="post" action="{{.Action}}">{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
{{if .Email}}<label for="e">メールアドレス</label><input id="e" name="email" type="email" autocomplete="username" required value="{{.EmailValue}}">{{end}}
<label for="p">{{.PasswordLabel}}</label><input id="p" name="password" type="password" autocomplete="{{.Autocomplete}}" required{{if .Min}} minlength="{{.Min}}"{{end}}>
{{if .New}}<label for="n">新しいパスワード（{{.Min}} 文字以上）</label><input id="n" name="new_password" type="password" autocomplete="new-password" required minlength="{{.Min}}">{{end}}
<button>{{.Button}}</button></form>{{end}}
{{if .Other}}<p class="n"><a href="{{.Other}}">{{.OtherLabel}}</a></p>{{end}}</main></body></html>`))

type view struct {
	Title, Lead, Error, Action, EmailValue, PasswordLabel, Autocomplete, Button, Other, OtherLabel string
	Hidden                                                                                         map[string]string
	Email, New                                                                                     bool
	Min                                                                                            int32
}

func (s *Service) render(w http.ResponseWriter, status int, v view) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	// form-action は書かない: ログインのあとの戻り先（アプリ）への移動まで止めるブラウザがある
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	if err := page.Execute(w, v); err != nil {
		s.c.Log.Warn("page failed", "error", err)
	}
}

// ---- 認可（ログイン） ----

// authRequest はアプリから来たログインの依頼
type authRequest struct {
	client, redirect, state, nonce, scope, challenge, prompt string
}

var authFields = []string{"response_type", "client_id", "redirect_uri", "state", "nonce", "scope", "code_challenge", "code_challenge_method"}

// parseAuth は依頼を確かめる。アプリと戻り先が正しくないときは、戻さずにここで止める（知らない URL に飛ばさない）
func parseAuth(spec service.UserPoolSpec, q url.Values) (authRequest, string, string) {
	a := authRequest{client: q.Get("client_id"), redirect: q.Get("redirect_uri"), state: q.Get("state"), nonce: q.Get("nonce"), scope: q.Get("scope"), challenge: q.Get("code_challenge"), prompt: q.Get("prompt")}
	c, ok := spec.Client(a.client)
	if !ok {
		return a, "このアプリは登録されていません（client_id）", ""
	}
	// 1 文字ずつ同じものだけ（前方一致にすると、ほかのページへコードを渡せる）
	if !slices.Contains(c.CallbackURLs, a.redirect) {
		return a, "戻り先の URL が登録されていません（redirect_uri）", ""
	}
	if q.Get("response_type") != "code" {
		return a, "", "unsupported_response_type"
	}
	if q.Get("code_challenge_method") != "S256" || len(a.challenge) != 43 || len(a.state) > 1000 || len(a.nonce) > 500 {
		return a, "", "invalid_request"
	}
	if a.scope == "" {
		a.scope = "openid email"
	}
	for _, v := range strings.Fields(a.scope) {
		if v != "openid" && v != "email" && v != "profile" && v != "offline_access" {
			return a, "", "invalid_scope"
		}
	}
	return a, "", ""
}

func back(a authRequest, v url.Values) string {
	if a.state != "" {
		v.Set("state", a.state)
	}
	sep := "?"
	if strings.Contains(a.redirect, "?") {
		sep = "&"
	}
	return a.redirect + sep + v.Encode()
}

func hidden(q url.Values) map[string]string {
	out := map[string]string{}
	for _, f := range authFields {
		if v := q.Get(f); v != "" {
			out[f] = v
		}
	}
	return out
}

func cookieName(pool string) string { return "__Secure-tc-" + pool }

func (s *Service) setCookie(w http.ResponseWriter, pool, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName(pool), Value: value, Path: "/" + pool + "/", MaxAge: maxAge, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func query(q url.Values) string {
	out := url.Values{}
	for k, v := range hidden(q) {
		out.Set(k, v)
	}
	return out.Encode()
}

func (s *Service) form(pool, kind string, spec service.UserPoolSpec, q url.Values, email, message string) view {
	v := view{Hidden: hidden(q), Error: message, EmailValue: email, Email: true, Lead: pool + " のアカウント"}
	switch kind {
	case "signup":
		v.Title, v.Action, v.Button, v.PasswordLabel, v.Autocomplete, v.Min = "アカウントを作る", "signup", "作ってログインする", "パスワード（"+strconv.Itoa(int(spec.PasswordMinLength))+" 文字以上）", "new-password", spec.PasswordMinLength
		v.Other, v.OtherLabel = "oauth2/authorize?"+query(q), "アカウントを持っている"
	case "change":
		v.Title, v.Action, v.Button, v.PasswordLabel, v.Autocomplete, v.Min, v.New = "パスワードを決める", "change-password", "決めてログインする", "今の（仮の）パスワード", "current-password", spec.PasswordMinLength, true
	default:
		v.Title, v.Action, v.Button, v.PasswordLabel, v.Autocomplete = "ログイン", "login", "ログイン", "パスワード", "current-password"
		if spec.SelfSignUp {
			v.Other, v.OtherLabel = "signup?"+query(q), "アカウントを作る"
		}
	}
	// 画面は /<プール>/… のどこからでも出るので、絶対パスにする
	v.Action = "/" + pool + "/" + v.Action
	if v.Other != "" {
		v.Other = "/" + pool + "/" + v.Other
	}
	return v
}

// finish はログインした利用者をアプリに戻す
func (s *Service) finish(w http.ResponseWriter, r *http.Request, pool string, a authRequest, user string, authTime time.Time) {
	now := s.c.Now()
	code, err := s.c.Store.put(r.Context(), s.c.Store.db, grant{kind: "code", pool: pool, user: user, client: a.client, authTime: authTime, expires: now.Add(codeTTL),
		data: tokenData{RedirectURI: a.redirect, Challenge: a.challenge, Nonce: a.nonce, Scope: a.scope}})
	if err != nil {
		s.broken(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, back(a, url.Values{"code": {code}}), http.StatusSeeOther)
}

func (s *Service) broken(w http.ResponseWriter, err error) {
	s.c.Log.Error("user pool failed", "error", err)
	s.render(w, http.StatusInternalServerError, view{Title: "うまくいきませんでした", Lead: "少し待ってから、もう一度やり直してください"})
}

func (s *Service) authorize(w http.ResponseWriter, r *http.Request, pool string, spec service.UserPoolSpec) {
	q := r.URL.Query()
	a, stop, code := parseAuth(spec, q)
	if stop != "" {
		s.render(w, http.StatusBadRequest, view{Title: "ログインを始められません", Lead: stop})
		return
	}
	if code != "" {
		http.Redirect(w, r, back(a, url.Values{"error": {code}}), http.StatusSeeOther)
		return
	}
	if c, err := r.Cookie(cookieName(pool)); err == nil && a.prompt != "login" {
		g, err := s.c.Store.session(r.Context(), pool, c.Value, s.c.Now())
		if err == nil {
			if u, err := s.c.Store.Get(r.Context(), pool, g.user); err == nil && u.Status == StatusConfirmed {
				s.finish(w, r, pool, a, g.user, g.authTime)
				return
			}
		} else if !errors.Is(err, ErrNotFound) {
			s.broken(w, err)
			return
		}
	}
	if a.prompt == "none" {
		http.Redirect(w, r, back(a, url.Values{"error": {"login_required"}}), http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, s.form(pool, "login", spec, q, "", ""))
}

// validPassword はパスワードの決まり
func validPassword(spec service.UserPoolSpec, email, password string) string {
	n := len([]rune(password))
	switch {
	case n < int(spec.PasswordMinLength):
		return "パスワードは " + strconv.Itoa(int(spec.PasswordMinLength)) + " 文字以上にしてください"
	case len(password) > 256:
		return "パスワードが長すぎます"
	case strings.EqualFold(password, email) || strings.Count(password, password[:1]) == len(password):
		return "推測されやすいパスワードです。別のものにしてください"
	}
	return ""
}

// submit はログイン・登録・パスワードの変更のフォームを受ける
func (s *Service) submit(w http.ResponseWriter, r *http.Request, pool string, spec service.UserPoolSpec, kind string) {
	// ほかのサイトのフォームから送らせない（知らないうちに、攻撃者のアカウントでログインさせられるのを防ぐ）
	if o := r.Header.Get("Origin"); o != "" && o != "https://"+r.Host || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		s.render(w, http.StatusForbidden, view{Title: "この画面からは送れません"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.render(w, http.StatusBadRequest, view{Title: "読めませんでした"})
		return
	}
	q := r.PostForm
	a, stop, code := parseAuth(spec, q)
	if stop != "" || code != "" {
		s.render(w, http.StatusBadRequest, view{Title: "ログインを始められません", Lead: stop})
		return
	}
	email, ok := NormalizeEmail(q.Get("email"))
	again := func(status int, kind, message string) {
		s.render(w, status, s.form(pool, kind, spec, q, email, message))
	}
	if s.limited(r) {
		again(http.StatusTooManyRequests, kind, "回数が多すぎます。10 分ほど待ってください")
		return
	}
	ctx, now, password := r.Context(), s.c.Now(), q.Get("password")
	var u User
	var err error
	if kind == "signup" {
		if !spec.SelfSignUp {
			again(http.StatusForbidden, "login", "このアプリでは、管理者がアカウントを作ります")
			return
		}
		if !ok {
			again(http.StatusBadRequest, kind, "メールアドレスの形を確かめてください")
			return
		}
		if m := validPassword(spec, email, password); m != "" {
			again(http.StatusBadRequest, kind, m)
			return
		}
		u, err = s.c.Store.Create(ctx, pool, email, password, StatusConfirmed, nil)
	} else {
		if len(password) > 256 {
			password = ""
		}
		u, err = s.c.Store.Login(ctx, pool, email, password, now)
	}
	switch {
	case errors.Is(err, ErrLogin) || errors.Is(err, ErrLocked) || errors.Is(err, ErrExists) || errors.Is(err, ErrFull):
		message := err.Error()
		for _, e := range []error{ErrLogin, ErrLocked, ErrExists, ErrFull} {
			if errors.Is(err, e) {
				message = e.Error()
			}
		}
		again(http.StatusUnauthorized, kind, message)
		return
	case err != nil:
		s.broken(w, err)
		return
	}
	if kind == "change" {
		next := q.Get("new_password")
		m := validPassword(spec, email, next)
		if m == "" && next == password {
			m = "今と違うパスワードにしてください"
		}
		if m != "" {
			again(http.StatusBadRequest, kind, m)
			return
		}
		if err := s.c.Store.SetPassword(ctx, pool, u.ID, next, StatusConfirmed); err != nil {
			s.broken(w, err)
			return
		}
	} else if u.Status == StatusForce {
		// 仮のパスワードでは、まだログインさせない
		again(http.StatusOK, "change", "")
		return
	}
	login, err := s.c.Store.put(ctx, s.c.Store.db, grant{kind: "login", pool: pool, user: u.ID, authTime: now, expires: now.Add(12 * time.Hour)})
	if err != nil {
		s.broken(w, err)
		return
	}
	s.setCookie(w, pool, login, int((12 * time.Hour).Seconds()))
	s.finish(w, r, pool, a, u.ID, now)
}

// ---- トークン ----

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"error": code})
}

// cors は、登録した戻り先と同じオリジンの画面からだけ、トークンの口を読ませる
func cors(w http.ResponseWriter, r *http.Request, spec service.UserPoolSpec) {
	w.Header().Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	for _, c := range spec.Clients {
		for _, v := range c.CallbackURLs {
			if u, err := url.Parse(v); err == nil && origin != "" && u.Scheme+"://"+u.Host == origin {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
				return
			}
		}
	}
}

func (s *Service) issue(ctx context.Context, pool string, spec service.UserPoolSpec, u User, g grant) (map[string]any, error) {
	kid, key, err := s.c.Store.Key(ctx, pool)
	if err != nil {
		return nil, err
	}
	now := s.c.Now()
	exp := now.Add(time.Duration(spec.AccessMinutes) * time.Minute)
	sign := func(c jwt.MapClaims) (string, error) {
		c["iss"], c["sub"], c["iat"], c["exp"], c["auth_time"] = service.UserPoolIssuer(s.c.HostSuffix, pool), u.ID, now.Unix(), exp.Unix(), g.authTime.Unix()
		if len(u.Groups) > 0 {
			c["cognito:groups"] = u.Groups
		}
		t := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
		t.Header["kid"] = kid
		return t.SignedString(key)
	}
	access, err := sign(jwt.MapClaims{"token_use": "access", "client_id": g.client, "scope": g.data.Scope, "username": u.Email, "jti": newToken()[:22]})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(exp.Sub(now).Seconds())}
	scopes := strings.Fields(g.data.Scope)
	if slices.Contains(scopes, "openid") {
		id := jwt.MapClaims{"token_use": "id", "aud": g.client, "email": u.Email, "email_verified": false, "cognito:username": u.Email}
		if g.data.Nonce != "" {
			id["nonce"] = g.data.Nonce
		}
		if out["id_token"], err = sign(id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) token(w http.ResponseWriter, r *http.Request, pool string, spec service.UserPoolSpec) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	q, ctx, now := r.PostForm, r.Context(), s.c.Now()
	client := q.Get("client_id")
	if _, ok := spec.Client(client); !ok {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	var g grant
	var err error
	switch q.Get("grant_type") {
	case "authorization_code":
		if g, err = s.c.Store.take(ctx, "code", pool, client, q.Get("code"), now); err == nil {
			sum := sha256.Sum256([]byte(q.Get("code_verifier")))
			got := base64.RawURLEncoding.EncodeToString(sum[:])
			if g.data.RedirectURI != q.Get("redirect_uri") || subtle.ConstantTimeCompare([]byte(got), []byte(g.data.Challenge)) != 1 {
				err = ErrGrant
			}
		}
	case "refresh_token":
		g, err = s.c.Store.take(ctx, "refresh", pool, client, q.Get("refresh_token"), now)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	var u User
	if err == nil {
		// 取り直すたびに、今の利用者を見る。止めた・消した・グループを替えたのが、ここで効く
		if u, err = s.c.Store.Get(ctx, pool, g.user); errors.Is(err, ErrNotFound) || (err == nil && u.Status != StatusConfirmed) {
			err = ErrGrant
		}
	}
	if err != nil {
		if !errors.Is(err, ErrGrant) {
			s.c.Log.Error("token failed", "pool", pool, "error", err)
			oauthError(w, http.StatusInternalServerError, "server_error")
			return
		}
		oauthError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	out, err := s.issue(ctx, pool, spec, u, g)
	if err == nil {
		// リフレッシュトークンは 1 回使うと新しいものに替わる。終わる時刻は、最初のログインから数える
		next := g
		next.kind = "refresh"
		if g.kind == "code" {
			next.expires = now.Add(time.Duration(spec.RefreshDays) * 24 * time.Hour)
			next.data = tokenData{Scope: g.data.Scope}
		}
		out["refresh_token"], err = s.c.Store.put(ctx, s.c.Store.db, next)
	}
	if err != nil {
		s.c.Log.Error("token failed", "pool", pool, "error", err)
		oauthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	reply(w, http.StatusOK, out)
}

// JWKS は署名を確かめるための公開鍵
func (s *Service) JWKS(ctx context.Context, pool string) (map[string]any, error) {
	kid, key, err := s.c.Store.Key(ctx, pool)
	if err != nil {
		return nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString
	return map[string]any{"keys": []any{map[string]string{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid, "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}}, nil
}

func (s *Service) userInfo(w http.ResponseWriter, r *http.Request, pool string) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	_, key, err := s.c.Store.Key(r.Context(), pool)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	claims := jwt.MapClaims{}
	if ok {
		_, err = jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}),
			jwt.WithIssuer(service.UserPoolIssuer(s.c.HostSuffix, pool)), jwt.WithExpirationRequired(), jwt.WithTimeFunc(s.c.Now))
	}
	sub, _ := claims["sub"].(string)
	if !ok || err != nil || claims["token_use"] != "access" {
		oauthError(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	u, err := s.c.Store.Get(r.Context(), pool, sub)
	if err != nil || u.Status != StatusConfirmed {
		oauthError(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	reply(w, http.StatusOK, map[string]any{"sub": u.ID, "email": u.Email, "email_verified": false, "username": u.Email, "cognito:groups": u.Groups})
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request, pool string, spec service.UserPoolSpec) {
	if c, err := r.Cookie(cookieName(pool)); err == nil {
		if err := s.c.Store.revoke(r.Context(), pool, c.Value); err != nil {
			s.broken(w, err)
			return
		}
	}
	s.setCookie(w, pool, "", -1)
	q := r.URL.Query()
	to := q.Get("logout_uri")
	if c, ok := spec.Client(q.Get("client_id")); ok && slices.Contains(c.LogoutURLs, to) {
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, view{Title: "ログアウトしました"})
}

// Handler は外に出す口（https://auth-cloud.taramanji.com/<プール>/…）。ログインの画面なので、Cloudflare Access の前に置かない
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	pool := func(h func(http.ResponseWriter, *http.Request, string, service.UserPoolSpec)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("pool")
			spec, ok := s.Pool(name)
			if !ok {
				s.render(w, http.StatusNotFound, view{Title: "ページがありません"})
				return
			}
			h(w, r, name, spec)
		}
	}
	mux.HandleFunc("GET /{pool}/.well-known/jwks.json", pool(func(w http.ResponseWriter, r *http.Request, name string, _ service.UserPoolSpec) {
		keys, err := s.JWKS(r.Context(), name)
		if err != nil {
			s.c.Log.Error("jwks failed", "pool", name, "error", err)
			oauthError(w, http.StatusInternalServerError, "server_error")
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=300")
		reply(w, http.StatusOK, keys)
	}))
	mux.HandleFunc("GET /{pool}/.well-known/openid-configuration", pool(func(w http.ResponseWriter, r *http.Request, name string, _ service.UserPoolSpec) {
		iss := service.UserPoolIssuer(s.c.HostSuffix, name)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=300")
		reply(w, http.StatusOK, map[string]any{"issuer": iss, "authorization_endpoint": iss + "/oauth2/authorize", "token_endpoint": iss + "/oauth2/token",
			"userinfo_endpoint": iss + "/oauth2/userInfo", "revocation_endpoint": iss + "/oauth2/revoke", "end_session_endpoint": iss + "/logout", "jwks_uri": iss + "/.well-known/jwks.json",
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
			"scopes_supported": []string{"openid", "email", "profile", "offline_access"}})
	}))
	mux.HandleFunc("GET /{pool}/oauth2/authorize", pool(s.authorize))
	mux.HandleFunc("GET /{pool}/signup", pool(func(w http.ResponseWriter, r *http.Request, name string, spec service.UserPoolSpec) {
		if _, stop, code := parseAuth(spec, r.URL.Query()); stop != "" || code != "" || !spec.SelfSignUp {
			s.render(w, http.StatusBadRequest, view{Title: "アカウントを作れません", Lead: stop})
			return
		}
		s.render(w, http.StatusOK, s.form(name, "signup", spec, r.URL.Query(), "", ""))
	}))
	for path, kind := range map[string]string{"login": "login", "signup": "signup", "change-password": "change"} {
		mux.HandleFunc("POST /{pool}/"+path, pool(func(w http.ResponseWriter, r *http.Request, name string, spec service.UserPoolSpec) {
			s.submit(w, r, name, spec, kind)
		}))
	}
	withCORS := func(h func(http.ResponseWriter, *http.Request, string, service.UserPoolSpec)) http.HandlerFunc {
		return pool(func(w http.ResponseWriter, r *http.Request, name string, spec service.UserPoolSpec) {
			cors(w, r, spec)
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			h(w, r, name, spec)
		})
	}
	for _, m := range []string{"POST", "OPTIONS"} {
		mux.HandleFunc(m+" /{pool}/oauth2/token", withCORS(s.token))
		mux.HandleFunc(m+" /{pool}/oauth2/revoke", withCORS(func(w http.ResponseWriter, r *http.Request, name string, _ service.UserPoolSpec) {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			if r.ParseForm() == nil {
				if err := s.c.Store.revoke(r.Context(), name, r.PostForm.Get("token")); err != nil {
					oauthError(w, http.StatusInternalServerError, "server_error")
					return
				}
			}
			w.WriteHeader(http.StatusOK)
		}))
	}
	for _, m := range []string{"GET", "OPTIONS"} {
		mux.HandleFunc(m+" /{pool}/oauth2/userInfo", withCORS(func(w http.ResponseWriter, r *http.Request, name string, _ service.UserPoolSpec) {
			s.userInfo(w, r, name)
		}))
	}
	mux.HandleFunc("GET /{pool}/logout", pool(s.logout))
	return mux
}

// NewTemporaryPassword は管理者が作る利用者の、仮のパスワード
func NewTemporaryPassword() string { return newToken()[:16] }
