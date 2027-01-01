// Package scheduler は EventBridge Scheduler にあたるもの。決まった時刻に、関数を呼ぶかキューに入れる。
// 次の時刻は PostgreSQL に置き、動かす前に「次」へ進める。2 台になっても 1 回しか動かさず、止まっていたあいだの分は 1 回にまとめる
package scheduler

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

const (
	// Grace より遅れた回は動かさない（長く止まっていたあとに、昔の「毎朝 9 時」を夜中に動かさない）
	Grace = 15 * time.Minute
	// 履歴に残す回数
	keepRuns = 50
)

// Run は動かした 1 回
type Run struct {
	ID       int64  `json:"id"`
	AtMs     int64  `json:"atMs"`
	Attempts int32  `json:"attempts"`
	State    string `json:"state"`
	Message  string `json:"message"`
}

const (
	StateOK      = "ok"
	StateFailed  = "failed"
	StateWaiting = "waiting"
	StateSkipped = "skipped"
)

type Status struct {
	NextMs int64 `json:"nextMs"`
	Runs   []Run `json:"runs"`
}

// Invoke は行き先に 1 回渡す
type Invoke func(ctx context.Context, name string, spec service.ScheduleSpec, runID int64, attempt int32) error

type Service struct {
	db     *sql.DB
	invoke Invoke
	log    *slog.Logger
	mu     sync.RWMutex
	specs  map[string]service.ScheduleSpec
}

func New(db *sql.DB, invoke Invoke, log *slog.Logger) *Service {
	return &Service{db: db, invoke: invoke, log: log, specs: map[string]service.ScheduleSpec{}}
}

func (s *Service) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schedules (name text PRIMARY KEY, definition text NOT NULL, started_at timestamptz NOT NULL, next_at timestamptz);
CREATE TABLE IF NOT EXISTS schedule_runs (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL, at timestamptz NOT NULL, attempts int NOT NULL DEFAULT 0,
  state text NOT NULL, message text NOT NULL DEFAULT '', retry_at timestamptz);
CREATE INDEX IF NOT EXISTS schedule_runs_name ON schedule_runs (name, id DESC);
CREATE INDEX IF NOT EXISTS schedule_runs_retry ON schedule_runs (retry_at) WHERE retry_at IS NOT NULL;`)
	return err
}

// SetSchedules は定義を入れ替える。式・タイムゾーンが変わった・止めていたのを戻したものは、今から数え直す
func (s *Service) SetSchedules(ctx context.Context, now time.Time, specs map[string]service.ScheduleSpec) error {
	s.mu.Lock()
	s.specs = specs
	s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT name, definition FROM schedules`)
	if err != nil {
		return err
	}
	defer rows.Close()
	have := map[string]string{}
	for rows.Next() {
		var n, d string
		if err := rows.Scan(&n, &d); err != nil {
			return err
		}
		have[n] = d
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for n := range have {
		if _, ok := specs[n]; !ok {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM schedules WHERE name = $1`, n); err != nil {
				return err
			}
			if _, err := s.db.ExecContext(ctx, `DELETE FROM schedule_runs WHERE name = $1`, n); err != nil {
				return err
			}
		}
	}
	for n, spec := range specs {
		def := fmt.Sprintf("%s|%s|%v", spec.Expression, spec.TimeZone, spec.Paused)
		if have[n] == def {
			continue
		}
		var next sql.NullTime
		if p, err := service.ParseSchedule(spec.Expression, spec.TimeZone); err == nil && !spec.Paused {
			next.Time, next.Valid = p.Next(now, now)
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schedules (name, definition, started_at, next_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (name) DO UPDATE SET definition = excluded.definition, started_at = excluded.started_at, next_at = excluded.next_at`, n, def, now, next); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) spec(name string) (service.ScheduleSpec, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.specs[name]
	return v, ok
}

// Tick は来た時刻のものを動かし、失敗したものをやり直す
func (s *Service) Tick(ctx context.Context, now time.Time) error {
	rows, err := s.db.QueryContext(ctx, `SELECT name, started_at, next_at FROM schedules WHERE next_at <= $1`, now)
	if err != nil {
		return err
	}
	type due struct {
		name        string
		start, next time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.name, &d.start, &d.next); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, d := range list {
		spec, ok := s.spec(d.name)
		if !ok {
			continue
		}
		p, err := service.ParseSchedule(spec.Expression, spec.TimeZone)
		if err != nil {
			continue
		}
		var next sql.NullTime
		next.Time, next.Valid = p.Next(now, d.start)
		if err := s.claim(ctx, d.name, d.next, next, now); err != nil {
			return err
		}
	}
	return s.runWaiting(ctx, now)
}

// claim は次の時刻へ進め、今回の分を 1 つ作る（同じ取引の中。進められた 1 台だけが作る）
func (s *Service) claim(ctx context.Context, name string, at time.Time, next sql.NullTime, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE schedules SET next_at = $3 WHERE name = $1 AND next_at = $2`, name, at, next)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	state, message, retry := StateWaiting, "", sql.NullTime{Time: now, Valid: true}
	if now.Sub(at) > Grace {
		state, message, retry = StateSkipped, "止まっていたあいだに時刻を過ぎたので、動かしませんでした", sql.NullTime{}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schedule_runs (name, at, state, message, retry_at) VALUES ($1, $2, $3, $4, $5)`, name, at, state, message, retry); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_runs WHERE name = $1 AND retry_at IS NULL AND id NOT IN (SELECT id FROM schedule_runs WHERE name = $1 ORDER BY id DESC LIMIT $2)`, name, keepRuns); err != nil {
		return err
	}
	return tx.Commit()
}

// RunNow は時刻を待たずに 1 回動かす（画面の「今すぐ動かす」）
func (s *Service) RunNow(ctx context.Context, name string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO schedule_runs (name, at, state, retry_at) VALUES ($1, $2, 'waiting', $2)`, name, now)
	return err
}

// callTimeout は 1 回の呼び出しを待つ長さ。取り出した分は lease のあいだ、ほかから見えない
const (
	callTimeout = 2 * time.Minute
	lease       = 3 * time.Minute
)

func backoff(attempt int32) time.Duration {
	d := 30 * time.Second
	for i := int32(1); i < attempt && d < 15*time.Minute; i++ {
		d *= 2
	}
	return min(d, 15*time.Minute)
}

func (s *Service) runWaiting(ctx context.Context, now time.Time) error {
	rows, err := s.db.QueryContext(ctx, `UPDATE schedule_runs SET attempts = attempts + 1, retry_at = $2 WHERE id IN (
  SELECT id FROM schedule_runs WHERE retry_at <= $1 ORDER BY retry_at LIMIT 20 FOR UPDATE SKIP LOCKED) RETURNING id, name, attempts`, now, now.Add(lease))
	if err != nil {
		return err
	}
	type job struct {
		id      int64
		name    string
		attempt int32
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.id, &j.name, &j.attempt); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, j := range jobs {
		spec, ok := s.spec(j.name)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			callCtx, cancel := context.WithTimeout(ctx, callTimeout)
			err := s.invoke(callCtx, j.name, spec, j.id, j.attempt)
			cancel()
			state, message, retry := StateOK, "", sql.NullTime{}
			if err != nil {
				state, message = StateFailed, err.Error()
				if j.attempt <= spec.MaxRetries {
					state, retry = StateWaiting, sql.NullTime{Time: time.Now().Add(backoff(j.attempt)), Valid: true}
				}
				s.log.Warn("schedule failed", "schedule", j.name, "attempt", j.attempt, "error", err)
			}
			if len(message) > 500 {
				message = strings.ToValidUTF8(message[:500], "")
			}
			// 止めているあいだでも、結果は書き切る
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if _, err := s.db.ExecContext(ctx, `UPDATE schedule_runs SET state = $2, message = $3, retry_at = $4 WHERE id = $1`, j.id, state, message, retry); err != nil {
				s.log.Error("schedule result was not saved", "schedule", j.name, "error", err)
			}
		}()
	}
	wg.Wait()
	return nil
}

func (s *Service) Status(ctx context.Context) (map[string]Status, error) {
	out := map[string]Status{}
	rows, err := s.db.QueryContext(ctx, `SELECT name, coalesce((extract(epoch FROM next_at) * 1000)::bigint, 0) FROM schedules`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		st := Status{Runs: []Run{}}
		if err := rows.Scan(&n, &st.NextMs); err != nil {
			return nil, err
		}
		out[n] = st
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	runs, err := s.db.QueryContext(ctx, `SELECT name, id, (extract(epoch FROM at) * 1000)::bigint, attempts, state, message FROM (
  SELECT *, row_number() OVER (PARTITION BY name ORDER BY id DESC) n FROM schedule_runs) t WHERE n <= 20 ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer runs.Close()
	for runs.Next() {
		var n string
		var r Run
		if err := runs.Scan(&n, &r.ID, &r.AtMs, &r.Attempts, &r.State, &r.Message); err != nil {
			return nil, err
		}
		if st, ok := out[n]; ok {
			st.Runs = append(st.Runs, r)
			out[n] = st
		}
	}
	return out, runs.Err()
}
