// Package logs は CloudWatch Logs にあたるもの。関数と Web アプリのサーバーの標準出力を集め、AWS の SDK（PutLogEvents）からも受ける。
// 1 行を 1 行として共有の PostgreSQL に置き、14 日で消す
package logs

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

const (
	Retention = 14 * 24 * time.Hour
	// MaxRows は全部のログの行の上限。超えたら古いものから消す（ログでデータベースのディスクを埋めない）
	MaxRows = 2_000_000
	// MaxLine は 1 行の長さの上限（CloudWatch Logs と同じ 256 KB では、2 百万行でディスクに入らない）
	MaxLine = 16 << 10

	maxBatch = 10_000
)

// Error は AWS の SDK に返すエラー
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func invalid(m string) error { return &Error{"InvalidParameterException", m} }

type Entry struct {
	ID      int64  `json:"id"`
	Group   string `json:"group"`
	Stream  string `json:"stream"`
	AtMs    int64  `json:"atMs"`
	Message string `json:"message"`
}

type Group struct {
	Name   string `json:"name"`
	Lines  int64  `json:"lines"`
	Bytes  int64  `json:"bytes"`
	LastMs int64  `json:"lastMs"`
}

type Store struct {
	db *sql.DB
	// OnAppend は書いたあとに呼ぶ（配信ストリームに流す）
	OnAppend func(ctx context.Context, entries []Entry)
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS log_groups (name text PRIMARY KEY, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS log_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  log_group text NOT NULL, stream text NOT NULL, at_ms bigint NOT NULL, message text NOT NULL,
  -- 集めた Pod のログは、読み直しても同じ行を 2 回入れない（<Pod>/<時刻（ナノ秒）>/<同じ時刻の何行目か>）
  source text UNIQUE
);
CREATE INDEX IF NOT EXISTS log_events_group ON log_events (log_group, at_ms DESC, id DESC);
CREATE INDEX IF NOT EXISTS log_events_at ON log_events (at_ms);`)
	return err
}

// clean は PostgreSQL の text に入らないもの（NUL・UTF-8 でないバイト）を落とし、長すぎる行を切る
func clean(s string) string {
	if len(s) > MaxLine {
		s = s[:MaxLine] + "…（長いので切りました）"
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// Line は書く 1 行。Source があれば、同じものは 1 回だけ入る
type Line struct {
	AtMs            int64
	Message, Source string
}

func (s *Store) Append(ctx context.Context, group, stream string, lines []Line) error {
	if len(lines) == 0 {
		return nil
	}
	type row struct {
		A int64   `json:"a"`
		M string  `json:"m"`
		S *string `json:"s"`
	}
	rows := make([]row, 0, len(lines))
	for _, l := range lines {
		r := row{A: l.AtMs, M: clean(l.Message)}
		if l.Source != "" {
			r.S = &l.Source
		}
		rows = append(rows, r)
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO log_groups (name) VALUES ($1) ON CONFLICT DO NOTHING`, group); err != nil {
		return err
	}
	res, err := s.db.QueryContext(ctx, `INSERT INTO log_events (log_group, stream, at_ms, message, source)
SELECT $1, $2, (r.v->>'a')::bigint, r.v->>'m', r.v->>'s' FROM jsonb_array_elements($3::jsonb) WITH ORDINALITY AS r(v, n) ORDER BY r.n
ON CONFLICT (source) DO NOTHING RETURNING id, at_ms, message`, group, clean(stream), string(b))
	if err != nil {
		return err
	}
	defer res.Close()
	out := make([]Entry, 0, len(rows))
	for res.Next() {
		e := Entry{Group: group, Stream: stream}
		if err := res.Scan(&e.ID, &e.AtMs, &e.Message); err != nil {
			return err
		}
		out = append(out, e)
	}
	if err := res.Err(); err != nil {
		return err
	}
	if s.OnAppend != nil && len(out) > 0 {
		s.OnAppend(ctx, out)
	}
	return nil
}

func (s *Store) CreateGroup(ctx context.Context, name string) (created bool, err error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO log_groups (name) VALUES ($1) ON CONFLICT DO NOTHING`, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.name, count(e.id), coalesce(sum(octet_length(e.message)), 0), coalesce(max(e.at_ms), 0)
FROM log_groups g LEFT JOIN log_events e ON e.log_group = g.name GROUP BY g.name ORDER BY g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.Name, &g.Lines, &g.Bytes, &g.LastMs); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) Delete(ctx context.Context, group string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM log_events WHERE log_group = $1`, group); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM log_groups WHERE name = $1`, group)
	return err
}

// Filter はさがす条件。Text は全部の語を含む行（大文字小文字は区別しない。"…" は 1 つの語。-語 は含まない行）
type Filter struct {
	Group, Stream, Text string
	FromMs, ToMs        int64
	// BeforeMs と BeforeID より前（次のページ）。AfterID より後（流し見）
	BeforeMs, BeforeID, AfterID int64
	Limit                       int
}

var termRe = regexp.MustCompile(`-?"[^"]*"|\S+`)

// terms は検索の文を、含む語と含まない語に分ける
func terms(text string) (with, without []string) {
	for _, t := range termRe.FindAllString(text, 10) {
		neg := len(t) > 1 && t[0] == '-'
		if neg {
			t = t[1:]
		}
		if t = strings.Trim(t, `"`); t == "" {
			continue
		}
		if neg {
			without = append(without, t)
		} else {
			with = append(with, t)
		}
	}
	return with, without
}

// Search は新しい順。AfterID があれば、それより後に入ったものを古い順で返す
func (s *Store) Search(ctx context.Context, f Filter) ([]Entry, error) {
	q := strings.Builder{}
	q.WriteString(`SELECT id, log_group, stream, at_ms, message FROM log_events WHERE log_group = $1`)
	args := []any{f.Group}
	arg := func(cond string, vs ...any) {
		for _, v := range vs {
			args = append(args, v)
			cond = strings.Replace(cond, "?", "$"+strconv.Itoa(len(args)), 1)
		}
		q.WriteString(" AND " + cond)
	}
	if f.Stream != "" {
		arg("stream = ?", f.Stream)
	}
	if f.FromMs > 0 {
		arg("at_ms >= ?", f.FromMs)
	}
	if f.ToMs > 0 {
		arg("at_ms <= ?", f.ToMs)
	}
	with, without := terms(f.Text)
	for _, t := range with {
		arg("strpos(lower(message), lower(?)) > 0", t)
	}
	for _, t := range without {
		arg("strpos(lower(message), lower(?)) = 0", t)
	}
	order := " ORDER BY at_ms DESC, id DESC"
	if f.AfterID > 0 {
		arg("id > ?", f.AfterID)
		order = " ORDER BY id"
	} else if f.BeforeMs > 0 {
		arg("(at_ms, id) < (?, ?)", f.BeforeMs, f.BeforeID)
	}
	limit := f.Limit
	if limit < 1 || limit > maxBatch {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, q.String()+order+" LIMIT "+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Group, &e.Stream, &e.AtMs, &e.Message); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Expire は 14 日より古いものと、行の上限を超えた分（古い順）を消す
func (s *Store) Expire(ctx context.Context, now time.Time, maxRows int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM log_events WHERE at_ms < $1`, now.Add(-Retention).UnixMilli()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM log_events WHERE id <= (SELECT id FROM log_events ORDER BY id DESC OFFSET $1 LIMIT 1)`, maxRows)
	return err
}

// LastAt は、この source の頭（Pod）で最後に入れた時刻（ミリ秒）。続きから読むため
func (s *Store) LastAt(ctx context.Context, group, stream string) (int64, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(at_ms), 0) FROM log_events WHERE log_group = $1 AND stream = $2 AND source IS NOT NULL`, group, stream).Scan(&at)
	return at, err
}

// ---- AWS の SDK の口（JSON プロトコル、Logs_20140328.*）----

type input struct {
	LogGroupName       string   `json:"logGroupName"`
	LogGroupNamePrefix string   `json:"logGroupNamePrefix"`
	LogStreamName      string   `json:"logStreamName"`
	LogStreamNames     []string `json:"logStreamNames"`
	FilterPattern      string   `json:"filterPattern"`
	StartTime          int64    `json:"startTime"`
	EndTime            int64    `json:"endTime"`
	StartFromHead      bool     `json:"startFromHead"`
	NextToken          string   `json:"nextToken"`
	Limit              int      `json:"limit"`
	LogEvents          []struct {
		Timestamp int64  `json:"timestamp"`
		Message   string `json:"message"`
	} `json:"logEvents"`
}

// Do は操作を 1 つする。allow は、そのロググループにしてよいかを確かめる
func (s *Store) Do(ctx context.Context, op string, body []byte, now time.Time, allow func(action, resource string) error) (any, error) {
	var in input
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, &Error{"SerializationException", "The request body could not be read"}
	}
	resource := "log-group/" + cmp.Or(in.LogGroupName, in.LogGroupNamePrefix+"*")
	if err := allow("logs:"+op, resource); err != nil {
		return nil, err
	}
	if op != "DescribeLogGroups" && !service.ValidLogGroup(in.LogGroupName) {
		return nil, invalid("logGroupName is invalid")
	}
	switch op {
	case "CreateLogGroup":
		created, err := s.CreateGroup(ctx, in.LogGroupName)
		if err == nil && !created {
			return nil, &Error{"ResourceAlreadyExistsException", "The specified log group already exists"}
		}
		return map[string]any{}, err
	case "CreateLogStream":
		if in.LogStreamName == "" || len(in.LogStreamName) > 512 {
			return nil, invalid("logStreamName is invalid")
		}
		// ストリームは、書いたときにできる
		_, err := s.CreateGroup(ctx, in.LogGroupName)
		return map[string]any{}, err
	case "PutLogEvents":
		if in.LogStreamName == "" || len(in.LogStreamName) > 512 || len(in.LogEvents) == 0 || len(in.LogEvents) > maxBatch {
			return nil, invalid("logStreamName is required and the batch must have 1 to 10,000 events")
		}
		old, future := now.Add(-Retention).UnixMilli(), now.Add(2*time.Hour).UnixMilli()
		lines, rejected := []Line{}, map[string]any{}
		for i, e := range in.LogEvents {
			switch {
			case e.Timestamp < old:
				rejected["expiredLogEventEndIndex"] = i + 1
			case e.Timestamp > future:
				if _, ok := rejected["tooNewLogEventStartIndex"]; !ok {
					rejected["tooNewLogEventStartIndex"] = i
				}
			default:
				lines = append(lines, Line{AtMs: e.Timestamp, Message: e.Message})
			}
		}
		if err := s.Append(ctx, in.LogGroupName, in.LogStreamName, lines); err != nil {
			return nil, err
		}
		out := map[string]any{"nextSequenceToken": "0"}
		if len(rejected) > 0 {
			out["rejectedLogEventsInfo"] = rejected
		}
		return out, nil
	case "FilterLogEvents", "GetLogEvents":
		f := Filter{Group: in.LogGroupName, Text: in.FilterPattern, FromMs: in.StartTime, ToMs: in.EndTime, Limit: in.Limit}
		if op == "GetLogEvents" {
			f.Stream, f.Text = in.LogStreamName, ""
		} else if len(in.LogStreamNames) == 1 {
			f.Stream = in.LogStreamNames[0]
		} else if len(in.LogStreamNames) > 1 {
			return nil, invalid("Only one logStreamNames value is supported")
		}
		if in.NextToken != "" {
			b, err := base64.RawURLEncoding.DecodeString(in.NextToken)
			ms, id, ok := strings.Cut(string(b), ".")
			if err != nil || !ok {
				return nil, invalid("nextToken is invalid")
			}
			f.BeforeMs, _ = strconv.ParseInt(ms, 10, 64)
			f.BeforeID, _ = strconv.ParseInt(id, 10, 64)
		}
		if f.Limit <= 0 {
			f.Limit = maxBatch
		}
		list, err := s.Search(ctx, f)
		if err != nil {
			return nil, err
		}
		events := make([]map[string]any, len(list))
		for i, e := range list {
			// SDK には古い順で返す
			events[len(list)-1-i] = map[string]any{"eventId": strconv.FormatInt(e.ID, 10), "logStreamName": e.Stream, "timestamp": e.AtMs, "ingestionTime": e.AtMs, "message": e.Message}
		}
		out := map[string]any{"events": events}
		if len(list) == f.Limit {
			last := list[len(list)-1]
			token := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(last.AtMs, 10) + "." + strconv.FormatInt(last.ID, 10)))
			if op == "GetLogEvents" {
				out["nextBackwardToken"] = token
			} else {
				out["nextToken"] = token
			}
		}
		return out, nil
	case "DescribeLogGroups":
		groups, err := s.Groups(ctx)
		if err != nil {
			return nil, err
		}
		list := []map[string]any{}
		for _, g := range groups {
			if strings.HasPrefix(g.Name, in.LogGroupNamePrefix) {
				list = append(list, map[string]any{"logGroupName": g.Name, "storedBytes": g.Bytes, "retentionInDays": int(Retention.Hours() / 24)})
			}
		}
		return map[string]any{"logGroups": list}, nil
	}
	return nil, &Error{"UnknownOperationException", "logs:" + op + " is not supported"}
}

// ---- Pod の標準出力を集める ----

// Target は読むコンテナ 1 つ
type Target struct{ Group, Namespace, Pod, Container string }

// Source は Kubernetes のログ
type Source interface {
	LogTargets(ctx context.Context) ([]Target, error)
	// PodLogs は since 以降のログ（各行の頭に RFC3339Nano の時刻）を返す
	PodLogs(ctx context.Context, t Target, since time.Time) ([]byte, error)
}

// Collector は数秒ごとに、動いている Pod の新しいログを読む。つなぎっぱなしにしないので、Pod が増えても軽く、切れても続きから読める
type Collector struct {
	Store  *Store
	Source Source
	// at は Pod → 次に読む時刻
	at map[string]time.Time
}

// Collect は 1 回集める
func (c *Collector) Collect(ctx context.Context) error {
	targets, err := c.Source.LogTargets(ctx)
	if err != nil {
		return err
	}
	next := map[string]time.Time{}
	var errs []error
	for _, t := range targets {
		key := t.Namespace + "/" + t.Pod + "/" + t.Container
		since, known := c.at[key]
		if !known {
			ms, err := c.Store.LastAt(ctx, t.Group, t.Pod)
			if err != nil {
				return err
			}
			if ms > 0 {
				since = time.UnixMilli(ms)
			}
		}
		b, err := c.Source.PodLogs(ctx, t, since)
		if err != nil {
			next[key] = since
			errs = append(errs, err)
			continue
		}
		lines, last := parse(key, b)
		if err := c.Store.Append(ctx, t.Group, t.Pod, lines); err != nil {
			next[key] = since
			errs = append(errs, err)
			continue
		}
		if last.After(since) {
			since = last
		}
		next[key] = since
	}
	c.at = next
	return errors.Join(errs...)
}

// parse は「時刻 本文」の行を読む。sinceTime は秒までしか効かないので、同じ行がまた来る。source で 2 回目を落とす
func parse(key string, b []byte) (lines []Line, last time.Time) {
	seen := map[int64]int{}
	for _, raw := range bytes.Split(b, []byte("\n")) {
		stamp, msg, ok := bytes.Cut(raw, []byte(" "))
		at, err := time.Parse(time.RFC3339Nano, string(stamp))
		if !ok || err != nil || len(bytes.TrimSpace(msg)) == 0 {
			continue
		}
		n := at.UnixNano()
		lines = append(lines, Line{AtMs: at.UnixMilli(), Message: string(msg), Source: key + "/" + strconv.FormatInt(n, 10) + "/" + strconv.Itoa(seen[n])})
		seen[n]++
		last = at
	}
	return lines, last
}
