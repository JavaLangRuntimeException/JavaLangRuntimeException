package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

func TestSchedule(t *testing.T) {
	dsn := os.Getenv("CORE_TEST_DSN")
	if dsn == "" {
		t.Skip("CORE_TEST_DSN がない")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TABLE IF EXISTS schedules, schedule_runs"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var mu sync.Mutex
	calls, fail := 0, error(nil)
	make1 := func() *Service {
		return New(db, func(context.Context, string, service.ScheduleSpec, int64, int32) error {
			mu.Lock()
			defer mu.Unlock()
			calls++
			return fail
		}, slog.Default())
	}
	a, b := make1(), make1()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Minute)
	specs := map[string]service.ScheduleSpec{"job": service.ScheduleSpec{Expression: "rate(5 minutes)", Function: "work", MaxRetries: 1}.Normalize()}
	tick := func(at time.Time, s ...*Service) {
		t.Helper()
		var wg sync.WaitGroup
		for _, v := range s {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := v.Tick(ctx, at); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
	}
	want := func(n int, what string) {
		t.Helper()
		if calls != n {
			t.Errorf("%s: %d 回（%d のはず）", what, calls, n)
		}
	}
	for _, s := range []*Service{a, b} {
		if err := s.SetSchedules(ctx, now, specs); err != nil {
			t.Fatal(err)
		}
	}
	tick(now.Add(4*time.Minute), a)
	want(0, "まだ")
	tick(now.Add(5*time.Minute), a, b)
	tick(now.Add(5*time.Minute), a, b)
	want(1, "2 台でも 1 回")
	// 定義を読み直しても、数え直さない
	if err := a.SetSchedules(ctx, now.Add(6*time.Minute), specs); err != nil {
		t.Fatal(err)
	}
	st, err := a.Status(ctx)
	if err != nil || st["job"].NextMs != now.Add(10*time.Minute).UnixMilli() || len(st["job"].Runs) != 1 || st["job"].Runs[0].State != StateOK {
		t.Error(st, err)
	}
	// 止まっていたあいだの分は、まとめて 1 回。遅れすぎたら動かさない
	tick(now.Add(time.Hour), a)
	want(1, "遅れすぎ")
	if st, _ = a.Status(ctx); st["job"].Runs[0].State != StateSkipped {
		t.Error(st["job"].Runs)
	}
	// 失敗したら、決めた回数だけやり直す
	fail = errors.New("500")
	if err := a.RunNow(ctx, "job", now); err != nil {
		t.Fatal(err)
	}
	tick(time.Now(), a)
	want(2, "今すぐ")
	tick(time.Now(), a)
	want(2, "間をあける")
	tick(time.Now().Add(time.Minute), a)
	want(3, "やり直し")
	tick(time.Now().Add(time.Hour), a)
	if st, _ = a.Status(ctx); st["job"].Runs[len(st["job"].Runs)-1].State == "" {
		t.Error(st)
	}
	var failed int
	for _, r := range st["job"].Runs {
		if r.State == StateFailed && r.Attempts == 2 && r.Message == "500" {
			failed++
		}
	}
	if failed != 1 {
		t.Error(st["job"].Runs)
	}
	if err := a.SetSchedules(ctx, now, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ = a.Status(ctx); len(st) != 0 {
		t.Error(st)
	}
}
