package dynamo

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// MaxTableBytes は 1 つのテーブルに置ける量（共有の PostgreSQL のディスクを使い切らないように）
const MaxTableBytes = 1 << 30

// Allow は、呼んだ人がこの操作をしてよいか（だめならエラー）
type Allow func(action, resource string) error

// Service は DynamoDB の操作
type Service struct {
	store  *Store
	mu     sync.RWMutex
	tables map[string]service.TableSpec
	bytes  map[string]TableStats
}

func New(store *Store) *Service {
	return &Service{store: store, tables: map[string]service.TableSpec{}, bytes: map[string]TableStats{}}
}

// SetTables は定義を入れ替える。索引を作り直せなかったテーブルは、前の定義のまま使う
func (s *Service) SetTables(ctx context.Context, list []service.TableObject) error {
	var errs []error
	next := map[string]service.TableSpec{}
	for _, t := range list {
		spec := t.Spec.Normalize()
		if spec.Validate(t.Name) != nil {
			continue
		}
		if err := s.store.Ensure(ctx, t.Name, spec); err != nil {
			errs = append(errs, err)
			s.mu.RLock()
			old, ok := s.tables[t.Name]
			s.mu.RUnlock()
			if !ok {
				continue
			}
			spec = old
		}
		next[t.Name] = spec
	}
	s.mu.Lock()
	s.tables = next
	s.mu.Unlock()
	return errors.Join(errs...)
}

// SetStats は大きさの数え直しの結果（上限を超えたテーブルには書かせない）
func (s *Service) SetStats(st map[string]TableStats) {
	s.mu.Lock()
	s.bytes = st
	s.mu.Unlock()
}

func (s *Service) spec(name string) (service.TableSpec, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tables[name]
	if !ok {
		return t, &Error{Code: "ResourceNotFoundException", Message: "Requested resource not found: Table: " + name + " not found"}
	}
	return t, nil
}

func (s *Service) writable(name string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.bytes[name].Bytes >= MaxTableBytes {
		return &Error{Code: "ProvisionedThroughputExceededException", Message: "The table has reached its size limit (1 GiB)"}
	}
	return nil
}

// request はどの操作でも使う項目。古い書き方（Expected・KeyConditions など）は受けない
type request struct {
	TableName, IndexName string
	Key, Item            Item
	ExclusiveStartKey    Item

	ConditionExpression, FilterExpression, KeyConditionExpression, ProjectionExpression, UpdateExpression string

	ExpressionAttributeNames  map[string]string
	ExpressionAttributeValues Item

	ReturnValues, ReturnValuesOnConditionCheckFailure string

	Limit            int
	ScanIndexForward *bool
	Select           string
	Segment          *int
	TotalSegments    int

	RequestItems  json.RawMessage
	TransactItems []map[string]request

	Expected, AttributeUpdates, KeyConditions, QueryFilter, ScanFilter, AttributesToGet json.RawMessage
}

var operations = map[string]func(*Service, context.Context, request, Allow) (any, error){
	"GetItem": (*Service).getItem, "PutItem": (*Service).write, "UpdateItem": (*Service).write, "DeleteItem": (*Service).write,
	"Query": (*Service).query, "Scan": (*Service).query,
	"BatchGetItem": (*Service).batchGet, "BatchWriteItem": (*Service).batchWrite,
	"TransactWriteItems": (*Service).transactWrite, "TransactGetItems": (*Service).transactGet,
	"DescribeTable": (*Service).describe, "ListTables": (*Service).list,
}

type opKey struct{}

func operation(ctx context.Context) string { op, _ := ctx.Value(opKey{}).(string); return op }

// Do は 1 つの操作をする。op は X-Amz-Target の後ろ（GetItem など）
func (s *Service) Do(ctx context.Context, op string, body []byte, allow Allow) (any, error) {
	run, ok := operations[op]
	if !ok {
		return nil, &Error{Code: "UnknownOperationException", Message: op + " is not supported. Tables are created in the console"}
	}
	var r request
	if err := json.Unmarshal(body, &r); err != nil {
		var e *Error
		if errors.As(err, &e) {
			return nil, e
		}
		return nil, &Error{Code: "SerializationException", Message: "The request body could not be read"}
	}
	for _, legacy := range []json.RawMessage{r.Expected, r.AttributeUpdates, r.KeyConditions, r.QueryFilter, r.ScanFilter, r.AttributesToGet} {
		if len(legacy) > 0 && string(legacy) != "null" {
			return nil, invalidf("Legacy conditional parameters are not supported. Use expressions instead")
		}
	}
	return run(s, context.WithValue(ctx, opKey{}, op), r, allow)
}

// table は許可を確かめてから定義を返す（許可のない人に、テーブルがあるかどうかを教えない）
func (s *Service) table(op, name string, allow Allow) (service.TableSpec, error) {
	if err := allow("dynamodb:"+op, service.ResourceTable+"/"+name); err != nil {
		return service.TableSpec{}, err
	}
	return s.spec(name)
}

func projection(r request, scope *Scope) (func(Item) Item, error) {
	if r.ProjectionExpression == "" {
		return func(it Item) Item { return it }, nil
	}
	return ParseProjection(r.ProjectionExpression, scope)
}

func (s *Service) getItem(ctx context.Context, r request, allow Allow) (any, error) {
	it, err := s.read(ctx, r, allow)
	if err != nil || it == nil {
		return map[string]any{}, err
	}
	return map[string]any{"Item": it}, nil
}

func (s *Service) read(ctx context.Context, r request, allow Allow) (Item, error) {
	t, err := s.table("GetItem", r.TableName, allow)
	if err != nil {
		return nil, err
	}
	scope := NewScope(r.ExpressionAttributeNames, nil)
	pick, err := projection(r, scope)
	if err != nil {
		return nil, err
	}
	if err := scope.Unused(); err != nil {
		return nil, err
	}
	k, err := onlyKey(t, r.Key)
	if err != nil {
		return nil, err
	}
	it, err := s.store.Get(ctx, r.TableName, k)
	if err != nil || it == nil {
		return nil, err
	}
	return pick(it), nil
}

func checkItem(t service.TableSpec, it Item) error {
	if itemSize(it) > maxItemBytes {
		return invalidf("Item size has exceeded the maximum allowed size")
	}
	// 索引のキーは、あるなら型が合っていなければならない
	for _, i := range t.Indexes {
		keys := []service.KeyAttribute{i.PartitionKey}
		if i.SortKey != nil {
			keys = append(keys, *i.SortKey)
		}
		for _, k := range keys {
			v, ok := it[k.Name]
			if n := len(sortKey(v)); ok && (v.Type != k.Type || n == 0 || n > maxKeyBytes) {
				return invalidf("One or more parameter values were invalid: Type mismatch or invalid size for Index Key %s Expected: %s Actual: %s IndexName: %s", k.Name, k.Type, v.Type, i.Name)
			}
		}
	}
	return nil
}

// plan は 1 つの書き込みを組み立てる。result は、書いたあとに前と後の項目を受け取る
func (s *Service) plan(op string, r request, allow Allow) (w Write, update *Update, result func() (old, next Item), err error) {
	action := op
	if op == "ConditionCheck" {
		action = "ConditionCheckItem"
	}
	t, err := s.table(action, r.TableName, allow)
	if err != nil {
		return w, nil, nil, err
	}
	if op == "PutItem" || op == "UpdateItem" {
		if err := s.writable(r.TableName); err != nil {
			return w, nil, nil, err
		}
	}
	scope := NewScope(r.ExpressionAttributeNames, r.ExpressionAttributeValues)
	match := func(Item) bool { return true }
	if r.ConditionExpression != "" {
		c, err := ParseCondition("ConditionExpression", r.ConditionExpression, scope)
		if err != nil {
			return w, nil, nil, err
		}
		match = c.Match
	} else if op == "ConditionCheck" {
		return w, nil, nil, invalidf("The ConditionExpression is required")
	}
	w = Write{Table: r.TableName, Spec: t}
	change := func(Item) (Item, error) { return nil, nil }
	switch op {
	case "PutItem":
		if w.Key, err = keyOf(t, r.Item); err != nil {
			return w, nil, nil, err
		}
		if err := checkItem(t, r.Item); err != nil {
			return w, nil, nil, err
		}
		change = func(Item) (Item, error) { return r.Item, nil }
	case "UpdateItem":
		if w.Key, err = onlyKey(t, r.Key); err != nil {
			return w, nil, nil, err
		}
		if r.UpdateExpression != "" {
			if update, err = ParseUpdate(r.UpdateExpression, scope); err != nil {
				return w, nil, nil, err
			}
			for name := range r.Key {
				if update.Touches(name) {
					return w, nil, nil, invalidf("One or more parameter values were invalid: Cannot update attribute %s. This attribute is part of the key", name)
				}
			}
		}
		change = func(old Item) (Item, error) {
			if old == nil {
				old = r.Key
			}
			if update == nil {
				return old, nil
			}
			next, err := update.Apply(old)
			if err != nil {
				return nil, err
			}
			return next, checkItem(t, next)
		}
	default:
		if w.Key, err = onlyKey(t, r.Key); err != nil {
			return w, nil, nil, err
		}
	}
	if err := scope.Unused(); err != nil {
		return w, nil, nil, err
	}
	var before, after Item
	w.Next = func(old Item) (Item, bool, error) {
		if !match(old) {
			e := &Error{Code: "ConditionalCheckFailedException", Message: "The conditional request failed"}
			if r.ReturnValuesOnConditionCheckFailure == "ALL_OLD" {
				e.Item = old
			}
			return nil, false, e
		}
		if op == "ConditionCheck" {
			return nil, false, nil
		}
		next, err := change(old)
		before, after = old, next
		return next, err == nil, err
	}
	return w, update, func() (Item, Item) { return before, after }, nil
}

func (s *Service) write(ctx context.Context, r request, allow Allow) (any, error) {
	op := operation(ctx)
	returns := []string{"", "NONE", "ALL_OLD"}
	if op == "UpdateItem" {
		returns = append(returns, "ALL_NEW", "UPDATED_OLD", "UPDATED_NEW")
	}
	if !slices.Contains(returns, r.ReturnValues) {
		return nil, invalidf("Return values set to invalid value")
	}
	w, update, result, err := s.plan(op, r, allow)
	if err != nil {
		return nil, err
	}
	if err := s.store.Apply(ctx, []Write{w}); err != nil {
		var list WriteErrors
		if errors.As(err, &list) {
			return nil, list[0]
		}
		return nil, err
	}
	old, next := result()
	var attrs Item
	switch r.ReturnValues {
	case "ALL_OLD":
		attrs = old
	case "ALL_NEW":
		attrs = next
	case "UPDATED_OLD":
		if update != nil {
			attrs = update.Changed(old)
		}
	case "UPDATED_NEW":
		if update != nil {
			attrs = update.Changed(next)
		}
	}
	if len(attrs) == 0 {
		return map[string]any{}, nil
	}
	return map[string]any{"Attributes": attrs}, nil
}

// keyRange は KeyConditionExpression を、読む範囲に直す
func keyRange(c *cond, pk service.KeyAttribute, sk *service.KeyAttribute, out *Range) error {
	bad := invalidf("Query condition missed key schema element, or the key condition is not supported")
	parts := []*cond{c}
	if c.op == "AND" {
		parts = c.kids
	}
	for _, p := range parts {
		if len(p.args) < 2 || len(p.args[0].path) != 1 || p.args[0].size {
			return bad
		}
		vals := [][]byte{}
		name := p.args[0].path[0].name
		attr := pk
		if sk != nil && name == sk.Name {
			attr = *sk
		} else if name != pk.Name {
			return bad
		}
		for _, a := range p.args[1:] {
			if a.literal == nil {
				return bad
			}
			if a.literal.Type != attr.Type {
				return invalidf("One or more parameter values were invalid: Condition parameter type does not match schema type")
			}
			// nil は「条件なし」の意味なので、空の値と区別する
			vals = append(vals, append([]byte{}, sortKey(*a.literal)...))
		}
		if name == pk.Name {
			if p.op != "=" || out.PK != nil {
				return bad
			}
			out.PK = vals[0]
			continue
		}
		if out.From != nil || out.To != nil || out.Prefix != nil {
			return bad
		}
		switch p.op {
		case "=":
			out.From, out.To = vals[0], vals[0]
		case "<", "<=":
			out.To, out.ToOpen = vals[0], p.op == "<"
		case ">", ">=":
			out.From, out.FromOpen = vals[0], p.op == ">"
		case "BETWEEN":
			out.From, out.To = vals[0], vals[1]
		case "begins_with":
			if attr.Type == "N" {
				return bad
			}
			out.Prefix = vals[0]
		default:
			return bad
		}
	}
	if out.PK == nil {
		return bad
	}
	return nil
}

func (s *Service) query(ctx context.Context, r request, allow Allow) (any, error) {
	op := operation(ctx)
	t, err := s.table(op, r.TableName, allow)
	if err != nil {
		return nil, err
	}
	rng := Range{Table: r.TableName, Spec: t, Start: r.ExclusiveStartKey, Limit: r.Limit, Backward: r.ScanIndexForward != nil && !*r.ScanIndexForward}
	if r.Limit < 0 {
		return nil, invalidf("Limit must be greater than or equal to 1")
	}
	pk, sk := t.PartitionKey, t.SortKey
	if r.IndexName != "" {
		i := slices.IndexFunc(t.Indexes, func(i service.TableIndex) bool { return i.Name == r.IndexName })
		if i < 0 {
			return nil, invalidf("The table does not have the specified index: %s", r.IndexName)
		}
		rng.Index, pk, sk = &t.Indexes[i], t.Indexes[i].PartitionKey, t.Indexes[i].SortKey
	}
	scope := NewScope(r.ExpressionAttributeNames, r.ExpressionAttributeValues)
	if op == "Query" {
		c, err := ParseCondition("KeyConditionExpression", r.KeyConditionExpression, scope)
		if err != nil {
			return nil, err
		}
		if err := keyRange(c, pk, sk, &rng); err != nil {
			return nil, err
		}
	}
	match := func(Item) bool { return true }
	if r.FilterExpression != "" {
		c, err := ParseCondition("FilterExpression", r.FilterExpression, scope)
		if err != nil {
			return nil, err
		}
		match = c.Match
	}
	pick, err := projection(r, scope)
	if err != nil {
		return nil, err
	}
	if err := scope.Unused(); err != nil {
		return nil, err
	}
	// 分けて読む Scan は、1 つ目にだけ全部を返す（ほかは空）。結果は分けないときと同じになる
	if op == "Scan" && r.Segment != nil && *r.Segment > 0 {
		return map[string]any{"Items": []Item{}, "Count": 0, "ScannedCount": 0}, nil
	}
	items, last, err := s.store.Read(ctx, rng)
	if err != nil {
		return nil, err
	}
	out := []Item{}
	for _, it := range items {
		if match(it) {
			out = append(out, pick(it))
		}
	}
	res := map[string]any{"Count": len(out), "ScannedCount": len(items)}
	if r.Select != "COUNT" {
		res["Items"] = out
	}
	if last != nil {
		res["LastEvaluatedKey"] = last
	}
	return res, nil
}

func (s *Service) batchGet(ctx context.Context, r request, allow Allow) (any, error) {
	var tables map[string]struct {
		Keys                     []Item
		ProjectionExpression     string
		ExpressionAttributeNames map[string]string
	}
	if err := json.Unmarshal(r.RequestItems, &tables); err != nil {
		return nil, invalidf("RequestItems is invalid")
	}
	n := 0
	for _, t := range tables {
		n += len(t.Keys)
	}
	if n == 0 || n > 100 {
		return nil, invalidf("Too many items requested for the BatchGetItem call, or none")
	}
	out := map[string][]Item{}
	for name, t := range tables {
		out[name] = []Item{}
		for _, k := range t.Keys {
			it, err := s.read(ctx, request{TableName: name, Key: k, ProjectionExpression: t.ProjectionExpression, ExpressionAttributeNames: t.ExpressionAttributeNames}, allow)
			if err != nil {
				return nil, err
			}
			if it != nil {
				out[name] = append(out[name], it)
			}
		}
	}
	return map[string]any{"Responses": out, "UnprocessedKeys": map[string]any{}}, nil
}

// unique は、同じ項目を 2 回書こうとしていないか
func unique(writes []Write) error {
	for i, a := range writes {
		for _, b := range writes[:i] {
			if a.Table == b.Table && sameKey(a.Key, b.Key) {
				return invalidf("Provided list of item keys contains duplicates")
			}
		}
	}
	return nil
}

func (s *Service) batchWrite(ctx context.Context, r request, allow Allow) (any, error) {
	var tables map[string][]map[string]request
	if err := json.Unmarshal(r.RequestItems, &tables); err != nil {
		return nil, invalidf("RequestItems is invalid")
	}
	var writes []Write
	for name, list := range tables {
		for _, e := range list {
			for kind, req := range e {
				op := map[string]string{"PutRequest": "PutItem", "DeleteRequest": "DeleteItem"}[kind]
				if op == "" || len(e) != 1 {
					return nil, invalidf("Supplied WriteRequest must contain exactly one of PutRequest or DeleteRequest")
				}
				w, _, _, err := s.plan(op, request{TableName: name, Item: req.Item, Key: req.Key}, allow)
				if err != nil {
					return nil, err
				}
				writes = append(writes, w)
			}
		}
	}
	if len(writes) == 0 || len(writes) > 25 {
		return nil, invalidf("Too many items requested for the BatchWriteItem call, or none")
	}
	if err := unique(writes); err != nil {
		return nil, err
	}
	if err := s.store.Apply(ctx, writes); err != nil {
		return nil, err
	}
	return map[string]any{"UnprocessedItems": map[string]any{}}, nil
}

// Cancelled はトランザクションの取り消し。Reasons は項目ごとの理由
type Cancelled struct{ Reasons []map[string]any }

func (c *Cancelled) Error() string {
	return "Transaction cancelled, please refer cancellation reasons for specific reasons"
}

func (s *Service) transactWrite(ctx context.Context, r request, allow Allow) (any, error) {
	if len(r.TransactItems) == 0 || len(r.TransactItems) > 100 {
		return nil, invalidf("TransactItems must have between 1 and 100 items")
	}
	var writes []Write
	for _, e := range r.TransactItems {
		for kind, req := range e {
			op := map[string]string{"Put": "PutItem", "Update": "UpdateItem", "Delete": "DeleteItem", "ConditionCheck": "ConditionCheck"}[kind]
			if op == "" || len(e) != 1 {
				return nil, invalidf("TransactItems can only contain one of Check, Put, Update or Delete")
			}
			w, _, _, err := s.plan(op, req, allow)
			if err != nil {
				return nil, err
			}
			writes = append(writes, w)
		}
	}
	if err := unique(writes); err != nil {
		return nil, err
	}
	err := s.store.Apply(ctx, writes)
	var list WriteErrors
	if !errors.As(err, &list) {
		return map[string]any{}, err
	}
	c := &Cancelled{}
	for _, err := range list {
		reason := map[string]any{"Code": "None"}
		var e *Error
		if errors.As(err, &e) {
			reason = map[string]any{"Code": e.Code, "Message": e.Message}
			if e.Code == "ConditionalCheckFailedException" {
				reason["Code"] = "ConditionalCheckFailed"
			} else if e.Code == "ValidationException" {
				reason["Code"] = "ValidationError"
			}
			if e.Item != nil {
				reason["Item"] = e.Item
			}
		} else if err != nil {
			return nil, err
		}
		c.Reasons = append(c.Reasons, reason)
	}
	return nil, c
}

func (s *Service) transactGet(ctx context.Context, r request, allow Allow) (any, error) {
	if len(r.TransactItems) == 0 || len(r.TransactItems) > 100 {
		return nil, invalidf("TransactItems must have between 1 and 100 items")
	}
	out := []any{}
	for _, e := range r.TransactItems {
		req, ok := e["Get"]
		if !ok || len(e) != 1 {
			return nil, invalidf("TransactItems can only contain Get")
		}
		it, err := s.read(ctx, req, allow)
		if err != nil {
			return nil, err
		}
		if it == nil {
			out = append(out, map[string]any{})
		} else {
			out = append(out, map[string]any{"Item": it})
		}
	}
	return map[string]any{"Responses": out}, nil
}

func (s *Service) describe(_ context.Context, r request, allow Allow) (any, error) {
	t, err := s.table("DescribeTable", r.TableName, allow)
	if err != nil {
		return nil, err
	}
	types := map[string]string{}
	schema := func(pk service.KeyAttribute, sk *service.KeyAttribute) []any {
		types[pk.Name] = pk.Type
		out := []any{map[string]string{"AttributeName": pk.Name, "KeyType": "HASH"}}
		if sk != nil {
			types[sk.Name] = sk.Type
			out = append(out, map[string]string{"AttributeName": sk.Name, "KeyType": "RANGE"})
		}
		return out
	}
	s.mu.RLock()
	st := s.bytes[r.TableName]
	s.mu.RUnlock()
	const arn = "arn:aws:dynamodb:ap-northeast-1:000000000000:table/"
	out := map[string]any{"TableName": r.TableName, "TableStatus": "ACTIVE", "TableArn": arn + r.TableName, "ItemCount": st.Items, "TableSizeBytes": st.Bytes,
		"KeySchema": schema(t.PartitionKey, t.SortKey), "BillingModeSummary": map[string]string{"BillingMode": "PAY_PER_REQUEST"}}
	indexes := []any{}
	for _, i := range t.Indexes {
		indexes = append(indexes, map[string]any{"IndexName": i.Name, "IndexStatus": "ACTIVE", "IndexArn": arn + r.TableName + "/index/" + i.Name,
			"KeySchema": schema(i.PartitionKey, i.SortKey), "Projection": map[string]string{"ProjectionType": "ALL"}})
	}
	if len(indexes) > 0 {
		out["GlobalSecondaryIndexes"] = indexes
	}
	attrs := []any{}
	for name, typ := range types {
		attrs = append(attrs, map[string]string{"AttributeName": name, "AttributeType": typ})
	}
	out["AttributeDefinitions"] = attrs
	return map[string]any{"Table": out}, nil
}

func (s *Service) list(_ context.Context, _ request, allow Allow) (any, error) {
	if err := allow("dynamodb:ListTables", service.ResourceTable+"/*"); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := []string{}
	for n := range s.tables {
		names = append(names, n)
	}
	slices.Sort(names)
	return map[string]any{"TableNames": names}, nil
}
