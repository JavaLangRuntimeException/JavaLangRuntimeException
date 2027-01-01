package iam

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// signed は本物の AWS SDK の署名を付けたリクエストを、サーバーが受け取った形にする
func signed(t *testing.T, c Credentials, method, url, service, body string, at time.Time, edit func(*http.Request)) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Amz-Target", "DynamoDB_20120810.GetItem")
	signer := v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = service == "s3" })
	if err := signer.SignHTTP(context.Background(), aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, SessionToken: c.SessionToken},
		req, hexSum([]byte(body)), service, "ap-northeast-1", at); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(req)
	}
	var wire bytes.Buffer
	if err := req.Write(&wire); err != nil {
		t.Fatal(err)
	}
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r; _, _ = io.Copy(io.Discard, r.Body) }))
	defer srv.Close()
	req.Body = io.NopCloser(strings.NewReader(body))
	host := req.URL.Host
	req.Host, req.URL.Host = host, strings.TrimPrefix(srv.URL, "http://")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return got
}

func TestVerifySDKSignature(t *testing.T) {
	now := time.Now()
	i := NewIssuer([]byte("master"), func() time.Time { return now })
	c, err := i.Issue("orders", "function/work")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct{ method, url, service, body string }{
		{"POST", "http://core:8080/", "dynamodb", `{"TableName":"orders"}`},
		{"GET", "http://core:8080/a%20b/c?x=1&y=a%20b&empty=&x=0", "logs", ""},
		{"PUT", "http://core:8080/site/%E5%86%99%E7%9C%9F%20(1)+2.png?partNumber=1", "s3", "data"},
	} {
		got, err := i.Verify(signed(t, c, r.method, r.url, r.service, r.body, now, nil), []byte(r.body))
		if err != nil || got.Session.Role != "orders" || got.Session.Principal != "function/work" || got.Service != r.service {
			t.Errorf("%s %s: %+v %v", r.method, r.url, got, err)
		}
	}
}

func TestVerifyRejects(t *testing.T) {
	now := time.Now()
	clock := now
	i := NewIssuer([]byte("master"), func() time.Time { return clock })
	c, _ := i.Issue("orders", "function/work")
	other, _ := NewIssuer([]byte("other"), nil).Issue("orders", "function/work")
	second, _ := i.Issue("admin", "function/other")
	mixed := Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, SessionToken: second.SessionToken}
	const url, body = "http://core:8080/", `{"TableName":"orders"}`
	for name, tc := range map[string]struct {
		creds Credentials
		edit  func(*http.Request)
		body  string
		at    time.Time
		want  error
	}{
		"本文を変えた":          {creds: c, body: `{"TableName":"users"}`, want: ErrSignature},
		"操作を変えた":          {creds: c, body: body, edit: func(r *http.Request) { r.Header.Set("X-Amz-Target", "DynamoDB_20120810.DeleteTable") }, want: ErrSignature},
		"署名のないヘッダーを足した":   {creds: c, body: body, edit: func(r *http.Request) { r.Header.Set("X-Amz-Extra", "1") }, want: ErrSignature},
		"行き先を変えた":         {creds: c, body: body, edit: func(r *http.Request) { r.URL.RawQuery = "a=1" }, want: ErrSignature},
		"ほかの鍵で出した":        {creds: other, body: body, want: ErrCredentials},
		"ほかのロールのトークンと混ぜた": {creds: mixed, body: body, want: ErrCredentials},
		"古い署名":            {creds: c, body: body, at: now.Add(-20 * time.Minute), want: ErrExpired},
		"署名がない":           {creds: c, body: body, edit: func(r *http.Request) { r.Header.Del("Authorization") }, want: ErrMissing},
	} {
		if tc.at.IsZero() {
			tc.at = now
		}
		if _, err := i.Verify(signed(t, tc.creds, "POST", url, "dynamodb", body, tc.at, tc.edit), []byte(tc.body)); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// 認証情報の期限が切れた
	clock = now.Add(SessionTTL + time.Second)
	if _, err := i.Verify(signed(t, c, "POST", url, "dynamodb", body, clock, nil), []byte(body)); !errors.Is(err, ErrExpired) {
		t.Errorf("期限切れ: %v", err)
	}
}

// RDS の IAM 認証のトークン（署名付き URL）
func TestVerifyPresigned(t *testing.T) {
	now := time.Now()
	i := NewIssuer([]byte("master"), func() time.Time { return now })
	c, _ := i.Issue("orders", "function/work")
	presign := func(expires string) *http.Request {
		req, _ := http.NewRequest("GET", "http://proxy:5432/?Action=connect&DBUser=main&X-Amz-Expires="+expires, nil)
		u, _, err := v4.NewSigner().PresignHTTP(context.Background(), aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, SessionToken: c.SessionToken},
			req, hexSum(nil), "rds-db", "ap-northeast-1", now)
		if err != nil {
			t.Fatal(err)
		}
		out, err := http.NewRequest("GET", u, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got, err := i.Verify(presign("900"), nil); err != nil || got.Service != "rds-db" {
		t.Fatalf("%+v %v", got, err)
	}
	tampered := presign("900")
	tampered.URL.RawQuery = strings.Replace(tampered.URL.RawQuery, "DBUser=main", "DBUser=admin", 1)
	if _, err := i.Verify(tampered, nil); !errors.Is(err, ErrSignature) {
		t.Errorf("DBUser を変えた: %v", err)
	}
	if _, err := i.Verify(presign("86400"), nil); !errors.Is(err, ErrSignature) {
		t.Errorf("長すぎる期限: %v", err)
	}
	now = now.Add(16 * time.Minute)
	if _, err := i.Verify(presign("900"), nil); err != nil {
		t.Errorf("新しいトークン: %v", err)
	}
}
