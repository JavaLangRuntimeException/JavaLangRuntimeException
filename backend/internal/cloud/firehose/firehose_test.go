package firehose

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
)

func TestDeliver(t *testing.T) {
	dsn := os.Getenv("CORE_TEST_DSN")
	if dsn == "" {
		t.Skip("CORE_TEST_DSN がない")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TABLE IF EXISTS firehose_records, firehose_streams"); err != nil {
		t.Fatal(err)
	}
	ctx, files := context.Background(), map[string][]byte{}
	var fail error
	s := New(db, func(_ context.Context, bucket, key string, body []byte) error {
		if fail == nil {
			files[bucket+"/"+key] = bytes.Clone(body)
		}
		return fail
	})
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s.SetStreams(map[string]service.StreamSpec{"events": {Bucket: "lake", Prefix: "raw/", BufferSeconds: 60, BufferMiB: 1, Gzip: true, LogGroup: "/functions/web"}})
	allow := func(string, string) error { return nil }
	if _, err := s.Do(ctx, "PutRecord", []byte(`{"DeliveryStreamName":"events","Record":{"Data":"eyJhIjoxfQ=="}}`), allow); err != nil {
		t.Fatal(err)
	}
	if err := s.FromLogs(ctx, []logs.Entry{{Group: "/functions/web", Stream: "p", AtMs: 1, Message: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.FromLogs(ctx, []logs.Entry{{Group: "/functions/other", Message: "no"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.Flush(ctx, now, "", false); err != nil || len(files) != 0 {
		t.Fatal("早すぎる", files, err)
	}
	// 置けなければ、消さずに残す
	fail = errors.New("bucket がない")
	if s.Flush(ctx, now.Add(61*time.Second), "", false) == nil {
		t.Error("失敗を返していない")
	}
	if st, _ := s.Stats(ctx); st["events"].Pending != 2 || st["events"].LastError == "" {
		t.Error(st)
	}
	fail = nil
	if err := s.Flush(ctx, now.Add(61*time.Second), "", false); err != nil {
		t.Fatal(err)
	}
	for k, b := range files {
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(z)
		if !strings.HasPrefix(k, "lake/raw/20") || !strings.HasSuffix(k, ".ndjson.gz") || strings.Count(string(text), "\n") != 2 || !strings.HasPrefix(string(text), "{\"a\":1}\n") {
			t.Error(k, string(text))
		}
	}
	st, _ := s.Stats(ctx)
	if got := st["events"]; len(files) != 1 || got.Pending != 0 || got.Delivered != 2 || got.LastError != "" {
		t.Error(len(files), got)
	}
	// 大きさがたまれば、時間を待たない。limit ずつに分ける
	big := bytes.Repeat([]byte("x"), 700<<10)
	if _, err := s.Append(ctx, "events", [][]byte{big, big, big}); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(ctx, time.Now(), "", false); err != nil || len(files) != 2 {
		t.Error(len(files), err)
	}
	if err := s.Flush(ctx, time.Now(), "events", true); err != nil || len(files) != 3 {
		t.Error(len(files), err)
	}
	for _, body := range []string{`{"DeliveryStreamName":"none","Record":{"Data":"eA=="}}`, `{"DeliveryStreamName":"events","Record":{}}`} {
		if _, err := s.Do(ctx, "PutRecord", []byte(body), allow); err == nil {
			t.Error(body)
		}
	}
}
