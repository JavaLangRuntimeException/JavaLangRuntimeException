// Package queue は taramanji cloud のキュー（cloud-queue）。
// メッセージは共有の PostgreSQL の表 1 つに置き、取り出しは FOR UPDATE SKIP LOCKED で取り合う（何台で動かしても二重に取らない）。
// 取り出すと見えなくなり（visible_at を先に延ばす）、消さなければまた見える。決めた回数失敗したら、失敗したメッセージの置き場（dead）に移す。
package queue

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	// MaxMessageBytes は 1 つのメッセージの上限（SQS と同じ）
	MaxMessageBytes = 256 << 10
	// MaxMessages は 1 つのキューに置ける数（共有の PostgreSQL のディスクを使い切らないように）
	MaxMessages = 50_000
)

var (
	ErrFull    = errors.New("queue is full")
	ErrReceipt = errors.New("receipt is not valid (the message was already deleted or became visible again)")
)

// Message は取り出したメッセージ
type Message struct {
	ID          int64
	Body        []byte
	ContentType string
	// Source は入れたもの（空なら HTTP。storage ならバケットの変更）
	Source string
	// Receives は今回を入れて何回取り出したか
	Receives int32
	Receipt  string
	SentAt   time.Time
	// LastError は前に失敗した理由（失敗したメッセージを見るとき）
	LastError string
}

// Stats はキューの今
type Stats struct {
	// Visible は取り出せるもの・これから見えるもの、InFlight は処理中、Dead は失敗したもの
	Visible  int64 `json:"visible"`
	InFlight int64 `json:"inFlight"`
	Dead     int64 `json:"dead"`
	// OldestMs は一番古い待ちメッセージを入れた時刻（なければ 0）
	OldestMs int64 `json:"oldestMs"`
}

type Store struct{ db *sql.DB }

func NewStore(dsn string) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	// 共有の PostgreSQL の接続を使いすぎない
	db.SetMaxOpenConns(8)
	db.SetConnMaxIdleTime(time.Minute)
	return &Store{db: db}, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS messages (
  id           bigserial PRIMARY KEY,
  queue        text        NOT NULL,
  body         bytea       NOT NULL,
  content_type text        NOT NULL DEFAULT '',
  source       text        NOT NULL DEFAULT '',
  receives     int         NOT NULL DEFAULT 0,
  receipt      text,
  sent_at      timestamptz NOT NULL DEFAULT now(),
  visible_at   timestamptz NOT NULL DEFAULT now(),
  dead         boolean     NOT NULL DEFAULT false,
  last_error   text        NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS messages_ready ON messages (queue, dead, visible_at);
CREATE INDEX IF NOT EXISTS messages_receipt ON messages (receipt) WHERE receipt IS NOT NULL;`

// Migrate は表を作る（あれば何もしない）
func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, schema)
	return err
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Send はメッセージを入れる。delay だけ、見えるようになるのを遅らせる
func (s *Store) Send(ctx context.Context, queue string, body []byte, contentType, source string, delay time.Duration) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
INSERT INTO messages (queue, body, content_type, source, visible_at)
SELECT $1, $2, $3, $4, now() + $5 * interval '1 millisecond'
WHERE (SELECT count(*) FROM (SELECT 1 FROM messages WHERE queue = $1 LIMIT $6) q) < $6
RETURNING id`, queue, body, contentType, source, delay.Milliseconds(), MaxMessages).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrFull
	}
	return id, err
}

// Receive は見えるメッセージを max 個まで取り出し、visibility だけ見えなくする。
// maxReceives 回取り出しても消えなかったものは、渡さずに失敗した置き場へ移す
func (s *Store) Receive(ctx context.Context, queue string, max int, visibility time.Duration, maxReceives int32) ([]Message, error) {
	if _, err := s.db.ExecContext(ctx, `
UPDATE messages SET dead = true, receipt = NULL,
  last_error = CASE WHEN last_error = '' THEN '取り出したあと、時間のうちに消されませんでした' ELSE last_error END
WHERE queue = $1 AND NOT dead AND visible_at <= now() AND receives >= $2`, queue, maxReceives); err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
UPDATE messages m SET receives = receives + 1, visible_at = now() + $3 * interval '1 millisecond', receipt = $4 || '-' || m.id
FROM (SELECT id FROM messages WHERE queue = $1 AND NOT dead AND visible_at <= now() ORDER BY visible_at, id LIMIT $2 FOR UPDATE SKIP LOCKED) n
WHERE m.id = n.id
RETURNING m.id, m.body, m.content_type, m.source, m.receives, m.receipt, m.sent_at`, queue, max, visibility.Milliseconds(), hex.EncodeToString(b))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Body, &m.ContentType, &m.Source, &m.Receives, &m.Receipt, &m.SentAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrReceipt)
	}
	return nil
}

// Delete は処理の終わったメッセージを消す。時間切れでほかが取り出していたら ErrReceipt
func (s *Store) Delete(ctx context.Context, queue, receipt string) error {
	return s.changed(s.db.ExecContext(ctx, `DELETE FROM messages WHERE queue = $1 AND receipt = $2 AND NOT dead`, queue, receipt))
}

// Retry は失敗したメッセージを after だけあとで見えるようにする。counted が false なら、失敗の回数に数えない
func (s *Store) Retry(ctx context.Context, queue, receipt, reason string, after time.Duration, counted bool) error {
	back := 1
	if counted {
		back = 0
	}
	return s.changed(s.db.ExecContext(ctx, `
UPDATE messages SET visible_at = now() + $3 * interval '1 millisecond', receipt = NULL, last_error = $4, receives = receives - $5
WHERE queue = $1 AND receipt = $2 AND NOT dead`, queue, receipt, after.Milliseconds(), reason, back))
}

// Bury は失敗した置き場へ移す
func (s *Store) Bury(ctx context.Context, queue, receipt, reason string) error {
	return s.changed(s.db.ExecContext(ctx, `UPDATE messages SET dead = true, receipt = NULL, last_error = $3 WHERE queue = $1 AND receipt = $2 AND NOT dead`, queue, receipt, reason))
}

// Redrive は失敗したメッセージを、初めからやり直す
func (s *Store) Redrive(ctx context.Context, queue string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET dead = false, receives = 0, visible_at = now(), receipt = NULL WHERE queue = $1 AND dead`, queue)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Purge は全部消す（dead なら、失敗したものだけ）
func (s *Store) Purge(ctx context.Context, queue string, dead bool) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE queue = $1 AND (dead OR NOT $2)`, queue, dead)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Peek は取り出さずに、新しい順に見る
func (s *Store) Peek(ctx context.Context, queue string, dead bool, limit int) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, body, content_type, source, receives, sent_at, last_error FROM messages
WHERE queue = $1 AND dead = $2 ORDER BY id DESC LIMIT $3`, queue, dead, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Body, &m.ContentType, &m.Source, &m.Receives, &m.SentAt, &m.LastError); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Stats(ctx context.Context) (map[string]Stats, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT queue,
  count(*) FILTER (WHERE NOT dead AND (receipt IS NULL OR visible_at <= now())),
  count(*) FILTER (WHERE NOT dead AND receipt IS NOT NULL AND visible_at > now()),
  count(*) FILTER (WHERE dead),
  coalesce((extract(epoch FROM min(sent_at) FILTER (WHERE NOT dead)) * 1000)::bigint, 0)
FROM messages GROUP BY queue`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Stats{}
	for rows.Next() {
		var name string
		var st Stats
		if err := rows.Scan(&name, &st.Visible, &st.InFlight, &st.Dead, &st.OldestMs); err != nil {
			return nil, err
		}
		out[name] = st
	}
	return out, rows.Err()
}

// Expire は残しておく長さを過ぎたメッセージを消す（失敗したものも）
func (s *Store) Expire(ctx context.Context, queue string, retention time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE queue = $1 AND sent_at < now() - $2 * interval '1 millisecond'`, queue, retention.Milliseconds())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
