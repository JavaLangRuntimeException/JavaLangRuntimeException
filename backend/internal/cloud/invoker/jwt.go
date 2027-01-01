package invoker

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// ユーザープールでログインした利用者を、関数に伝えるヘッダー。外から来たものは消す
const (
	HeaderUserID     = "X-User-Id"
	HeaderUserName   = "X-User-Name"
	HeaderUserGroups = "X-User-Groups"
)

var UserHeaders = []string{HeaderUserID, HeaderUserName, HeaderUserGroups}

var (
	ErrToken = errors.New("invalid token")
	// ErrKeys は公開鍵を取れない（利用者のせいではない）
	ErrKeys = errors.New("signing keys are not available")
)

type AuthUser struct {
	ID, Name string
	Groups   []string
}

// JWTVerifier はユーザープールのアクセストークンを確かめる。公開鍵は取ってきて覚えておく
type JWTVerifier struct {
	base   string
	issuer func(pool string) string
	client *http.Client
	mu     sync.Mutex
	pools  map[string]*poolKeys
}

type poolKeys struct {
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

const (
	keysTTL = 5 * time.Minute
	// 知らない鍵の番号が来ても、この間隔より短くは取り直さない（でたらめなトークンで cloud-core を叩かせない）
	keysRetry = 10 * time.Second
)

// NewJWTVerifier の base は http://cloud-core:8081。空なら、どのトークンも確かめられない
func NewJWTVerifier(base string, issuer func(pool string) string) *JWTVerifier {
	return &JWTVerifier{base: base, issuer: issuer, client: &http.Client{Timeout: 5 * time.Second}, pools: map[string]*poolKeys{}}
}

func (v *JWTVerifier) fetch(ctx context.Context, pool string) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.base+"/"+pool+"/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	res, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var doc struct {
		Keys []struct{ Kty, Kid, N, E string } `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&doc); err != nil {
		return nil, err
	}
	out := map[string]*rsa.PublicKey{}
	for _, k := range doc.Keys {
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if k.Kty == "RSA" && err1 == nil && err2 == nil && len(e) <= 4 && len(n) >= 256 {
			out[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		}
	}
	return out, nil
}

func (v *JWTVerifier) key(ctx context.Context, pool, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.pools[pool]
	age := time.Hour
	if p != nil {
		age = time.Since(p.fetched)
	}
	if p == nil || age > keysTTL || (p.keys[kid] == nil && age > keysRetry) {
		keys, err := v.fetch(ctx, pool)
		switch {
		case err == nil:
			p = &poolKeys{keys: keys, fetched: time.Now()}
			v.pools[pool] = p
		case p == nil || p.keys[kid] == nil:
			// 前に取った鍵があれば、cloud-core が止まっていてもそれで確かめる
			return nil, fmt.Errorf("%w: %v", ErrKeys, err)
		default:
			// 覚えている鍵で続ける。リクエストのたびに取り直しを待たせないよう、次は keysRetry のあと
			p.fetched = time.Now().Add(keysRetry - keysTTL)
		}
	}
	if k := p.keys[kid]; k != nil {
		return k, nil
	}
	return nil, ErrToken
}

// Verify はアクセストークンを確かめる（署名・出したプール・期限・種類）
func (v *JWTVerifier) Verify(ctx context.Context, pool, raw string) (AuthUser, error) {
	if v == nil || v.base == "" || !service.ValidName(pool) {
		return AuthUser{}, ErrKeys
	}
	if raw == "" || len(raw) > 8<<10 {
		return AuthUser{}, ErrToken
	}
	claims := struct {
		jwt.RegisteredClaims
		Use    string   `json:"token_use"`
		Name   string   `json:"username"`
		Groups []string `json:"cognito:groups"`
	}{}
	var keyErr error
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		k, err := v.key(ctx, pool, kid)
		keyErr = err
		return k, err
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(v.issuer(pool)), jwt.WithExpirationRequired(), jwt.WithLeeway(30*time.Second))
	if errors.Is(keyErr, ErrKeys) {
		return AuthUser{}, keyErr
	}
	// ID トークンは「だれか」をアプリに知らせるもの。API には使わせない
	if err != nil || claims.Use != "access" || claims.Subject == "" || strings.ContainsAny(claims.Name, "\r\n") {
		return AuthUser{}, ErrToken
	}
	return AuthUser{ID: claims.Subject, Name: claims.Name, Groups: claims.Groups}, nil
}
