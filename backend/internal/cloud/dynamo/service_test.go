package dynamo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

func testService(t *testing.T) (*Service, *Store) {
	t.Helper()
	dsn := os.Getenv("CORE_TEST_DSN")
	if dsn == "" {
		t.Skip("CORE_TEST_DSN がない")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, ctx := NewStore(db), context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`TRUNCATE ddb_items, ddb_index, ddb_tables`); err != nil {
		t.Fatal(err)
	}
	return New(store), store
}

func S(n string) *service.KeyAttribute { return &service.KeyAttribute{Name: n, Type: "S"} }

var orders = service.TableSpec{PartitionKey: *S("user"), SortKey: &service.KeyAttribute{Name: "no", Type: "N"}, TTLAttribute: "ttl",
	Indexes: []service.TableIndex{{Name: "by-status", PartitionKey: *S("status"), SortKey: S("at")}}}

func anyone(string, string) error { return nil }

func call(t *testing.T, s *Service, op, body string) (string, error) {
	t.Helper()
	out, err := s.Do(context.Background(), op, []byte(body), anyone)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), nil
}

func must(t *testing.T, s *Service, op, body string) string {
	t.Helper()
	out, err := call(t, s, op, body)
	if err != nil {
		t.Fatalf("%s %s: %v", op, body, err)
	}
	return out
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return fmt.Sprint(err)
}

func TestItems(t *testing.T) {
	s, store := testService(t)
	ctx := context.Background()
	if err := s.SetTables(ctx, []service.TableObject{{Name: "orders", Spec: orders}}); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		status := "open"
		if i%3 == 0 {
			status = "done"
		}
		must(t, s, "PutItem", fmt.Sprintf(`{"TableName":"orders","Item":{"user":{"S":"a"},"no":{"N":"%d"},"status":{"S":"%s"},"at":{"S":"same"}}}`, i, status))
	}
	// 数のソートキーは、大きさの順（10 は 9 の後ろ）。2 ページに分けても、抜けと重なりがない
	got, start := []string{}, ""
	for range 5 {
		var page struct {
			Items            []Item
			LastEvaluatedKey json.RawMessage
		}
		_ = json.Unmarshal([]byte(must(t, s, "Query", `{"TableName":"orders","KeyConditionExpression":"#u = :a AND no >= :n","ExpressionAttributeNames":{"#u":"user"},"ExpressionAttributeValues":{":a":{"S":"a"},":n":{"N":"2"}},"Limit":4`+start+`}`)), &page)
		for _, it := range page.Items {
			got = append(got, it["no"].Str)
		}
		if page.LastEvaluatedKey == nil {
			break
		}
		start = `,"ExclusiveStartKey":` + string(page.LastEvaluatedKey)
	}
	if strings.Join(got, " ") != "2 3 4 5 6 7 8 9 10 11" {
		t.Error(got)
	}
	// 索引: 同じソートキーの項目がいくつあっても、ページをまたいで全部読める
	n, start := 0, ""
	for range 10 {
		var page struct {
			Items            []Item
			LastEvaluatedKey json.RawMessage
		}
		_ = json.Unmarshal([]byte(must(t, s, "Query", `{"TableName":"orders","IndexName":"by-status","ScanIndexForward":false,"KeyConditionExpression":"#s = :s and begins_with(#a, :p)","ExpressionAttributeNames":{"#s":"status","#a":"at"},"ExpressionAttributeValues":{":s":{"S":"open"},":p":{"S":"sa"}},"Limit":3`+start+`}`)), &page)
		n += len(page.Items)
		if page.LastEvaluatedKey == nil {
			break
		}
		start = `,"ExclusiveStartKey":` + string(page.LastEvaluatedKey)
	}
	if n != 8 {
		t.Errorf("索引から %d 件", n)
	}
	if out := must(t, s, "Scan", `{"TableName":"orders","FilterExpression":"no < :n","ExpressionAttributeValues":{":n":{"N":"2"}},"Select":"COUNT"}`); out != `{"Count":2,"ScannedCount":12}` {
		t.Error(out)
	}
	// 更新すると索引も変わる
	out := must(t, s, "UpdateItem", `{"TableName":"orders","Key":{"user":{"S":"a"},"no":{"N":"1.0"}},"UpdateExpression":"SET #s = :d ADD hits :one","ExpressionAttributeNames":{"#s":"status"},"ExpressionAttributeValues":{":d":{"S":"done"},":one":{"N":"1"}},"ReturnValues":"UPDATED_NEW"}`)
	if out != `{"Attributes":{"hits":{"N":"1"},"status":{"S":"done"}}}` {
		t.Error(out)
	}
	if out := must(t, s, "Query", `{"TableName":"orders","IndexName":"by-status","KeyConditionExpression":"#s = :s","ExpressionAttributeNames":{"#s":"status"},"ExpressionAttributeValues":{":s":{"S":"done"}},"Select":"COUNT"}`); out != `{"Count":5,"ScannedCount":5}` {
		t.Error(out)
	}
	// 条件付き
	_, err := call(t, s, "PutItem", `{"TableName":"orders","Item":{"user":{"S":"a"},"no":{"N":"1"}},"ConditionExpression":"attribute_not_exists(no)","ReturnValuesOnConditionCheckFailure":"ALL_OLD"}`)
	var e *Error
	if !errors.As(err, &e) || e.Code != "ConditionalCheckFailedException" || e.Item["hits"].Str != "1" {
		t.Error(err)
	}
	// 索引をあとから足す・TTL
	next := orders
	next.Indexes = append([]service.TableIndex{{Name: "by-no", PartitionKey: service.KeyAttribute{Name: "no", Type: "N"}}}, orders.Indexes...)
	if err := s.SetTables(ctx, []service.TableObject{{Name: "orders", Spec: next}}); err != nil {
		t.Fatal(err)
	}
	if out := must(t, s, "Query", `{"TableName":"orders","IndexName":"by-no","KeyConditionExpression":"no = :n","ExpressionAttributeValues":{":n":{"N":"7"}},"ProjectionExpression":"at"}`); !strings.Contains(out, `"Items":[{"at":{"S":"same"}}]`) {
		t.Error(out)
	}
	// 項目があるあいだは、キーを変えさせない（前の定義のまま動く）
	moved := next
	moved.PartitionKey = *S("other")
	if err := s.SetTables(ctx, []service.TableObject{{Name: "orders", Spec: moved}}); err == nil {
		t.Error("項目があるのにキーを変えられた")
	}
	must(t, s, "UpdateItem", `{"TableName":"orders","Key":{"user":{"S":"a"},"no":{"N":"0"}},"UpdateExpression":"SET #t = :t","ExpressionAttributeNames":{"#t":"ttl"},"ExpressionAttributeValues":{":t":{"N":"1000"}}}`)
	if n, err := store.Expire(ctx, time.Now()); n != 1 || err != nil {
		t.Error(n, err)
	}
	if out := must(t, s, "GetItem", `{"TableName":"orders","Key":{"user":{"S":"a"},"no":{"N":"0"}}}`); out != `{}` {
		t.Error(out)
	}
	if st, err := store.Stats(ctx); err != nil || st["orders"].Items != 11 {
		t.Error(st, err)
	}

	for body, want := range map[string]string{
		`{"TableName":"none","Key":{"id":{"S":"a"}}}`:                                            "ResourceNotFoundException",
		`{"TableName":"orders","Key":{"user":{"S":"a"}}}`:                                        "ValidationException",
		`{"TableName":"orders","Key":{"user":{"S":"a"},"no":{"S":"1"}}}`:                         "ValidationException",
		`{"TableName":"orders","Key":{"user":{"S":""},"no":{"N":"1"}}}`:                          "ValidationException",
		`{"TableName":"orders","Key":{"user":{"S":"a"},"no":{"N":"1"}},"AttributesToGet":["a"]}`: "ValidationException",
		`{"TableName":1}`: "SerializationException",
	} {
		if _, err := call(t, s, "GetItem", body); code(err) != want {
			t.Errorf("%s: %v", body, err)
		}
	}
	if _, err := call(t, s, "PutItem", `{"TableName":"orders","Item":{"user":{"S":"a"},"no":{"N":"1"},"x":{"S":"`+strings.Repeat("a", maxItemBytes)+`"}}}`); code(err) != "ValidationException" {
		t.Error(err)
	}
	if _, err := call(t, s, "PutItem", `{"TableName":"orders","Item":{"user":{"S":"a"},"no":{"N":"1"},"status":{"N":"1"}}}`); code(err) != "ValidationException" {
		t.Error("索引のキーの型違いが通った", err)
	}
}

func TestTransactionsAndRaces(t *testing.T) {
	s, _ := testService(t)
	counter := service.TableSpec{PartitionKey: *S("id")}
	if err := s.SetTables(context.Background(), []service.TableObject{{Name: "counter", Spec: counter}}); err != nil {
		t.Fatal(err)
	}
	// まだない項目に同時に足しても、数え落とさない
	var wg sync.WaitGroup
	wins := make(chan bool, 40)
	for range 20 {
		wg.Go(func() {
			_, err := call(t, s, "UpdateItem", `{"TableName":"counter","Key":{"id":{"S":"n"}},"UpdateExpression":"ADD c :one","ExpressionAttributeValues":{":one":{"N":"1"}}}`)
			if err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			_, err := call(t, s, "PutItem", `{"TableName":"counter","Item":{"id":{"S":"lock"}},"ConditionExpression":"attribute_not_exists(id)"}`)
			wins <- err == nil
		})
		// 2 つの項目を逆の順で書いても、止まらない
		for _, ids := range [][2]string{{"x", "y"}, {"y", "x"}} {
			wg.Go(func() {
				if _, err := call(t, s, "TransactWriteItems", fmt.Sprintf(`{"TransactItems":[{"Put":{"TableName":"counter","Item":{"id":{"S":"%s"}}}},{"Put":{"TableName":"counter","Item":{"id":{"S":"%s"}}}}]}`, ids[0], ids[1])); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	close(wins)
	won := 0
	for w := range wins {
		if w {
			won++
		}
	}
	if out := must(t, s, "GetItem", `{"TableName":"counter","Key":{"id":{"S":"n"}},"ProjectionExpression":"c"}`); out != `{"Item":{"c":{"N":"20"}}}` || won != 1 {
		t.Error(out, won)
	}
	// 1 つでも合わなければ、何も書かない
	_, err := call(t, s, "TransactWriteItems", `{"TransactItems":[{"Put":{"TableName":"counter","Item":{"id":{"S":"new"}}}},{"ConditionCheck":{"TableName":"counter","Key":{"id":{"S":"none"}},"ConditionExpression":"attribute_exists(id)"}}]}`)
	var c *Cancelled
	if !errors.As(err, &c) || len(c.Reasons) != 2 || c.Reasons[0]["Code"] != "None" || c.Reasons[1]["Code"] != "ConditionalCheckFailed" {
		t.Error(err, c)
	}
	must(t, s, "BatchWriteItem", `{"RequestItems":{"counter":[{"PutRequest":{"Item":{"id":{"S":"b1"}}}},{"DeleteRequest":{"Key":{"id":{"S":"x"}}}}]}}`)
	out := must(t, s, "BatchGetItem", `{"RequestItems":{"counter":{"Keys":[{"id":{"S":"new"}},{"id":{"S":"b1"}},{"id":{"S":"x"}}]}}}`)
	if out != `{"Responses":{"counter":[{"id":{"S":"b1"}}]},"UnprocessedKeys":{}}` {
		t.Error(out)
	}
	// 許可は項目ごとに確かめる
	_, err = s.Do(context.Background(), "BatchWriteItem", []byte(`{"RequestItems":{"counter":[{"PutRequest":{"Item":{"id":{"S":"z"}}}},{"DeleteRequest":{"Key":{"id":{"S":"b1"}}}}]}}`), func(action, resource string) error {
		if action == "dynamodb:PutItem" && resource == "table/counter" {
			return nil
		}
		return &Error{Code: "AccessDeniedException", Message: action}
	})
	if code(err) != "AccessDeniedException" || must(t, s, "GetItem", `{"TableName":"counter","Key":{"id":{"S":"z"}}}`) != `{}` {
		t.Error("許可のない書き込みが通った", err)
	}
}
