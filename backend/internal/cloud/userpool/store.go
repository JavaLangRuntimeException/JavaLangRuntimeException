// Package userpool は Cognito のユーザープールにあたるもの。アプリの利用者の登録・ログインの画面・トークン（OpenID Connect）。
//   - ログインは「認可コード + PKCE」だけ。トークンは RS256 の JWT で、API Gateway が関数を起こす前に確かめられる
//   - パスワードは PBKDF2、署名の鍵は暗号化して、リフレッシュトークンはハッシュだけを PostgreSQL に置く
//   - メールは送れない。登録したメールアドレスが本人のものかは確かめていないので、email_verified は false のまま出す
package userpool

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

const (
	pbkdf2Rounds = 600_000
	maxUsers     = 10_000
	maxFailures  = 5
	lockFor      = 15 * time.Minute
	codeTTL      = 2 * time.Minute

	StatusConfirmed = "confirmed"
	StatusForce     = "force_change"
	StatusDisabled  = "disabled"
)

var (
	ErrLogin    = errors.New("メールアドレスかパスワードが違います")
	ErrLocked   = errors.New("続けて間違えたので、しばらくログインできません。15 分ほど待ってください")
	ErrExists   = errors.New("このメールアドレスは使えません")
	ErrNotFound = errors.New("利用者がいません")
	ErrFull     = errors.New("利用者の数が上限に届いています")
	ErrGrant    = errors.New("invalid_grant")
)

type User struct {
	ID          string   `json:"id"`
	Email       string   `json:"email"`
	Status      string   `json:"status"`
	Groups      []string `json:"groups"`
	CreatedMs   int64    `json:"createdMs"`
	LastLoginMs int64    `json:"lastLoginMs"`
}

type Store struct {
	db  *sql.DB
	key []byte
}

func NewStore(db *sql.DB, masterKey []byte) *Store {
	m := hmac.New(sha256.New, masterKey)
	m.Write([]byte("userpool:v1"))
	return &Store{db: db, key: m.Sum(nil)}
}

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS pool_users (
  pool text NOT NULL, id uuid NOT NULL DEFAULT gen_random_uuid(), email text NOT NULL, password text NOT NULL, status text NOT NULL,
  groups jsonb NOT NULL DEFAULT '[]', failures int NOT NULL DEFAULT 0, locked_until timestamptz, created_at timestamptz NOT NULL DEFAULT now(), last_login timestamptz,
  PRIMARY KEY (pool, id), UNIQUE (pool, email));
-- kind: code（認可コード）・refresh（リフレッシュトークン）・login（ブラウザのログイン状態）。トークンそのものは置かない
CREATE TABLE IF NOT EXISTS pool_tokens (
  hash text PRIMARY KEY, kind text NOT NULL, pool text NOT NULL, user_id uuid NOT NULL, client text NOT NULL DEFAULT '', data jsonb NOT NULL DEFAULT '{}',
  family text NOT NULL DEFAULT '', used boolean NOT NULL DEFAULT false, auth_time timestamptz NOT NULL, expires_at timestamptz NOT NULL,
  FOREIGN KEY (pool, user_id) REFERENCES pool_users (pool, id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS pool_tokens_user ON pool_tokens (pool, user_id);
CREATE INDEX IF NOT EXISTS pool_tokens_family ON pool_tokens (family);
CREATE TABLE IF NOT EXISTS pool_keys (pool text PRIMARY KEY, kid text NOT NULL, sealed bytea NOT NULL);`)
	return err
}

// ---- パスワード ----

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	k, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Rounds, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Rounds, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(k)), nil
}

func checkPassword(hash, password string) bool {
	p := strings.Split(hash, "$")
	var rounds int
	if len(p) != 4 {
		return false
	}
	if _, err := fmt.Sscanf(p[1], "%d", &rounds); err != nil || rounds < 1 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(p[2])
	want, err2 := base64.RawStdEncoding.DecodeString(p[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash は、いない利用者でも同じ時間だけ計算するためのもの（時間の差で、登録があるかを知られない）
var dummyHash = "pbkdf2-sha256$600000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func NormalizeEmail(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	a, err := mail.ParseAddress(v)
	return v, err == nil && a.Address == v && len(v) <= 254 && strings.Contains(v, ".")
}

// ---- 利用者 ----

func (s *Store) Create(ctx context.Context, pool, email, password, status string, groups []string) (User, error) {
	u := User{Email: email, Status: status, Groups: append([]string{}, groups...)}
	hash, err := hashPassword(password)
	if err != nil {
		return u, err
	}
	g, err := json.Marshal(u.Groups)
	if err != nil {
		return u, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM pool_users WHERE pool = $1`, pool).Scan(&n); err != nil {
		return u, err
	}
	if n >= maxUsers {
		return u, ErrFull
	}
	err = s.db.QueryRowContext(ctx, `INSERT INTO pool_users (pool, email, password, status, groups) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (pool, email) DO NOTHING RETURNING id, (extract(epoch FROM created_at) * 1000)::bigint`, pool, email, hash, status, string(g)).Scan(&u.ID, &u.CreatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrExists
	}
	return u, err
}

const userColumns = `id, email, status, groups, (extract(epoch FROM created_at) * 1000)::bigint, coalesce((extract(epoch FROM last_login) * 1000)::bigint, 0)`

func scanUser(row interface{ Scan(...any) error }, more ...any) (User, error) {
	var u User
	var g string
	if err := row.Scan(append([]any{&u.ID, &u.Email, &u.Status, &g, &u.CreatedMs, &u.LastLoginMs}, more...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return u, ErrNotFound
		}
		return u, err
	}
	return u, json.Unmarshal([]byte(g), &u.Groups)
}

func (s *Store) Get(ctx context.Context, pool, id string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM pool_users WHERE pool = $1 AND id::text = $2`, pool, id))
}

func (s *Store) List(ctx context.Context, pool, search string) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM pool_users WHERE pool = $1 AND strpos(email, lower($2)) > 0 ORDER BY created_at DESC LIMIT 200`, pool, search)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) Counts(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pool, count(*) FROM pool_users GROUP BY pool`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var p string
		var n int64
		if err := rows.Scan(&p, &n); err != nil {
			return nil, err
		}
		out[p] = n
	}
	return out, rows.Err()
}

func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}

func (s *Store) Delete(ctx context.Context, pool, id string) error {
	return changed(s.db.ExecContext(ctx, `DELETE FROM pool_users WHERE pool = $1 AND id::text = $2`, pool, id))
}

func (s *Store) SetGroups(ctx context.Context, pool, id string, groups []string) error {
	g, err := json.Marshal(append([]string{}, groups...))
	if err != nil {
		return err
	}
	return changed(s.db.ExecContext(ctx, `UPDATE pool_users SET groups = $3 WHERE pool = $1 AND id::text = $2`, pool, id, string(g)))
}

// SetDisabled は止める・戻す。止めたら、続いているログインも終わらせる
func (s *Store) SetDisabled(ctx context.Context, pool, id string, disabled bool) error {
	// 一度も自分のパスワードを決めていない人は、仮のパスワードのまま戻す（last_login はログインし終えたときだけ入る）
	if err := changed(s.db.ExecContext(ctx, `UPDATE pool_users SET status = CASE WHEN $3 THEN 'disabled' WHEN last_login IS NULL THEN 'force_change' ELSE 'confirmed' END
WHERE pool = $1 AND id::text = $2`, pool, id, disabled)); err != nil {
		return err
	}
	return s.SignOut(ctx, pool, id)
}

// SetPassword はパスワードを替え、ほかのログインを終わらせる
func (s *Store) SetPassword(ctx context.Context, pool, id, password, status string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	if err := changed(s.db.ExecContext(ctx, `UPDATE pool_users SET password = $3, status = $4, failures = 0, locked_until = NULL,
  last_login = CASE WHEN $4 = 'confirmed' THEN now() END WHERE pool = $1 AND id::text = $2`, pool, id, hash, status)); err != nil {
		return err
	}
	return s.SignOut(ctx, pool, id)
}

func (s *Store) SignOut(ctx context.Context, pool, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pool_tokens WHERE pool = $1 AND user_id::text = $2`, pool, id)
	return err
}

// Login はパスワードを確かめる。続けて間違えると、15 分止める
func (s *Store) Login(ctx context.Context, pool, email, password string, now time.Time) (User, error) {
	var hash string
	var locked sql.NullTime
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`, password, locked_until FROM pool_users WHERE pool = $1 AND email = $2`, pool, email), &hash, &locked)
	if errors.Is(err, ErrNotFound) {
		checkPassword(dummyHash, password)
		return u, ErrLogin
	}
	if err != nil {
		return u, err
	}
	if locked.Valid && now.Before(locked.Time) {
		checkPassword(dummyHash, password)
		return u, ErrLocked
	}
	if !checkPassword(hash, password) {
		_, err := s.db.ExecContext(ctx, `UPDATE pool_users SET failures = CASE WHEN failures + 1 >= $3 THEN 0 ELSE failures + 1 END,
  locked_until = CASE WHEN failures + 1 >= $3 THEN $4::timestamptz END WHERE pool = $1 AND id::text = $2`, pool, u.ID, maxFailures, now.Add(lockFor))
		return u, errors.Join(ErrLogin, err)
	}
	if u.Status == StatusDisabled {
		return u, ErrLogin
	}
	_, err = s.db.ExecContext(ctx, `UPDATE pool_users SET failures = 0, locked_until = NULL,
  last_login = CASE WHEN status = 'confirmed' THEN $3::timestamptz END WHERE pool = $1 AND id::text = $2`, pool, u.ID, now)
	return u, err
}

// ---- トークン ----

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

type tokenData struct {
	RedirectURI string `json:"redirectUri,omitempty"`
	Challenge   string `json:"challenge,omitempty"`
	Nonce       string `json:"nonce,omitempty"`
	Scope       string `json:"scope,omitempty"`
}

type grant struct {
	kind, pool, user, client, family string
	data                             tokenData
	authTime, expires                time.Time
}

func (s *Store) put(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, g grant) (string, error) {
	token := newToken()
	d, err := json.Marshal(g.data)
	if err != nil {
		return "", err
	}
	if g.family == "" {
		g.family = tokenHash(token)[:32]
	}
	_, err = db.ExecContext(ctx, `INSERT INTO pool_tokens (hash, kind, pool, user_id, client, data, family, auth_time, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		tokenHash(token), g.kind, g.pool, g.user, g.client, string(d), g.family, g.authTime, g.expires)
	return token, err
}

// take は 1 回だけ使えるトークンを使う。もう使ったものが来たら、盗まれたとみて、そこから出たものも全部使えなくする
func (s *Store) take(ctx context.Context, kind, pool, client, token string, now time.Time) (grant, error) {
	g := grant{kind: kind, pool: pool, client: client}
	var d string
	err := s.db.QueryRowContext(ctx, `UPDATE pool_tokens SET used = true WHERE hash = $1 AND kind = $2 AND pool = $3 AND client = $4 AND NOT used AND expires_at > $5
RETURNING user_id, data, family, auth_time, expires_at`, tokenHash(token), kind, pool, client, now).Scan(&g.user, &d, &g.family, &g.authTime, &g.expires)
	if errors.Is(err, sql.ErrNoRows) {
		_, err := s.db.ExecContext(ctx, `DELETE FROM pool_tokens WHERE family IN (SELECT family FROM pool_tokens WHERE hash = $1 AND kind = $2 AND pool = $3 AND used)`, tokenHash(token), kind, pool)
		return g, errors.Join(ErrGrant, err)
	}
	if err != nil {
		return g, err
	}
	return g, json.Unmarshal([]byte(d), &g.data)
}

// session はブラウザのログイン状態
func (s *Store) session(ctx context.Context, pool, token string, now time.Time) (grant, error) {
	g := grant{kind: "login", pool: pool}
	err := s.db.QueryRowContext(ctx, `SELECT user_id, auth_time, expires_at FROM pool_tokens WHERE hash = $1 AND kind = 'login' AND pool = $2 AND expires_at > $3`,
		tokenHash(token), pool, now).Scan(&g.user, &g.authTime, &g.expires)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

// revoke はそのトークンと、同じログインから出たものを消す
func (s *Store) revoke(ctx context.Context, pool, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pool_tokens WHERE pool = $1 AND family IN (SELECT family FROM pool_tokens WHERE hash = $2 AND pool = $1)`, pool, tokenHash(token))
	return err
}

func (s *Store) Expire(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pool_tokens WHERE expires_at < $1`, now)
	return err
}

// ---- 署名の鍵 ----

func (s *Store) aead() (cipher.AEAD, error) {
	b, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// Key はプールの署名の鍵（なければ作る）。暗号化して置くので、データベースだけ読まれてもトークンは作れない
func (s *Store) Key(ctx context.Context, pool string) (string, *rsa.PrivateKey, error) {
	gcm, err := s.aead()
	if err != nil {
		return "", nil, err
	}
	for range 2 {
		var kid string
		var sealed []byte
		err := s.db.QueryRowContext(ctx, `SELECT kid, sealed FROM pool_keys WHERE pool = $1`, pool).Scan(&kid, &sealed)
		if err == nil {
			if len(sealed) < gcm.NonceSize() {
				return "", nil, errors.New("signing key is broken")
			}
			der, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte(pool))
			if err != nil {
				return "", nil, err
			}
			k, err := x509.ParsePKCS1PrivateKey(der)
			return kid, k, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", nil, err
		}
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return "", nil, err
		}
		nonce := make([]byte, gcm.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return "", nil, err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO pool_keys (pool, kid, sealed) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			pool, newToken()[:16], gcm.Seal(nonce, nonce, x509.MarshalPKCS1PrivateKey(k), []byte(pool))); err != nil {
			return "", nil, err
		}
	}
	return "", nil, errors.New("signing key could not be created")
}
