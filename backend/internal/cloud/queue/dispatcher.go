package queue

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/invoker"
)

// Result は関数を 1 回呼んだ結果
type Result struct {
	OK bool
	// Reason は失敗した理由（画面に出す）
	Reason string
	// Busy は、関数を呼ぶ前に断られた（ほかの関数がメモリを使っている）。失敗に数えずに、あとでやり直す
	Busy bool
}

const (
	minBackoff = 5 * time.Second
	maxBackoff = 15 * time.Minute
	busyRetry  = 30 * time.Second
	// 関数を呼ぶ係が、知らせなしで見に行く間隔（遅らせたもの・時間切れで戻ったもの）
	pollEvery = 2 * time.Second
	// 取り出しの期限を、関数を待つ長さより少し長くする（返事を受けて消すまでに、ほかが取り出さないように）
	leaseMargin = 15 * time.Second
)

// backoff は receives 回目の失敗のあとに待つ長さ（5 秒・10 秒・20 秒…、15 分まで）
func backoff(receives int32) time.Duration {
	d := minBackoff
	for i := int32(1); i < receives && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

// GatewayInvoker は API Gateway（cloud-gw）を通して関数を呼ぶ。0 台なら cloud-gw が起こす。
// secret の署名で、外から来たリクエストと区別する（外から X-Cloud-Event を付けて来ても、cloud-gw が消す）
func GatewayInvoker(gateway *url.URL, secret []byte, client *http.Client) func(context.Context, service.QueueObject, Message) Result {
	return func(ctx context.Context, q service.QueueObject, m Message) Result {
		t := q.Spec.Trigger
		u := *gateway
		u.Path = t.Path
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(m.Body))
		if err != nil {
			return Result{Reason: err.Error()}
		}
		req.Host = t.Function + ".internal"
		h := req.Header
		h.Set("Content-Type", cmp.Or(m.ContentType, "application/octet-stream"))
		h.Set(service.HeaderFunction, t.Function)
		h.Set(invoker.HeaderEvent, cmp.Or(m.Source, "queue"))
		h.Set(invoker.HeaderEventQueue, q.Name)
		h.Set(invoker.HeaderEventMessage, strconv.FormatInt(m.ID, 10))
		h.Set(invoker.HeaderEventAttempt, strconv.Itoa(int(m.Receives)))
		h.Set(invoker.HeaderVia, invoker.Sign(secret, invoker.Via{Kind: invoker.ViaEvent, Host: req.Host}, req.Host, time.Now()))
		res, err := client.Do(req)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return Result{Reason: fmt.Sprintf("関数が %d 秒のうちに答えませんでした", q.Spec.VisibilitySeconds)}
			}
			return Result{Reason: "関数を呼べませんでした: " + err.Error()}
		}
		defer res.Body.Close()
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
			return Result{OK: true}
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return Result{Busy: res.Header.Get(invoker.HeaderReason) == invoker.ReasonCapacity,
			Reason: strings.TrimSpace(fmt.Sprintf("HTTP %d %s", res.StatusCode, strings.ToValidUTF8(string(b), "?")))}
	}
}

// Handle は取り出したメッセージ 1 つを関数に渡し、結果に合わせて消す・やり直す・失敗の置き場に移す
func (s *Service) Handle(ctx context.Context, q service.QueueObject, m Message) {
	callCtx, cancel := context.WithTimeout(ctx, q.Spec.Visibility())
	res := s.c.Invoke(callCtx, q, m)
	cancel()
	// 止めているあいだでも、結果は書き切る
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var err error
	switch {
	case res.OK:
		err = s.c.Store.Delete(ctx, q.Name, m.Receipt)
	case res.Busy:
		err = s.c.Store.Retry(ctx, q.Name, m.Receipt, res.Reason, busyRetry, false)
	case m.Receives >= q.Spec.MaxReceives:
		s.c.Log.Warn("message moved to dead letters", "queue", q.Name, "function", q.Spec.Trigger.Function, "message", m.ID, "reason", res.Reason)
		err = s.c.Store.Bury(ctx, q.Name, m.Receipt, res.Reason)
	default:
		err = s.c.Store.Retry(ctx, q.Name, m.Receipt, res.Reason, backoff(m.Receives), true)
	}
	if err != nil && !errors.Is(err, ErrReceipt) {
		s.c.Log.Error("message result was not saved", "queue", q.Name, "message", m.ID, "error", err)
	}
}

// Run は ctx が終わるまで、定義を読み直し、関数を呼び続ける。戻る前に、呼んでいる途中のものを待つ
func (s *Service) Run(ctx context.Context) {
	running := map[string]context.CancelFunc{}
	var wg sync.WaitGroup
	lastExpire := time.Time{}
	for ctx.Err() == nil {
		if err := s.Refresh(ctx); err != nil {
			s.c.Log.Warn("queue refresh failed", "error", err)
		}
		s.mu.RLock()
		queues := make(map[string]service.QueueSpec, len(s.queues))
		for n, q := range s.queues {
			queues[n] = q
		}
		s.mu.RUnlock()
		for n, q := range queues {
			if q.Trigger != nil && running[n] == nil {
				runCtx, cancel := context.WithCancel(ctx)
				running[n] = cancel
				wg.Add(1)
				go func() { defer wg.Done(); s.consume(runCtx, n) }()
			}
		}
		for n, cancel := range running {
			if q, ok := queues[n]; !ok || q.Trigger == nil {
				cancel()
				delete(running, n)
			}
		}
		if time.Since(lastExpire) > time.Hour && len(queues) > 0 {
			lastExpire = time.Now()
			for n, q := range queues {
				if _, err := s.c.Store.Expire(ctx, n, q.Retention()); err != nil {
					s.c.Log.Warn("expire failed", "queue", n, "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	for _, cancel := range running {
		cancel()
	}
	wg.Wait()
}

// consume は 1 つのキューから取り出して、Concurrency 個まで同時に関数を呼ぶ
func (s *Service) consume(ctx context.Context, name string) {
	var wg sync.WaitGroup
	defer wg.Wait()
	// 空いた席（設定を変えても、次の取り出しから効く）
	done := make(chan struct{}, service.MaxQueueConcurrency)
	busy := 0
	for ctx.Err() == nil {
		spec, ok := s.spec(name)
		if !ok || spec.Trigger == nil {
			return
		}
		woken := s.waiter(name)
		var list []Message
		if free := int(spec.Trigger.Concurrency) - busy; free > 0 {
			var err error
			if list, err = s.c.Store.Receive(ctx, name, free, spec.Visibility()+leaseMargin, spec.MaxReceives); err != nil && ctx.Err() == nil {
				s.c.Log.Warn("receive failed", "queue", name, "error", err)
			}
		}
		for _, m := range list {
			busy++
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.Handle(context.WithoutCancel(ctx), service.QueueObject{Name: name, Spec: spec}, m)
				done <- struct{}{}
			}()
		}
		if len(list) > 0 && busy < int(spec.Trigger.Concurrency) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-done:
			busy--
		case <-woken:
			if busy >= int(spec.Trigger.Concurrency) {
				// 席が空くまで待つ（知らせが続いても回り続けない）
				select {
				case <-ctx.Done():
				case <-done:
					busy--
				}
			}
		case <-time.After(pollEvery):
		}
	}
}
