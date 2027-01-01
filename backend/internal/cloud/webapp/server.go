package webapp

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// SSR のサーバー: ビルドごとに Deployment と Service を 1 つずつ作る（名前はビルドと同じ）。
//   - Job が終わったら、まず 1 台起こして、待ち受けるまで待つ。起動しなければそのビルドは失敗で、前のビルドを配り続ける
//   - 起動したら HTTPRoute を向ける。そのあとの台数（0 と 1）は、関数と同じく cloud-gw が決める
//   - 配らなくなったビルドのサーバーは、cloud-gw が 0 台にしてから消す（つながっているリクエストを切らない）

// ServerState は SSR のサーバーの今（Name はビルドの名前）
type ServerState struct {
	Name     string
	WebApp   string
	Replicas int32
	Ready    bool
	// TimedOut は progressDeadlineSeconds のうちに起動しなかった
	TimedOut bool
}

const (
	// サーバーが待ち受けるまで待つ長さ
	serverDeadlineSeconds = 180
	// サーバーの一式を開く場所（/app は、開く段のイメージでは実行ファイルそのものなので使えない）
	serverDir = "/server"
	// ほかの関数がメモリを使っていて起こせないときに、待つ長さ
	serverCapacityWait    = 15 * time.Minute
	serverBundleToken     = "bundle-token"
	annotationEnvVersion  = "cloud.taramanji.com/env-version"
	envPrefixInServerData = "env."
)

// connections は名前 → 接続先の Secret の中身（コントローラーが共有の namespace に置いたもの）
type sharedValues struct {
	secrets   map[string]string
	databases map[string]map[string]string
	buckets   map[string]map[string]string
	queues    map[string]map[string]string
}

func (o *Operator) shared(ctx context.Context) (sharedValues, error) {
	v := sharedValues{secrets: map[string]string{}, databases: map[string]map[string]string{}, buckets: map[string]map[string]string{},
		queues: map[string]map[string]string{}}
	for _, k := range []struct {
		label  string
		object func(string) string
		put    func(name string, data map[string]string)
	}{
		{service.LabelSecret, service.SecretObjectName, func(n string, d map[string]string) { v.secrets[n] = d[service.SecretValueKey] }},
		{service.LabelDatabase, service.DatabaseObjectName, func(n string, d map[string]string) { v.databases[n] = d }},
		{service.LabelBucket, service.BucketSecretName, func(n string, d map[string]string) { v.buckets[n] = d }},
		{service.LabelQueue, service.QueueObjectName, func(n string, d map[string]string) { v.queues[n] = d }},
	} {
		list, err := o.c.Cluster.SharedSecrets(ctx, k.label)
		if err != nil {
			return v, err
		}
		for _, s := range list {
			if n := s.Labels[k.label]; s.Name == k.object(n) {
				k.put(n, s.Data)
			}
		}
	}
	return v, nil
}

// serverSecret はサーバーに入れる秘密の環境変数。足りないものがあればエラー
func serverSecret(s service.WebAppSpec, v sharedValues) (map[string]string, error) {
	out := map[string]string{}
	for _, r := range s.Secrets {
		value, ok := v.secrets[r.Secret]
		if !ok {
			return nil, fmt.Errorf("シークレット %s がまだ使えません", r.Secret)
		}
		out[r.Name] = value
	}
	add := func(prefix string, data map[string]string) {
		for k, value := range data {
			out[prefix+k] = value
		}
	}
	for _, n := range s.Databases {
		if v.databases[n] == nil {
			return nil, fmt.Errorf("データベース %s がまだ使えません", n)
		}
		add(service.DatabaseEnvPrefix(n), v.databases[n])
	}
	for _, n := range s.Buckets {
		if v.buckets[n] == nil {
			return nil, fmt.Errorf("バケット %s がまだ使えません", n)
		}
		add(service.BucketEnvPrefix(n), v.buckets[n])
	}
	for _, n := range s.Queues {
		if v.queues[n] == nil {
			return nil, fmt.Errorf("キュー %s がまだ使えません", n)
		}
		add(service.QueueEnvPrefix(n), v.queues[n])
	}
	return out, nil
}

// ensureServer はサーバーを入れる。変わっていなければ書かない（5 分ごとには入れ直す）。
// 環境変数・つなぐもの・大きさを変えると、動いている Pod は入れ替わる（ビルドし直しは要らない）
func (o *Operator) ensureServer(ctx context.Context, a service.WebAppObject, b service.WebAppBuildObject, v sharedValues) error {
	s := a.Spec.Normalize()
	if s.InstanceType == "" {
		// SSR をやめたあとで、SSR のころのビルドを配っている
		s.InstanceType = service.DefaultServerType
	}
	size, ok := service.InstanceTypeOf(s.InstanceType)
	if !ok {
		return fmt.Errorf("大きさ %s がありません", s.InstanceType)
	}
	values, err := serverSecret(s, v)
	if err != nil {
		return err
	}
	name := objectName(a.Name)
	data := map[string]string{serverBundleToken: o.c.BucketToken(service.WebAppBucket(a.Name))}
	// 値が変わったら Pod を入れ替えるための印。トークンを鍵にした HMAC なので、印から値は推し量れない
	mac := hmac.New(sha256.New, []byte(data[serverBundleToken]))
	for _, k := range slices.Sorted(maps.Keys(values)) {
		data[envPrefixInServerData+k] = values[k]
		fmt.Fprintf(mac, "%s\n%d\n%s\n", k, len(values[k]), values[k])
	}
	host := ""
	if i, ok := s.Branch(b.Spec.Branch); ok {
		host = service.WebAppHost(a.Name, s.Branches[i], o.c.Target)
	}
	dep, svc := o.serverObjects(a.Name, s, b, size, host, slices.Sorted(maps.Keys(values)), hex.EncodeToString(mac.Sum(nil))[:16])
	now := o.c.Clock()
	if last, ok := o.servers[b.Name]; ok && now.Sub(last.at) < 5*time.Minute && reflect.DeepEqual(last.obj, dep) {
		return nil
	}
	if err := cmp.Or(o.c.Cluster.PutServerSecret(ctx, name, labels(a.Name, ""), data), o.c.Cluster.ApplyServer(ctx, svc), o.c.Cluster.ApplyServer(ctx, dep)); err != nil {
		return err
	}
	o.servers[b.Name] = applied{at: now, obj: dep}
	return nil
}

func (o *Operator) serverObjects(app string, s service.WebAppSpec, b service.WebAppBuildObject, size service.InstanceType, host string, secretKeys []string, version string) (dep, svc map[string]any) {
	secret, l := objectName(app), labels(app, b.Name)
	restricted := map[string]any{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]any{"drop": []string{"ALL"}}}
	mem := strconv.FormatInt(size.MemoryBytes>>20, 10) + "Mi"
	resources := map[string]any{"requests": map[string]string{"cpu": strconv.FormatInt(size.CPUMillis, 10) + "m", "memory": mem},
		// メモリは予約した分まで。CPU は空いていれば 1 CPU まで使う（起動を待たせないため）
		"limits": map[string]string{"cpu": "1", "memory": mem}}

	vars := []env{}
	own := map[string]bool{}
	for _, e := range s.Env {
		own[e.Name] = true
		vars = append(vars, value(e.Name, e.Value))
	}
	for _, k := range secretKeys {
		if !own[k] {
			own[k] = true
			vars = append(vars, fromSecret(k, secret, envPrefixInServerData+k, false))
		}
	}
	// 利用者が決めていれば、そちらを使う。下の 2 つは SvelteKit（adapter-node）が、POST のオリジンを確かめるのに使う（ホスト名は 1 つとは限らない）
	for _, d := range [][2]string{{"NODE_ENV", "production"}, {"PROTOCOL_HEADER", "x-forwarded-proto"}, {"HOST_HEADER", "host"}, {"NEXT_TELEMETRY_DISABLED", "1"}} {
		if !own[d[0]] {
			vars = append(vars, value(d[0], d[1]))
		}
	}
	vars = append(vars, value("PORT", strconv.Itoa(service.WebAppServerPort)), value("HOST", "0.0.0.0"), value("HOSTNAME", "0.0.0.0"), value("HOME", "/tmp"),
		value("CLOUD_WEBAPP", app), value("CLOUD_BRANCH", b.Spec.Branch), value("CLOUD_COMMIT", b.Spec.Commit), value("CLOUD_URL", "https://"+host))

	node := b.Spec.NodeVersion
	if node == "" {
		node = s.NodeVersion
	}
	probe := map[string]any{"tcpSocket": map[string]any{"port": service.WebAppServerPort}}
	with := func(extra map[string]any) map[string]any {
		out := maps.Clone(probe)
		maps.Copy(out, extra)
		return out
	}
	files := map[string]any{"name": "app", "mountPath": serverDir}
	pod := map[string]any{
		"priorityClassName": service.PriorityClass, "automountServiceAccountToken": false, "enableServiceLinks": false, "terminationGracePeriodSeconds": 30,
		"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "runAsGroup": 1000, "fsGroup": 1000, "seccompProfile": map[string]string{"type": "RuntimeDefault"}},
		"volumes": []any{
			map[string]any{"name": "app", "emptyDir": map[string]string{"sizeLimit": "2Gi"}},
			map[string]any{"name": "tmp", "emptyDir": map[string]string{"sizeLimit": "512Mi"}},
		},
		"initContainers": []any{map[string]any{"name": "unpack", "image": o.c.RunnerImage, "env": []env{value("CLOUD_MODE", "webapp-unpack"), value("APP_DIR", serverDir),
			value("BUNDLE_URL", o.c.StorageURL+"/b/"+service.WebAppBucket(app)+"/"+service.WebAppServerKey(b.Name)), fromSecret("STORAGE_TOKEN", secret, serverBundleToken, false)},
			"resources": resources, "securityContext": restricted, "volumeMounts": []any{files}, "terminationMessagePolicy": "FallbackToLogsOnError"}},
		"containers": []any{map[string]any{"name": "server", "image": "node:" + node + "-bookworm-slim", "command": []string{"sh", serverDir + "/start.sh"}, "env": vars,
			"ports":     []any{map[string]any{"name": "http", "containerPort": service.WebAppServerPort, "protocol": "TCP"}},
			"resources": resources, "securityContext": restricted, "volumeMounts": []any{files, map[string]any{"name": "tmp", "mountPath": "/tmp"}},
			"startupProbe":             with(map[string]any{"periodSeconds": 1, "failureThreshold": serverDeadlineSeconds}),
			"readinessProbe":           with(map[string]any{"periodSeconds": 5}),
			"terminationMessagePolicy": "FallbackToLogsOnError"}},
	}
	selector := map[string]string{service.LabelWebAppBuild: b.Name}
	meta := map[string]any{"name": b.Name, "labels": l}
	dep = map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta, "spec": map[string]any{
		// replicas は書かない: cloud-gw が 0 と 1 を行き来させる
		"revisionHistoryLimit": 1, "progressDeadlineSeconds": serverDeadlineSeconds,
		"strategy": map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxSurge": 1, "maxUnavailable": 0}},
		"selector": map[string]any{"matchLabels": selector},
		"template": map[string]any{"metadata": map[string]any{"labels": l, "annotations": map[string]string{annotationEnvVersion: version}}, "spec": pod},
	}}
	svc = map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": meta, "spec": map[string]any{
		"selector": selector, "ports": []any{map[string]any{"name": "http", "port": 80, "protocol": "TCP", "targetPort": "http"}}}}
	return dep, svc
}

// startServer は、Job が終わった SSR のビルドのサーバーを起こし、待ち受けたら成功にする
func (o *Operator) startServer(ctx context.Context, a service.WebAppObject, b *service.WebAppBuildObject, servers []ServerState, v sharedValues) error {
	st, ok := find(servers, func(s ServerState) bool { return s.Name == b.Name })
	if !ok {
		size, _ := service.InstanceTypeOf(a.Spec.Normalize().InstanceType)
		if o.c.Fits != nil {
			fits, err := o.c.Fits(ctx, size.MemoryBytes)
			if err != nil {
				return err
			}
			if !fits {
				if b.Status.StartedAt != nil && o.c.Clock().Sub(*b.Status.StartedAt) > serverCapacityWait+jobDeadlineSeconds*time.Second {
					return o.failServer(ctx, b, "ほかの関数がメモリを使っていて、サーバーを起こせませんでした。大きさを下げるか、あとでもう一度ビルドしてください")
				}
				return nil
			}
		}
		if err := o.ensureServer(ctx, a, *b, v); err != nil {
			return o.failServer(ctx, b, "サーバーを起こせませんでした: "+err.Error())
		}
		return nil
	}
	if st.Ready {
		return o.finish(ctx, b, service.BuildSucceeded, "")
	}
	crashed, message, err := o.c.Cluster.ServerCrash(ctx, b.Name)
	if err != nil {
		return err
	}
	if crashed {
		return o.failServer(ctx, b, "サーバーがすぐに終わってしまいました: "+message)
	}
	if st.TimedOut {
		return o.failServer(ctx, b, fmt.Sprintf("サーバーが %d 秒のうちに待ち受けを始めませんでした。環境変数 PORT のポートで、0.0.0.0 で待ち受けてください", serverDeadlineSeconds))
	}
	return nil
}

func (o *Operator) failServer(ctx context.Context, b *service.WebAppBuildObject, message string) error {
	// ビルドのログに、サーバーのログを足して残す
	if text, err := o.c.Cluster.ServerLogs(ctx, b.Name); err == nil && text != "" {
		o.saveLogs(ctx, *b, text)
	}
	if err := o.deleteServer(ctx, b.Name); err != nil {
		return err
	}
	return o.finish(ctx, b, service.BuildFailed, message)
}

func (o *Operator) deleteServer(ctx context.Context, build string) error {
	delete(o.servers, build)
	return o.c.Cluster.DeleteServer(ctx, build)
}

// pruneServers は、もう配っていないビルドのサーバーを消す。0 台になるまでは待つ
func (o *Operator) pruneServers(ctx context.Context, app string, servers []ServerState, keep map[string]bool, now bool) error {
	problems := []error{}
	for _, s := range servers {
		if s.WebApp == app && !keep[s.Name] && (now || s.Replicas == 0) {
			problems = append(problems, o.deleteServer(ctx, s.Name))
		}
	}
	return errors.Join(problems...)
}
