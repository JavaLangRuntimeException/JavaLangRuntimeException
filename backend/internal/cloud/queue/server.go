package queue

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// AdminScope は、コンソールの API とストレージが使うトークンの名前（キューの名前には使えない文字）
const AdminScope = "queues:*"

type Config struct {
	Store *Store
	// Queues はクラスターの Queue（定義）
	Queues func(ctx context.Context) ([]service.QueueObject, error)
	// Token は名前からトークンを導く（storage.Token）
	Token func(scope string) string
	// Invoke は関数を 1 回呼ぶ
	Invoke func(ctx context.Context, q service.QueueObject, m Message) Result
	Log    *slog.Logger
}

// Service はキューの HTTP の口と、関数を呼ぶ係
type Service struct {
	c      Config
	mu     sync.RWMutex
	queues map[string]service.QueueSpec
	loaded bool
	// wake はメッセージが入ったら閉じて作り直す（待っている取り出しを起こす）
	wake map[string]chan struct{}
}

func New(c Config) *Service {
	if c.Log == nil {
		c.Log = slog.Default()
	}
	return &Service{c: c, queues: map[string]service.QueueSpec{}, wake: map[string]chan struct{}{}}
}

// Refresh は定義を読み直す
func (s *Service) Refresh(ctx context.Context) error {
	list, err := s.c.Queues(ctx)
	if err != nil {
		return err
	}
	next := map[string]service.QueueSpec{}
	for _, q := range list {
		if spec := q.Spec.Normalize(); spec.Validate(q.Name) == nil {
			next[q.Name] = spec
		}
	}
	s.mu.Lock()
	s.queues, s.loaded = next, true
	s.mu.Unlock()
	return nil
}

func (s *Service) spec(name string) (service.QueueSpec, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	q, ok := s.queues[name]
	return q, ok
}

// Ready は定義とデータベースを読めているか
func (s *Service) Ready(ctx context.Context) error {
	s.mu.RLock()
	loaded := s.loaded
	s.mu.RUnlock()
	if !loaded {
		return errors.New("queues are not loaded")
	}
	return s.c.Store.Ping(ctx)
}

func (s *Service) waiter(name string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.wake[name]
	if !ok {
		ch = make(chan struct{})
		s.wake[name] = ch
	}
	return ch
}

func (s *Service) notify(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, ok := s.wake[name]; ok {
		close(ch)
		delete(s.wake, name)
	}
}

func (s *Service) send(ctx context.Context, queue string, body []byte, contentType, source string, delay time.Duration) (int64, error) {
	id, err := s.c.Store.Send(ctx, queue, body, contentType, source, delay)
	if err == nil {
		s.notify(queue)
	}
	return id, err
}

// StorageEvent はバケットの変更（cloud-storage から届き、そのままメッセージの本文になる）
type StorageEvent struct {
	Event  string    `json:"event"`
	Bucket string    `json:"bucket"`
	Key    string    `json:"key"`
	Size   int64     `json:"size"`
	At     time.Time `json:"at"`
}

// Publish はバケットの変更を、それを待っているキューに入れる。どれかに入れられなければエラー（ストレージがあとでやり直す）
func (s *Service) Publish(ctx context.Context, e StorageEvent) error {
	s.mu.RLock()
	names, loaded := []string{}, s.loaded
	for name, q := range s.queues {
		for _, src := range q.Sources {
			if src.Matches(e.Bucket, e.Key, e.Event) {
				names = append(names, name)
				break
			}
		}
	}
	s.mu.RUnlock()
	if !loaded {
		return errors.New("queues are not loaded")
	}
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, err := s.send(ctx, n, body, "application/json", "storage", 0); errors.Is(err, ErrFull) {
			// いっぱいのキューのために、ほかの変更まで止めない
			s.c.Log.Error("storage event dropped: queue is full", "queue", n, "bucket", e.Bucket)
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) authorized(r *http.Request, scopes ...string) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	match := false
	for _, scope := range scopes {
		match = subtle.ConstantTimeCompare([]byte(got), []byte(s.c.Token(scope))) == 1 || match
	}
	return match
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"message": message})
}

func (s *Service) failErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrFull):
		fail(w, http.StatusTooManyRequests, "キューがいっぱいです")
	case errors.Is(err, ErrReceipt):
		fail(w, http.StatusNotFound, "この receipt のメッセージはありません（もう消したか、時間が過ぎてまた見えるようになりました）")
	default:
		s.c.Log.Error("queue failed", "error", err)
		fail(w, http.StatusInternalServerError, "キューを使えません")
	}
}

// intParam は 0〜max の整数のクエリ
func intParam(r *http.Request, name string, def, max int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n >= 0 && n <= max
}

// jsonMessage は画面と取り出しの応答で使う形。本文は UTF-8 なら body、そうでなければ bodyBase64
func jsonMessage(m Message) map[string]any {
	out := map[string]any{"id": strconv.FormatInt(m.ID, 10), "contentType": m.ContentType, "receives": m.Receives, "sentAt": m.SentAt.UTC()}
	if utf8.Valid(m.Body) {
		out["body"] = string(m.Body)
	} else {
		out["bodyBase64"] = base64.StdEncoding.EncodeToString(m.Body)
	}
	for k, v := range map[string]string{"receipt": m.Receipt, "source": m.Source, "lastError": m.LastError} {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// Handler は HTTP の口
//
//	POST   /q/{queue}                      入れる（本文がそのままメッセージ。?delay=秒 で遅らせる。15 分まで）
//	POST   /q/{queue}/receive?max=&wait=   取り出す（10 個・20 秒まで待つ）
//	DELETE /q/{queue}/messages/{receipt}   終わったメッセージを消す
//	/admin/…                               コンソールの API とストレージだけ（管理用のトークン）
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	queue := func(admin bool, h func(http.ResponseWriter, *http.Request, string, service.QueueSpec)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("queue")
			scopes := []string{AdminScope}
			if !admin {
				scopes = append(scopes, service.QueueTokenScope(name))
			}
			if !service.ValidName(name) || !s.authorized(r, scopes...) {
				fail(w, http.StatusUnauthorized, "トークンが違います")
				return
			}
			q, ok := s.spec(name)
			if !ok {
				fail(w, http.StatusNotFound, "キューがありません")
				return
			}
			h(w, r, name, q)
		}
	}
	mux.HandleFunc("POST /q/{queue}", queue(false, func(w http.ResponseWriter, r *http.Request, name string, _ service.QueueSpec) {
		delay, ok := intParam(r, "delay", 0, 900)
		if !ok {
			fail(w, http.StatusBadRequest, "delay は 0〜900 秒です")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxMessageBytes+1))
		if err != nil {
			fail(w, http.StatusBadRequest, "本文を読めませんでした")
			return
		}
		contentType := r.Header.Get("Content-Type")
		if len(body) > MaxMessageBytes || len(contentType) > 200 {
			fail(w, http.StatusRequestEntityTooLarge, "メッセージは 256 KB までです。大きいものはバケットに置いて、キーを入れてください")
			return
		}
		id, err := s.send(r.Context(), name, body, contentType, "", time.Duration(delay)*time.Second)
		if err != nil {
			s.failErr(w, err)
			return
		}
		reply(w, http.StatusAccepted, map[string]string{"id": strconv.FormatInt(id, 10)})
	}))
	mux.HandleFunc("POST /q/{queue}/receive", queue(false, func(w http.ResponseWriter, r *http.Request, name string, q service.QueueSpec) {
		max, ok1 := intParam(r, "max", 1, 10)
		wait, ok2 := intParam(r, "wait", 0, 20)
		if !ok1 || !ok2 || max == 0 {
			fail(w, http.StatusBadRequest, "max は 1〜10、wait は 0〜20 秒です")
			return
		}
		deadline := time.Now().Add(time.Duration(wait) * time.Second)
		for {
			woken := s.waiter(name)
			list, err := s.c.Store.Receive(r.Context(), name, max, q.Visibility(), q.MaxReceives)
			if err != nil {
				s.failErr(w, err)
				return
			}
			left := time.Until(deadline)
			if len(list) > 0 || left <= 0 {
				out := []any{}
				for _, m := range list {
					out = append(out, jsonMessage(m))
				}
				reply(w, http.StatusOK, map[string]any{"messages": out})
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-woken:
			case <-time.After(min(left, 2*time.Second)):
				// 遅らせたもの・時間切れで戻ったものは、知らせが来ないので見に行く
			}
		}
	}))
	mux.HandleFunc("DELETE /q/{queue}/messages/{receipt}", queue(false, func(w http.ResponseWriter, r *http.Request, name string, _ service.QueueSpec) {
		if err := s.c.Store.Delete(r.Context(), name, r.PathValue("receipt")); err != nil {
			s.failErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	admin := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.authorized(r, AdminScope) {
				fail(w, http.StatusUnauthorized, "トークンが違います")
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /admin/stats", admin(func(w http.ResponseWriter, r *http.Request) {
		st, err := s.c.Store.Stats(r.Context())
		if err != nil {
			s.failErr(w, err)
			return
		}
		reply(w, http.StatusOK, st)
	}))
	mux.HandleFunc("POST /admin/events/storage", admin(func(w http.ResponseWriter, r *http.Request) {
		var e StorageEvent
		if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&e) != nil {
			fail(w, http.StatusBadRequest, "読めません")
			return
		}
		if err := s.Publish(r.Context(), e); err != nil {
			s.failErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /admin/q/{queue}/messages", queue(true, func(w http.ResponseWriter, r *http.Request, name string, _ service.QueueSpec) {
		list, err := s.c.Store.Peek(r.Context(), name, r.URL.Query().Get("dead") == "true", 50)
		if err != nil {
			s.failErr(w, err)
			return
		}
		out := []any{}
		for _, m := range list {
			out = append(out, jsonMessage(m))
		}
		reply(w, http.StatusOK, map[string]any{"messages": out})
	}))
	count := func(h func(context.Context, string, *http.Request) (int64, error)) http.HandlerFunc {
		return queue(true, func(w http.ResponseWriter, r *http.Request, name string, _ service.QueueSpec) {
			n, err := h(r.Context(), name, r)
			if err != nil {
				s.failErr(w, err)
				return
			}
			s.notify(name)
			reply(w, http.StatusOK, map[string]int64{"count": n})
		})
	}
	mux.HandleFunc("POST /admin/q/{queue}/redrive", count(func(ctx context.Context, name string, _ *http.Request) (int64, error) {
		return s.c.Store.Redrive(ctx, name)
	}))
	mux.HandleFunc("POST /admin/q/{queue}/purge", count(func(ctx context.Context, name string, r *http.Request) (int64, error) {
		return s.c.Store.Purge(ctx, name, r.URL.Query().Get("dead") == "true")
	}))
	return mux
}
