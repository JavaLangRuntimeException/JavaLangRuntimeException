package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

func TestGitHubHeads(t *testing.T) {
	sha := strings.Repeat("a", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, p, _ := r.BasicAuth(); p != "tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if r.URL.String() != "/me/shop.git/info/refs?service=git-upload-pack" {
			t.Errorf("url: %s", r.URL)
		}
		_, _ = fmt.Fprint(w, pkt("# service=git-upload-pack\n"), "0000", pkt(sha+" HEAD\x00multi_ack side-band\n"), pkt(sha+" refs/heads/feat/a\n"), pkt(sha+" refs/tags/v1\n"), "0000")
	}))
	defer srv.Close()
	g := NewGitHubHeads(srv.URL)
	got, err := g.Heads(context.Background(), "me/shop", "tok")
	if err != nil || len(got) != 1 || got["feat/a"] != sha {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := g.Heads(context.Background(), "me/shop", ""); err == nil || !strings.Contains(err.Error(), "トークン") {
		t.Fatalf("%v", err)
	}
	if _, err := parseRefs(strings.NewReader("<!DOCTYPE html>")); err == nil {
		t.Fatal("HTML を読めてしまう")
	}
}
