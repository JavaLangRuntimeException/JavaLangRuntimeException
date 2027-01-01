// Package core は cloud-core（CLOUD_MODE=core）の HTTP の口。AWS の SDK がそのまま話せる形で、次のものを出す。
//   - STS（AssumeRoleWithWebIdentity）: 関数の ServiceAccount のトークンを、ロールの短命な認証情報に替える
//   - DynamoDB・SQS・CloudWatch Logs・Data Firehose（JSON プロトコル）と S3（REST）: 署名（SigV4）を確かめ、ロールの許可を確かめてから動かす
//   - RDS の IAM 認証（rdsproxy.go）、スケジュール（internal/cloud/scheduler）、ユーザープール（internal/cloud/userpool）
//
// 許可は、認証情報を出したときではなくリクエストのたびに確かめる。ロールを書き換える・外すと、すぐに効く
package core

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"encoding/xml"
	"errors"
	"hash/crc32"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/dynamo"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/firehose"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/iam"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/scheduler"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/userpool"
)

const (
	// AdminScope は、コンソールの API が使うトークンの名前（利用者の名前には使えない文字）
	AdminScope = "core:*"

	dynamoTarget   = "DynamoDB_20120810."
	sqsTarget      = "AmazonSQS."
	logsTarget     = "Logs_20140328."
	firehoseTarget = "Firehose_20150804."
	// TransactWriteItems は 100 項目、BatchWriteItem は 25 項目 × 400 KB。全部の上限は DynamoDB と同じ 16 MB
	maxBody = 16 << 20
)

// Function はロールを付けた関数
type Function struct{ Name, Namespace, Role string }

// Definitions はクラスターにある定義
type Definitions struct {
	Roles     []service.RoleObject
	Tables    []service.TableObject
	Functions []Function
	Databases []string
	Queues    []string
	Streams   map[string]service.StreamSpec
	Schedules map[string]service.ScheduleSpec
	UserPools map[string]service.UserPoolSpec
}

type Config struct {
	Issuer *iam.Issuer
	Dynamo *dynamo.Service
	Store  *dynamo.Store
	Load   func(ctx context.Context) (Definitions, error)
	// Review は ServiceAccount のトークンを Kubernetes に確かめてもらい、ユーザー名（system:serviceaccount:…）を返す。無効なら空
	Review func(ctx context.Context, token, audience string) (string, error)
	// AdminToken はコンソールの API のトークン
	AdminToken string
	// ストレージとキューは、許可を確かめたあと、管理用のトークンで呼ぶ
	StorageURL, StorageToken string
	QueueURL, QueueToken     string
	HTTP                     *http.Client
	Logs                     *logs.Store
	Firehose                 *firehose.Service
	Scheduler                *scheduler.Service
	Pools                    *userpool.Service
	PoolStore                *userpool.Store
	// Collector は Pod の標準出力を集める。nil なら集めない
	Collector *logs.Collector
	Log       *slog.Logger
}

type Service struct {
	c      Config
	mu     sync.RWMutex
	roles  map[string]service.RoleSpec
	fns    map[string]Function // 名前 → 関数
	dbs    []string
	queues []string
	loaded bool
}

func New(c Config) *Service {
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.HTTP == nil {
		c.HTTP = http.DefaultClient
	}
	return &Service{c: c}
}

// Refresh は定義を読み直す
func (s *Service) Refresh(ctx context.Context) error {
	d, err := s.c.Load(ctx)
	if err != nil {
		return err
	}
	roles, fns := map[string]service.RoleSpec{}, map[string]Function{}
	for _, r := range d.Roles {
		if spec := r.Spec.Normalize(); spec.Validate(r.Name) == nil {
			roles[r.Name] = spec
		}
	}
	for _, f := range d.Functions {
		fns[f.Name] = f
	}
	s.mu.Lock()
	s.roles, s.fns, s.dbs, s.queues = roles, fns, d.Databases, d.Queues
	s.mu.Unlock()
	if s.c.Firehose != nil {
		s.c.Firehose.SetStreams(valid(d.Streams))
	}
	if s.c.Pools != nil {
		s.c.Pools.SetPools(valid(d.UserPools))
	}
	err = s.c.Dynamo.SetTables(ctx, d.Tables)
	if s.c.Scheduler != nil {
		err = errors.Join(err, s.c.Scheduler.SetSchedules(ctx, time.Now(), valid(d.Schedules)))
	}
	s.mu.Lock()
	s.loaded = true
	s.mu.Unlock()
	return err
}

// valid は決まりに合うものだけを残す（CRD を通っても、コードの決まりに合わないものは動かさない）
func valid[S interface {
	Normalize() S
	Validate(string) error
}](in map[string]S) map[string]S {
	out := map[string]S{}
	for n, v := range in {
		if v = v.Normalize(); v.Validate(n) == nil {
			out[n] = v
		}
	}
	return out
}

func (s *Service) databaseNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dbs
}

func (s *Service) queueNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.queues
}

// every は ctx が終わるまで、間をあけて繰り返す。前の回が終わってから次を数えるので、重ならない
func (s *Service) every(ctx context.Context, name string, d time.Duration, f func(context.Context) error) {
	for {
		if err := f(ctx); err != nil && ctx.Err() == nil {
			s.c.Log.Warn(name+" failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

// RunServices は、あとから足したサービスの裏の仕事。サービスごとに分けて、1 つが遅くてもほかを待たせない
func (s *Service) RunServices(ctx context.Context) {
	var wg sync.WaitGroup
	start := func(name string, d time.Duration, f func(context.Context) error) {
		wg.Add(1)
		go func() { defer wg.Done(); s.every(ctx, name, d, f) }()
	}
	start("schedule", time.Second, func(ctx context.Context) error { return s.c.Scheduler.Tick(ctx, time.Now()) })
	start("firehose", 5*time.Second, func(ctx context.Context) error { return s.c.Firehose.Flush(ctx, time.Now(), "", false) })
	if s.c.Collector != nil {
		start("log collection", 3*time.Second, s.c.Collector.Collect)
	}
	start("expiration", 10*time.Minute, func(ctx context.Context) error {
		return errors.Join(s.c.Logs.Expire(ctx, time.Now(), logs.MaxRows), s.c.PoolStore.Expire(ctx, time.Now()))
	})
	wg.Wait()
}

// Run は ctx が終わるまで、定義を読み直し、時刻の過ぎた項目を消し、大きさを数える
func (s *Service) Run(ctx context.Context) {
	refresh, sweep := time.NewTicker(5*time.Second), time.NewTicker(time.Minute)
	defer refresh.Stop()
	defer sweep.Stop()
	for {
		if err := s.sweepOr(ctx, refresh.C, sweep.C); err != nil {
			if ctx.Err() != nil {
				return
			}
			s.c.Log.Warn("core background work failed", "error", err)
		}
	}
}

func (s *Service) sweepOr(ctx context.Context, refresh, sweep <-chan time.Time) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-refresh:
		return s.Refresh(ctx)
	case <-sweep:
		if _, err := s.c.Store.Expire(ctx, time.Now()); err != nil {
			return err
		}
		return s.Count(ctx)
	}
}

// Count はテーブルの大きさを数え直す
func (s *Service) Count(ctx context.Context) error {
	st, err := s.c.Store.Stats(ctx)
	if err == nil {
		s.c.Dynamo.SetStats(st)
	}
	return err
}

func (s *Service) Ready(ctx context.Context) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.loaded {
		return errors.New("definitions are not loaded")
	}
	return s.c.Store.Ping(ctx)
}

// ---- STS ----

const principalFunction = "function/"

func (s *Service) functionIn(namespace string) (Function, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, f := range s.fns {
		if f.Namespace == namespace {
			return f, true
		}
	}
	return Function{}, false
}

type stsError struct {
	XMLName xml.Name `xml:"https://sts.amazonaws.com/doc/2011-06-15/ ErrorResponse"`
	Type    string   `xml:"Error>Type"`
	Code    string   `xml:"Error>Code"`
	Message string   `xml:"Error>Message"`
}

type assumed struct {
	XMLName     xml.Name `xml:"https://sts.amazonaws.com/doc/2011-06-15/ AssumeRoleWithWebIdentityResponse"`
	AccessKey   string   `xml:"AssumeRoleWithWebIdentityResult>Credentials>AccessKeyId"`
	Secret      string   `xml:"AssumeRoleWithWebIdentityResult>Credentials>SecretAccessKey"`
	Token       string   `xml:"AssumeRoleWithWebIdentityResult>Credentials>SessionToken"`
	Expiration  string   `xml:"AssumeRoleWithWebIdentityResult>Credentials>Expiration"`
	AssumedID   string   `xml:"AssumeRoleWithWebIdentityResult>AssumedRoleUser>AssumedRoleId"`
	AssumedARN  string   `xml:"AssumeRoleWithWebIdentityResult>AssumedRoleUser>Arn"`
	Subject     string   `xml:"AssumeRoleWithWebIdentityResult>SubjectFromWebIdentityToken"`
	AudienceOut string   `xml:"AssumeRoleWithWebIdentityResult>Audience"`
}

func writeXML(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = xml.NewEncoder(w).Encode(v)
}

func (s *Service) sts(w http.ResponseWriter, r *http.Request, body []byte) {
	deny := func(status int, code, message string) {
		writeXML(w, status, stsError{Type: "Sender", Code: code, Message: message})
	}
	form, err := url.ParseQuery(string(body))
	if err != nil || form.Get("Action") != "AssumeRoleWithWebIdentity" {
		deny(http.StatusBadRequest, "InvalidAction", "Only AssumeRoleWithWebIdentity is supported")
		return
	}
	role, ok := service.RoleNameOf(form.Get("RoleArn"))
	if !ok {
		deny(http.StatusBadRequest, "ValidationError", "RoleArn is invalid")
		return
	}
	user, err := s.c.Review(r.Context(), form.Get("WebIdentityToken"), service.STSAudience)
	if err != nil {
		s.c.Log.Error("token review failed", "error", err)
		writeXML(w, http.StatusServiceUnavailable, stsError{Type: "Receiver", Code: "ServiceUnavailable", Message: "The token could not be verified. Try again"})
		return
	}
	// system:serviceaccount:<namespace>:<名前>。関数の Pod は default で動く
	parts := strings.Split(user, ":")
	if len(parts) != 4 || parts[0] != "system" || parts[1] != "serviceaccount" {
		deny(http.StatusBadRequest, "InvalidIdentityToken", "The web identity token is not valid")
		return
	}
	fn, ok := s.functionIn(parts[2])
	if !ok || parts[3] != "default" || fn.Role != role || !s.hasRole(role) {
		deny(http.StatusForbidden, "AccessDenied", "Not authorized to perform sts:AssumeRoleWithWebIdentity")
		return
	}
	c, err := s.c.Issuer.Issue(role, principalFunction+fn.Name)
	if err != nil {
		writeXML(w, http.StatusInternalServerError, stsError{Type: "Receiver", Code: "InternalFailure", Message: "internal error"})
		return
	}
	s.c.Log.Info("role assumed", "role", role, "function", fn.Name)
	session := strings.NewReplacer("/", "-", ":", "-").Replace(fn.Name)
	writeXML(w, http.StatusOK, assumed{AccessKey: c.AccessKeyID, Secret: c.SecretAccessKey, Token: c.SessionToken, Expiration: c.Expires.UTC().Format(time.RFC3339),
		AssumedID: role + ":" + session, AssumedARN: "arn:aws:sts::000000000000:assumed-role/" + role + "/" + session, Subject: user, AudienceOut: service.STSAudience})
}

func (s *Service) hasRole(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.roles[name]
	return ok
}

// Allowed は今の定義で、この人がこの操作をしてよいか。認証情報を出したあとにロールを替えた・外したなら、もう通さない
func (s *Service) Allowed(session iam.Session, action, resource string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	name, ok := strings.CutPrefix(session.Principal, principalFunction)
	if !ok || s.fns[name].Role != session.Role {
		return false
	}
	role, ok := s.roles[session.Role]
	return ok && role.Allows(action, resource)
}

// ---- DynamoDB ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		status, b = http.StatusInternalServerError, []byte(`{"__type":"com.amazonaws.dynamodb.v20120810#InternalServerError"}`)
	}
	w.Header().Set("Content-Type", "application/x-amz-json-1.0")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("X-Amz-Crc32", strconv.FormatUint(uint64(crc32.ChecksumIEEE(b)), 10))
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	const common, ddb = "com.amazon.coral.service#", "com.amazonaws.dynamodb.v20120810#"
	out := map[string]any{"message": err.Error()}
	status := http.StatusBadRequest
	var e *dynamo.Error
	var c *dynamo.Cancelled
	switch {
	case errors.As(err, &e):
		prefix := ddb
		if e.Code == "ValidationException" || e.Code == "AccessDeniedException" || e.Code == "SerializationException" || e.Code == "UnknownOperationException" {
			prefix = common
		}
		out["__type"], out["message"] = prefix+e.Code, e.Message
		if e.Item != nil {
			out["Item"] = e.Item
		}
	case errors.As(err, &c):
		out["__type"], out["CancellationReasons"] = ddb+"TransactionCanceledException", c.Reasons
	case errors.Is(err, iam.ErrMissing):
		out["__type"] = common + "MissingAuthenticationTokenException"
	case errors.Is(err, iam.ErrExpired):
		out["__type"] = common + "ExpiredTokenException"
	case errors.Is(err, iam.ErrCredentials):
		out["__type"] = common + "UnrecognizedClientException"
	case errors.Is(err, iam.ErrSignature):
		out["__type"] = common + "InvalidSignatureException"
	default:
		s.c.Log.Error("dynamodb failed", "error", err)
		status = http.StatusInternalServerError
		out["__type"], out["message"] = ddb+"InternalServerError", "internal error"
	}
	writeJSON(w, status, out)
}

func (s *Service) dynamodb(w http.ResponseWriter, r *http.Request, op string, body []byte) {
	v, err := s.c.Issuer.Verify(r, body)
	if err == nil && v.Service != "dynamodb" {
		err = iam.ErrSignature
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	out, err := s.c.Dynamo.Do(r.Context(), op, body, func(action, resource string) error {
		if s.Allowed(v.Session, action, resource) {
			return nil
		}
		return &dynamo.Error{Code: "AccessDeniedException", Message: "User: " + service.RoleARN(v.Session.Role) + " is not authorized to perform: " + action + " on resource: " + resource}
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// aws は JSON プロトコルのほかのサービス（SQS・Logs・Firehose）
func (s *Service) aws(w http.ResponseWriter, r *http.Request, name, op string, body []byte) {
	fail := func(err error) {
		var a *apiError
		var l *logs.Error
		var f *firehose.Error
		code, message, status := "", err.Error(), http.StatusBadRequest
		switch {
		case errors.As(err, &a):
			code, message = a.Code, a.Message
		case errors.As(err, &l):
			code, message = l.Code, l.Message
		case errors.As(err, &f):
			code, message = f.Code, f.Message
		case errors.Is(err, iam.ErrMissing):
			code = "MissingAuthenticationTokenException"
		case errors.Is(err, iam.ErrExpired):
			code = "ExpiredTokenException"
		case errors.Is(err, iam.ErrCredentials):
			code = "UnrecognizedClientException"
		case errors.Is(err, iam.ErrSignature):
			code = "InvalidSignatureException"
		default:
			s.c.Log.Error("request failed", "service", name, "operation", op, "error", err)
			status, code, message = http.StatusInternalServerError, "InternalFailure", "internal error"
		}
		if name == "sqs" {
			// 前からあるエラーの名前で見分ける SDK のため
			w.Header().Set("X-Amzn-Query-Error", code[strings.LastIndex(code, "#")+1:]+";Sender")
		}
		writeJSON(w, status, map[string]string{"__type": code, "message": message})
	}
	v, err := s.c.Issuer.Verify(r, body)
	if err == nil && v.Service != name {
		err = iam.ErrSignature
	}
	if err != nil {
		fail(err)
		return
	}
	allow := func(action, resource string) error {
		if s.Allowed(v.Session, action, resource) {
			return nil
		}
		return awsErr("AccessDeniedException", "User: "+service.RoleARN(v.Session.Role)+" is not authorized to perform: "+action+" on resource: "+resource)
	}
	var out any
	switch {
	case name == "sqs" && s.c.QueueURL != "":
		out, err = s.sqs(r.Context(), r.Host, op, body, allow)
	case name == "logs" && s.c.Logs != nil:
		out, err = s.c.Logs.Do(r.Context(), op, body, time.Now(), allow)
	case name == "firehose" && s.c.Firehose != nil:
		out, err = s.c.Firehose.Do(r.Context(), op, body, allow)
	default:
		err = awsErr("UnknownOperationException", "This service is not supported")
	}
	if err != nil {
		fail(err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// Handler は HTTP の口
//
//	POST /                              AWS の SDK（STS・DynamoDB・SQS・Logs・Firehose）
//	/<バケット>/<キー>                     S3（署名で見分ける）
//	/admin/v1/…                         コンソールの API（admin.go）
//	GET  /admin/tables                  テーブルごとの項目の数と大きさ
//	POST /admin/dynamodb/{op}           コンソールからの操作（管理用のトークン。ロールは見ない）
//	POST /admin/tables/{table}/purge    項目を全部消す
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			s.fail(w, &dynamo.Error{Code: "SerializationException", Message: "The request body is too large or could not be read"})
			return
		}
		if op, ok := strings.CutPrefix(r.Header.Get("X-Amz-Target"), dynamoTarget); ok {
			s.dynamodb(w, r, op, body)
			return
		}
		for target, name := range map[string]string{sqsTarget: "sqs", logsTarget: "logs", firehoseTarget: "firehose"} {
			if op, ok := strings.CutPrefix(r.Header.Get("X-Amz-Target"), target); ok {
				s.aws(w, r, name, op, body)
				return
			}
		}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			s.sts(w, r, body)
			return
		}
		s.fail(w, &dynamo.Error{Code: "UnknownOperationException", Message: "This service is not supported"})
	})
	admin := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.c.AdminToken)) != 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /admin/tables", admin(func(w http.ResponseWriter, r *http.Request) {
		st, err := s.c.Store.Stats(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	}))
	mux.HandleFunc("POST /admin/dynamodb/{op}", admin(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			s.fail(w, err)
			return
		}
		out, err := s.c.Dynamo.Do(r.Context(), r.PathValue("op"), body, func(string, string) error { return nil })
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /admin/tables/{table}/purge", admin(func(w http.ResponseWriter, r *http.Request) {
		n, err := s.c.Store.Purge(r.Context(), r.PathValue("table"))
		if err != nil {
			s.fail(w, err)
			return
		}
		if err := s.Count(r.Context()); err != nil {
			s.c.Log.Warn("table count failed", "error", err)
		}
		writeJSON(w, http.StatusOK, map[string]int64{"count": n})
	}))
	s.adminRoutes(mux, admin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.c.StorageURL != "" && isS3(r) {
			s.s3(w, r)
			return
		}
		// JavaScript の SDK は、SQS をキューの URL（/000000000000/<名前>）に送る
		if r.Method == http.MethodPost && strings.HasPrefix(r.Header.Get("X-Amz-Target"), sqsTarget) && r.URL.Path != "/" {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
			if err != nil {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			s.aws(w, r, "sqs", strings.TrimPrefix(r.Header.Get("X-Amz-Target"), sqsTarget), body)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
