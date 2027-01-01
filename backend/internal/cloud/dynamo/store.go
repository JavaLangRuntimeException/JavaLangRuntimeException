package dynamo

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

const (
	maxItemBytes = 400 << 10
	maxPageBytes = 1 << 20
	// PostgreSQL の索引 1 行に収まる長さ（DynamoDB のパーティションキーは 2048 まで）
	maxKeyBytes = 1024
)

// Store は項目の置き場。索引は別の表に持ち、項目と同じトランザクションで書く
type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

const schema = `
CREATE TABLE IF NOT EXISTS ddb_items (
  id         bigserial PRIMARY KEY,
  tbl        text   NOT NULL,
  pk         bytea  NOT NULL,
  sk         bytea  NOT NULL,
  item       bytea  NOT NULL,
  size       int    NOT NULL,
  expires_at bigint,
  UNIQUE (tbl, pk, sk)
);
CREATE INDEX IF NOT EXISTS ddb_items_expires ON ddb_items (expires_at) WHERE expires_at IS NOT NULL;
CREATE TABLE IF NOT EXISTS ddb_index (
  item_id bigint NOT NULL REFERENCES ddb_items (id) ON DELETE CASCADE,
  tbl     text   NOT NULL,
  idx     text   NOT NULL,
  pk      bytea  NOT NULL,
  sk      bytea  NOT NULL,
  PRIMARY KEY (tbl, idx, pk, sk, item_id)
);
CREATE INDEX IF NOT EXISTS ddb_index_item ON ddb_index (item_id);
CREATE TABLE IF NOT EXISTS ddb_tables (
  tbl     text PRIMARY KEY,
  keys    text NOT NULL,
  indexes text NOT NULL,
  ttl     text NOT NULL
);`

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Purge はテーブルの項目を全部消す
func (s *Store) Purge(ctx context.Context, table string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ddb_items WHERE tbl = $1`, table)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, schema)
	return err
}

type key struct{ pk, sk []byte }

func keyValue(it Item, k service.KeyAttribute) (Value, bool) {
	v, ok := it[k.Name]
	return v, ok && v.Type == k.Type
}

// keyOf は項目のキー。キーの属性が足りない・型が違う・長すぎるなら断る
func keyOf(t service.TableSpec, it Item) (key, error) {
	var out key
	read := func(k service.KeyAttribute) ([]byte, error) {
		v, ok := keyValue(it, k)
		if !ok {
			return nil, invalidf("One or more parameter values were invalid: Missing the key %s in the item, or its type is not %s", k.Name, k.Type)
		}
		b := sortKey(v)
		if len(b) == 0 || len(b) > maxKeyBytes {
			return nil, invalidf("One or more parameter values were invalid: The key %s must be between 1 and %d bytes", k.Name, maxKeyBytes)
		}
		return b, nil
	}
	var err error
	if out.pk, err = read(t.PartitionKey); err != nil {
		return out, err
	}
	out.sk = []byte{}
	if t.SortKey != nil {
		out.sk, err = read(*t.SortKey)
	}
	return out, err
}

// onlyKey は、キーだけが渡されたことを確かめる
func onlyKey(t service.TableSpec, it Item) (key, error) {
	n := 1
	if t.SortKey != nil {
		n = 2
	}
	if len(it) != n {
		return key{}, invalidf("The provided key element does not match the schema")
	}
	return keyOf(t, it)
}

// keyAttributes は項目から、テーブル（と索引）のキーだけを取り出す
func keyAttributes(t service.TableSpec, index *service.TableIndex, it Item) Item {
	keys := []service.KeyAttribute{t.PartitionKey}
	if t.SortKey != nil {
		keys = append(keys, *t.SortKey)
	}
	if index != nil {
		keys = append(keys, index.PartitionKey)
		if index.SortKey != nil {
			keys = append(keys, *index.SortKey)
		}
	}
	out := Item{}
	for _, k := range keys {
		out[k.Name] = it[k.Name]
	}
	return out
}

// indexKey は索引のキー。属性がない項目は索引に載らない（DynamoDB と同じ）
func indexKey(i service.TableIndex, it Item) (key, bool) {
	v, ok := keyValue(it, i.PartitionKey)
	if !ok {
		return key{}, false
	}
	k := key{pk: sortKey(v), sk: []byte{}}
	if i.SortKey != nil {
		if v, ok = keyValue(it, *i.SortKey); !ok {
			return key{}, false
		}
		k.sk = sortKey(v)
	}
	return k, len(k.pk) <= maxKeyBytes && len(k.sk) <= maxKeyBytes
}

func expiry(t service.TableSpec, it Item) sql.NullInt64 {
	v, ok := it[t.TTLAttribute]
	if t.TTLAttribute == "" || !ok || v.Type != "N" {
		return sql.NullInt64{}
	}
	var sec int64
	whole, _, _ := strings.Cut(v.Str, ".")
	if _, err := fmt.Sscan(whole, &sec); err != nil || sec <= 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: sec, Valid: true}
}

func decodeItem(b []byte) (Item, error) {
	var it Item
	return it, json.Unmarshal(b, &it)
}

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func get(ctx context.Context, q querier, table string, k key) (Item, error) {
	var b []byte
	err := q.QueryRowContext(ctx, `SELECT item FROM ddb_items WHERE tbl = $1 AND pk = $2 AND sk = $3`, table, k.pk, k.sk).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeItem(b)
}

func (s *Store) Get(ctx context.Context, table string, k key) (Item, error) {
	return get(ctx, s.db, table, k)
}

// Write は 1 つの項目の書き込み。Next は今の項目（なければ nil）から、書き込む項目を返す。
// 返した項目が nil なら消す。前と同じものを返せば何もしない（条件の確認だけ）
type Write struct {
	Table string
	Spec  service.TableSpec
	Key   key
	Next  func(old Item) (next Item, changed bool, err error)
}

func lockID(table string, k key) int64 {
	h := fnv.New64a()
	var n [8]byte
	for _, b := range [][]byte{[]byte(table), k.pk, k.sk} {
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		_, _ = h.Write(n[:])
		_, _ = h.Write(b)
	}
	return int64(h.Sum64())
}

// WriteErrors はまとめて書くときの、項目ごとの失敗（失敗していなければ nil）
type WriteErrors []error

func (e WriteErrors) Error() string { return "transaction cancelled" }

// Apply は全部を 1 つのトランザクションで書く。1 つでも条件に合わなければ、何も書かず WriteErrors を返す
func (s *Store) Apply(ctx context.Context, writes []Write) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// まだない項目は行をロックできないので、キーごとのロックを取る。順番をそろえて、互いに待ち合わないようにする
	locks := make([]int64, len(writes))
	for i, w := range writes {
		locks[i] = lockID(w.Table, w.Key)
	}
	slices.Sort(locks)
	for _, l := range slices.Compact(locks) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, l); err != nil {
			return err
		}
	}
	failed, errs := false, make(WriteErrors, len(writes))
	for i, w := range writes {
		old, err := get(ctx, tx, w.Table, w.Key)
		if err != nil {
			return err
		}
		next, changed, err := w.Next(old)
		if err != nil {
			errs[i], failed = err, true
			continue
		}
		if !changed || failed {
			continue
		}
		if err := put(ctx, tx, w, next); err != nil {
			return err
		}
	}
	if failed {
		return errs
	}
	return tx.Commit()
}

func put(ctx context.Context, tx *sql.Tx, w Write, next Item) error {
	if next == nil {
		_, err := tx.ExecContext(ctx, `DELETE FROM ddb_items WHERE tbl = $1 AND pk = $2 AND sk = $3`, w.Table, w.Key.pk, w.Key.sk)
		return err
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `
INSERT INTO ddb_items (tbl, pk, sk, item, size, expires_at) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (tbl, pk, sk) DO UPDATE SET item = EXCLUDED.item, size = EXCLUDED.size, expires_at = EXCLUDED.expires_at
RETURNING id`, w.Table, w.Key.pk, w.Key.sk, b, itemSize(next), expiry(w.Spec, next)).Scan(&id); err != nil {
		return err
	}
	return reindex(ctx, tx, w.Table, w.Spec, id, next)
}

func reindex(ctx context.Context, tx *sql.Tx, table string, t service.TableSpec, id int64, it Item) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM ddb_index WHERE item_id = $1`, id); err != nil {
		return err
	}
	for _, i := range t.Indexes {
		if k, ok := indexKey(i, it); ok {
			if _, err := tx.ExecContext(ctx, `INSERT INTO ddb_index (item_id, tbl, idx, pk, sk) VALUES ($1, $2, $3, $4, $5)`, id, table, i.Name, k.pk, k.sk); err != nil {
				return err
			}
		}
	}
	return nil
}

// Range は読む範囲。PK が nil なら全部（Scan）
type Range struct {
	Table string
	Spec  service.TableSpec
	Index *service.TableIndex
	PK    []byte
	// From・To はソートキーの範囲（nil なら端まで）。FromOpen・ToOpen なら、その値を含まない
	From, To         []byte
	FromOpen, ToOpen bool
	Prefix           []byte
	Backward         bool
	// Start の次から読む（前の LastEvaluatedKey）
	Start Item
	Limit int
}

// Read は範囲の項目を順に読む。Limit 個か 1 MB で止まり、続きがあるなら最後に読んだ項目のキーを返す
func (s *Store) Read(ctx context.Context, r Range) (items []Item, last Item, err error) {
	// 並びは（パーティション, ソート, 元の pk, 元の sk）。索引では同じキーの項目がいくつもあるので、元のキーまで見て順を決める
	from, where, cols := `ddb_items i`, []string{`i.tbl = $1`}, []string{"i.pk", "i.sk"}
	args := []any{r.Table}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	pk, sk := "i.pk", "i.sk"
	if r.Index != nil {
		from, pk, sk = `ddb_index x JOIN ddb_items i ON i.id = x.item_id`, "x.pk", "x.sk"
		where = []string{`x.tbl = $1`, `x.idx = ` + arg(r.Index.Name)}
		cols = []string{"x.pk", "x.sk", "i.pk", "i.sk"}
	}
	if r.PK != nil {
		where = append(where, pk+" = "+arg(r.PK))
	}
	if r.From != nil {
		op := " >= "
		if r.FromOpen {
			op = " > "
		}
		where = append(where, sk+op+arg(r.From))
	}
	if r.To != nil {
		op := " <= "
		if r.ToOpen {
			op = " < "
		}
		where = append(where, sk+op+arg(r.To))
	}
	if r.Prefix != nil {
		where = append(where, sk+" >= "+arg(r.Prefix), fmt.Sprintf("substring(%s from 1 for %d) = %s", sk, len(r.Prefix), arg(r.Prefix)))
	}
	dir, op := "ASC", ">"
	if r.Backward {
		dir, op = "DESC", "<"
	}
	if r.Start != nil {
		k, err := keyOf(r.Spec, r.Start)
		if err != nil {
			return nil, nil, invalidf("The provided starting key is invalid")
		}
		start := []any{k.pk, k.sk}
		if r.Index != nil {
			ik, ok := indexKey(*r.Index, r.Start)
			if !ok {
				return nil, nil, invalidf("The provided starting key is invalid")
			}
			start = append([]any{ik.pk, ik.sk}, start...)
		}
		marks := []string{}
		for _, v := range start {
			marks = append(marks, arg(v))
		}
		where = append(where, fmt.Sprintf("(%s) %s (%s)", strings.Join(cols, ", "), op, strings.Join(marks, ", ")))
	}
	order := []string{}
	for _, c := range cols {
		order = append(order, c+" "+dir)
	}
	q := `SELECT i.item, i.size FROM ` + from + ` WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + strings.Join(order, ", ")
	// 1 つ多く読んで、続きがあるかを確かめる。大きさで止まることもあるので、少しずつ流して読む
	limit := 10_000
	if r.Limit > 0 {
		limit = min(limit, r.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q+fmt.Sprintf(" LIMIT %d", limit+1), args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		if len(items) == limit || total >= maxPageBytes {
			return items, keyAttributes(r.Spec, r.Index, items[len(items)-1]), nil
		}
		var b []byte
		var size int
		if err := rows.Scan(&b, &size); err != nil {
			return nil, nil, err
		}
		it, err := decodeItem(b)
		if err != nil {
			return nil, nil, err
		}
		items, total = append(items, it), total+size
	}
	return items, nil, rows.Err()
}

// Ensure は定義に合わせて、索引と自動で消す時刻を作り直す（定義が変わったときだけ）
func (s *Store) Ensure(ctx context.Context, table string, t service.TableSpec) error {
	def, err := json.Marshal(t.Indexes)
	if err != nil {
		return err
	}
	keyDef, err := json.Marshal(service.TableSpec{PartitionKey: t.PartitionKey, SortKey: t.SortKey})
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var keys, indexes, ttl string
	err = tx.QueryRowContext(ctx, `SELECT keys, indexes, ttl FROM ddb_tables WHERE tbl = $1`, table).Scan(&keys, &indexes, &ttl)
	if err == nil && keys == string(keyDef) && indexes == string(def) && ttl == t.TTLAttribute {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// 作り直すあいだの書き込みが索引から漏れないよう、書き込みを待たせる（読むのは止めない）
	if _, err := tx.ExecContext(ctx, `LOCK TABLE ddb_items IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	// 項目は前のキーで並べてあるので、項目があるままキーは変えられない
	if keys != "" && keys != string(keyDef) {
		var any bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ddb_items WHERE tbl = $1)`, table).Scan(&any); err != nil {
			return err
		}
		if any {
			return fmt.Errorf("table %s: the key schema cannot be changed while the table has items", table)
		}
	}
	for after := int64(0); ; {
		type row struct {
			id int64
			b  []byte
		}
		var batch []row
		rows, err := tx.QueryContext(ctx, `SELECT id, item FROM ddb_items WHERE tbl = $1 AND id > $2 ORDER BY id LIMIT 200`, table, after)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.b); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			it, err := decodeItem(r.b)
			if err != nil {
				return err
			}
			if err := reindex(ctx, tx, table, t, r.id, it); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE ddb_items SET expires_at = $2 WHERE id = $1`, r.id, expiry(t, it)); err != nil {
				return err
			}
			after = r.id
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO ddb_tables (tbl, keys, indexes, ttl) VALUES ($1, $2, $3, $4)
ON CONFLICT (tbl) DO UPDATE SET keys = EXCLUDED.keys, indexes = EXCLUDED.indexes, ttl = EXCLUDED.ttl`, table, string(keyDef), string(def), t.TTLAttribute); err != nil {
		return err
	}
	return tx.Commit()
}

// Expire は時刻の過ぎた項目を消す
func (s *Store) Expire(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ddb_items WHERE expires_at IS NOT NULL AND expires_at <= $1`, now.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type TableStats struct {
	Items int64 `json:"items"`
	Bytes int64 `json:"bytes"`
}

func (s *Store) Stats(ctx context.Context) (map[string]TableStats, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tbl, count(*), coalesce(sum(size), 0) FROM ddb_items GROUP BY tbl`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]TableStats{}
	for rows.Next() {
		var name string
		var st TableStats
		if err := rows.Scan(&name, &st.Items, &st.Bytes); err != nil {
			return nil, err
		}
		out[name] = st
	}
	return out, rows.Err()
}

func sameKey(a, b key) bool { return bytes.Equal(a.pk, b.pk) && bytes.Equal(a.sk, b.sk) }
