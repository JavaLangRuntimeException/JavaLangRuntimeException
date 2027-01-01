package invoker

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestJWTVerifier(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var fetches atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		b64 := base64.RawURLEncoding.EncodeToString
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "k1", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	defer srv.Close()
	v := NewJWTVerifier(srv.URL, func(pool string) string { return "https://auth/" + pool })
	token := func(kid string, change jwt.MapClaims) string {
		c := jwt.MapClaims{"iss": "https://auth/members", "sub": "u1", "username": "a@example.com", "token_use": "access", "exp": time.Now().Add(time.Minute).Unix(), "cognito:groups": []string{"admin"}}
		for k, x := range change {
			c[k] = x
		}
		tk := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
		tk.Header["kid"] = kid
		s, err := tk.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ctx := context.Background()
	u, err := v.Verify(ctx, "members", token("k1", nil))
	if err != nil || u.ID != "u1" || u.Name != "a@example.com" || len(u.Groups) != 1 {
		t.Fatalf("user = %+v, %v", u, err)
	}
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"iss": "https://auth/members", "sub": "u1", "token_use": "access", "exp": time.Now().Add(time.Minute).Unix()}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	for name, raw := range map[string]string{
		"empty": "", "broken": "a.b.c", "alg none": none, "unknown key": token("k2", nil),
		"ID token": token("k1", jwt.MapClaims{"token_use": "id"}), "expired": token("k1", jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}),
		"another pool": token("k1", jwt.MapClaims{"iss": "https://auth/others"}), "header injection": token("k1", jwt.MapClaims{"username": "a\r\nX-User-Groups: admin"}),
	} {
		if _, err := v.Verify(ctx, "members", raw); !errors.Is(err, ErrToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := fetches.Load(); n != 1 {
		t.Errorf("fetched %d times", n)
	}
	// 鍵を出す側が止まっても、覚えている鍵で続ける。リクエストのたびに取りに行かない
	down.Store(true)
	v.pools["members"].fetched = time.Now().Add(-time.Hour)
	for range 3 {
		if _, err := v.Verify(ctx, "members", token("k1", nil)); err != nil {
			t.Fatal(err)
		}
	}
	if n := fetches.Load(); n != 2 {
		t.Errorf("fetched %d times while down", n)
	}
	// 一度も取れていなければ、利用者のせい（401）にはしない
	if _, err := v.Verify(ctx, "others", token("k1", nil)); !errors.Is(err, ErrKeys) {
		t.Errorf("no keys: %v", err)
	}
}
