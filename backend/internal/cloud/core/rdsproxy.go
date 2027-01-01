package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// RDS の IAM 認証。パスワードの代わりに、SDK が作る 15 分だけ有効なトークン（署名付きの URL）でつなぐ。
//
//	関数 → ここ（トークンを確かめ、rds-db:connect の許可を見る）→ cloud-postgres（そのデータベースのユーザーとして入る）
//
// つないだあとは、そのまま中継する。管理者のパスワードは持たない

const (
	maxProxyConns  = 30
	proxyHandshake = 15 * time.Second
)

// RDSProxy は PostgreSQL のプロトコルを話す入口
type RDSProxy struct {
	Service *Service
	// DSN はデータベースの名前 → 本物の PostgreSQL につなぐ URL
	DSN   func(name string) string
	slots chan struct{}
}

func (p *RDSProxy) Serve(ctx context.Context, l net.Listener) error {
	p.slots = make(chan struct{}, maxProxyConns)
	go func() { <-ctx.Done(); _ = l.Close() }()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case p.slots <- struct{}{}:
			go func() {
				defer func() { <-p.slots }()
				p.handle(ctx, c)
			}()
		default:
			pgFail(c, "53300", "too many connections")
			_ = c.Close()
		}
	}
}

func pgFail(c net.Conn, code, message string) {
	b, err := (&pgproto3.ErrorResponse{Severity: "FATAL", SeverityUnlocalized: "FATAL", Code: code, Message: message}).Encode(nil)
	if err == nil {
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, _ = c.Write(b)
	}
}

// startup は最初のやり取り。TLS は断る（クラスターの中だけ。クライアントは sslmode=disable か prefer）
func startup(b *pgproto3.Backend, c net.Conn) (*pgproto3.StartupMessage, error) {
	for range 3 {
		m, err := b.ReceiveStartupMessage()
		if err != nil {
			return nil, err
		}
		switch m := m.(type) {
		case *pgproto3.SSLRequest, *pgproto3.GSSEncRequest:
			if _, err := c.Write([]byte{'N'}); err != nil {
				return nil, err
			}
		case *pgproto3.StartupMessage:
			return m, nil
		default:
			// キャンセルの依頼など。扱わない
			return nil, io.EOF
		}
	}
	return nil, io.EOF
}

// authorize はトークンを確かめ、つないでよいデータベースの名前を返す
func (p *RDSProxy) authorize(user, database, token string) (string, error) {
	u, err := url.Parse("http://" + token)
	if err != nil || u.Query().Get("Action") != "connect" || u.Query().Get("DBUser") != user {
		return "", errors.New("the token is not an RDS authentication token for this user")
	}
	r := &http.Request{Method: http.MethodGet, URL: u, Host: u.Host, Header: http.Header{}}
	v, err := p.Service.c.Issuer.Verify(r, nil)
	if err != nil {
		return "", err
	}
	if v.Service != "rds-db" {
		return "", errors.New("the token is not for rds-db")
	}
	// ユーザーの名前は、データベースの名前の - を _ にしたもの
	for _, name := range p.Service.databaseNames() {
		if service.PostgresIdent(name) == user && database == user {
			if !p.Service.Allowed(v.Session, "rds-db:connect", "database/"+name) {
				return "", errors.New(service.RoleARN(v.Session.Role) + " is not authorized to perform: rds-db:connect on resource: database/" + name)
			}
			return name, nil
		}
	}
	return "", errors.New("the database does not exist")
}

func (p *RDSProxy) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(proxyHandshake))
	b := pgproto3.NewBackend(c, c)
	m, err := startup(b, c)
	if err != nil {
		return
	}
	user := m.Parameters["user"]
	database := m.Parameters["database"]
	if database == "" {
		database = user
	}
	b.Send(&pgproto3.AuthenticationCleartextPassword{})
	if b.Flush() != nil || b.SetAuthType(pgproto3.AuthTypeCleartextPassword) != nil {
		return
	}
	got, err := b.Receive()
	pw, ok := got.(*pgproto3.PasswordMessage)
	if err != nil || !ok {
		return
	}
	name, err := p.authorize(user, database, pw.Password)
	if err != nil {
		// 理由はこちらのログにだけ詳しく残す
		p.Service.c.Log.Warn("rds connection denied", "user", user, "error", err)
		pgFail(c, "28000", fmt.Sprintf("PAM authentication failed for user %q", user))
		return
	}
	up, err := p.connect(ctx, name, m.Parameters)
	if err != nil {
		p.Service.c.Log.Error("rds upstream failed", "database", name, "error", err)
		pgFail(c, "08006", "the database is not available")
		return
	}
	defer up.Conn.Close()
	b.Send(&pgproto3.AuthenticationOk{})
	for k, v := range up.ParameterStatuses {
		b.Send(&pgproto3.ParameterStatus{Name: k, Value: v})
	}
	// 取り消し（CancelRequest）は受けないので、本物の鍵は渡さない
	key := make([]byte, 4)
	_, _ = rand.Read(key)
	b.Send(&pgproto3.BackendKeyData{ProcessID: up.PID, SecretKey: key})
	b.Send(&pgproto3.ReadyForQuery{TxStatus: up.TxStatus})
	if b.Flush() != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	_ = up.Conn.SetDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() { _ = c.Close(); _ = up.Conn.Close() })
	defer stop()
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn, r io.Reader) {
		_, _ = io.Copy(dst, r)
		// 片方が閉じたら、もう片方も閉じる
		_ = dst.Close()
		_ = src.Close()
		done <- struct{}{}
	}
	go pipe(up.Conn, c, c)
	go pipe(c, up.Conn, up.Conn)
	<-done
	<-done
}

// connect は本物の PostgreSQL に、そのデータベースのユーザーで入る
func (p *RDSProxy) connect(ctx context.Context, name string, params map[string]string) (*pgconn.HijackedConn, error) {
	cfg, err := pgconn.ParseConfig(p.DSN(name))
	if err != nil {
		return nil, err
	}
	for k, v := range params {
		// クライアントが決めた設定（application_name・timezone など）は引き継ぐ。だれか・どのデータベースかは変えさせない
		switch strings.ToLower(k) {
		case "user", "database", "replication":
		default:
			cfg.RuntimeParams[k] = v
		}
	}
	ctx, cancel := context.WithTimeout(ctx, proxyHandshake)
	defer cancel()
	conn, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return conn.Hijack()
}
