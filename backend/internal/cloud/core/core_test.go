package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"github.com/jackc/pgx/v5"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"crypto/sha256"
	"encoding/hex"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/dynamo"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/firehose"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/iam"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/queue"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/storage"
)

type world struct {
	defs Definitions
	svc  *Service
	url  string
	dsn  string
}

func newWorld(t *testing.T) *world {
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
	store, ctx := dynamo.NewStore(db), context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Purge(ctx, "core-orders"); err != nil {
		t.Fatal(err)
	}
	allow := func(actions, resources string) service.RoleSpec {
		return service.RoleSpec{Statements: []service.RoleStatement{{Effect: "Allow", Actions: strings.Split(actions, ","), Resources: []string{resources}}}}
	}
	key, storageKey := []byte("master"), []byte("storage-master-key-for-tests")
	files, err := storage.New(t.TempDir(), storageKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Reconcile([]string{"photos", "secret"}); err != nil {
		t.Fatal(err)
	}
	storageSrv := httptest.NewServer(files.Handler())
	t.Cleanup(storageSrv.Close)
	messages, err := queue.NewStore(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := messages.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	queues := queue.New(queue.Config{Store: messages, Token: func(scope string) string { return storage.Token(storageKey, scope) }, Log: slog.Default(),
		Queues: func(context.Context) ([]service.QueueObject, error) {
			return []service.QueueObject{{Name: "jobs", Spec: service.QueueSpec{}.Normalize()}, {Name: "other", Spec: service.QueueSpec{}.Normalize()}}, nil
		}})
	if err := queues.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	queueSrv := httptest.NewServer(queues.Handler())
	t.Cleanup(queueSrv.Close)
	logStore := logs.NewStore(db)
	var w *world
	stream := firehose.New(db, func(ctx context.Context, bucket, key string, body []byte) error {
		return w.svc.PutObject(ctx, bucket, key, body)
	})
	for _, m := range []func(context.Context) error{logStore.Migrate, stream.Migrate} {
		if err := m(ctx); err != nil {
			t.Fatal(err)
		}
	}
	w = &world{dsn: dsn, defs: Definitions{
		Databases: []string{"core-db", "core-closed"}, Queues: []string{"jobs", "other"},
		Streams: map[string]service.StreamSpec{"events": {Bucket: "photos", Prefix: "raw/"}},
		Roles: []service.RoleObject{{Name: "limited", Spec: service.RoleSpec{Statements: []service.RoleStatement{
			{Effect: "Allow", Actions: []string{"s3:GetObject", "s3:PutObject"}, Resources: []string{"bucket/photos/in/*"}},
			{Effect: "Allow", Actions: []string{"sqs:SendMessage"}, Resources: []string{"queue/jobs"}},
			{Effect: "Allow", Actions: []string{"rds-db:connect"}, Resources: []string{"database/core-db"}}}}},
			{Name: "everything", Spec: allow("s3:*,sqs:*,logs:*,firehose:*,rds-db:connect,dynamodb:*", "*")},
			{Name: "orders", Spec: allow("dynamodb:GetItem,dynamodb:PutItem", "table/core-orders")}, {Name: "admin", Spec: allow("dynamodb:*", "*")}},
		Tables: []service.TableObject{{Name: "core-orders", Spec: service.TableSpec{PartitionKey: service.KeyAttribute{Name: "id", Type: "S"}}},
			{Name: "core-users", Spec: service.TableSpec{PartitionKey: service.KeyAttribute{Name: "id", Type: "S"}}}},
		Functions: []Function{{Name: "work", Namespace: "fn-work", Role: "orders"}},
	}}
	w.svc = New(Config{Issuer: iam.NewIssuer(key, nil), Dynamo: dynamo.New(store), Store: store, AdminToken: "admin-token",
		StorageURL: storageSrv.URL, StorageToken: storage.Token(storageKey, "*"), QueueURL: queueSrv.URL, QueueToken: storage.Token(storageKey, queue.AdminScope),
		Logs: logStore, Firehose: stream,
		Load: func(context.Context) (Definitions, error) { return w.defs, nil },
		// テストのトークンは「ユーザー名|宛先」
		Review: func(_ context.Context, token, audience string) (string, error) {
			user, aud, _ := strings.Cut(token, "|")
			if aud != audience {
				return "", nil
			}
			return user, nil
		}})
	if err := w.svc.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(w.svc.Handler())
	t.Cleanup(srv.Close)
	w.url = srv.URL
	return w
}

func (w *world) assume(t *testing.T, user, audience, role string) (aws.Credentials, int) {
	t.Helper()
	res, err := http.PostForm(w.url+"/", url.Values{"Action": {"AssumeRoleWithWebIdentity"}, "Version": {"2011-06-15"}, "RoleArn": {service.RoleARN(role)},
		"RoleSessionName": {"s"}, "WebIdentityToken": {user + "|" + audience}})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out assumed
	if res.StatusCode == http.StatusOK {
		if err := xml.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return aws.Credentials{AccessKeyID: out.AccessKey, SecretAccessKey: out.Secret, SessionToken: out.Token}, res.StatusCode
}

func (w *world) dynamo(t *testing.T, c aws.Credentials, op, body string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, w.url+"/", strings.NewReader(body))
	req.Header.Set("X-Amz-Target", dynamoTarget+op)
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	sum := sha256.Sum256([]byte(body))
	if c.AccessKeyID != "" {
		if err := v4.NewSigner().SignHTTP(context.Background(), c, req, hex.EncodeToString(sum[:]), "dynamodb", "ap-northeast-1", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusOK {
		return string(b)
	}
	var e struct {
		Type string `json:"__type"`
	}
	_ = json.Unmarshal(b, &e)
	_, code, _ := strings.Cut(e.Type, "#")
	return code
}

func TestRoleToDynamo(t *testing.T) {
	w := newWorld(t)
	const sa = "system:serviceaccount:fn-work:default"
	// 宛先違い・知らない namespace・ほかの ServiceAccount・付いていないロール・ないロールは、替えられない
	for name, tc := range map[string][3]string{
		"宛先違い":   {sa, "https://kubernetes.default.svc", "orders"},
		"ほかの関数":  {"system:serviceaccount:fn-other:default", service.STSAudience, "orders"},
		"ほかの SA": {"system:serviceaccount:fn-work:other", service.STSAudience, "orders"},
		"人":      {"fn-work", service.STSAudience, "orders"},
		"ほかのロール": {sa, service.STSAudience, "admin"},
		"ないロール":  {sa, service.STSAudience, "none"},
		"空のトークン": {"", service.STSAudience, "orders"},
	} {
		if _, status := w.assume(t, tc[0], tc[1], tc[2]); status < 400 || status >= 500 {
			t.Errorf("%s: %d", name, status)
		}
	}
	c, status := w.assume(t, sa, service.STSAudience, "orders")
	if status != http.StatusOK {
		t.Fatal(status)
	}
	const put, get = `{"TableName":"core-orders","Item":{"id":{"S":"1"}}}`, `{"TableName":"core-orders","Key":{"id":{"S":"1"}}}`
	for _, tc := range []struct{ op, body, want string }{
		{"PutItem", put, `{}`},
		{"GetItem", get, `{"Item":{"id":{"S":"1"}}}`},
		{"DeleteItem", get, "AccessDeniedException"},
		{"Scan", `{"TableName":"core-orders"}`, "AccessDeniedException"},
		{"GetItem", `{"TableName":"core-users","Key":{"id":{"S":"1"}}}`, "AccessDeniedException"},
		// 許可のないテーブルは、あるかどうかも教えない
		{"GetItem", `{"TableName":"core-none","Key":{"id":{"S":"1"}}}`, "AccessDeniedException"},
		{"BatchWriteItem", `{"RequestItems":{"core-orders":[{"DeleteRequest":{"Key":{"id":{"S":"1"}}}}]}}`, "AccessDeniedException"},
		{"CreateTable", `{}`, "UnknownOperationException"},
	} {
		if got := w.dynamo(t, c, tc.op, tc.body); got != tc.want {
			t.Errorf("%s %s: %s", tc.op, tc.body, got)
		}
	}
	if got := w.dynamo(t, aws.Credentials{}, "GetItem", get); got != "MissingAuthenticationTokenException" {
		t.Error(got)
	}
	// 認証情報を出したあとでも、ロールを弱める・外す・関数を消すと、すぐに効く
	ctx, full := context.Background(), w.defs
	for name, change := range map[string]func(d *Definitions){
		"許可を消した":   func(d *Definitions) { d.Roles = []service.RoleObject{{Name: "orders"}} },
		"ロールを消した":  func(d *Definitions) { d.Roles = nil },
		"ロールを替えた":  func(d *Definitions) { d.Functions = []Function{{Name: "work", Namespace: "fn-work", Role: "admin"}} },
		"関数からはずした": func(d *Definitions) { d.Functions = nil },
	} {
		w.defs = full
		change(&w.defs)
		if err := w.svc.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if got := w.dynamo(t, c, "GetItem", get); got != "AccessDeniedException" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestAdminNeedsToken(t *testing.T) {
	w := newWorld(t)
	do := func(token string) int {
		req, _ := http.NewRequest(http.MethodPost, w.url+"/admin/dynamodb/Scan", strings.NewReader(`{"TableName":"core-orders"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if do("") != 401 || do("x") != 401 || do("admin-token") != 200 {
		t.Error(do(""), do("x"), do("admin-token"))
	}
}

// TestServe は、本物の SDK を外からつないで確かめるためのもの（CORE_TEST_SERVE=秒 のときだけ待ち受ける）。
// 関数 work は everything、関数 small は limited のロール
func TestServe(t *testing.T) {
	wait, err := time.ParseDuration(os.Getenv("CORE_TEST_SERVE"))
	if err != nil {
		t.Skip("CORE_TEST_SERVE がない")
	}
	w := newWorld(t)
	w.defs.Functions = []Function{{Name: "work", Namespace: "fn-work", Role: "everything"}, {Name: "small", Namespace: "fn-small", Role: "limited"}}
	if err := w.svc.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:18432")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = (&RDSProxy{Service: w.svc, DSN: w.database}).Serve(ctx, l) }()
	srv := &http.Server{Addr: "127.0.0.1:18099", Handler: w.svc.Handler()}
	go func() { <-ctx.Done(); srv.Close() }()
	_ = srv.ListenAndServe()
}

// database は、テスト用のデータベース core_db に、そのデータベースのユーザーで入る URL（初めてなら作る）
func (w *world) database(name string) string {
	u, _ := url.Parse(w.dsn)
	id := service.PostgresIdent(name)
	db, err := sql.Open("pgx", w.dsn)
	if err == nil {
		_, _ = db.Exec("CREATE ROLE " + id + " LOGIN PASSWORD 'pw'")
		_, _ = db.Exec("CREATE DATABASE " + id + " OWNER " + id)
		db.Close()
	}
	u.User, u.Path = url.UserPassword(id, "pw"), "/"+id
	return u.String()
}

func TestRDSProxy(t *testing.T) {
	w, ctx := newWorld(t), context.Background()
	w.defs.Functions[0].Role = "limited"
	if err := w.svc.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	c, status := w.assume(t, "system:serviceaccount:fn-work:default", service.STSAudience, "limited")
	if status != 200 {
		t.Fatal(status)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = (&RDSProxy{Service: w.svc, DSN: w.database}).Serve(ctx, l) }()
	token := func(user, signed string) string {
		req, _ := http.NewRequest(http.MethodGet, "http://"+l.Addr().String()+"/?Action=connect&DBUser="+user+"&X-Amz-Expires=900", nil)
		out, _, err := v4.NewSigner().PresignHTTP(ctx, c, req, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", signed, "ap-northeast-1", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(out, "http://")
	}
	try := func(user, database, password string) (string, error) {
		u := url.URL{Scheme: "postgres", User: url.UserPassword(user, password), Host: l.Addr().String(), Path: "/" + database}
		conn, err := pgx.Connect(ctx, u.String()+"?sslmode=prefer")
		if err != nil {
			return "", err
		}
		defer conn.Close(ctx)
		var who string
		return who, conn.QueryRow(ctx, "SELECT current_user || '@' || current_database() || $1::text", "!").Scan(&who)
	}
	if got, err := try("core_db", "core_db", token("core_db", "rds-db")); err != nil || got != "core_db@core_db!" {
		t.Error(got, err)
	}
	for name, a := range map[string][3]string{
		"許可のないデータベース": {"core_closed", "core_closed", token("core_closed", "rds-db")}, "ほかのユーザーのトークン": {"core_closed", "core_closed", token("core_db", "rds-db")},
		"ほかのサービスの署名": {"core_db", "core_db", token("core_db", "s3")}, "ただのパスワード": {"core_db", "core_db", "pw"}, "ユーザーと違うデータベース": {"core_db", "postgres", token("core_db", "rds-db")},
	} {
		if got, err := try(a[0], a[1], a[2]); err == nil || !strings.Contains(err.Error(), "28000") {
			t.Errorf("%s: %s %v", name, got, err)
		}
	}
}
