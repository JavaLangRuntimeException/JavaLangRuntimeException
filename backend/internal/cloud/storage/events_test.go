package storage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 送り先が止まっていても、再起動しても、変更の通知はなくならない
func TestEvents(t *testing.T) {
	dir, key := t.TempDir(), []byte("0123456789abcdef0123456789abcdef")
	open := func(send func(context.Context, Event) error) (*Store, func()) {
		s, err := New(dir, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Reconcile([]string{"in", "webapp-x"}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		if err := s.EnableEvents(ctx, send); err != nil {
			t.Fatal(err)
		}
		return s, cancel
	}
	do := func(s *Store, method, bucket, path, body string) {
		t.Helper()
		r := httptest.NewRequest(method, "/b/"+bucket+"/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+Token(key, bucket))
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("%s %s: %d", method, path, w.Code)
		}
	}
	tried := make(chan struct{}, 10)
	s, stop := open(func(context.Context, Event) error { tried <- struct{}{}; return errors.New("down") })
	do(s, "PUT", "in", "a/b.txt", "hello")
	do(s, "DELETE", "in", "a/b.txt", "")
	do(s, "PUT", "webapp-x", "sites/1/index.html", "x")
	<-tried
	stop()
	time.Sleep(50 * time.Millisecond)

	got := make(chan Event, 10)
	s, stop = open(func(_ context.Context, e Event) error { got <- e; return nil })
	defer stop()
	for _, want := range []Event{{Event: "created", Bucket: "in", Key: "a/b.txt", Size: 5}, {Event: "deleted", Bucket: "in", Key: "a/b.txt"}} {
		select {
		case e := <-got:
			if e.At.IsZero() {
				t.Fatal("時刻がない")
			}
			e.At = time.Time{}
			if e != want {
				t.Fatalf("%+v", e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("届かない")
		}
	}
	select {
	case e := <-got:
		t.Fatalf("余分: %+v", e)
	case <-time.After(100 * time.Millisecond):
	}
	// たまりのディレクトリは、バケットの一覧に出ない
	if b, _ := s.Buckets(); len(b) != 2 {
		t.Fatalf("%+v", b)
	}
}
