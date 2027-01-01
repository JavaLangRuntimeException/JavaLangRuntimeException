package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // イメージ（distroless）にタイムゾーンのデータがなくても読めるように
)

// ScheduleSpec は決まった時刻に動かすもの（AWS の EventBridge Scheduler にあたる）。
// 書き方も同じ: cron(分 時 日 月 曜日 年) / rate(5 minutes) / at(2027-01-31T09:00:00)
type ScheduleSpec struct {
	Expression string `yaml:"expression" json:"expression"`
	TimeZone   string `yaml:"timeZone" json:"timeZone"`
	// 行き先は、関数（function と path）かキュー（queue）のどちらか
	Function string `yaml:"function,omitempty" json:"function,omitempty"`
	Path     string `yaml:"path,omitempty" json:"path,omitempty"`
	Queue    string `yaml:"queue,omitempty" json:"queue,omitempty"`
	// Input は渡す本文
	Input string `yaml:"input,omitempty" json:"input,omitempty"`
	// MaxRetries は失敗したときにやり直す回数
	MaxRetries int32 `yaml:"maxRetries" json:"maxRetries"`
	Paused     bool  `yaml:"paused,omitempty" json:"paused,omitempty"`
}

const MaxScheduleInput = 64 << 10

func (s ScheduleSpec) Normalize() ScheduleSpec {
	s.Expression, s.TimeZone = strings.Join(strings.Fields(s.Expression), " "), strings.TrimSpace(s.TimeZone)
	s.Function, s.Queue, s.Path = strings.TrimSpace(s.Function), strings.TrimSpace(s.Queue), strings.TrimSpace(s.Path)
	if s.TimeZone == "" {
		s.TimeZone = "Asia/Tokyo"
	}
	if s.Function == "" {
		s.Path = ""
	} else if s.Path == "" {
		s.Path = "/"
	}
	return s
}

func (s ScheduleSpec) Validate(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if _, err := ParseSchedule(s.Expression, s.TimeZone); err != nil {
		return err
	}
	if (s.Function == "") == (s.Queue == "") || (s.Function != "" && !ValidName(s.Function)) || (s.Queue != "" && !ValidName(s.Queue)) {
		return fieldErr("target", "呼ぶ関数か、入れるキューの、どちらか 1 つを選んでください")
	}
	if s.Function != "" && (!pathRe.MatchString(s.Path) || strings.Contains(s.Path, "//") || strings.Contains(s.Path, "..")) {
		return fieldErr("path", "パスは / で始まる英数字と . _ ~ - / にしてください")
	}
	if len(s.Input) > MaxScheduleInput {
		return fieldErr("input", "渡す本文は 64 KB までです")
	}
	if s.MaxRetries < 0 || s.MaxRetries > 10 {
		return fieldErr("maxRetries", "やり直す回数は 0〜10 です")
	}
	return nil
}

// Schedule は読んだ式。Next で次の時刻がわかる
type Schedule struct {
	loc   *time.Location
	at    time.Time
	every time.Duration
	// cron の欄ごとに、当たる値（ビット）
	minute, hour, dom, month, dow uint64
	anyDom, anyDow                bool
	// lastDom は日の欄の L（月の最後の日）、nth は曜日の欄の 2#1（第 1 月曜）
	lastDom          bool
	nthDow, nth      int
	yearMin, yearMax int
}

var (
	rateRe = regexp.MustCompile(`^rate\((\d{1,6}) (minutes?|hours?|days?)\)$`)
	cronRe = regexp.MustCompile(`^cron\((\S+) (\S+) (\S+) (\S+) (\S+) (\S+)\)$`)
	atRe   = regexp.MustCompile(`^at\((\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})\)$`)
	months = []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}
	// AWS の曜日は 1 が日曜
	weekdays = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

// cronField は 1 つの欄（*、1,2、1-5、0/15、*/15、MON-FRI）を、当たる値のビットにする
func cronField(label, src string, min, max int, names []string) (uint64, error) {
	bad := func() (uint64, error) {
		return 0, fieldErr("expression", "cron の%s「%s」を読めません（%d〜%d）", label, src, min, max)
	}
	value := func(v string) (int, bool) {
		for i, n := range names {
			if strings.EqualFold(n, v) {
				return i + min, true
			}
		}
		n, err := strconv.Atoi(v)
		return n, err == nil && n >= min && n <= max
	}
	var bits uint64
	for _, part := range strings.Split(src, ",") {
		base, stepText, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 || n > max {
				return bad()
			}
			step = n
		}
		from, to := min, max
		if base != "*" && base != "?" {
			a, b, ranged := strings.Cut(base, "-")
			n, ok := value(a)
			if !ok {
				return bad()
			}
			from = n
			if ranged {
				if to, ok = value(b); !ok {
					return bad()
				}
			} else if !stepped {
				to = n
			}
		}
		if from > to {
			return bad()
		}
		for v := from; v <= to; v += step {
			bits |= 1 << v
		}
	}
	return bits, nil
}

// ParseSchedule は式を読む
func ParseSchedule(expression, timeZone string) (*Schedule, error) {
	loc, err := time.LoadLocation(timeZone)
	if err != nil || timeZone == "" || timeZone == "Local" {
		return nil, fieldErr("timeZone", "タイムゾーン %q がわかりません（Asia/Tokyo など）", timeZone)
	}
	s := &Schedule{loc: loc}
	if m := rateRe.FindStringSubmatch(expression); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}[m[2][0]]
		s.every = time.Duration(n) * unit
		if n < 1 || s.every > 366*24*time.Hour {
			return nil, fieldErr("expression", "間隔は 1 分から 366 日までです")
		}
		return s, nil
	}
	if m := atRe.FindStringSubmatch(expression); m != nil {
		if s.at, err = time.ParseInLocation("2006-01-02T15:04:05", m[1], loc); err != nil {
			return nil, fieldErr("expression", "日時 %s がありません", m[1])
		}
		return s, nil
	}
	m := cronRe.FindStringSubmatch(expression)
	if m == nil {
		return nil, fieldErr("expression", "cron(0 9 * * ? *)・rate(5 minutes)・at(2027-01-31T09:00:00) のどれかの形で書いてください")
	}
	if s.minute, err = cronField("分", m[1], 0, 59, nil); err != nil {
		return nil, err
	}
	if s.hour, err = cronField("時", m[2], 0, 23, nil); err != nil {
		return nil, err
	}
	s.anyDom, s.anyDow = m[3] == "?" || m[3] == "*", m[5] == "?" || m[5] == "*"
	// AWS と同じ: 日と曜日は、どちらかを ? にする
	if (m[3] == "?") == (m[5] == "?") {
		return nil, fieldErr("expression", "cron の日と曜日は、どちらか 1 つを ? にしてください")
	}
	if m[3] == "L" {
		s.lastDom = true
	} else if s.dom, err = cronField("日", m[3], 1, 31, nil); err != nil {
		return nil, err
	}
	if s.month, err = cronField("月", m[4], 1, 12, months); err != nil {
		return nil, err
	}
	if day, nth, ok := strings.Cut(m[5], "#"); ok {
		bits, err := cronField("曜日", day, 1, 7, weekdays)
		n, nerr := strconv.Atoi(nth)
		if err != nil || nerr != nil || n < 1 || n > 5 || strings.ContainsAny(day, ",-/*?") {
			return nil, fieldErr("expression", "cron の曜日「%s」を読めません（第 1 月曜は 2#1）", m[5])
		}
		s.dow, s.nth = bits, n
	} else if s.dow, err = cronField("曜日", m[5], 1, 7, weekdays); err != nil {
		return nil, err
	}
	s.yearMin, s.yearMax = 0, 9999
	if m[6] != "*" {
		a, b, ranged := strings.Cut(m[6], "-")
		from, err1 := strconv.Atoi(a)
		to, err2 := from, error(nil)
		if ranged {
			to, err2 = strconv.Atoi(b)
		}
		if err1 != nil || err2 != nil || from < 1970 || to > 2199 || from > to {
			return nil, fieldErr("expression", "cron の年「%s」を読めません（*・2027・2027-2030）", m[6])
		}
		s.yearMin, s.yearMax = from, to
	}
	return s, nil
}

func (s *Schedule) day(t time.Time) bool {
	if t.Year() < s.yearMin || t.Year() > s.yearMax || s.month&(1<<int(t.Month())) == 0 {
		return false
	}
	if s.lastDom {
		return t.AddDate(0, 0, 1).Day() == 1
	}
	if !s.anyDom && s.dom&(1<<t.Day()) == 0 {
		return false
	}
	if s.anyDow {
		return true
	}
	return s.dow&(1<<(int(t.Weekday())+1)) != 0 && (s.nth == 0 || (t.Day()-1)/7+1 == s.nth)
}

// Next は after より後で、いちばん近い時刻。もう来なければ false。
// rate は start（作った時刻）から数える
func (s *Schedule) Next(after, start time.Time) (time.Time, bool) {
	if !s.at.IsZero() {
		return s.at, s.at.After(after)
	}
	if s.every > 0 {
		if after.Before(start) {
			return start, true
		}
		return start.Add((after.Sub(start)/s.every + 1) * s.every), true
	}
	t := after.In(s.loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, s.loc)
	// うるう年の 2 月 29 日の曜日指定などでも、28 年で一巡する
	for range 366 * 28 {
		if day.Year() > s.yearMax {
			return time.Time{}, false
		}
		if s.day(day) {
			for h := range 24 {
				if s.hour&(1<<h) == 0 {
					continue
				}
				for m := range 60 {
					if s.minute&(1<<m) == 0 {
						continue
					}
					c := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, s.loc)
					// 夏時間でなくなる時刻（2:30 など）は、その日は飛ばす
					if c.After(after) && c.Hour() == h && c.Minute() == m {
						return c, true
					}
				}
			}
		}
		day = time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, s.loc)
	}
	return time.Time{}, false
}

// Upcoming は次の n 回（画面で確かめるため）
func (s *Schedule) Upcoming(now time.Time, n int) []time.Time {
	out := []time.Time{}
	for range n {
		t, ok := s.Next(now, now)
		if !ok {
			break
		}
		out, now = append(out, t), t
		if s.every > 0 {
			for len(out) < n {
				out = append(out, out[len(out)-1].Add(s.every))
			}
			return out
		}
	}
	return out
}

// SnapshotSpec はデータベースの自動スナップショットの決まり（AWS の RDS の自動バックアップにあたる）。名前はデータベースの名前と同じ
type SnapshotSpec struct {
	// Hour は毎日とる時刻（日本時間）
	Hour int32 `yaml:"hour" json:"hour"`
	// RetentionDays は自動でとったものを残す日数。手でとったものは、消すまで残る
	RetentionDays int32 `yaml:"retentionDays" json:"retentionDays"`
}

func (s SnapshotSpec) Normalize() SnapshotSpec {
	if s.RetentionDays == 0 {
		s.RetentionDays = 7
	}
	return s
}

func (s SnapshotSpec) Validate(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if s.Hour < 0 || s.Hour > 23 {
		return fieldErr("hour", "時刻は 0〜23 時です")
	}
	if s.RetentionDays < 1 || s.RetentionDays > 35 {
		return fieldErr("retentionDays", "残す日数は 1〜35 日です")
	}
	return nil
}

func (s SnapshotSpec) String() string { return fmt.Sprintf("%02d:00 %dd", s.Hour, s.RetentionDays) }
