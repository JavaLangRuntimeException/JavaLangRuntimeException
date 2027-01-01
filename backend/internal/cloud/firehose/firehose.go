// Package firehose は Data Firehose にあたるもの。届いた記録を PostgreSQL にため、時間か大きさがたまったら 1 つのファイルにしてバケットに置く。
// 置けたことを確かめてから消すので、途中で落ちても記録はなくならない（同じ記録が 2 つのファイルに入ることはある。Firehose と同じ）
package firehose

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
)

const (
	maxRecord = 1 << 20
	maxBatch  = 500
	// MaxPending は 1 つのストリームにためられる大きさ。バケットに置けないまま、データベースのディスクを埋めない
	MaxPending = 256 << 20
)

type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

type Stats struct {
	Pending      int64  `json:"pending"`
	PendingBytes int64  `json:"pendingBytes"`
	Delivered    int64  `json:"delivered"`
	LastKey      string `json:"lastKey"`
	LastMs       int64  `json:"lastMs"`
	LastError    string `json:"lastError"`
}

type Service struct {
	db *sql.DB
	// Put はバケットにファイルを置く
	Put     func(ctx context.Context, bucket, key string, body []byte) error
	mu      sync.RWMutex
	streams map[string]service.StreamSpec
}

func New(db *sql.DB, put func(ctx context.Context, bucket, key string, body []byte) error) *Service {
	return &Service{db: db, Put: put, streams: map[string]service.StreamSpec{}}
}

func (s *Service) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS firehose_records (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, stream text NOT NULL, data bytea NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS firehose_records_stream ON firehose_records (stream, id);
CREATE TABLE IF NOT EXISTS firehose_streams (
  name text PRIMARY KEY, delivered bigint NOT NULL DEFAULT 0, last_key text NOT NULL DEFAULT '', last_at timestamptz, last_error text NOT NULL DEFAULT '');`)
	return err
}

func (s *Service) SetStreams(m map[string]service.StreamSpec) {
	s.mu.Lock()
	s.streams = m
	s.mu.Unlock()
}

func (s *Service) spec(name string) (service.StreamSpec, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.streams[name]
	return v, ok
}

// Append は記録をためる（全部か、1 つもためないか）
func (s *Service) Append(ctx context.Context, stream string, records [][]byte) ([]int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var size int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(octet_length(data)), 0) FROM firehose_records WHERE stream = $1`, stream).Scan(&size); err != nil {
		return nil, err
	}
	if size > MaxPending {
		return nil, &Error{"ServiceUnavailableException", "The buffer is full. Slow down or check the destination bucket"}
	}
	ids := make([]int64, len(records))
	for i, r := range records {
		if err := tx.QueryRowContext(ctx, `INSERT INTO firehose_records (stream, data) VALUES ($1, $2) RETURNING id`, stream, r).Scan(&ids[i]); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

// FromLogs は、ロググループを選んだストリームに、届いたログを JSON の 1 行として流す
func (s *Service) FromLogs(ctx context.Context, entries []logs.Entry) error {
	s.mu.RLock()
	names := []string{}
	for n, v := range s.streams {
		if v.LogGroup != "" && len(entries) > 0 && v.LogGroup == entries[0].Group {
			names = append(names, n)
		}
	}
	s.mu.RUnlock()
	if len(names) == 0 {
		return nil
	}
	records := make([][]byte, len(entries))
	for i, e := range entries {
		b, err := json.Marshal(map[string]any{"timestamp": time.UnixMilli(e.AtMs).UTC().Format(time.RFC3339Nano), "logGroup": e.Group, "logStream": e.Stream, "message": e.Message})
		if err != nil {
			return err
		}
		records[i] = b
	}
	for _, n := range names {
		if _, err := s.Append(ctx, n, records); err != nil {
			return err
		}
	}
	return nil
}

// Flush は、たまったストリームをファイルにする。force なら、たまっていなくても置く
func (s *Service) Flush(ctx context.Context, now time.Time, only string, force bool) error {
	s.mu.RLock()
	streams := make(map[string]service.StreamSpec, len(s.streams))
	for n, v := range s.streams {
		if only == "" || n == only {
			streams[n] = v
		}
	}
	s.mu.RUnlock()
	var first error
	for name, spec := range streams {
		for {
			more, err := s.flushOne(ctx, now, name, spec, force)
			if err != nil {
				_, _ = s.db.ExecContext(ctx, `INSERT INTO firehose_streams (name, last_error) VALUES ($1, $2) ON CONFLICT (name) DO UPDATE SET last_error = excluded.last_error`, name, err.Error())
				if first == nil {
					first = fmt.Errorf("stream %s: %w", name, err)
				}
			}
			if err != nil || !more {
				break
			}
		}
	}
	return first
}

func (s *Service) flushOne(ctx context.Context, now time.Time, name string, spec service.StreamSpec, force bool) (more bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// 入れ替えのあいだ 2 台になっても、同じストリームを置くのは 1 台だけ
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('firehose/' || $1))`, name).Scan(&locked); err != nil || !locked {
		return false, err
	}
	limit := int64(spec.BufferMiB) << 20
	var upTo sql.NullInt64
	var size int64
	var oldest sql.NullTime
	// 古い順に、limit に届くところまで（1 つで超えるものは、それだけで 1 ファイル）
	if err := tx.QueryRowContext(ctx, `SELECT max(id), coalesce(sum(n), 0), min(at) FROM (
  SELECT id, at, octet_length(data) n, sum(octet_length(data)) OVER (ORDER BY id) - octet_length(data) before FROM firehose_records WHERE stream = $1) t WHERE before < $2`,
		name, limit).Scan(&upTo, &size, &oldest); err != nil || !upTo.Valid {
		return false, err
	}
	full := size >= limit
	if !full && !force && now.Sub(oldest.Time) < time.Duration(spec.BufferSeconds)*time.Second {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT data FROM firehose_records WHERE stream = $1 AND id <= $2 ORDER BY id`, name, upTo.Int64)
	if err != nil {
		return false, err
	}
	var buf bytes.Buffer
	count := 0
	for rows.Next() {
		var b sql.RawBytes
		if err := rows.Scan(&b); err != nil {
			rows.Close()
			return false, err
		}
		buf.Write(b)
		// 1 記録 1 行にそろえる（改行で終わっていれば足さない）
		if len(b) == 0 || b[len(b)-1] != '\n' {
			buf.WriteByte('\n')
		}
		count++
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	body, ext := buf.Bytes(), ".ndjson"
	if spec.Gzip {
		var z bytes.Buffer
		w := gzip.NewWriter(&z)
		if _, err := w.Write(body); err != nil {
			return false, err
		}
		if err := w.Close(); err != nil {
			return false, err
		}
		body, ext = z.Bytes(), ".ndjson.gz"
	}
	// キーは最後の記録の番号で決まるので、置いたあとで落ちてやり直しても、同じ記録の同じファイルを上書きする
	key := fmt.Sprintf("%s%s/%s-%s%s", spec.Prefix, oldest.Time.UTC().Format("2006/01/02/15"), name, strconv.FormatInt(upTo.Int64, 10), ext)
	if err := s.Put(ctx, spec.Bucket, key, body); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM firehose_records WHERE stream = $1 AND id <= $2`, name, upTo.Int64); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO firehose_streams (name, delivered, last_key, last_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (name) DO UPDATE SET delivered = firehose_streams.delivered + excluded.delivered, last_key = excluded.last_key, last_at = excluded.last_at, last_error = ''`,
		name, count, key, now); err != nil {
		return false, err
	}
	return full, tx.Commit()
}

func (s *Service) Stats(ctx context.Context) (map[string]Stats, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT coalesce(f.name, r.stream), coalesce(r.n, 0), coalesce(r.b, 0), coalesce(f.delivered, 0), coalesce(f.last_key, ''),
  coalesce((extract(epoch FROM f.last_at) * 1000)::bigint, 0), coalesce(f.last_error, '')
FROM firehose_streams f FULL JOIN (SELECT stream, count(*) n, sum(octet_length(data)) b FROM firehose_records GROUP BY stream) r ON r.stream = f.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Stats{}
	for rows.Next() {
		var n string
		var st Stats
		if err := rows.Scan(&n, &st.Pending, &st.PendingBytes, &st.Delivered, &st.LastKey, &st.LastMs, &st.LastError); err != nil {
			return nil, err
		}
		out[n] = st
	}
	return out, rows.Err()
}

type record struct{ Data []byte }

// Do は AWS の SDK の操作（Firehose_20150804.*）
func (s *Service) Do(ctx context.Context, op string, body []byte, allow func(action, resource string) error) (any, error) {
	var in struct {
		DeliveryStreamName string
		Record             record
		Records            []record
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, &Error{"SerializationException", "The request body could not be read"}
	}
	if err := allow("firehose:"+op, "stream/"+in.DeliveryStreamName); err != nil {
		return nil, err
	}
	if op != "PutRecord" && op != "PutRecordBatch" && op != "DescribeDeliveryStream" {
		return nil, &Error{"UnknownOperationException", "firehose:" + op + " is not supported"}
	}
	spec, ok := s.spec(in.DeliveryStreamName)
	if !ok {
		return nil, &Error{"ResourceNotFoundException", "Firehose " + in.DeliveryStreamName + " not found"}
	}
	if op == "DescribeDeliveryStream" {
		return map[string]any{"DeliveryStreamDescription": map[string]any{"DeliveryStreamName": in.DeliveryStreamName, "DeliveryStreamStatus": "ACTIVE", "DeliveryStreamType": "DirectPut",
			"DeliveryStreamARN": "arn:aws:firehose:" + service.RoleRegion + ":000000000000:deliverystream/" + in.DeliveryStreamName, "VersionId": "1", "HasMoreDestinations": false,
			"Destinations": []any{map[string]any{"DestinationId": "bucket", "S3DestinationDescription": map[string]any{"BucketARN": "arn:aws:s3:::" + spec.Bucket, "Prefix": spec.Prefix}}}}}, nil
	}
	if op == "PutRecord" {
		in.Records = []record{in.Record}
	}
	total := 0
	records := make([][]byte, len(in.Records))
	for i, r := range in.Records {
		if len(r.Data) == 0 || len(r.Data) > maxRecord {
			return nil, &Error{"InvalidArgumentException", "Each record must be between 1 byte and 1,000 KiB"}
		}
		records[i], total = r.Data, total+len(r.Data)
	}
	if len(records) == 0 || len(records) > maxBatch || total > 4<<20 {
		return nil, &Error{"InvalidArgumentException", "A batch must have 1 to 500 records and at most 4 MiB"}
	}
	ids, err := s.Append(ctx, in.DeliveryStreamName, records)
	if err != nil {
		return nil, err
	}
	if op == "PutRecord" {
		return map[string]any{"RecordId": strconv.FormatInt(ids[0], 10), "Encrypted": false}, nil
	}
	res := make([]any, len(ids))
	for i, id := range ids {
		res[i] = map[string]any{"RecordId": strconv.FormatInt(id, 10)}
	}
	return map[string]any{"FailedPutCount": 0, "Encrypted": false, "RequestResponses": res}, nil
}

// Object はバケットのファイルの URL のパス（キーの / はそのまま）
func Object(bucket, key string) string { return "/b/" + bucket + "/" + strings.TrimLeft(key, "/") }
