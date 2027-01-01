package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
)

func TestDomainsAndVisibility(t *testing.T) {
	uc, store, _ := newComputeUC()
	log := &orderLog{}
	dns, acc, purge := &loggingDNS{log: log, hosts: map[string]bool{}}, &fakeAccess{log: log}, &fakePurger{}
	uc.d.Objects, uc.d.DNS, uc.d.Access, uc.d.Purger = &fakeObjects{objects: map[string][]gateway.StoredObject{}}, dns, acc, purge
	uc.d.APITarget.AliasZone = "taramanji.com"
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := uc.CreateBucket(ctx, CreateBucketInput{Name: "front"})
	must(err)
	cdn := func(public bool) ApplyDistributionInput {
		return ApplyDistributionInput{Spec: &DistributionSpec{Name: "shop", OriginType: "bucket", Origin: "front", Public: public}, Revision: store.files["cdn/shop"].Revision}
	}
	made, err := uc.ApplyDistribution(ctx, cdn(false))
	must(err)
	if made.Distribution.PublicHost != "" || dns.hosts["shop-edge-cloud.taramanji.com"] {
		t.Fatalf("既定で公開された: %+v", made.Distribution)
	}
	domain := func(name, typ, target string, public bool) ApplyDomainInput {
		return ApplyDomainInput{Spec: &DomainSpec{Name: name, TargetType: typ, Target: target, Public: public}, Revision: store.files["domains/"+name].Revision}
	}

	// ない先・公開していない先への公開・非公開のバケット・予約した名前は断る
	for _, in := range []ApplyDomainInput{domain("shop", "cdn", "none", false), domain("shop", "cdn", "shop", true), domain("shop", "bucket", "front", false), domain("www", "cdn", "shop", false)} {
		if _, err := uc.ApplyDomain(ctx, in); code(err) != "invalid" {
			t.Fatalf("%+v: %v", in.Spec, err)
		}
	}
	// Access に登録できなければ、保存も DNS もしない
	acc.err = errors.New("forbidden")
	if _, err := uc.ApplyDomain(ctx, domain("shop", "cdn", "shop", false)); code(err) != "access_failed" || store.files["domains/shop"].YAML != "" || dns.hosts["shop.taramanji.com"] {
		t.Fatalf("%v", err)
	}
	acc.err, log.steps = nil, nil
	_, err = uc.ApplyDomain(ctx, domain("shop", "cdn", "shop", false))
	must(err)
	if strings.Join(log.steps, " | ") != "access shop.taramanji.com | dns+ shop.taramanji.com" {
		t.Fatalf("順番: %v", log.steps)
	}
	// もうある名前を新しく作ろうとしたら、Access に触らない
	log.steps = nil
	if _, err := uc.ApplyDomain(ctx, ApplyDomainInput{Spec: domain("shop", "cdn", "shop", false).Spec}); code(err) != "conflict" || len(log.steps) != 0 {
		t.Fatalf("%v %v", err, log.steps)
	}

	// CDN を公開し、サブドメインも公開に
	pub, err := uc.ApplyDistribution(ctx, cdn(true))
	must(err)
	if pub.Distribution.PublicHost != "shop-edge-cloud.taramanji.com" || !dns.hosts["shop-edge-cloud.taramanji.com"] || !dns.hosts["shop-cdn-cloud.taramanji.com"] {
		t.Fatalf("%+v %v", pub.Distribution, dns.hosts)
	}
	_, err = uc.ApplyDomain(ctx, domain("shop", "cdn", "shop", true))
	must(err)
	if len(acc.hosts) != 0 {
		t.Fatalf("公開したのに Access に残った: %v", acc.hosts)
	}
	// 公開のサブドメインが向いているあいだは、公開をやめられず、消せない
	if _, err := uc.ApplyDistribution(ctx, cdn(false)); code(err) != "domain_in_use" {
		t.Fatalf("%v", err)
	}
	if _, err := uc.DeleteDistribution(ctx, DeleteDistributionInput{Name: "shop", Revision: store.files["cdn/shop"].Revision}); code(err) != "domain_in_use" {
		t.Fatalf("%v", err)
	}
	// ログインありに戻すと、CDN の公開をやめられ、公開のホスト名の DNS とキャッシュが消える
	_, err = uc.ApplyDomain(ctx, domain("shop", "cdn", "shop", false))
	must(err)
	purge.hosts = nil
	_, err = uc.ApplyDistribution(ctx, cdn(false))
	must(err)
	if got := strings.Join(purge.hosts, " "); dns.hosts["shop-edge-cloud.taramanji.com"] || !strings.Contains(got, "shop-edge-cloud.taramanji.com") || !strings.Contains(got, "shop.taramanji.com") {
		t.Fatalf("%v %v", dns.hosts, got)
	}
	// CDN の独自ドメインを変えても、ログインありのサブドメインは Access から外れない。同じ名前は取れない
	in := cdn(false)
	in.Spec.Aliases = []string{"qa.taramanji.com"}
	_, err = uc.ApplyDistribution(ctx, in)
	must(err)
	if strings.Join(acc.hosts, ",") != "qa.taramanji.com,shop.taramanji.com" {
		t.Fatalf("%v", acc.hosts)
	}
	in = cdn(false)
	in.Spec.Aliases = []string{"shop.taramanji.com"}
	if _, err := uc.ApplyDistribution(ctx, in); code(err) != "host_taken" {
		t.Fatalf("%v", err)
	}
	if _, err := uc.ApplyDomain(ctx, domain("qa", "cdn", "shop", false)); code(err) != "host_taken" {
		t.Fatalf("%v", err)
	}
	log.steps = nil
	_, err = uc.DeleteDomain(ctx, DeleteDomainInput{Name: "shop", Revision: store.files["domains/shop"].Revision})
	must(err)
	if strings.Join(log.steps, " | ") != "dns- shop.taramanji.com | access qa.taramanji.com" {
		t.Fatalf("消す順番: %v", log.steps)
	}
}

type fakeQueues struct{ stats map[string]gateway.QueueStats }

func (f *fakeQueues) Stats(context.Context) (map[string]gateway.QueueStats, error) {
	return f.stats, nil
}
func (f *fakeQueues) Messages(context.Context, string, bool) ([]gateway.QueueMessage, error) {
	return []gateway.QueueMessage{{ID: "1", BodyBase64: "/w=="}}, nil
}
func (f *fakeQueues) Send(context.Context, string, []byte) (string, error) { return "1", nil }
func (f *fakeQueues) Redrive(context.Context, string) (int64, error)       { return 1, nil }
func (f *fakeQueues) Purge(context.Context, string, bool) (int64, error)   { return 1, nil }

func TestQueues(t *testing.T) {
	uc, store, _ := newComputeUC()
	ctx := context.Background()
	spec := &QueueSpec{Name: "jobs", Trigger: &QueueTrigger{Function: "blog"}, Sources: []*QueueSource{{Bucket: "in", Suffix: ".png", Events: []string{"created"}}}}
	if _, err := uc.ApplyQueue(ctx, ApplyQueueInput{Spec: spec}); code(err) != "queues_disabled" {
		t.Fatalf("%v", err)
	}
	fq := &fakeQueues{stats: map[string]gateway.QueueStats{"jobs": {Dead: 1}}}
	uc.d.Queues, uc.d.Objects = fq, &fakeObjects{objects: map[string][]gateway.StoredObject{}}
	if _, err := uc.ApplyQueue(ctx, ApplyQueueInput{Spec: spec}); code(err) != "invalid" {
		t.Fatalf("ない関数: %v", err)
	}
	if _, err := uc.ApplyFunction(ctx, ApplyFunctionInput{Spec: blogSpec()}); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateBucket(ctx, CreateBucketInput{Name: "in"}); err != nil {
		t.Fatal(err)
	}
	made, err := uc.ApplyQueue(ctx, ApplyQueueInput{Spec: spec})
	if err != nil || made.Queue.Spec.VisibilitySeconds != 60 || made.Queue.Spec.MaxReceives != 5 || made.Queue.Spec.Trigger.Path != "/" || made.Queue.Spec.Trigger.Concurrency != 1 {
		t.Fatalf("%+v %v", made, err)
	}
	// 結果を入れるキューをつなぐ。YAML はフォームで編集でき、登録にも入る
	fn := blogSpec()
	fn.Queues = []string{"jobs"}
	got, err := uc.ApplyFunction(ctx, ApplyFunctionInput{Spec: fn, Revision: store.files["functions/blog"].Revision})
	if err != nil || !got.Function.Source.FormEditable || len(got.Function.Spec.Queues) != 1 || !strings.Contains(got.Function.Source.Yaml, "QUEUE_JOBS_") {
		t.Fatalf("%+v %v", got, err)
	}
	fns, _ := uc.ListFunctions(ctx, ListFunctionsInput{})
	list, err := uc.ListQueues(ctx, ListQueuesInput{})
	if err != nil || list.Queues[0].Dead != 1 || len(list.Queues[0].Functions) != 1 || len(fns.Functions[0].Triggers) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	// 使われているものは消せない
	if _, err := uc.DeleteFunction(ctx, DeleteFunctionInput{Name: "blog", Revision: store.files["functions/blog"].Revision}); code(err) != "function_in_use" {
		t.Fatalf("%v", err)
	}
	if _, err := uc.DeleteBucket(ctx, DeleteBucketInput{Name: "in", Revision: store.files["buckets/in"].Revision}); code(err) != "bucket_in_use" {
		t.Fatalf("%v", err)
	}
	if err := uc.DeleteQueue(ctx, DeleteQueueInput{Name: "jobs", Revision: store.files["queues/jobs"].Revision}); code(err) != "queue_in_use" {
		t.Fatalf("%v", err)
	}
	if _, err := uc.ApplyFunction(ctx, ApplyFunctionInput{Spec: blogSpec(), Revision: store.files["functions/blog"].Revision}); err != nil {
		t.Fatal(err)
	}
	if err := uc.DeleteQueue(ctx, DeleteQueueInput{Name: "jobs", Revision: store.files["queues/jobs"].Revision}); code(err) != "queue_not_empty" {
		t.Fatalf("%v", err)
	}
	fq.stats = nil
	if err := uc.DeleteQueue(ctx, DeleteQueueInput{Name: "jobs", Revision: store.files["queues/jobs"].Revision}); err != nil {
		t.Fatal(err)
	}
	if m, err := uc.ListQueueMessages(ctx, ListQueueMessagesInput{Name: "jobs"}); err != nil || !m.Messages[0].Binary {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := uc.CreateDatabase(ctx, CreateDatabaseInput{Name: "cloud-queue", Engine: "postgres"}); code(err) != "invalid" {
		t.Fatalf("キューのデータベースの名前が取れた: %v", err)
	}
}
