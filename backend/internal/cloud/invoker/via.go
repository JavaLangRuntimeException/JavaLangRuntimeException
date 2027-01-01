package invoker

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HeaderVia は cloud の中で渡し直したリクエストの署名（<UNIX 秒>.<HMAC>.<種類>.<元のホスト名>）。
// HMAC は 秒・種類・元のホスト名・送り先のホスト名にかかるので、ほかの送り先には使い回せない
const HeaderVia = "X-Cloud-Cdn"

// Via はどこから渡し直したか
type Via struct {
	Kind string
	// Host は利用者が見ているホスト名（CDN・サブドメイン）
	Host string
}

const (
	// ViaLogin は Cloudflare Access のログインの後ろの入口から。API キーは求めない
	ViaLogin = "login"
	// ViaPublic はログインのない入口から
	ViaPublic = "public"
	// ViaEvent はキュー（cloud-queue）から
	ViaEvent = "event"
)

// キューから関数を呼ぶときのヘッダー。外から来たリクエストでは消す
const (
	HeaderEvent        = "X-Cloud-Event"
	HeaderEventQueue   = "X-Cloud-Queue"
	HeaderEventMessage = "X-Cloud-Message-Id"
	HeaderEventAttempt = "X-Cloud-Attempt"
)

var EventHeaders = []string{HeaderEvent, HeaderEventQueue, HeaderEventMessage, HeaderEventAttempt}

// HeaderReason は API Gateway が関数を呼ばずに断った理由（キューは、失敗に数えずにあとでやり直す）
const (
	HeaderReason   = "X-Cloud-Reason"
	ReasonCapacity = "capacity"
)

// viaTTL より古い署名は使わない（ログに残った値を、あとから使い回させない）
const viaTTL = time.Minute

func viaMAC(secret []byte, ts, kind, host, to string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(strings.Join([]string{ts, kind, host, to}, "\n")))
	return hex.EncodeToString(m.Sum(nil))
}

// Sign は to（送り先のホスト名）に渡し直すリクエストの署名を作る
func Sign(secret []byte, v Via, to string, now time.Time) string {
	ts := strconv.FormatInt(now.Unix(), 10)
	return strings.Join([]string{ts, viaMAC(secret, ts, v.Kind, v.Host, to), v.Kind, v.Host}, ".")
}

// Verify は署名が、このホスト名に向けて、この 1 分のうちに付けられたものなら、その中身を返す
func Verify(secret []byte, value, to string, now time.Time) (Via, bool) {
	p := strings.SplitN(value, ".", 4)
	if len(secret) == 0 || len(p) != 4 {
		return Via{}, false
	}
	sec, err := strconv.ParseInt(p[0], 10, 64)
	if err != nil {
		return Via{}, false
	}
	if d := now.Sub(time.Unix(sec, 0)); d > viaTTL || d < -viaTTL {
		return Via{}, false
	}
	if !hmac.Equal([]byte(p[1]), []byte(viaMAC(secret, p[0], p[2], p[3], to))) {
		return Via{}, false
	}
	return Via{Kind: p[2], Host: p[3]}, true
}

type viaKey struct{}

func viaOf(r *http.Request) Via {
	v, _ := r.Context().Value(viaKey{}).(Via)
	return v
}

// Internal は、cloud の中で渡し直したリクエスト（1 回目で数えた。またはキューから）か。レート制限で数えない
func (i *Invoker) Internal(r *http.Request) bool {
	_, ok := Verify(i.c.InternalSecret, r.Header.Get(HeaderVia), r.Host, i.c.Clock())
	return ok
}
