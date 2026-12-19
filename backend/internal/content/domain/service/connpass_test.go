package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/jst"
)

// fakeConnpass は主催イベント一覧を 1 ページ size 件ずつ返す（開始が新しい順に並べて渡す）
type fakeConnpass struct {
	events []gateway.ConnpassEvent
	size   int
	pages  []int
	errAt  int
}

func (f *fakeConnpass) OwnedEvents(_ context.Context, _ string, page int) ([]gateway.ConnpassEvent, error) {
	f.pages = append(f.pages, page)
	if page == f.errAt {
		return nil, errors.New("boom")
	}
	from := (page - 1) * f.size
	if from >= len(f.events) {
		return nil, nil
	}
	return f.events[from:min(from+f.size, len(f.events))], nil
}

func ev(id int64, y int, m time.Month, d int) gateway.ConnpassEvent {
	return gateway.ConnpassEvent{EventID: id, Title: "e", EventURL: "https://x.connpass.com/event/1/", StartedAt: time.Date(y, m, d, 10, 0, 0, 0, jst.Location)}
}

func ids(es []gateway.ConnpassEvent) []int64 {
	out := make([]int64, len(es))
	for i, e := range es {
		out[i] = e.EventID
	}
	return out
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// 2026-12-18 12:00 JST
var now = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, jst.Location) }

func TestUpcomingOwnedEvents(t *testing.T) {
	// 新しい順。今日（12/18）開始のものは「これから」に入れる
	f := &fakeConnpass{size: 2, events: []gateway.ConnpassEvent{
		ev(1, 2027, 3, 7), ev(2, 2027, 1, 10), ev(3, 2026, 12, 18), ev(4, 2026, 12, 13), ev(5, 2026, 11, 21),
	}}
	s := NewContentService(nil, f, nil, nil, nil, now)
	got, err := s.UpcomingOwnedEvents(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{3, 2, 1}; !equal(ids(got), want) {
		t.Fatalf("got %v want %v", ids(got), want)
	}
	// 過去のイベントが出たページで読むのをやめる
	if want := []int{1, 2}; len(f.pages) != len(want) || f.pages[1] != 2 {
		t.Fatalf("pages %v want %v", f.pages, want)
	}
}

func TestUpcomingOwnedEventsAllPages(t *testing.T) {
	// これからのイベントが 1 ページに収まらなくても、すべて返す
	var es []gateway.ConnpassEvent
	for i := 0; i < 12; i++ {
		es = append(es, ev(int64(i+1), 2027, 12, 31-i))
	}
	s := NewContentService(nil, &fakeConnpass{size: 10, events: es}, nil, nil, nil, now)
	got, err := s.UpcomingOwnedEvents(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 12 {
		t.Fatalf("got %d events", len(got))
	}
}

func TestPastOwnedEvents(t *testing.T) {
	f := &fakeConnpass{size: 3, events: []gateway.ConnpassEvent{
		ev(1, 2027, 3, 7), ev(2, 2026, 12, 13), ev(3, 2026, 11, 21), ev(4, 2026, 11, 1),
		ev(5, 2026, 10, 10), ev(6, 2026, 10, 3), ev(7, 2026, 9, 11), ev(8, 2026, 8, 30),
	}}
	s := NewContentService(nil, f, nil, nil, nil, now)
	got, err := s.PastOwnedEvents(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{2, 3, 4, 5, 6}; !equal(ids(got), want) {
		t.Fatalf("got %v want %v", ids(got), want)
	}
	if len(f.pages) != 2 {
		t.Fatalf("pages %v: 5 件そろったら次のページは読まない", f.pages)
	}
}

func TestOwnedEventsLaterPageError(t *testing.T) {
	f := &fakeConnpass{size: 2, errAt: 2, events: []gateway.ConnpassEvent{ev(1, 2027, 3, 7), ev(2, 2026, 12, 13), ev(3, 2026, 11, 1)}}
	s := NewContentService(nil, f, nil, nil, nil, now)
	got, err := s.PastOwnedEvents(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{2}; !equal(ids(got), want) {
		t.Fatalf("got %v want %v", ids(got), want)
	}
	f = &fakeConnpass{size: 2, errAt: 1}
	if _, err := NewContentService(nil, f, nil, nil, nil, now).UpcomingOwnedEvents(context.Background(), ""); err == nil {
		t.Fatal("1 ページ目が読めなければエラー")
	}
}

// memCache は Redis の代わり（Redis と同じく JSON で出し入れし、TTL は覚えるだけ）
type memCache struct {
	data map[string][]byte
	ttl  map[string]time.Duration
}

func newMemCache() *memCache {
	return &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
}

func (m *memCache) Get(_ context.Context, key string, v any) (bool, error) {
	raw, ok := m.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

func (m *memCache) Set(_ context.Context, key string, v any, ttl time.Duration) error {
	raw, err := json.Marshal(v)
	m.data[key] = raw
	m.ttl[key] = ttl
	return err
}

func TestOwnedEventsCache(t *testing.T) {
	f := &fakeConnpass{size: 3, events: []gateway.ConnpassEvent{ev(1, 2027, 3, 7), ev(2, 2026, 12, 13)}}
	c := newMemCache()
	s := NewContentService(nil, f, nil, nil, c, now)
	for i := 0; i < 2; i++ {
		got, err := s.UpcomingOwnedEvents(context.Background(), "")
		if err != nil || !equal(ids(got), []int64{1}) {
			t.Fatalf("got %v %v", ids(got), err)
		}
	}
	if len(f.pages) != 1 {
		t.Fatalf("pages %v: 2 回目はキャッシュから返す", f.pages)
	}
	if c.ttl["content:connpass:tarakokko3233:0"] != connpassTTL || c.ttl["content:connpass:tarakokko3233:0:last"] != connpassLastTTL {
		t.Fatalf("ttl %v", c.ttl)
	}
}

func TestOwnedEventsFallsBackToLastGood(t *testing.T) {
	c := newMemCache()
	ok := &fakeConnpass{size: 3, events: []gateway.ConnpassEvent{ev(1, 2027, 3, 7), ev(2, 2026, 12, 13)}}
	if _, err := NewContentService(nil, ok, nil, nil, c, now).UpcomingOwnedEvents(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	delete(c.data, "content:connpass:tarakokko3233:0") // 短いキャッシュが切れた

	// 1 ページ目が読めない（WAF のチャレンジ）
	got, err := NewContentService(nil, &fakeConnpass{size: 3, errAt: 1}, nil, nil, c, now).UpcomingOwnedEvents(context.Background(), "")
	if err != nil || !equal(ids(got), []int64{1}) {
		t.Fatalf("最後に読めた一覧を返す: %v %v", ids(got), err)
	}
	// 1 ページ目が空（一覧でないページが返った）
	got, err = NewContentService(nil, &fakeConnpass{size: 3}, nil, nil, c, now).UpcomingOwnedEvents(context.Background(), "")
	if err != nil || !equal(ids(got), []int64{1}) {
		t.Fatalf("空のページでも最後に読めた一覧を返す: %v %v", ids(got), err)
	}
	// 最後に読めた一覧もなければエラー
	if _, err := NewContentService(nil, &fakeConnpass{size: 3}, nil, nil, newMemCache(), now).UpcomingOwnedEvents(context.Background(), ""); err == nil {
		t.Fatal("読めず、最後に読めた一覧もなければエラー")
	}
}

func TestOwnedEventsPartialIsNotCached(t *testing.T) {
	c := newMemCache()
	f := &fakeConnpass{size: 2, errAt: 2, events: []gateway.ConnpassEvent{ev(1, 2027, 3, 7), ev(2, 2026, 12, 13), ev(3, 2026, 11, 1)}}
	got, err := NewContentService(nil, f, nil, nil, c, now).PastOwnedEvents(context.Background(), "")
	if err != nil || !equal(ids(got), []int64{2}) {
		t.Fatalf("got %v %v", ids(got), err)
	}
	if len(c.data) != 0 {
		t.Fatalf("途中までしか読めなかった一覧はキャッシュしない: %v", c.ttl)
	}
}
