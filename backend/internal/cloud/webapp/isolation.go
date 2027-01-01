package webapp

import (
	"context"
	"net"
	"time"
)

// WaitIsolated は、addr（Kubernetes API）に届かなくなるまで待つ。届かなくなれば true。
// kind の NetworkPolicy は Pod が起動してから効くまで 1 秒ほどかかる（実測で 0.6〜0.8 秒）。
// 取得の段でここを待てば、次の段で動く利用者のコマンドには、はじめから通信の制限が効いている
func WaitIsolated(ctx context.Context, addr string, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	d := net.Dialer{Timeout: time.Second}
	for ctx.Err() == nil {
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return ctx.Err() == nil
		}
		_ = c.Close()
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}
