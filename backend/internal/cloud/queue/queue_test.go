package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/invoker"
)

// newStore は本物の PostgreSQL（QUEUE_TEST_DSN）につなぐ。なければ飛ばす
func newStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("QUEUE_TEST_DSN")
	if dsn == "" {
		t.Skip("QUEUE_TEST_DSN がない")
	}
	s, err := NewStore(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DROP TABLE IF EXISTS messages"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Migrate(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestStore(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	recv := func(n int, vis time.Duration) []Message {
		t.Helper()
		l, err := s.Receive(ctx, "q", n, vis, 2)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	for _, b := range []string{"a", "b", "c"} {
		if _, err := s.Send(ctx, "q", []byte(b), "text/plain", "", 0); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = s.Send(ctx, "other", []byte("x"), "", "", 0)
	_, _ = s.Send(ctx, "q", []byte("later"), "", "", time.Hour)
	got := recv(2, time.Minute)
	if len(got) != 2 || got[0].Receives != 1 || got[0].Receipt == got[1].Receipt {
		t.Fatalf("%+v", got)
	}
	if rest := recv(10, 100*time.Millisecond); len(rest) != 1 || string(rest[0].Body) != "c" {
		t.Fatalf("%+v", rest)
	}
	if err := s.Delete(ctx, "other", got[0].Receipt); !errors.Is(err, ErrReceipt) {
		t.Fatalf("ほかのキューから消せた: %v", err)
	}
	if err := s.Delete(ctx, "q", got[0].Receipt); err != nil {
		t.Fatal(err)
	}
	// 失敗に数えないやり直しは、回数が戻る
	if err := s.Retry(ctx, "q", got[1].Receipt, "busy", 0, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	// 時間切れの c と、戻した b が、また届く
	again := recv(10, 50*time.Millisecond)
	if len(again) != 2 {
		t.Fatalf("%+v", again)
	}
	for _, m := range again {
		if want := map[string]int32{"b": 1, "c": 2}[string(m.Body)]; m.Receives != want {
			t.Fatalf("%s: %d", m.Body, m.Receives)
		}
	}
	time.Sleep(100 * time.Millisecond)
	// 2 回で消えなかった c は、失敗した置き場へ。古い receipt は使えない
	if l := recv(10, time.Minute); len(l) != 1 || string(l[0].Body) != "b" {
		t.Fatalf("%+v", l)
	}
	st, err := s.Stats(ctx)
	if err != nil || st["q"] != (Stats{Visible: 1, InFlight: 1, Dead: 1, OldestMs: st["q"].OldestMs}) || st["q"].OldestMs == 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if d, _ := s.Peek(ctx, "q", true, 5); len(d) != 1 || d[0].LastError == "" {
		t.Fatalf("%+v", d)
	}
	if n, err := s.Redrive(ctx, "q"); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if l := recv(10, time.Minute); len(l) != 1 || l[0].Receives != 1 {
		t.Fatalf("%+v", l)
	}
	if n, _ := s.Expire(ctx, "q", time.Hour); n != 0 {
		t.Fatalf("新しいものが消えた: %d", n)
	}
	if n, _ := s.Purge(ctx, "q", false); n != 3 {
		t.Fatalf("%d", n)
	}
}

// 入れる → 関数を呼ぶ → 失敗はやり直し・決めた回数で失敗の置き場へ → やり直す、の全部を通す
func TestDispatch(t *testing.T) {
	store := newStore(t)
	secret := []byte("0123456789abcdef0123456789abcdef")
	var fail, calls, running, peak atomic.Int32
	// API Gateway のまね。署名が合わないものは受けない
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := invoker.Verify(secret, r.Header.Get(invoker.HeaderVia), r.Host, time.Now())
		if !ok || v.Kind != invoker.ViaEvent || r.Header.Get(service.HeaderFunction) != "work" || r.URL.Path != "/run" || r.Header.Get(invoker.HeaderEventQueue) != "jobs" {
			t.Errorf("%v %v", r.URL, r.Header)
		}
		if n := running.Add(1); n > peak.Load() {
			peak.Store(n)
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		calls.Add(1)
		if fail.Load() == 1 {
			http.Error(w, "boom", 500)
		}
		if fail.Load() == 2 {
			w.Header().Set(invoker.HeaderReason, invoker.ReasonCapacity)
			w.WriteHeader(503)
		}
	}))
	defer gw.Close()
	u, _ := url.Parse(gw.URL)
	spec := service.QueueSpec{MaxReceives: 1, Trigger: &service.QueueTrigger{Function: "work", Path: "/run", Concurrency: 2},
		Sources: []service.QueueSource{{Bucket: "in", Prefix: "img/", Events: []string{"created"}}}}
	svc := New(Config{Store: store, Token: func(s string) string { return "t-" + s }, Invoke: GatewayInvoker(u, secret, http.DefaultClient),
		Queues: func(context.Context) ([]service.QueueObject, error) {
			return []service.QueueObject{{Name: "jobs", Spec: spec}, {Name: "pull", Spec: service.QueueSpec{}}}, nil
		}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); svc.Run(ctx) }()
	defer func() { cancel(); <-done }()
	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()
	call := func(method, path, scope, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer t-"+scope)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		out := map[string]any{}
		_ = json.Unmarshal(b, &out)
		return res.StatusCode, out
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 200 {
			if ok() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("%s: 待っても起きない", what)
	}
	stats := func() Stats { st, _ := store.Stats(ctx); return st["jobs"] }
	until("読み込み", func() bool { return svc.Ready(ctx) == nil })

	// トークンは、そのキューのものだけ
	if c, _ := call("POST", "/q/jobs", "queue:pull", "x"); c != 401 {
		t.Fatalf("%d", c)
	}
	if c, _ := call("GET", "/admin/stats", "queue:jobs", ""); c != 401 {
		t.Fatalf("%d", c)
	}
	if c, _ := call("POST", "/q/jobs", "queue:jobs", strings.Repeat("x", MaxMessageBytes+1)); c != 413 {
		t.Fatalf("%d", c)
	}
	for range 6 {
		if c, _ := call("POST", "/q/jobs", "queue:jobs", `{"n":1}`); c != 202 {
			t.Fatalf("%d", c)
		}
	}
	until("6 件の処理", func() bool { return calls.Load() == 6 && stats() == Stats{} })
	if peak.Load() != 2 {
		t.Fatalf("同時に %d", peak.Load())
	}
	// バケットの変更。合わないものは入らない
	for _, k := range []string{"img/a.png", "doc/a.png"} {
		if c, _ := call("POST", "/admin/events/storage", AdminScope, `{"event":"created","bucket":"in","key":"`+k+`"}`); c != 204 {
			t.Fatalf("%d", c)
		}
	}
	until("バケットの変更", func() bool { return calls.Load() == 7 && stats() == Stats{} })
	// 失敗 → 置き場 → やり直す
	fail.Store(1)
	call("POST", "/q/jobs", "queue:jobs", "x")
	until("失敗の置き場", func() bool { return stats().Dead == 1 })
	if d, _ := store.Peek(ctx, "jobs", true, 1); !strings.Contains(d[0].LastError, "HTTP 500 boom") {
		t.Fatalf("%+v", d)
	}
	fail.Store(0)
	if c, o := call("POST", "/admin/q/jobs/redrive", AdminScope, ""); c != 200 || o["count"] != float64(1) {
		t.Fatalf("%d %v", c, o)
	}
	until("やり直し", func() bool { return stats() == Stats{} })
	// メモリが足りなくて断られたものは、失敗に数えない
	fail.Store(2)
	n := calls.Load()
	call("POST", "/q/jobs", "queue:jobs", "x")
	until("混んでいる", func() bool { return calls.Load() == n+1 && stats().Visible == 1 })
	if stats().Dead != 0 {
		t.Fatal("混んでいるだけで、失敗の置き場に入った")
	}

	// 自分で取り出す: 待っているあいだに入ったら、すぐ返る
	go func() { time.Sleep(200 * time.Millisecond); call("POST", "/q/pull", "queue:pull", "hi") }()
	at := time.Now()
	_, o := call("POST", "/q/pull/receive?wait=10", "queue:pull", "")
	list, _ := o["messages"].([]any)
	if len(list) != 1 || time.Since(at) > 3*time.Second {
		t.Fatalf("%v %s", o, time.Since(at))
	}
	m := list[0].(map[string]any)
	if c, _ := call("DELETE", "/q/pull/messages/"+m["receipt"].(string), "queue:pull", ""); m["body"] != "hi" || c != 204 {
		t.Fatalf("%v %d", m, c)
	}
}

func TestBackoff(t *testing.T) {
	for n, want := range map[int32]time.Duration{1: 5 * time.Second, 2: 10 * time.Second, 3: 20 * time.Second, 20: 15 * time.Minute} {
		if got := backoff(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
}
