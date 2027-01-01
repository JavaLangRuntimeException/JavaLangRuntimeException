package usecase

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

func (u *ConsoleUsecaseImpl) queueAdmin() (gateway.QueueAdmin, error) {
	if u.d.Queues == nil {
		return nil, errs.New(errs.ErrorTypeBadRequest, "この環境ではキューを使えません").WithCode("queues_disabled")
	}
	return u.d.Queues, nil
}

func queueErr(err error) error {
	return errs.New(errs.ErrorTypeUpstream, "キューとやり取りできませんでした（作った直後なら、反映を少し待ってください）").WithCode("queue_failed").WithCause(err)
}

type namedQueue struct {
	name string
	spec service.QueueSpec
}

// queueSpecs はリポジトリのキューのうち、読めるものの定義
func (u *ConsoleUsecaseImpl) queueSpecs(ctx context.Context) ([]namedQueue, error) {
	files, err := u.d.Apps.List(ctx, gateway.KindQueues)
	if err != nil {
		return nil, err
	}
	out := []namedQueue{}
	for _, f := range files {
		if s, err := service.ParseQueueYAML(f.Name, f.YAML); err == nil {
			out = append(out, namedQueue{f.Name, s})
		}
	}
	return out, nil
}

// queuesUsing は使っているもの（関数・バケット）の名前 → それを使っているキュー
func queuesUsing(queues []namedQueue, uses func(service.QueueSpec) []string) map[string][]string {
	out := map[string][]string{}
	for _, q := range queues {
		for _, n := range uses(q.spec) {
			out[n] = append(out[n], q.name)
		}
	}
	for _, names := range out {
		sort.Strings(names)
	}
	return out
}

func queuesOf(f service.FunctionSpec) []string { return f.Queues }

func queueSpecOf(s *QueueSpec) service.QueueSpec {
	if s == nil {
		return service.QueueSpec{}
	}
	out := service.QueueSpec{VisibilitySeconds: s.VisibilitySeconds, MaxReceives: s.MaxReceives, RetentionDays: s.RetentionDays}
	if t := s.Trigger; t != nil {
		out.Trigger = &service.QueueTrigger{Function: t.Function, Path: t.Path, Concurrency: t.Concurrency}
	}
	for _, src := range s.Sources {
		if src != nil {
			out.Sources = append(out.Sources, service.QueueSource{Bucket: src.Bucket, Prefix: src.Prefix, Suffix: src.Suffix, Events: src.Events})
		}
	}
	return out.Normalize()
}

func (u *ConsoleUsecaseImpl) queueOf(f gateway.ResourceFile, stats map[string]gateway.QueueStats, fns, webApps []string) *Queue {
	q := &Queue{Spec: &QueueSpec{Name: f.Name, Sources: []*QueueSource{}}, StatsReady: stats != nil,
		Functions: append([]string{}, fns...), WebApps: append([]string{}, webApps...),
		Source: &Source{Yaml: f.YAML, Revision: f.Revision, URL: u.d.Apps.URL(gateway.KindQueues, f.Name)}}
	st := stats[f.Name]
	q.Visible, q.InFlight, q.Dead, q.OldestMs = st.Visible, st.InFlight, st.Dead, st.OldestMs
	s, err := service.ParseQueueYAML(f.Name, f.YAML)
	if err != nil {
		q.Source.Problem = err.Error()
		return q
	}
	q.Source.FormEditable = true
	q.Spec.VisibilitySeconds, q.Spec.MaxReceives, q.Spec.RetentionDays = s.VisibilitySeconds, s.MaxReceives, s.RetentionDays
	if t := s.Trigger; t != nil {
		q.Spec.Trigger = &QueueTrigger{Function: t.Function, Path: t.Path, Concurrency: t.Concurrency}
	}
	for _, src := range s.Sources {
		q.Spec.Sources = append(q.Spec.Sources, &QueueSource{Bucket: src.Bucket, Prefix: src.Prefix, Suffix: src.Suffix, Events: src.Events})
	}
	return q
}

func (u *ConsoleUsecaseImpl) ListQueues(ctx context.Context, _ ListQueuesInput) (*ListQueuesOutput, error) {
	store, err := u.store()
	if err != nil {
		return nil, err
	}
	admin, err := u.queueAdmin()
	if err != nil {
		return nil, err
	}
	files, err := store.List(ctx, gateway.KindQueues)
	if err != nil {
		return nil, storeErr(err)
	}
	fns, err := u.functionSpecs(ctx)
	if err != nil {
		return nil, storeErr(err)
	}
	webApps, err := u.webAppSpecs(ctx)
	if err != nil {
		return nil, storeErr(err)
	}
	// 数を読めなくても、定義の一覧は出す
	stats, err := admin.Stats(ctx)
	if err != nil {
		stats = nil
	}
	byFn, byWeb := connectedBy(fns, queuesOf), webAppsUsing(webApps, service.WebAppSpec.QueueNames)
	out := &ListQueuesOutput{Queues: []*Queue{}}
	for _, f := range files {
		out.Queues = append(out.Queues, u.queueOf(f, stats, byFn[f.Name], byWeb[f.Name]))
	}
	sort.Slice(out.Queues, func(i, j int) bool { return out.Queues[i].Spec.Name < out.Queues[j].Spec.Name })
	return out, nil
}

func (u *ConsoleUsecaseImpl) PreviewQueue(_ context.Context, in PreviewQueueInput) (*PreviewQueueOutput, error) {
	if in.Spec == nil {
		in.Spec = &QueueSpec{}
	}
	s := queueSpecOf(in.Spec)
	if err := s.Validate(in.Spec.Name); err != nil {
		return nil, invalid(err)
	}
	y, err := service.RenderQueueYAML(in.Spec.Name, s)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	return &PreviewQueueOutput{Yaml: y}, nil
}

func (u *ConsoleUsecaseImpl) ApplyQueue(ctx context.Context, in ApplyQueueInput) (*ApplyQueueOutput, error) {
	store, err := u.store()
	if err != nil {
		return nil, err
	}
	if _, err := u.queueAdmin(); err != nil {
		return nil, err
	}
	if in.Spec == nil {
		in.Spec = &QueueSpec{}
	}
	name, y := in.Spec.Name, in.Yaml
	s := queueSpecOf(in.Spec)
	if y != "" && service.ValidName(name) {
		if s, err = service.ParseQueueYAML(name, y); err != nil {
			return nil, invalid(err)
		}
	} else {
		if err := s.Validate(name); err != nil {
			return nil, invalid(err)
		}
		if y, err = service.RenderQueueYAML(name, s); err != nil {
			return nil, errs.NewInternalError(err)
		}
	}
	for _, c := range []struct {
		names              []string
		kind, field, label string
	}{{s.Functions(), gateway.KindFunctions, "trigger", "関数"}, {s.Buckets(), gateway.KindBuckets, "sources", "バケット"}} {
		if len(c.names) == 0 {
			continue
		}
		files, err := store.List(ctx, c.kind)
		if err != nil {
			return nil, storeErr(err)
		}
		for _, n := range c.names {
			if !slices.ContainsFunc(files, func(f gateway.ResourceFile) bool { return f.Name == n }) {
				return nil, errs.NewValidationError(c.field, fmt.Sprintf("%s %q がありません", c.label, n)).WithCode("invalid")
			}
		}
	}
	rev, err := store.Put(ctx, gateway.KindQueues, name, y, in.Revision, u.commitMessage(ctx, verbOf(in.Revision), "queue", name))
	if err != nil {
		return nil, storeErr(err)
	}
	return &ApplyQueueOutput{Queue: u.queueOf(gateway.ResourceFile{Name: name, YAML: y, Revision: rev}, nil, nil, nil)}, nil
}

// DeleteQueue はどこからもつながれていないキューを消す。残っているメッセージは、先に消してもらう（同じ名前で作り直すと、前のものが届くため）
func (u *ConsoleUsecaseImpl) DeleteQueue(ctx context.Context, in DeleteQueueInput) error {
	store, err := u.store()
	if err != nil {
		return err
	}
	admin, err := u.queueAdmin()
	if err != nil {
		return err
	}
	if !service.ValidName(in.Name) {
		return storeErr(gateway.ErrResourceNotFound)
	}
	fns, err := u.functionSpecs(ctx)
	if err != nil {
		return storeErr(err)
	}
	webApps, err := u.webAppSpecs(ctx)
	if err != nil {
		return storeErr(err)
	}
	used := append(connectedBy(fns, queuesOf)[in.Name], webAppsUsing(webApps, service.WebAppSpec.QueueNames)[in.Name]...)
	if len(used) > 0 {
		return errs.New(errs.ErrorTypeBadRequest, fmt.Sprintf("%v がこのキューをつないでいます。先に外してください", used)).WithCode("queue_in_use")
	}
	stats, err := admin.Stats(ctx)
	if err != nil {
		return queueErr(err)
	}
	if st := stats[in.Name]; st.Visible+st.InFlight+st.Dead > 0 {
		return errs.New(errs.ErrorTypeBadRequest, "キューにメッセージが残っています。先に全部消してください").WithCode("queue_not_empty")
	}
	if err := store.Delete(ctx, gateway.KindQueues, in.Name, in.Revision, u.commitMessage(ctx, "delete", "queue", in.Name)); err != nil {
		return storeErr(err)
	}
	return nil
}

func (u *ConsoleUsecaseImpl) onQueue(name string) (gateway.QueueAdmin, error) {
	if !service.ValidName(name) {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	return u.queueAdmin()
}

func (u *ConsoleUsecaseImpl) ListQueueMessages(ctx context.Context, in ListQueueMessagesInput) (*ListQueueMessagesOutput, error) {
	admin, err := u.onQueue(in.Name)
	if err != nil {
		return nil, err
	}
	list, err := admin.Messages(ctx, in.Name, in.Dead)
	if err != nil {
		return nil, queueErr(err)
	}
	out := &ListQueueMessagesOutput{Messages: []*QueueMessage{}}
	for _, m := range list {
		out.Messages = append(out.Messages, &QueueMessage{ID: m.ID, Body: m.Body, Binary: m.BodyBase64 != "", ContentType: m.ContentType, Source: m.Source,
			Receives: m.Receives, SentMs: m.SentAt.UnixMilli(), LastError: m.LastError})
	}
	return out, nil
}

func (u *ConsoleUsecaseImpl) SendQueueMessage(ctx context.Context, in SendQueueMessageInput) (*SendQueueMessageOutput, error) {
	admin, err := u.onQueue(in.Name)
	if err != nil {
		return nil, err
	}
	id, err := admin.Send(ctx, in.Name, []byte(in.Body))
	if err != nil {
		return nil, queueErr(err)
	}
	return &SendQueueMessageOutput{ID: id}, nil
}

func (u *ConsoleUsecaseImpl) RedriveQueue(ctx context.Context, in RedriveQueueInput) (*RedriveQueueOutput, error) {
	admin, err := u.onQueue(in.Name)
	if err != nil {
		return nil, err
	}
	n, err := admin.Redrive(ctx, in.Name)
	if err != nil {
		return nil, queueErr(err)
	}
	return &RedriveQueueOutput{Count: n}, nil
}

func (u *ConsoleUsecaseImpl) PurgeQueue(ctx context.Context, in PurgeQueueInput) (*PurgeQueueOutput, error) {
	admin, err := u.onQueue(in.Name)
	if err != nil {
		return nil, err
	}
	n, err := admin.Purge(ctx, in.Name, in.Dead)
	if err != nil {
		return nil, queueErr(err)
	}
	return &PurgeQueueOutput{Count: n}, nil
}
