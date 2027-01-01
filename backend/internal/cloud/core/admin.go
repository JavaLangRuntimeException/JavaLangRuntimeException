package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/userpool"
)

// コンソールの API のための口。POST /admin/v1/<サービス>/<操作>、本文と答えは JSON。
// 利用者に見せる理由は 400 の message に入れる

type userError string

func (e userError) Error() string { return string(e) }

type adminInput struct {
	Name string `json:"name"`
	// ログ
	Stream   string `json:"stream"`
	Text     string `json:"text"`
	FromMs   int64  `json:"fromMs"`
	ToMs     int64  `json:"toMs"`
	BeforeMs int64  `json:"beforeMs"`
	BeforeID int64  `json:"beforeId"`
	AfterID  int64  `json:"afterId"`
	Limit    int    `json:"limit"`
	// 利用者
	User     string   `json:"user"`
	Email    string   `json:"email"`
	Groups   []string `json:"groups"`
	Disabled bool     `json:"disabled"`
}

func (s *Service) adminRoutes(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc) {
	route := func(path string, f func(r *http.Request, in adminInput) (any, error)) {
		mux.HandleFunc("POST /admin/v1/"+path, auth(func(w http.ResponseWriter, r *http.Request) {
			var in adminInput
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"message": "読めません"})
				return
			}
			out, err := f(r, in)
			if err == nil {
				if out == nil {
					out = struct{}{}
				}
				writeJSON(w, http.StatusOK, out)
				return
			}
			var u userError
			if errors.As(err, &u) || errors.Is(err, userpool.ErrExists) || errors.Is(err, userpool.ErrNotFound) || errors.Is(err, userpool.ErrFull) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
				return
			}
			s.c.Log.Error("admin request failed", "path", path, "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal error"})
		}))
	}
	if s.c.Logs != nil {
		route("logs/groups", func(r *http.Request, _ adminInput) (any, error) { return s.c.Logs.Groups(r.Context()) })
		route("logs/search", func(r *http.Request, in adminInput) (any, error) {
			if !service.ValidLogGroup(in.Name) {
				return nil, userError("ロググループの名前が正しくありません")
			}
			return s.c.Logs.Search(r.Context(), logs.Filter{Group: in.Name, Stream: in.Stream, Text: in.Text, FromMs: in.FromMs, ToMs: in.ToMs,
				BeforeMs: in.BeforeMs, BeforeID: in.BeforeID, AfterID: in.AfterID, Limit: min(max(in.Limit, 1), 500)})
		})
		route("logs/delete", func(r *http.Request, in adminInput) (any, error) { return nil, s.c.Logs.Delete(r.Context(), in.Name) })
	}
	if s.c.Firehose != nil {
		route("streams/status", func(r *http.Request, _ adminInput) (any, error) { return s.c.Firehose.Stats(r.Context()) })
		route("streams/flush", func(r *http.Request, in adminInput) (any, error) {
			if in.Name == "" {
				return nil, userError("配信ストリームを選んでください")
			}
			if err := s.c.Firehose.Flush(r.Context(), time.Now(), in.Name, true); err != nil {
				return nil, userError(err.Error())
			}
			return nil, nil
		})
	}
	if s.c.Scheduler != nil {
		route("schedules/status", func(r *http.Request, _ adminInput) (any, error) { return s.c.Scheduler.Status(r.Context()) })
		route("schedules/run", func(r *http.Request, in adminInput) (any, error) {
			if !service.ValidName(in.Name) {
				return nil, userError("スケジュールがありません")
			}
			return nil, s.c.Scheduler.RunNow(r.Context(), in.Name, time.Now())
		})
	}
	if s.c.PoolStore != nil {
		store := s.c.PoolStore
		route("userpools/status", func(r *http.Request, _ adminInput) (any, error) { return store.Counts(r.Context()) })
		route("userpools/users", func(r *http.Request, in adminInput) (any, error) { return store.List(r.Context(), in.Name, in.Text) })
		pool := func(name string, groups []string) error {
			p, ok := s.c.Pools.Pool(name)
			if !ok {
				return userError("ユーザープールがまだ反映されていません。少し待ってください")
			}
			for _, g := range groups {
				if !slices.Contains(p.Groups, g) {
					return userError("グループ " + g + " はありません")
				}
			}
			return nil
		}
		route("userpools/create-user", func(r *http.Request, in adminInput) (any, error) {
			if err := pool(in.Name, in.Groups); err != nil {
				return nil, err
			}
			email, ok := userpool.NormalizeEmail(in.Email)
			if !ok {
				return nil, userError("メールアドレスの形を確かめてください")
			}
			pw := userpool.NewTemporaryPassword()
			u, err := store.Create(r.Context(), in.Name, email, pw, userpool.StatusForce, in.Groups)
			return map[string]any{"user": u, "temporaryPassword": pw}, err
		})
		route("userpools/reset-password", func(r *http.Request, in adminInput) (any, error) {
			pw := userpool.NewTemporaryPassword()
			return map[string]any{"temporaryPassword": pw}, store.SetPassword(r.Context(), in.Name, in.User, pw, userpool.StatusForce)
		})
		route("userpools/set-groups", func(r *http.Request, in adminInput) (any, error) {
			if err := pool(in.Name, in.Groups); err != nil {
				return nil, err
			}
			return nil, store.SetGroups(r.Context(), in.Name, in.User, in.Groups)
		})
		route("userpools/set-disabled", func(r *http.Request, in adminInput) (any, error) {
			return nil, store.SetDisabled(r.Context(), in.Name, in.User, in.Disabled)
		})
		route("userpools/delete-user", func(r *http.Request, in adminInput) (any, error) {
			return nil, store.Delete(r.Context(), in.Name, in.User)
		})
	}
}
