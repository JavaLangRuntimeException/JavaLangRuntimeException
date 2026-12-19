package service

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/content/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/jst"
)

const (
	OrcidID         = "0009-0005-4751-648X"
	DefaultConnpass = "tarakokko3233"
	// 主催イベントの一覧を読むページ数の上限（1 ページ 10 件）。これからのイベントがこれより多いことは考えない
	maxConnpassPages = 5
	pastOwnedEvents  = 5
	articlesPerGroup = 3
	ogpTTL           = 365 * 24 * time.Hour // 旧実装と同じ 1 年
	orcidTTL         = time.Hour            // 旧実装の revalidate: 3600
	// connpass は前段の WAF が続けて読むとチャレンジ（HTTP 202 など）を返して読めなくなるので、
	// 読めた一覧を短くキャッシュし、読めなかったときは最後に読めた一覧を返す
	connpassTTL     = 10 * time.Minute
	connpassLastTTL = 30 * 24 * time.Hour
	ogpConcurrency  = 8
)

type ContentService struct {
	qiita    gateway.Qiita
	connpass gateway.Connpass
	orcid    gateway.Orcid
	ogp      gateway.OgpFetcher
	cache    gateway.Cache
	clock    func() time.Time
}

func NewContentService(q gateway.Qiita, c gateway.Connpass, o gateway.Orcid, og gateway.OgpFetcher, cache gateway.Cache, clock func() time.Time) *ContentService {
	if clock == nil {
		clock = time.Now
	}
	return &ContentService{qiita: q, connpass: c, orcid: o, ogp: og, cache: cache, clock: clock}
}

// QiitaItems は旧 API と同じ件数規則（指定がなければ初回 15 件・以降 20 件、初回は 5 秒・以降 8 秒で打ち切る）
func (s *ContentService) QiitaItems(ctx context.Context, page int, initial bool, perPage int) []gateway.QiitaItem {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
		if initial {
			perPage = 15
		}
	}
	timeout := 8 * time.Second
	if initial {
		timeout = 5 * time.Second
	}
	items, err := s.qiita.ListItems(ctx, page, perPage, timeout)
	if err != nil {
		return nil // 旧 API と同じく失敗は空で返す
	}
	return items
}

// SplitProfileArticles はピックアップ（ストック済み）3 件と最新 3 件に分ける。
// 最新が 3 件に満たず、ピックアップ候補が 4 件以上あれば、4 件目以降を最新として補う（旧実装と同じ）。
func SplitProfileArticles(all []gateway.ProfileArticle) (pickup, latest []gateway.ProfileArticle) {
	var pickupCandidates, latestCandidates []gateway.ProfileArticle
	seen := map[string]bool{}
	for _, a := range all {
		if seen[a.URL] {
			continue
		}
		seen[a.URL] = true
		if a.Stocked {
			pickupCandidates = append(pickupCandidates, a)
		} else {
			latestCandidates = append(latestCandidates, a)
		}
	}
	pickup = pickupCandidates[:min(articlesPerGroup, len(pickupCandidates))]
	latest = latestCandidates
	if len(latest) < articlesPerGroup && len(pickupCandidates) > articlesPerGroup {
		latest = append(latest, pickupCandidates[articlesPerGroup:]...)
	}
	latest = latest[:min(articlesPerGroup, len(latest))]
	return pickup, latest
}

func (s *ContentService) ProfileArticles(ctx context.Context) (pickup, latest []gateway.ProfileArticle, err error) {
	all, err := s.qiita.ProfileArticles(ctx)
	if err != nil {
		return nil, nil, err
	}
	pickup, latest = SplitProfileArticles(all)
	return pickup, latest, nil
}

// ErrNotQiita は qiita.com 以外の URL（任意の URL を取得させない）
var ErrNotQiita = fmt.Errorf("only https://qiita.com URLs are allowed")

func IsQiitaURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "qiita.com" || strings.HasSuffix(h, ".qiita.com")
}

func (s *ContentService) CheatSheetLinks(ctx context.Context, articleURL string) ([]gateway.ArticleLink, error) {
	if !IsQiitaURL(articleURL) {
		return nil, ErrNotQiita
	}
	return s.qiita.CheatSheetLinks(ctx, articleURL)
}

// UpcomingOwnedEvents は今日（JST）以降の主催イベントをすべて、開始が近い順に返す。
func (s *ContentService) UpcomingOwnedEvents(ctx context.Context, nickname string) ([]gateway.ConnpassEvent, error) {
	upcoming, _, err := s.ownedEvents(ctx, nickname, 0)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(upcoming, func(i, j int) bool { return upcoming[i].StartedAt.Before(upcoming[j].StartedAt) })
	return upcoming, nil
}

// PastOwnedEvents は昨日（JST）までに開催した主催イベントを、新しい順に 5 件返す。
func (s *ContentService) PastOwnedEvents(ctx context.Context, nickname string) ([]gateway.ConnpassEvent, error) {
	_, past, err := s.ownedEvents(ctx, nickname, pastOwnedEvents)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(past, func(i, j int) bool { return past[i].StartedAt.After(past[j].StartedAt) })
	if len(past) > pastOwnedEvents {
		past = past[:pastOwnedEvents]
	}
	return past, nil
}

// ownedEvents は主催イベントを今日以降と過去に分ける。一覧はキャッシュを通して読む（cachedOwnedEvents）。
func (s *ContentService) ownedEvents(ctx context.Context, nickname string, pastWant int) (upcoming, past []gateway.ConnpassEvent, err error) {
	if nickname == "" {
		nickname = DefaultConnpass
	}
	today := s.today()
	events, err := s.cachedOwnedEvents(ctx, nickname, pastWant, today)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range events {
		if e.StartedAt.Before(today) {
			past = append(past, e)
		} else {
			upcoming = append(upcoming, e)
		}
	}
	return upcoming, past, nil
}

func (s *ContentService) today() time.Time {
	t := s.clock().In(jst.Location)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, jst.Location)
}

// cachedOwnedEvents は読めた一覧を connpassTTL のあいだ使い回す。読めなかったとき（途中のページまでしか読めなかったときも）は、
// 最後に最後まで読めた一覧（connpassLastTTL のあいだ残す）があればそれを返す。
func (s *ContentService) cachedOwnedEvents(ctx context.Context, nickname string, pastWant int, today time.Time) ([]gateway.ConnpassEvent, error) {
	key := fmt.Sprintf("content:connpass:%s:%d", nickname, pastWant)
	var cached []gateway.ConnpassEvent
	if s.cacheGet(ctx, key, &cached) {
		return cached, nil
	}
	events, complete, err := s.scrapeOwnedEvents(ctx, nickname, pastWant, today)
	if err == nil && complete {
		s.cacheSet(ctx, key, events, connpassTTL)
		s.cacheSet(ctx, key+":last", events, connpassLastTTL)
		return events, nil
	}
	var last []gateway.ConnpassEvent
	if s.cacheGet(ctx, key+":last", &last) {
		return last, nil
	}
	return events, err
}

func (s *ContentService) cacheGet(ctx context.Context, key string, v any) bool {
	if s.cache == nil {
		return false
	}
	ok, err := s.cache.Get(ctx, key, v)
	return ok && err == nil
}

func (s *ContentService) cacheSet(ctx context.Context, key string, v any, ttl time.Duration) {
	if s.cache != nil {
		_ = s.cache.Set(ctx, key, v, ttl)
	}
}

// scrapeOwnedEvents は主催イベントの一覧を新しい順にページをめくって読む。
// 一覧は開始が新しい順なので、過去のイベントが pastWant 件を超えたら（pastWant が 0 なら 1 件でも出たら）その先は読まない。
// 2 ページ目以降が読めなければ、読めた分を complete = false で返す。
func (s *ContentService) scrapeOwnedEvents(ctx context.Context, nickname string, pastWant int, today time.Time) (out []gateway.ConnpassEvent, complete bool, err error) {
	seen := map[int64]bool{}
	pastCount := 0
	for page := 1; page <= maxConnpassPages; page++ {
		events, err := s.connpass.OwnedEvents(ctx, nickname, page)
		if err != nil {
			if page == 1 {
				return nil, false, err
			}
			return out, false, nil
		}
		if len(events) == 0 {
			if page == 1 {
				// 主催イベントが 1 件もないことはない。チャレンジのページなど、一覧でないものが返ってきている
				return nil, false, fmt.Errorf("connpass: no owned events on the first page of %s", nickname)
			}
			break
		}
		for _, e := range events {
			if e.StartedAt.IsZero() || e.Title == "" || e.EventURL == "" || seen[e.EventID] {
				continue
			}
			seen[e.EventID] = true
			out = append(out, e)
			if e.StartedAt.Before(today) {
				pastCount++
			}
		}
		if pastCount > pastWant || (pastWant > 0 && pastCount == pastWant) {
			break
		}
	}
	return out, true, nil
}

// OrcidWorks は 1 時間キャッシュする（レプリカ間で共有）。
func (s *ContentService) OrcidWorks(ctx context.Context) ([]gateway.OrcidWork, error) {
	key := "content:orcid:" + OrcidID
	var cached []gateway.OrcidWork
	if ok, _ := s.cache.Get(ctx, key, &cached); ok {
		return cached, nil
	}
	works, err := s.orcid.Works(ctx, OrcidID)
	if err != nil {
		return nil, err
	}
	_ = s.cache.Set(ctx, key, works, orcidTTL)
	return works, nil
}

// Ogp は入力と同じ順番で返す。qiita.com 以外と取得失敗は空。未取得分は並行して取りに行く（旧実装の Promise.all と同じ）。
// noCache なら取得し直し、キャッシュも更新しない（旧実装と同じ）。
func (s *ContentService) Ogp(ctx context.Context, urls []string, noCache bool) []gateway.Ogp {
	out := make([]gateway.Ogp, len(urls))
	var wg sync.WaitGroup
	sem := make(chan struct{}, ogpConcurrency)
	for i, u := range urls {
		if !IsQiitaURL(u) {
			continue
		}
		key := "content:ogp:" + u
		if !noCache {
			var cached gateway.Ogp
			if ok, _ := s.cache.Get(ctx, key, &cached); ok {
				out[i] = cached
				continue
			}
		}
		wg.Add(1)
		go func(i int, u, key string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			o, err := s.ogp.Fetch(ctx, u)
			if err != nil || o == nil {
				return
			}
			out[i] = *o
			if !noCache {
				_ = s.cache.Set(ctx, key, o, ogpTTL)
			}
		}(i, u, key)
	}
	wg.Wait()
	return out
}
