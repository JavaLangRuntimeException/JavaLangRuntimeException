// Package iam は taramanji cloud の認証（AWS の STS と SigV4 にあたる）。
// 関数は Pod の ServiceAccount のトークンを、短命な認証情報（アクセスキー・秘密の鍵・セッショントークン）に替える。
// 秘密の鍵はセッショントークンとマスターキーから導くので、どこにも保存しない。
package iam

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// SessionTTL は認証情報の長さ。SDK は切れる前に自分で取り直す
const SessionTTL = time.Hour

var (
	ErrCredentials = errors.New("the security token included in the request is invalid")
	ErrExpired     = errors.New("the security token included in the request is expired")
)

// Session はだれが（Principal）どのロールで動いているか
type Session struct {
	Role string `json:"r"`
	// Principal は function/<名前> など
	Principal string `json:"p"`
	Expires   int64  `json:"e"`
}

type Credentials struct {
	AccessKeyID, SecretAccessKey, SessionToken string
	Expires                                    time.Time
}

// Issuer は認証情報を出し、確かめる
type Issuer struct {
	key []byte
	now func() time.Time
}

func NewIssuer(masterKey []byte, now func() time.Time) *Issuer {
	if now == nil {
		now = time.Now
	}
	// ほかの用途（バケットのトークンなど）の鍵と混ざらないよう、専用の鍵を導く
	return &Issuer{key: mac(masterKey, "iam:session:v1"), now: now}
}

func mac(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

func (i *Issuer) accessKey(token string) string {
	return "ASIA" + base32.StdEncoding.EncodeToString(mac(i.key, "access:"+token))[:16]
}

func (i *Issuer) secret(token string) string {
	return base64.RawStdEncoding.EncodeToString(mac(i.key, "secret:"+token))
}

func (i *Issuer) Issue(role, principal string) (Credentials, error) {
	exp := i.now().Add(SessionTTL).Truncate(time.Second)
	b, err := json.Marshal(Session{Role: role, Principal: principal, Expires: exp.Unix()})
	if err != nil {
		return Credentials{}, err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	token := payload + "." + base64.RawURLEncoding.EncodeToString(mac(i.key, "token:"+payload))
	return Credentials{AccessKeyID: i.accessKey(token), SecretAccessKey: i.secret(token), SessionToken: token, Expires: exp}, nil
}

// open はセッショントークンを確かめ、中身と秘密の鍵を返す
func (i *Issuer) open(accessKey, token string) (Session, string, error) {
	payload, sig, ok := strings.Cut(token, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if !ok || err != nil || !hmac.Equal(got, mac(i.key, "token:"+payload)) || !hmac.Equal([]byte(accessKey), []byte(i.accessKey(token))) {
		return Session{}, "", ErrCredentials
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	var s Session
	if err != nil || json.Unmarshal(b, &s) != nil {
		return Session{}, "", ErrCredentials
	}
	if i.now().Unix() >= s.Expires {
		return Session{}, "", ErrExpired
	}
	return s, i.secret(token), nil
}
