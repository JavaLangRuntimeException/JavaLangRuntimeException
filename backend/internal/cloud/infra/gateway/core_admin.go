package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
)

type coreAdmin struct {
	http        *http.Client
	base, token string
}

// NewCoreAdmin の base は http://cloud-core:8080、token は管理用のトークン
func NewCoreAdmin(base, token string) gateway.CoreAdmin {
	return &coreAdmin{http: &http.Client{Timeout: 30 * time.Second}, base: base, token: token}
}

func (c *coreAdmin) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusOK {
		return b, nil
	}
	var e struct {
		Message string `json:"message"`
	}
	// 400 は利用者の書き間違い（式の誤り・条件に合わないなど）。理由をそのまま見せる
	if res.StatusCode == http.StatusBadRequest && json.Unmarshal(b, &e) == nil && e.Message != "" {
		return nil, &gateway.TableRequestError{Message: e.Message}
	}
	return nil, fmt.Errorf("core %s %s: HTTP %d", method, path, res.StatusCode)
}

func (c *coreAdmin) Tables(ctx context.Context) (map[string]gateway.TableStats, error) {
	b, err := c.do(ctx, http.MethodGet, "/admin/tables", nil)
	if err != nil {
		return nil, err
	}
	out := map[string]gateway.TableStats{}
	return out, json.Unmarshal(b, &out)
}

func (c *coreAdmin) Run(ctx context.Context, operation string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/admin/dynamodb/"+url.PathEscape(operation), body)
}

func (c *coreAdmin) Call(ctx context.Context, operation string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/admin/v1/"+operation, body)
}

type snapshots struct{ coreAdmin }

// NewSnapshots の base は http://cloud-backup:8080、token は管理用のトークン
func NewSnapshots(base, token string) gateway.Snapshots {
	return &snapshots{coreAdmin{http: &http.Client{Timeout: 30 * time.Second}, base: base, token: token}}
}

func (s *snapshots) List(ctx context.Context) ([]byte, error) {
	return s.do(ctx, http.MethodGet, "/admin/snapshots", nil)
}

func (s *snapshots) Create(ctx context.Context, database string) ([]byte, error) {
	return s.do(ctx, http.MethodPost, "/admin/snapshots?database="+url.QueryEscape(database), nil)
}

func (s *snapshots) Delete(ctx context.Context, id string) error {
	_, err := s.do(ctx, http.MethodDelete, "/admin/snapshots/"+url.PathEscape(id), nil)
	return err
}

func (s *snapshots) Restore(ctx context.Context, id, target string) error {
	_, err := s.do(ctx, http.MethodPost, "/admin/snapshots/"+url.PathEscape(id)+"/restore?target="+url.QueryEscape(target), nil)
	return err
}

func (c *coreAdmin) Purge(ctx context.Context, table string) (int64, error) {
	b, err := c.do(ctx, http.MethodPost, "/admin/tables/"+url.PathEscape(table)+"/purge", nil)
	if err != nil {
		return 0, err
	}
	var out struct {
		Count int64 `json:"count"`
	}
	return out.Count, json.Unmarshal(b, &out)
}
