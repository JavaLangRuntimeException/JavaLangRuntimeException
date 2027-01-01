package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
)

type queueAdmin struct {
	http        *http.Client
	base, token string
}

// NewQueueAdmin の base は http://cloud-queue:8080、token は管理用のトークン
func NewQueueAdmin(base, token string) gateway.QueueAdmin {
	return &queueAdmin{http: &http.Client{Timeout: 15 * time.Second}, base: base, token: token}
}

func (q *queueAdmin) do(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, q.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+q.token)
	if len(body) > 0 {
		contentType := "text/plain; charset=utf-8"
		if json.Valid(body) {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	res, err := q.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("queue %s %s: HTTP %d: %s", method, path, res.StatusCode, b)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

func (q *queueAdmin) Stats(ctx context.Context) (map[string]gateway.QueueStats, error) {
	out := map[string]gateway.QueueStats{}
	return out, q.do(ctx, http.MethodGet, "/admin/stats", nil, &out)
}

func (q *queueAdmin) Messages(ctx context.Context, queue string, dead bool) ([]gateway.QueueMessage, error) {
	var out struct {
		Messages []gateway.QueueMessage `json:"messages"`
	}
	err := q.do(ctx, http.MethodGet, "/admin/q/"+url.PathEscape(queue)+"/messages?dead="+strconv.FormatBool(dead), nil, &out)
	return out.Messages, err
}

func (q *queueAdmin) Send(ctx context.Context, queue string, body []byte) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := q.do(ctx, http.MethodPost, "/q/"+url.PathEscape(queue), body, &out)
	return out.ID, err
}

func (q *queueAdmin) count(ctx context.Context, path string) (int64, error) {
	var out struct {
		Count int64 `json:"count"`
	}
	err := q.do(ctx, http.MethodPost, path, nil, &out)
	return out.Count, err
}

func (q *queueAdmin) Redrive(ctx context.Context, queue string) (int64, error) {
	return q.count(ctx, "/admin/q/"+url.PathEscape(queue)+"/redrive")
}

func (q *queueAdmin) Purge(ctx context.Context, queue string, dead bool) (int64, error) {
	return q.count(ctx, "/admin/q/"+url.PathEscape(queue)+"/purge?dead="+strconv.FormatBool(dead))
}
