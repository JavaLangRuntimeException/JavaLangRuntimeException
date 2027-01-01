package iam

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	algorithm  = "AWS4-HMAC-SHA256"
	amzDate    = "20060102T150405Z"
	clockSkew  = 15 * time.Minute
	maxPresign = 15 * time.Minute

	headerToken   = "X-Amz-Security-Token"
	headerSHA     = "X-Amz-Content-Sha256"
	unsignedBody  = "UNSIGNED-PAYLOAD"
	streamingBody = "STREAMING-"
)

var (
	ErrMissing   = errors.New("missing authentication token")
	ErrSignature = errors.New("the request signature we calculated does not match the signature you provided")
)

// Verified は署名を確かめたリクエスト
type Verified struct {
	Session Session
	Service string
	// BodyHash は署名した人が言った本文のハッシュ。UNSIGNED-PAYLOAD・STREAMING-… なら、本文は署名に入っていない
	BodyHash string
}

func hexSum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// uriEncode は SigV4 の決まりのエンコード（RFC 3986。url.QueryEscape とは空白と ~ が違う）
func uriEncode(s string, slash bool) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || strings.IndexByte("-_.~", c) >= 0 || c == '/' && !slash {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteString(strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
	}
	return b.String()
}

func canonicalQuery(q url.Values) string {
	pairs := []string{}
	for k, vs := range q {
		if k == "X-Amz-Signature" {
			continue
		}
		for _, v := range vs {
			pairs = append(pairs, uriEncode(k, true)+"="+uriEncode(v, true))
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "&")
}

func canonicalHeader(r *http.Request, name string) string {
	switch name {
	case "host":
		return r.Host
	case "content-length":
		// Go は Content-Length を Header に入れない
		return strconv.FormatInt(r.ContentLength, 10)
	}
	vs := slices.Clone(r.Header.Values(name))
	for i, v := range vs {
		vs[i] = strings.Join(strings.Fields(v), " ")
	}
	return strings.Join(vs, ",")
}

// Verify は SigV4 の署名（Authorization ヘッダーか、署名付き URL）を確かめる。body は読み終えた本文。
// 本文が大きくて先に読めないとき（S3 の PUT）は nil を渡し、呼ぶ側が BodyHash と比べる
func (i *Issuer) Verify(r *http.Request, body []byte) (Verified, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return Verified{}, ErrSignature
	}
	var credential, signed, signature, date, token, bodyHash string
	life := clockSkew
	if auth := r.Header.Get("Authorization"); auth != "" {
		rest, ok := strings.CutPrefix(auth, algorithm+" ")
		if !ok {
			return Verified{}, ErrMissing
		}
		for _, part := range strings.Split(rest, ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch k {
			case "Credential":
				credential = v
			case "SignedHeaders":
				signed = v
			case "Signature":
				signature = v
			}
		}
		date, token, bodyHash = r.Header.Get("X-Amz-Date"), r.Header.Get(headerToken), r.Header.Get(headerSHA)
		if bodyHash == "" && body != nil {
			bodyHash = hexSum(body)
		}
		// 本文を署名に入れない送り方は、先に読めない S3 だけに認める
		if body != nil && bodyHash != hexSum(body) {
			return Verified{}, ErrSignature
		}
	} else if q.Get("X-Amz-Algorithm") == algorithm {
		credential, signed, signature, date, token = q.Get("X-Amz-Credential"), q.Get("X-Amz-SignedHeaders"), q.Get("X-Amz-Signature"), q.Get("X-Amz-Date"), q.Get(headerToken)
		sec, err := strconv.Atoi(q.Get("X-Amz-Expires"))
		limit := maxPresign
		if strings.Contains(credential, "/s3/") {
			// S3 の署名付き URL は 7 日まで。どちらにしても、認証情報の期限が先に来る
			limit = 7 * 24 * time.Hour
		}
		if err != nil || sec < 1 || time.Duration(sec)*time.Second > limit {
			return Verified{}, ErrSignature
		}
		life = time.Duration(sec) * time.Second
		if bodyHash = unsignedBody; len(body) == 0 && q.Get("X-Amz-Content-Sha256") == "" && !strings.Contains(credential, "/s3/") {
			bodyHash = hexSum(nil)
		}
	} else {
		return Verified{}, ErrMissing
	}

	scope := strings.Split(credential, "/")
	if len(scope) != 5 || scope[4] != "aws4_request" || token == "" || bodyHash == "" {
		return Verified{}, ErrCredentials
	}
	session, secret, err := i.open(scope[0], token)
	if err != nil {
		return Verified{}, err
	}
	at, err := time.Parse(amzDate, date)
	if err != nil || at.Format("20060102") != scope[1] {
		return Verified{}, ErrSignature
	}
	if now := i.now(); now.Before(at.Add(-clockSkew)) || !now.Before(at.Add(life)) {
		return Verified{}, ErrExpired
	}

	names := strings.Split(signed, ";")
	if !slices.Contains(names, "host") {
		return Verified{}, ErrSignature
	}
	// 署名に入っていない x-amz-* は、途中で足されたもの。黙って通さない
	for h := range r.Header {
		if n := strings.ToLower(h); strings.HasPrefix(n, "x-amz-") && !slices.Contains(names, n) {
			return Verified{}, ErrSignature
		}
	}
	var headers strings.Builder
	for _, n := range names {
		headers.WriteString(n + ":" + strings.TrimSpace(canonicalHeader(r, n)) + "\n")
	}
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	// S3 のほかは、パスを 2 回エンコードする決まり
	if scope[3] != "s3" {
		path = uriEncode(path, false)
	}
	canonical := strings.Join([]string{r.Method, path, canonicalQuery(q), headers.String(), signed, bodyHash}, "\n")
	toSign := strings.Join([]string{algorithm, date, strings.Join(scope[1:], "/"), hexSum([]byte(canonical))}, "\n")
	key := mac(mac(mac(mac([]byte("AWS4"+secret), scope[1]), scope[2]), scope[3]), "aws4_request")
	if !hmac.Equal([]byte(hex.EncodeToString(mac(key, toSign))), []byte(signature)) {
		return Verified{}, ErrSignature
	}
	return Verified{Session: session, Service: scope[3], BodyHash: bodyHash}, nil
}

// BodySigned は、本文のハッシュが署名に入っているか（呼ぶ側が、読みながら比べる）
func (v Verified) BodySigned() bool {
	return v.BodyHash != unsignedBody && !strings.HasPrefix(v.BodyHash, streamingBody)
}
