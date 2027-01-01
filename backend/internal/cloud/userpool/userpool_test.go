package userpool

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/invoker"
)

const callback = "https://app.example.com/callback"

type world struct {
	t     *testing.T
	store *Store
	svc   *Service
	srv   *httptest.Server
	now   time.Time
	http  *http.Client
}

func newWorld(t *testing.T) *world {
	dsn := os.Getenv("CORE_TEST_DSN")
	if dsn == "" {
		t.Skip("CORE_TEST_DSN がない")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE IF EXISTS pool_tokens, pool_users, pool_keys"); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, store: NewStore(db, []byte("master")), now: time.Now()}
	if err := w.store.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.svc = New(Config{Store: w.store, HostSuffix: "-cloud.example.com", Now: func() time.Time { return w.now }})
	w.svc.SetPools(map[string]service.UserPoolSpec{"app": service.UserPoolSpec{SelfSignUp: true, Clients: []service.UserPoolClient{{ID: "web", CallbackURLs: []string{callback}, LogoutURLs: []string{"https://app.example.com/"}}}}.Normalize(),
		"closed": service.UserPoolSpec{Clients: []service.UserPoolClient{{ID: "web", CallbackURLs: []string{callback}}}}.Normalize()})
	w.srv = httptest.NewServer(w.svc.Handler())
	w.http = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(func() { w.srv.Close(); db.Close() })
	return w
}

const verifier = "a-long-random-verifier-a-long-random-verifier"

func request() url.Values {
	sum := sha256.Sum256([]byte(verifier))
	return url.Values{"response_type": {"code"}, "client_id": {"web"}, "redirect_uri": {callback}, "state": {"st"}, "nonce": {"no"}, "scope": {"openid email"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
}

// post はフォームを送り、状態・戻り先の code・本文・Cookie を返す
func (w *world) post(path string, more url.Values, header ...string) (int, string, string, string) {
	w.t.Helper()
	q := request()
	for k, v := range more {
		q[k] = v
	}
	req, _ := http.NewRequest(http.MethodPost, w.srv.URL+path, strings.NewReader(q.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := w.http.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	loc, _ := url.Parse(res.Header.Get("Location"))
	cookie, _, _ := strings.Cut(res.Header.Get("Set-Cookie"), ";")
	return res.StatusCode, loc.Query().Get("code"), string(b), cookie
}

func (w *world) token(v url.Values) (map[string]any, int) {
	w.t.Helper()
	v.Set("client_id", "web")
	res, err := http.PostForm(w.srv.URL+"/app/oauth2/token", v)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out, res.StatusCode
}

func exchange(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}}
}

func refresh(t any) url.Values {
	s, _ := t.(string)
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s}}
}

func TestSignUpAndTokens(t *testing.T) {
	w := newWorld(t)
	user := url.Values{"email": {"A@example.com"}, "password": {"correct horse"}}
	status, code, body, cookie := w.post("/app/signup", user)
	if status != 303 || code == "" || !strings.HasPrefix(cookie, "__Secure-tc-app=") {
		t.Fatal(status, body)
	}
	tok, status := w.token(exchange(code))
	if status != 200 || tok["refresh_token"] == nil || tok["id_token"] == nil {
		t.Fatal(status, tok)
	}
	// API Gateway が使うのと同じ確かめ方で通る。ID トークン・ほかのプール・書き換えたものは通らない
	issuer := func(p string) string { return service.UserPoolIssuer("-cloud.example.com", p) }
	v := invoker.NewJWTVerifier(w.srv.URL, issuer)
	ctx := context.Background()
	access := tok["access_token"].(string)
	u, err := v.Verify(ctx, "app", access)
	if err != nil || u.Name != "a@example.com" || u.ID == "" {
		t.Error(u, err)
	}
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"iss": issuer("app"), "sub": "x", "token_use": "access", "exp": time.Now().Add(time.Hour).Unix()}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	for name, c := range map[string][2]string{"ID トークン": {"app", tok["id_token"].(string)}, "ほかのプール": {"closed", access}, "署名なし": {"app", none}, "空": {"app", ""}, "書き換え": {"app", access[:len(access)-6] + "AAAAAA"}} {
		if _, err := v.Verify(ctx, c[0], c[1]); err == nil {
			t.Error(name, "が通った")
		}
	}
	if _, err := invoker.NewJWTVerifier("http://127.0.0.1:1", issuer).Verify(ctx, "app", access); !errors.Is(err, invoker.ErrKeys) {
		t.Error(err)
	}
	// 認可コードは 1 回だけ。2 回目が来たら、そこから出したトークンも止める
	if _, status := w.token(exchange(code)); status != 400 {
		t.Error("コードを 2 回使えた")
	}
	if _, status := w.token(refresh(tok["refresh_token"])); status != 400 {
		t.Error("盗まれたかもしれないのに続いた")
	}
	// ログイン状態の Cookie があれば、画面を出さずに戻る
	req, _ := http.NewRequest(http.MethodGet, w.srv.URL+"/app/oauth2/authorize?"+request().Encode(), nil)
	req.Header.Set("Cookie", cookie)
	res, err := w.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc, _ := url.Parse(res.Header.Get("Location"))
	if code = loc.Query().Get("code"); code == "" || loc.Query().Get("state") != "st" {
		t.Fatal(loc)
	}
	bad := exchange(code)
	bad.Set("code_verifier", "wrong")
	if _, status := w.token(bad); status != 400 {
		t.Error("PKCE なしで通った")
	}
	_, code, _, _ = w.post("/app/login", user)
	tok, _ = w.token(exchange(code))
	next, status := w.token(refresh(tok["refresh_token"]))
	if status != 200 || next["refresh_token"] == tok["refresh_token"] {
		t.Fatal(status, next)
	}
	if err := w.store.SetDisabled(ctx, "app", u.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, status := w.token(refresh(next["refresh_token"])); status != 400 {
		t.Error("止めた利用者が続けられる")
	}
}

func TestBadRequests(t *testing.T) {
	w := newWorld(t)
	good := url.Values{"email": {"b@example.com"}, "password": {"correct horse"}}
	with := func(k, v string) url.Values {
		return url.Values{"email": good["email"], "password": good["password"], k: {v}}
	}
	for name, c := range map[string]struct {
		path   string
		v      url.Values
		header []string
		want   int
	}{
		"知らない戻り先":   {"/app/signup", with("redirect_uri", "https://evil.example/"), nil, 400},
		"戻り先の続き":    {"/app/signup", with("redirect_uri", callback+"/x"), nil, 400},
		"PKCE なし":   {"/app/signup", with("code_challenge", ""), nil, 400},
		"短いパスワード":   {"/app/signup", with("password", "short"), nil, 400},
		"登録できないプール": {"/closed/signup", good, nil, 403},
		"ほかのサイトから":  {"/app/signup", good, []string{"Origin", "https://evil.example"}, 403},
		"ないプール":     {"/none/login", good, nil, 404},
		"いない利用者":    {"/app/login", good, nil, 401},
	} {
		if status, code, body, _ := w.post(c.path, c.v, c.header...); status != c.want || code != "" {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	_, _, body, _ := w.post("/app/login", url.Values{"email": {`"><script>x</script>`}, "password": {"x"}})
	if strings.Contains(body, "<script>") {
		t.Error("エスケープしていない")
	}
}

func TestTemporaryPasswordAndLock(t *testing.T) {
	w, ctx := newWorld(t), context.Background()
	u, err := w.store.Create(ctx, "closed", "c@example.com", "temporary-pw", StatusForce, []string{"admin"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.Create(ctx, "closed", "c@example.com", "x", StatusForce, nil); !errors.Is(err, ErrExists) {
		t.Error(err)
	}
	login := url.Values{"email": {"c@example.com"}, "password": {"temporary-pw"}}
	status, code, body, cookie := w.post("/closed/login", login)
	if status != 200 || code != "" || cookie != "" || !strings.Contains(body, "新しいパスワード") {
		t.Fatal(status, code, cookie, body)
	}
	// 止めて戻しても、仮のパスワードのまま
	for _, off := range []bool{true, false} {
		if err := w.store.SetDisabled(ctx, "closed", u.ID, off); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := w.store.Get(ctx, "closed", u.ID); got.Status != StatusForce {
		t.Error(got)
	}
	login.Set("new_password", "temporary-pw")
	if status, _, _, _ := w.post("/closed/change-password", login); status != 400 {
		t.Error("同じパスワードにできた")
	}
	login.Set("new_password", "my own password")
	if status, code, body, _ := w.post("/closed/change-password", login); status != 303 || code == "" {
		t.Fatal(status, body)
	}
	for range maxFailures {
		w.post("/closed/login", login)
	}
	ok := url.Values{"email": {"c@example.com"}, "password": {"my own password"}}
	if status, _, _, _ := w.post("/closed/login", ok); status != 401 {
		t.Error("続けて間違えたのに入れた")
	}
	w.now = w.now.Add(lockFor + time.Second)
	if status, _, _, _ := w.post("/closed/login", ok); status != 303 {
		t.Error("時間がたっても入れない", status)
	}
	for range triesPerWindow {
		w.post("/closed/login", login, "Cf-Connecting-Ip", "1.2.3.4")
	}
	if status, _, _, _ := w.post("/closed/login", login, "Cf-Connecting-Ip", "1.2.3.4"); status != 429 {
		t.Error(status)
	}
}
