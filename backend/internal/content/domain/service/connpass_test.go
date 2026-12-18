package service

import (
	"context"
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
