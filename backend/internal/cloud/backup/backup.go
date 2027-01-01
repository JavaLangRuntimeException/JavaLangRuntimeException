// Package backup は RDS のスナップショットにあたるもの。pg_dump でデータベースを 1 つのファイルにし、専用のボリュームに置く。
//   - とる・戻すのは、管理者ではなく、そのデータベースのユーザー（ほかのデータベースには触れない）
//   - 戻す先は、いつも新しいデータベース。今あるものを上書きしない（AWS の RDS と同じ）
//   - 毎日とったものは決めた日数で消える。手でとったものは、消すまで残る
package backup

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

const (
	StateCreating  = "creating"
	StateAvailable = "available"
	StateFailed    = "failed"

	KindManual    = "manual"
	KindAutomatic = "automatic"

	AdminScope = "backup:*"

	jobTimeout = 30 * time.Minute
	// minFree より空きがなければ、とらない（ディスクを埋めて、ほかを止めない）
	minFree    = 2 << 30
	maxManual  = 20
	restoreTry = 10 * time.Minute
)

// Snapshot はとったもの 1 つ（<ID>.json に置く。中身は <ID>.dump）
type Snapshot struct {
	ID       string `json:"id"`
	Database string `json:"database"`
	Kind     string `json:"kind"`
	State    string `json:"state"`
	AtMs     int64  `json:"atMs"`
	Bytes    int64  `json:"bytes"`
	Message  string `json:"message,omitempty"`
}

// Restore は戻す作業 1 つ
type Restore struct {
	Snapshot string `json:"snapshot"`
	Target   string `json:"target"`
	State    string `json:"state"`
	AtMs     int64  `json:"atMs"`
	Message  string `json:"message,omitempty"`
}

type Config struct {
	Dir string
	// DSN はデータベースの名前 → そのユーザーでつなぐ URL
	DSN func(name string) string
	// Policies は自動でとる決まり（データベースの名前 → 決まり）。Databases は今ある PostgreSQL のデータベース
	Policies   func(ctx context.Context) (map[string]service.SnapshotSpec, []string, error)
	AdminToken string
	Now        func() time.Time
	Log        *slog.Logger
	// Free はボリュームの空き（テストで差し替える）
	Free func(dir string) (int64, error)
}

type Service struct {
	c    Config
	jobs chan func(ctx context.Context)
	mu   sync.Mutex
	// pending は作業待ちか作業中のもの（同じデータベースを重ねてとらない）
	pending  map[string]bool
	restores map[string]Restore
	loc      *time.Location
}

func freeBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func New(c Config) (*Service, error) {
	c.Now = cmpFunc(c.Now, time.Now)
	c.Log = cmp.Or(c.Log, slog.Default())
	if c.Free == nil {
		c.Free = freeBytes
	}
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		return nil, err
	}
	s := &Service{c: c, jobs: make(chan func(context.Context), 64), pending: map[string]bool{}, restores: map[string]Restore{}, loc: loc}
	// 途中で止まったもの（再起動）は、失敗にして書きかけを消す
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	for _, v := range list {
		if v.State == StateCreating {
			v.State, v.Message = StateFailed, "とっている途中で止まりました"
			_ = os.Remove(s.file(v.ID, ".dump.part"))
			if err := s.save(v); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

func cmpFunc(a, b func() time.Time) func() time.Time {
	if a != nil {
		return a
	}
	return b
}

var idRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

func (s *Service) file(id, ext string) string { return filepath.Join(s.c.Dir, id+ext) }

func (s *Service) save(v Snapshot) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := s.file(v.ID, ".json.part")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file(v.ID, ".json"))
}

func (s *Service) get(id string) (Snapshot, error) {
	var v Snapshot
	if !idRe.MatchString(id) {
		return v, fs.ErrNotExist
	}
	b, err := os.ReadFile(s.file(id, ".json"))
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(b, &v)
}

// List は新しい順
func (s *Service) List() ([]Snapshot, error) {
	files, err := filepath.Glob(filepath.Join(s.c.Dir, "*.json"))
	if err != nil {
		return nil, err
	}
	out := []Snapshot{}
	for _, f := range files {
		v, err := s.get(strings.TrimSuffix(filepath.Base(f), ".json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			s.c.Log.Warn("snapshot record is broken", "file", f, "error", err)
			continue
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return cmp.Or(cmp.Compare(b.AtMs, a.AtMs), cmp.Compare(b.ID, a.ID)) })
	return out, nil
}

// ErrRequest は利用者に見せる理由
type ErrRequest string

func (e ErrRequest) Error() string { return string(e) }

func (s *Service) enqueue(job func(context.Context)) error {
	select {
	case s.jobs <- job:
		return nil
	default:
		return ErrRequest("ほかの作業がたまっています。少し待ってください")
	}
}

// Create はスナップショットを 1 つとり始める
func (s *Service) Create(database, kind string) (Snapshot, error) {
	now := s.c.Now()
	r := make([]byte, 3)
	if _, err := rand.Read(r); err != nil {
		return Snapshot{}, err
	}
	v := Snapshot{ID: fmt.Sprintf("%s-%s-%s", database, now.UTC().Format("20060102-150405"), hex.EncodeToString(r)), Database: database, Kind: kind, State: StateCreating, AtMs: now.UnixMilli()}
	if !service.ValidName(database) || !idRe.MatchString(v.ID) {
		return v, ErrRequest("データベースの名前が正しくありません")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending[database] {
		return v, ErrRequest("このデータベースは、今とっているところです")
	}
	if kind == KindManual {
		list, err := s.List()
		if err != nil {
			return v, err
		}
		n := 0
		for _, o := range list {
			if o.Kind == KindManual {
				n++
			}
		}
		if n >= maxManual {
			return v, ErrRequest(fmt.Sprintf("手でとったスナップショットは %d 個までです。いらないものを消してください", maxManual))
		}
	}
	if free, err := s.c.Free(s.c.Dir); err != nil {
		return v, err
	} else if free < minFree {
		return v, ErrRequest("スナップショットを置く場所の空きが足りません")
	}
	if err := s.save(v); err != nil {
		return v, err
	}
	s.pending[database] = true
	err := s.enqueue(func(ctx context.Context) {
		defer func() { s.mu.Lock(); delete(s.pending, database); s.mu.Unlock() }()
		s.dump(ctx, v)
	})
	if err != nil {
		delete(s.pending, database)
		_ = os.Remove(s.file(v.ID, ".json"))
	}
	return v, err
}

// run は PostgreSQL の道具を動かす。接続先は環境変数で渡す（引数はほかのプロセスから見える）
func (s *Service) run(ctx context.Context, dsn string, stdin io.Reader, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	cfg, err := service.PostgresEnv(dsn)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=/tmp", "PGCONNECT_TIMEOUT=10"}, cfg...)
	cmd.Stdin = stdin
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.Discard, &out
	if err := cmd.Run(); err != nil {
		m := strings.TrimSpace(strings.ToValidUTF8(out.String(), "?"))
		if len(m) > 400 {
			m = strings.ToValidUTF8(m[len(m)-400:], "")
		}
		return fmt.Errorf("%s: %w: %s", name, err, m)
	}
	return nil
}

func (s *Service) dump(ctx context.Context, v Snapshot) {
	part := s.file(v.ID, ".dump.part")
	// custom 形式: 圧縮済みで、pg_restore で戻せる。ほかのユーザーのことは書かない
	err := s.run(ctx, s.c.DSN(v.Database), nil, "pg_dump", "--format=custom", "--no-owner", "--no-acl", "--lock-wait-timeout=30s", "--file="+part)
	if err == nil {
		// 中身の目次を読めることを確かめてから「使える」にする
		err = s.run(ctx, s.c.DSN(v.Database), nil, "pg_restore", "--list", part)
	}
	if err == nil {
		err = os.Rename(part, s.file(v.ID, ".dump"))
	}
	if err == nil {
		var info os.FileInfo
		if info, err = os.Stat(s.file(v.ID, ".dump")); err == nil {
			v.State, v.Bytes = StateAvailable, info.Size()
		}
	}
	if err != nil {
		_ = os.Remove(part)
		v.State, v.Message = StateFailed, err.Error()
		s.c.Log.Error("snapshot failed", "snapshot", v.ID, "error", err)
	}
	if err := s.save(v); err != nil {
		s.c.Log.Error("snapshot record was not saved", "snapshot", v.ID, "error", err)
	}
}

func (s *Service) Delete(id string) error {
	v, err := s.get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.State == StateCreating && s.pending[v.Database] {
		return ErrRequest("とっている途中のものは消せません")
	}
	for _, r := range s.restores {
		if r.Snapshot == id && r.State == StateCreating {
			return ErrRequest("今、戻すのに使っています")
		}
	}
	if err := os.Remove(s.file(id, ".dump")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Remove(s.file(id, ".json"))
}

// Restore は新しいデータベース（コントローラーが作るのを待つ）に戻す
func (s *Service) Restore(id, target string) error {
	v, err := s.get(id)
	if err != nil {
		return err
	}
	if v.State != StateAvailable {
		return ErrRequest("このスナップショットは使えません")
	}
	if !service.ValidName(target) || target == v.Database {
		return ErrRequest("戻す先は、新しいデータベースの名前にしてください")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.restores[target].State == StateCreating {
		return ErrRequest("このデータベースには、今戻しているところです")
	}
	r := Restore{Snapshot: id, Target: target, State: StateCreating, AtMs: s.c.Now().UnixMilli()}
	s.restores[target] = r
	err = s.enqueue(func(ctx context.Context) {
		err := s.restore(ctx, id, target)
		r.State = StateAvailable
		if err != nil {
			r.State, r.Message = StateFailed, err.Error()
			s.c.Log.Error("restore failed", "snapshot", id, "target", target, "error", err)
		}
		s.mu.Lock()
		s.restores[target] = r
		s.mu.Unlock()
	})
	if err != nil {
		delete(s.restores, target)
	}
	return err
}

func (s *Service) restore(ctx context.Context, id, target string) error {
	dsn := s.c.DSN(target)
	deadline := time.Now().Add(restoreTry)
	for {
		// 空のデータベースにだけ戻す（表が 1 つでもあれば、だれかが使い始めている）
		err := s.run(ctx, dsn, nil, "psql", "--no-psqlrc", "--quiet", "--set=ON_ERROR_STOP=1", "--command=DO $$ BEGIN IF EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%') THEN RAISE EXCEPTION 'database is not empty'; END IF; END $$")
		if err == nil {
			break
		}
		if strings.Contains(err.Error(), "database is not empty") {
			return ErrRequest("戻す先のデータベースが空ではありません")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("戻す先のデータベースができませんでした: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	// 途中で失敗したら、何もなかったことにする
	return s.run(ctx, dsn, nil, "pg_restore", "--no-owner", "--no-acl", "--exit-on-error", "--single-transaction", "--dbname="+service.PostgresIdent(target), s.file(id, ".dump"))
}

// Tick は時刻の来たデータベースをとり、古くなった自動のものを消す
func (s *Service) Tick(ctx context.Context) error {
	policies, _, err := s.c.Policies(ctx)
	if err != nil {
		return err
	}
	list, err := s.List()
	if err != nil {
		return err
	}
	now := s.c.Now().In(s.loc)
	var errs []error
	for name, p := range policies {
		due := time.Date(now.Year(), now.Month(), now.Day(), int(p.Hour), 0, 0, 0, s.loc)
		if now.Before(due) {
			due = due.AddDate(0, 0, -1)
		}
		last, ok, tries := int64(0), false, 0
		for _, v := range list {
			if v.Database != name || v.Kind != KindAutomatic || v.AtMs < due.UnixMilli() {
				continue
			}
			last, tries = max(last, v.AtMs), tries+1
			ok = ok || v.State != StateFailed
		}
		// 失敗したら 30 分おきに 3 回まで。決まりを作った直後の、過ぎた時刻の分（6 時間より前）はとらない
		if ok || tries >= 3 || now.Sub(time.UnixMilli(last)) < 30*time.Minute || now.Sub(due) > 6*time.Hour {
			continue
		}
		if _, err := s.Create(name, KindAutomatic); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	for _, v := range list {
		if v.Kind != KindAutomatic {
			continue
		}
		days := int32(7)
		if p, ok := policies[v.Database]; ok {
			days = p.RetentionDays
		}
		if now.Sub(time.UnixMilli(v.AtMs)) > time.Duration(days)*24*time.Hour {
			if err := s.Delete(v.ID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// Run は作業を 1 つずつ動かし、毎分、時刻を見る
func (s *Service) Run(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				s.c.Log.Warn("automatic snapshots failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.jobs:
			job(ctx)
		}
	}
}

// Handler はコンソールの API だけが使う口
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json")
		var e ErrRequest
		switch {
		case err == nil:
			_ = json.NewEncoder(w).Encode(v)
			return
		case errors.As(err, &e):
			w.WriteHeader(http.StatusBadRequest)
		case errors.Is(err, fs.ErrNotExist):
			w.WriteHeader(http.StatusBadRequest)
			e = "スナップショットがありません"
		default:
			s.c.Log.Error("backup failed", "error", err)
			w.WriteHeader(http.StatusInternalServerError)
			e = "スナップショットを扱えません"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"message": string(e)})
	}
	mux.HandleFunc("GET /admin/snapshots", func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.List()
		free, ferr := s.c.Free(s.c.Dir)
		s.mu.Lock()
		restores := []Restore{}
		for _, r := range s.restores {
			restores = append(restores, r)
		}
		s.mu.Unlock()
		slices.SortFunc(restores, func(a, b Restore) int { return cmp.Compare(b.AtMs, a.AtMs) })
		reply(w, map[string]any{"snapshots": list, "restores": restores, "freeBytes": free}, errors.Join(err, ferr))
	})
	mux.HandleFunc("POST /admin/snapshots", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Create(r.URL.Query().Get("database"), KindManual)
		reply(w, v, err)
	})
	mux.HandleFunc("DELETE /admin/snapshots/{id}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{}, s.Delete(r.PathValue("id")))
	})
	mux.HandleFunc("POST /admin/snapshots/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{}, s.Restore(r.PathValue("id"), r.URL.Query().Get("target")))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.c.AdminToken)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
