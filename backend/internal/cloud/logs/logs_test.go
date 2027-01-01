package logs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("CORE_TEST_DSN")
	if dsn == "" {
		t.Skip("CORE_TEST_DSN がない")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("DROP TABLE IF EXISTS log_events, log_groups"); err != nil {
		t.Fatal(err)
	}
	s := NewStore(db)
	for range 2 {
		if err := s.Migrate(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func messages(list []Entry) string {
	out := []string{}
	for _, e := range list {
		out = append(out, e.Message)
	}
	return strings.Join(out, ",")
}

func TestSearch(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	now := time.Now().UnixMilli()
	lines := []Line{{AtMs: now - 3, Message: "GET /a 200"}, {AtMs: now - 2, Message: "GET /b 500\x00 Error"}, {AtMs: now - 1, Message: "POST /a error"}}
	if err := s.Append(ctx, "/functions/web", "pod", lines); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{"": "POST /a error,GET /b 500 Error,GET /a 200", "error": "POST /a error,GET /b 500 Error", "error -post": "GET /b 500 Error",
		`"/a 200"`: "GET /a 200", "%": "", "GET /a": "GET /a 200"} {
		if got, err := s.Search(ctx, Filter{Group: "/functions/web", Text: text}); err != nil || messages(got) != want {
			t.Errorf("%q: %q %v", text, messages(got), err)
		}
	}
	first, err := s.Search(ctx, Filter{Group: "/functions/web", Limit: 2})
	if err != nil || len(first) != 2 {
		t.Fatal(first, err)
	}
	if next, err := s.Search(ctx, Filter{Group: "/functions/web", Limit: 2, BeforeMs: first[1].AtMs, BeforeID: first[1].ID}); err != nil || messages(next) != "GET /a 200" {
		t.Error(messages(next), err)
	}
	if tail, err := s.Search(ctx, Filter{Group: "/functions/web", AfterID: first[1].ID}); err != nil || messages(tail) != "POST /a error" {
		t.Error(messages(tail), err)
	}
	// 行の上限と期限
	if err := s.Expire(ctx, time.Now(), 2); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Search(ctx, Filter{Group: "/functions/web"}); len(got) != 2 {
		t.Error(messages(got))
	}
	if err := s.Expire(ctx, time.Now().Add(Retention+time.Minute), MaxRows); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Groups(ctx); err != nil || len(g) != 1 || g[0].Lines != 0 {
		t.Error(g, err)
	}
}

type fakeSource struct {
	targets []Target
	out     string
	since   []time.Time
	err     error
}

func (f *fakeSource) LogTargets(context.Context) ([]Target, error) { return f.targets, nil }
func (f *fakeSource) PodLogs(_ context.Context, _ Target, since time.Time) ([]byte, error) {
	f.since = append(f.since, since)
	return []byte(f.out), f.err
}

func TestCollect(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	appended := 0
	s.OnAppend = func(_ context.Context, e []Entry) { appended += len(e) }
	at := time.Now().UTC().Truncate(time.Second)
	line := func(d time.Duration, m string) string { return at.Add(d).Format(time.RFC3339Nano) + " " + m + "\n" }
	src := &fakeSource{targets: []Target{{"/functions/web", "ns", "pod", "app"}}, out: line(1, "one") + line(1, "one") + line(2, "two")}
	c := &Collector{Store: s, Source: src}
	if err := c.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	// 同じ秒の行はまた来る。前に入れたものは増えない
	src.out += line(3, "three")
	if err := c.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	// 再起動しても、入れたところの続きから読む
	again := &Collector{Store: s, Source: src}
	if err := again.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Search(ctx, Filter{Group: "/functions/web"}); messages(got) != "three,two,one,one" || appended != 4 {
		t.Error(messages(got), appended)
	}
	if !src.since[0].IsZero() || src.since[1].IsZero() || src.since[2].IsZero() {
		t.Error(src.since)
	}
	src.err = errors.New("x")
	if c.Collect(ctx) == nil {
		t.Error("失敗を返していない")
	}
}

func TestPutLogEvents(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	now := time.Now()
	var asked []string
	do := func(op string, in any) (map[string]any, error) {
		b, _ := json.Marshal(in)
		out, err := s.Do(ctx, op, b, now, func(a, r string) error { asked = append(asked, a+" "+r); return nil })
		m, _ := out.(map[string]any)
		return m, err
	}
	ev := func(d time.Duration, m string) map[string]any {
		return map[string]any{"timestamp": now.Add(d).UnixMilli(), "message": m}
	}
	out, err := do("PutLogEvents", map[string]any{"logGroupName": "app", "logStreamName": "s", "logEvents": []any{ev(-15*24*time.Hour, "old"), ev(0, "ok"), ev(3*time.Hour, "future")}})
	if err != nil || out["rejectedLogEventsInfo"] == nil || asked[0] != "logs:PutLogEvents log-group/app" {
		t.Error(out, err, asked)
	}
	out, err = do("FilterLogEvents", map[string]any{"logGroupName": "app"})
	if err != nil || len(out["events"].([]map[string]any)) != 1 {
		t.Error(out, err)
	}
	if _, err := do("CreateLogGroup", map[string]any{"logGroupName": "app"}); err == nil || !strings.HasPrefix(err.Error(), "ResourceAlreadyExists") {
		t.Error(err)
	}
	denied := errors.New("denied")
	if _, err := s.Do(ctx, "PutLogEvents", []byte(`{"logGroupName":"app"}`), now, func(string, string) error { return denied }); !errors.Is(err, denied) {
		t.Error(err)
	}
}
