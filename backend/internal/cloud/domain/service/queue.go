package service

import (
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// キュー（AWS の SQS にあたるもの）と、そこから関数を呼ぶ設定。
//   - 定義は Queue（CRD）。ほかのリソースと同じく <環境>/queues/<名前>.yaml が正
//   - メッセージは cloud-queue（internal/cloud/queue）が共有の PostgreSQL に置く
//   - 入れるのは、キューをつないだ関数・Web アプリ（HTTP）と、バケットの変更（Sources）
//   - 出すのは、Trigger の関数（cloud-queue が呼ぶ）か、キューをつないだ関数・Web アプリ（自分で取りに行く）
//
// 少なくとも 1 回は届く（同じものが 2 回届くことがある）。順番は決まっていない
const (
	KindQueue  = "queue"
	LabelQueue = "cloud.taramanji.com/queue"

	// EventCreated・EventDeleted はバケットの変更の種類
	EventCreated = "created"
	EventDeleted = "deleted"

	DefaultVisibilitySeconds = 60
	// 関数の応答を待つのは 2 分まで（API Gateway の上限と同じ）
	MaxTriggerSeconds    = 120
	MaxVisibilitySeconds = 3600
	DefaultMaxReceives   = 5
	MaxMaxReceives       = 20
	DefaultRetentionDays = 4
	MaxRetentionDays     = 14
	MaxQueueConcurrency  = 10
	MaxQueueSources      = 10
	// QueueDatabase は cloud-queue が使うデータベースの名前（利用者は使えない）
	QueueDatabase = "cloud-queue"
)

// QueueTrigger はメッセージが来たら呼ぶ関数
type QueueTrigger struct {
	Function string `yaml:"function" json:"function"`
	// Path は関数に送る POST のパス
	Path string `yaml:"path" json:"path"`
	// Concurrency は同時に呼ぶ数
	Concurrency int32 `yaml:"concurrency" json:"concurrency"`
}

// QueueSource はバケットの変更をキューに入れる
type QueueSource struct {
	Bucket string   `yaml:"bucket" json:"bucket"`
	Prefix string   `yaml:"prefix,omitempty" json:"prefix,omitempty"`
	Suffix string   `yaml:"suffix,omitempty" json:"suffix,omitempty"`
	Events []string `yaml:"events" json:"events"`
}

// Matches は、このファイルの変更を入れるか
func (s QueueSource) Matches(bucket, key, event string) bool {
	return s.Bucket == bucket && strings.HasPrefix(key, s.Prefix) && strings.HasSuffix(key, s.Suffix) && slices.Contains(s.Events, event)
}

// QueueSpec は Queue の spec（git の YAML と Kubernetes のオブジェクトで同じ形）
type QueueSpec struct {
	// VisibilitySeconds は取り出したメッセージを、ほかに見せない長さ。このあいだに消さなければ（関数が 2xx を返さなければ）また届く
	VisibilitySeconds int32 `yaml:"visibilitySeconds" json:"visibilitySeconds"`
	// MaxReceives 回失敗したら、失敗したメッセージの置き場（DLQ）に移す
	MaxReceives   int32         `yaml:"maxReceives" json:"maxReceives"`
	RetentionDays int32         `yaml:"retentionDays" json:"retentionDays"`
	Trigger       *QueueTrigger `yaml:"trigger,omitempty" json:"trigger,omitempty"`
	Sources       []QueueSource `yaml:"sources,omitempty" json:"sources,omitempty"`
}

// QueueObject はクラスターの Queue
type QueueObject struct {
	Name string
	Spec QueueSpec
}

func (s QueueSpec) Visibility() time.Duration {
	return time.Duration(s.VisibilitySeconds) * time.Second
}
func (s QueueSpec) Retention() time.Duration { return time.Duration(s.RetentionDays) * 24 * time.Hour }

// QueueObjectName はキューの接続先の Secret の名前
func QueueObjectName(name string) string { return "queue-" + name }

// QueueEnvPrefix は、つないだ関数に入る環境変数の接頭辞（QUEUE_JOBS_URL・QUEUE_JOBS_TOKEN）
func QueueEnvPrefix(name string) string { return "QUEUE_" + envToken(name) + "_" }

// QueueTokenScope は、キューのトークンをマスターキーから導くときの名前（: はバケットの名前に使えないので、ぶつからない）
func QueueTokenScope(name string) string { return "queue:" + name }

func (s QueueSpec) Normalize() QueueSpec {
	def := func(v *int32, d int32) {
		if *v == 0 {
			*v = d
		}
	}
	def(&s.VisibilitySeconds, DefaultVisibilitySeconds)
	def(&s.MaxReceives, DefaultMaxReceives)
	def(&s.RetentionDays, DefaultRetentionDays)
	if s.Trigger != nil {
		t := *s.Trigger
		t.Function, t.Path = strings.TrimSpace(t.Function), strings.TrimSpace(t.Path)
		if t.Path == "" {
			t.Path = "/"
		}
		def(&t.Concurrency, 1)
		s.Trigger = &t
	}
	sources := slices.Clone(s.Sources)
	for i := range sources {
		sources[i].Bucket = strings.TrimSpace(sources[i].Bucket)
		sources[i].Events = ordered(sources[i].Events, []string{EventCreated, EventDeleted})
	}
	s.Sources = sources
	return s
}

func (s QueueSpec) Validate(name string) error {
	if !ValidName(name) {
		return fieldErr("name", "名前は英小文字で始め、英小文字・数字・ハイフンで 40 文字までにしてください")
	}
	limit := int32(MaxVisibilitySeconds)
	if s.Trigger != nil {
		limit = MaxTriggerSeconds
	}
	if s.VisibilitySeconds < 1 || s.VisibilitySeconds > limit {
		return fieldErr("visibility_seconds", "処理を待つ長さは 1〜%d 秒です", limit)
	}
	if s.MaxReceives < 1 || s.MaxReceives > MaxMaxReceives {
		return fieldErr("max_receives", "やり直す回数は 1〜%d 回です", MaxMaxReceives)
	}
	if s.RetentionDays < 1 || s.RetentionDays > MaxRetentionDays {
		return fieldErr("retention_days", "残しておく日数は 1〜%d 日です", MaxRetentionDays)
	}
	if t := s.Trigger; t != nil {
		if !ValidName(t.Function) {
			return fieldErr("trigger", "呼ぶ関数を選んでください")
		}
		if !pathRe.MatchString(t.Path) || strings.Contains(t.Path, "//") || strings.Contains(t.Path, "..") {
			return fieldErr("trigger", "パス %q は / で始まる英数字と . _ ~ - / にしてください", t.Path)
		}
		if t.Concurrency < 1 || t.Concurrency > MaxQueueConcurrency {
			return fieldErr("trigger", "同時に呼ぶ数は 1〜%d です", MaxQueueConcurrency)
		}
	}
	if len(s.Sources) > MaxQueueSources {
		return fieldErr("sources", "バケットの変更は %d 個までです", MaxQueueSources)
	}
	for _, src := range s.Sources {
		if !ValidName(src.Bucket) {
			return fieldErr("sources", "バケットを選んでください")
		}
		if len(src.Prefix) > 200 || len(src.Suffix) > 200 {
			return fieldErr("sources", "キーの頭と末尾は 200 文字までです")
		}
		if len(src.Events) == 0 || len(src.Events) > 2 || slices.ContainsFunc(src.Events, func(e string) bool { return e != EventCreated && e != EventDeleted }) {
			return fieldErr("sources", "きっかけは「置いた」（%s）か「消した」（%s）から選んでください", EventCreated, EventDeleted)
		}
	}
	return nil
}

// Buckets は変更を受け取っているバケット（重複なし）
func (s QueueSpec) Buckets() []string {
	names := []string{}
	for _, src := range s.Sources {
		names = append(names, src.Bucket)
	}
	return connections(names)
}

// Functions は呼ぶ関数
func (s QueueSpec) Functions() []string {
	if s.Trigger == nil {
		return []string{}
	}
	return []string{s.Trigger.Function}
}

type k8sQueue struct {
	typeMeta `yaml:",inline"`
	Metadata objectMeta `yaml:"metadata"`
	Spec     QueueSpec  `yaml:"spec"`
}

// RenderQueueYAML は定義を Kubernetes の YAML（Queue 1 つ）にする
func RenderQueueYAML(name string, s QueueSpec) (string, error) {
	var q k8sQueue
	q.APIVersion, q.Kind = WebAppAPIVersion, "Queue"
	q.Metadata = objectMeta{Name: name, Labels: map[string]string{LabelKind: KindQueue, LabelQueue: name}}
	q.Spec = s
	return encodeDocs(q)
}

// ParseQueueYAML は Queue 1 つの YAML を確かめて読む。知らない項目があれば断る
func ParseQueueYAML(name, src string) (QueueSpec, error) {
	var zero QueueSpec
	if len(src) > MaxYAMLBytes {
		return zero, fieldErr("yaml", "YAML が大きすぎます（%d KB まで）", MaxYAMLBytes>>10)
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	var q k8sQueue
	if err := dec.Decode(&q); err != nil {
		return zero, fieldErr("yaml", "Queue として読めません: %v", err)
	}
	if err := dec.Decode(&k8sQueue{}); !errors.Is(err, io.EOF) {
		return zero, fieldErr("yaml", "Queue を 1 つだけ書いてください")
	}
	if q.APIVersion != WebAppAPIVersion || q.Kind != "Queue" || q.Metadata.Name != name || q.Metadata.Namespace != "" {
		return zero, fieldErr("yaml", "%s の Queue %q（namespace なし）にしてください", WebAppAPIVersion, name)
	}
	spec := q.Spec.Normalize()
	if err := spec.Validate(name); err != nil {
		return zero, fieldErr("yaml", "%v", err)
	}
	return spec, nil
}
