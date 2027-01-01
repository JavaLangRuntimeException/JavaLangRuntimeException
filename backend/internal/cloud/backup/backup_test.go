package backup

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// 本物の pg_dump が要る（PostgreSQL のイメージの中で動かす）
func TestSnapshotAndRestore(t *testing.T) {
	dsn := os.Getenv("CORE_TEST_DSN")
	if _, err := exec.LookPath("pg_dump"); dsn == "" || err != nil {
		t.Skip("CORE_TEST_DSN か pg_dump がない")
	}
	at := func(name string) string {
		u, _ := url.Parse(dsn)
		u.Path = "/" + service.PostgresIdent(name)
		return u.String()
	}
	exe := func(name, q string) {
		t.Helper()
		db, err := sql.Open("pgx", at(name))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	for _, n := range []string{"bk_src", "bk_new", "bk_used"} {
		exe("postgres", "DROP DATABASE IF EXISTS "+n)
		if n != "bk_new" {
			exe("postgres", "CREATE DATABASE "+n)
		}
	}
	exe("bk-src", "CREATE TABLE notes (id serial PRIMARY KEY, body text); INSERT INTO notes (body) VALUES ('一'), ('二')")
	exe("bk-used", "CREATE TABLE mine (id int)")
	now := time.Date(2027, 1, 1, 3, 10, 0, 0, time.FixedZone("JST", 9*3600))
	policies := map[string]service.SnapshotSpec{}
	free := int64(minFree)
	c := Config{Dir: t.TempDir(), DSN: at, AdminToken: "tok", Now: func() time.Time { return now }, Free: func(string) (int64, error) { return free, nil },
		Policies: func(context.Context) (map[string]service.SnapshotSpec, []string, error) {
			return policies, []string{"bk-src"}, nil
		}}
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	wait := func(what string, f func() bool) {
		t.Helper()
		for range 150 {
			if f() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal(what, "が終わらない")
	}
	state := func(id string) string { v, _ := s.get(id); return v.State }
	restored := func(target string) Restore { s.mu.Lock(); defer s.mu.Unlock(); return s.restores[target] }

	v, err := s.Create("bk-src", KindManual)
	if err != nil {
		t.Fatal(err)
	}
	wait("スナップショット", func() bool { return state(v.ID) != StateCreating })
	if got, _ := s.get(v.ID); got.State != StateAvailable || got.Bytes == 0 {
		t.Fatal(got)
	}
	exe("bk-src", "DELETE FROM notes")
	// データベースは、コントローラーがあとから作る
	if err := s.Restore(v.ID, "bk-new"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if s.Delete(v.ID) == nil {
		t.Error("戻している途中で消せた")
	}
	exe("postgres", "CREATE DATABASE bk_new")
	wait("復元", func() bool { return restored("bk-new").State != StateCreating })
	if r := restored("bk-new"); r.State != StateAvailable {
		t.Fatal(r)
	}
	db, _ := sql.Open("pgx", at("bk-new"))
	var n int
	if err := db.QueryRow("SELECT count(*) FROM notes").Scan(&n); err != nil || n != 2 {
		t.Error(n, err)
	}
	db.Close()
	// 使っているデータベースには戻さない
	if err := s.Restore(v.ID, "bk-used"); err != nil {
		t.Fatal(err)
	}
	wait("断り", func() bool { return restored("bk-used").State == StateFailed })
	if s.Restore(v.ID, "bk-src") == nil {
		t.Error("元のデータベースに戻せた")
	}
	// 毎日とる分は 1 日 1 つ。ないデータベースは失敗として残る
	policies["bk-src"], policies["gone"] = service.SnapshotSpec{Hour: 3, RetentionDays: 2}, service.SnapshotSpec{Hour: 3, RetentionDays: 2}
	autos := func() (ok, failed int) {
		list, _ := s.List()
		for _, v := range list {
			if v.Kind == KindAutomatic && v.State == StateAvailable {
				ok++
			} else if v.Kind == KindAutomatic && v.State == StateFailed {
				failed++
			}
		}
		return
	}
	for range 2 {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		wait("自動", func() bool { a, b := autos(); return a == 1 && b == 1 })
	}
	delete(policies, "gone")
	now = now.AddDate(0, 0, 3)
	free = 0
	if s.Tick(ctx) == nil {
		t.Error("空きがないのに、とった")
	}
	if a, _ := autos(); a != 0 || state(v.ID) != StateAvailable {
		t.Error("古い自動の分が残っているか、手の分が消えた", a)
	}
	// 途中で止まったものは、次に始まるときに失敗にする
	half := Snapshot{ID: "bk-src-20270101-000000-abcdef", Database: "bk-src", State: StateCreating}
	if err := s.save(half); err != nil {
		t.Fatal(err)
	}
	again, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := again.get(half.ID); got.State != StateFailed {
		t.Error(got)
	}
	for _, id := range []string{"../x", "x"} {
		if s.Delete(id) == nil {
			t.Error(id)
		}
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	if res, err := http.Get(srv.URL + "/admin/snapshots"); err != nil || res.StatusCode != 401 {
		t.Error(res, err)
	}
}
