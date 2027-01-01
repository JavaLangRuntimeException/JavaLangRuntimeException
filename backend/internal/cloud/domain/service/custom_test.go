package service

import (
	"strings"
	"testing"
	"time"
)

func TestScheduleNext(t *testing.T) {
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, tokyo)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	now := at("2027-01-01 18:10") // 金曜
	for expr, want := range map[string]string{
		"cron(0 9 * * ? *)":           "2027-01-02 09:00",
		"cron(0/15 * * * ? *)":        "2027-01-01 18:15",
		"cron(30 8 ? * MON-FRI *)":    "2027-01-04 08:30",
		"cron(0 0 L * ? *)":           "2027-01-31 00:00",
		"cron(0 10 ? * 2#1 *)":        "2027-01-04 10:00",
		"cron(0 0 29 2 ? *)":          "2028-02-29 00:00",
		"cron(0 12 1 JAN,JUL ? 2028)": "2028-01-01 12:00",
		"rate(5 minutes)":             "2027-01-01 18:15",
		"at(2027-02-01T07:30:00)":     "2027-02-01 07:30",
		"cron(10 18 1 1 ? *)":         "2028-01-01 18:10", // ちょうど今は、もう過ぎた
	} {
		s, err := ParseSchedule(expr, "Asia/Tokyo")
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		if got, ok := s.Next(now, now); !ok || !got.Equal(at(want)) {
			t.Errorf("%s: %v %v, want %s", expr, got, ok, want)
		}
	}
	for _, expr := range []string{"cron(0 12 1 1 ? 2026)", "at(2026-12-31T00:00:00)", "cron(0 0 31 2 ? *)"} {
		s, err := ParseSchedule(expr, "Asia/Tokyo")
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if got, ok := s.Next(now, now); ok {
			t.Errorf("%s: もう来ないのに %v", expr, got)
		}
	}
	for _, expr := range []string{"", "0 9 * * *", "cron(60 * * * ? *)", "cron(0 9 * * * *)", "cron(0 9 ? * ? *)", "cron(0/0 * * * ? *)", "rate(0 minutes)", "rate(5 seconds)", "at(2027-13-01T00:00:00)", "cron(5-1 * * * ? *)"} {
		if _, err := ParseSchedule(expr, "Asia/Tokyo"); err == nil {
			t.Errorf("%q を読めてしまった", expr)
		}
	}
	// 夏時間: ない時刻は飛ばし、ある日は 1 回だけ
	ny, _ := time.LoadLocation("America/New_York")
	s, _ := ParseSchedule("cron(30 2 * * ? *)", "America/New_York")
	got, _ := s.Next(time.Date(2027, 3, 13, 12, 0, 0, 0, ny), now)
	if want := time.Date(2027, 3, 15, 2, 30, 0, 0, ny); !got.Equal(want) {
		t.Errorf("%v want %v", got, want)
	}
	if up := mustSchedule(t, "rate(1 hour)").Upcoming(now, 3); len(up) != 3 || !up[2].Equal(now.Add(3*time.Hour)) {
		t.Errorf("%v", up)
	}
}

func mustSchedule(t *testing.T, e string) *Schedule {
	s, err := ParseSchedule(e, "Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCustomYAML(t *testing.T) {
	for dir, spec := range map[string]CustomSpec{
		"streams":   StreamSpec{Bucket: "logs", Prefix: "app/", Gzip: true}.Normalize(),
		"schedules": ScheduleSpec{Expression: "rate(5 minutes)", Function: "work", Input: `{"a":1}`, MaxRetries: 2}.Normalize(),
		"userpools": UserPoolSpec{SelfSignUp: true, Groups: []string{"admin"}, Clients: []UserPoolClient{{ID: "web", CallbackURLs: []string{"https://shop.taramanji.com/callback"}}}}.Normalize(),
		"snapshots": SnapshotSpec{Hour: 3}.Normalize(),
	} {
		k := CustomKinds[dir]
		y, err := RenderCustomYAML(k, "main", spec)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseCustomYAML(k, "main", y)
		if err != nil {
			t.Fatalf("%s: %v\n%s", dir, err, y)
		}
		if again, _ := RenderCustomYAML(k, "main", got); again != y {
			t.Errorf("%s: 読んで書くと変わる\n%s\n%s", dir, y, again)
		}
		for name, bad := range map[string]string{
			"知らない項目":        strings.Replace(y, "spec:", "spec:\n    surprise: 1", 1),
			"2 つ":           y + "---\n" + y,
			"ほかの namespace": strings.Replace(y, "name: main", "name: main\n    namespace: kube-system", 1),
			"ほかの種類":         strings.Replace(y, "kind: "+k.Kind, "kind: Secret", 1),
		} {
			if _, err := ParseCustomYAML(k, "main", bad); err == nil {
				t.Errorf("%s: %s を読めてしまった", dir, name)
			}
		}
		if _, err := ParseCustomYAML(k, "other", y); err == nil {
			t.Error("ファイルの名前と違うのに読めた")
		}
	}
}

func TestCustomValidate(t *testing.T) {
	pool := func(u string) CustomSpec {
		return UserPoolSpec{Clients: []UserPoolClient{{ID: "web", CallbackURLs: []string{u}}}}.Normalize()
	}
	for name, s := range map[string]CustomSpec{
		"バケットがない":    StreamSpec{}.Normalize(),
		"上の階層":       StreamSpec{Bucket: "a", Prefix: "../x"}.Normalize(),
		"行き先が 2 つ":   ScheduleSpec{Expression: "rate(5 minutes)", Function: "a", Queue: "b"}.Normalize(),
		"行き先がない":     ScheduleSpec{Expression: "rate(5 minutes)"}.Normalize(),
		"http の戻り先":  pool("http://example.com/cb"),
		"javascript": pool("javascript:alert(1)"),
		"# 付き":       pool("https://a.example/#x"),
		"利用者つき":      pool("https://a@b.example/"),
		"長すぎる保存":     SnapshotSpec{RetentionDays: 99}.Normalize(),
	} {
		if s.Validate("main") == nil {
			t.Errorf("%s が通った", name)
		}
	}
	if err := pool("http://localhost:5173/cb").Validate("main"); err != nil {
		t.Error(err)
	}
}
