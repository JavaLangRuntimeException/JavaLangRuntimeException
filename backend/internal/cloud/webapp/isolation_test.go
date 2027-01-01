package webapp

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestWaitIsolated(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if WaitIsolated(context.Background(), l.Addr().String(), 300*time.Millisecond) {
		t.Fatal("届くのに、遮断されたことになる")
	}
	time.AfterFunc(300*time.Millisecond, func() { _ = l.Close() })
	if !WaitIsolated(context.Background(), l.Addr().String(), 5*time.Second) {
		t.Fatal("届かなくなったのに気づかない")
	}
}
