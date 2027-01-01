package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// バケットの変更の通知（S3 のイベント通知にあたるもの）。
// ファイルを置いた・消したら、応答を返す前にディスク（eventsDir）に 1 件書き、あとから順番に送る。
// 送り先（cloud-queue）が止まっていても、ストレージが再起動しても、なくならない（2 回届くことはある）
const eventsDir = ".events"

// maxPendingEvents を超えてたまったら、新しい通知は捨てる（ファイルの読み書きは止めない）
const maxPendingEvents = 20_000

// Event はバケットの変更 1 つ
type Event struct {
	Event  string    `json:"event"`
	Bucket string    `json:"bucket"`
	Key    string    `json:"key"`
	Size   int64     `json:"size"`
	At     time.Time `json:"at"`
}

// EnableEvents は通知を始める。send が成功するまで、同じ通知を送り直す
func (s *Store) EnableEvents(ctx context.Context, send func(context.Context, Event) error) error {
	dir := filepath.Join(s.dir, eventsDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	s.events = make(chan struct{}, 1)
	go func() {
		for ctx.Err() == nil {
			left := s.flushEvents(ctx, dir, send)
			wait := time.Minute
			if left {
				wait = 3 * time.Second
			}
			select {
			case <-ctx.Done():
			case <-s.events:
			case <-time.After(wait):
			}
		}
	}()
	return nil
}

// flushEvents はたまった通知を古い順に送る。送れなかったら、残して true を返す
func (s *Store) flushEvents(ctx context.Context, dir string, send func(context.Context, Event) error) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		slog.Error("storage events are not readable", "error", err)
		return true
	}
	names := []string{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	s.pending.Store(int64(len(names)))
	sort.Strings(names)
	for _, n := range names {
		p := filepath.Join(dir, n)
		b, err := os.ReadFile(p)
		if err != nil {
			return true
		}
		var e Event
		if err := json.Unmarshal(b, &e); err != nil {
			slog.Error("storage event is broken", "file", n, "error", err)
		} else if err := send(ctx, e); err != nil {
			slog.Warn("storage event is waiting", "error", err, "pending", len(names))
			return true
		}
		if err := os.Remove(p); err != nil {
			return true
		}
		s.pending.Add(-1)
	}
	return false
}

// emit は通知を 1 件たまりに書く。書けなければエラー（変更した人にエラーを返し、やり直してもらう）
func (s *Store) emit(event, bucket, key string, size int64) error {
	// webapp-<名前> は Web アプリのビルドの置き場なので、通知しない
	if s.events == nil || strings.HasPrefix(bucket, "webapp-") {
		return nil
	}
	if s.pending.Load() >= maxPendingEvents {
		slog.Error("storage event dropped: too many pending events", "bucket", bucket, "key", key)
		return nil
	}
	now := time.Now().UTC()
	b, err := json.Marshal(Event{Event: event, Bucket: bucket, Key: key, Size: size, At: now})
	if err != nil {
		return err
	}
	name := filepath.Join(s.dir, eventsDir, fmt.Sprintf("%020d-%08d", now.UnixNano(), s.seq.Add(1)%1e8))
	if err := os.WriteFile(name+".tmp", b, 0o640); err != nil {
		return err
	}
	if err := os.Rename(name+".tmp", name+".json"); err != nil {
		return err
	}
	s.pending.Add(1)
	select {
	case s.events <- struct{}{}:
	default:
	}
	return nil
}

// SendEvents は通知を cloud-queue に送る
func SendEvents(client *http.Client, base, token string) func(context.Context, Event) error {
	return func(ctx context.Context, e Event) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/admin/events/storage", bytes.NewReader(b))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return fmt.Errorf("queue: HTTP %d", res.StatusCode)
		}
		return nil
	}
}
