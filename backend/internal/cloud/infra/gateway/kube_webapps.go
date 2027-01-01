package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/webapp"
)

var _ webapp.Cluster = (*Kube)(nil)

const (
	webAppFinalizer  = "cloud.taramanji.com/webapp-cleanup"
	ctlFieldManager  = "cloud-ctl"
	maxContainerLogs = 1 << 20
)

// WithBuilds は Web アプリのビルドを動かす namespace を決める
func (k *Kube) WithBuilds(namespace string) *Kube {
	k.buildsNamespace = namespace
	return k
}

// WithServers は Web アプリの SSR のサーバーを動かす namespace を決める
func (k *Kube) WithServers(namespace string) *Kube {
	k.serversNamespace = namespace
	return k
}

func (k *Kube) crPath(resource, name string) string {
	p := "/apis/" + service.WebAppGroup + "/" + service.WebAppVersion + "/namespaces/" + url.PathEscape(k.appsNamespace) + "/" + resource
	if name != "" {
		p += "/" + url.PathEscape(name)
	}
	return p
}

func (k *Kube) jobPath(name string) string {
	p := "/apis/batch/v1/namespaces/" + url.PathEscape(k.buildsNamespace) + "/jobs"
	if name != "" {
		p += "/" + url.PathEscape(name)
	}
	return p
}

func isConflict(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.status == http.StatusConflict
}

func (k *Kube) delete(ctx context.Context, path string) error {
	if err := k.send(ctx, http.MethodDelete, path, nil); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

type crMeta struct {
	Name              string     `json:"name"`
	UID               string     `json:"uid"`
	CreationTimestamp time.Time  `json:"creationTimestamp"`
	DeletionTimestamp *time.Time `json:"deletionTimestamp"`
	Finalizers        []string   `json:"finalizers"`
}

func (k *Kube) WebApps(ctx context.Context) ([]service.WebAppObject, error) {
	var list struct {
		Items []struct {
			Metadata crMeta               `json:"metadata"`
			Spec     service.WebAppSpec   `json:"spec"`
			Status   service.WebAppStatus `json:"status"`
		} `json:"items"`
	}
	if err := k.get(ctx, k.crPath("webapps", ""), &list); err != nil {
		return nil, err
	}
	out := make([]service.WebAppObject, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, service.WebAppObject{Name: it.Metadata.Name, UID: it.Metadata.UID, Spec: it.Spec, Status: it.Status,
			Finalizer: slices.Contains(it.Metadata.Finalizers, webAppFinalizer), Deleting: it.Metadata.DeletionTimestamp != nil})
	}
	return out, nil
}

func (k *Kube) WebAppBuilds(ctx context.Context) ([]service.WebAppBuildObject, error) {
	var list struct {
		Items []struct {
			Metadata crMeta                    `json:"metadata"`
			Spec     service.WebAppBuildSpec   `json:"spec"`
			Status   service.WebAppBuildStatus `json:"status"`
		} `json:"items"`
	}
	if err := k.get(ctx, k.crPath("webappbuilds", ""), &list); err != nil {
		return nil, err
	}
	out := make([]service.WebAppBuildObject, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, service.WebAppBuildObject{Name: it.Metadata.Name, CreatedAt: it.Metadata.CreationTimestamp, Spec: it.Spec, Status: it.Status})
	}
	return out, nil
}

// SetWebAppFinalizer は自分の finalizer だけを足す・外す（読んだ版から変わっていたら、次の回にやり直す）
func (k *Kube) SetWebAppFinalizer(ctx context.Context, name string, on bool) error {
	var cur struct {
		Metadata struct {
			ResourceVersion string   `json:"resourceVersion"`
			Finalizers      []string `json:"finalizers"`
		} `json:"metadata"`
	}
	if err := k.get(ctx, k.crPath("webapps", name), &cur); err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	fs := slices.DeleteFunc(cur.Metadata.Finalizers, func(f string) bool { return f == webAppFinalizer })
	if on {
		fs = append(fs, webAppFinalizer)
	}
	if fs == nil {
		fs = []string{}
	}
	return k.patch(ctx, k.crPath("webapps", name)+"?fieldManager="+ctlFieldManager,
		map[string]any{"metadata": map[string]any{"resourceVersion": cur.Metadata.ResourceVersion, "finalizers": fs}}, nil)
}

// putStatus は status を丸ごと入れ替える（merge patch では、なくなった項目が残る）
func (k *Kube) putStatus(ctx context.Context, path string, status any) error {
	b, err := json.Marshal([]map[string]any{{"op": "add", "path": "/status", "value": status}})
	if err != nil {
		return err
	}
	return k.do(ctx, http.MethodPatch, path+"/status?fieldManager="+ctlFieldManager, "application/json-patch+json", b, nil)
}

func (k *Kube) PutWebAppStatus(ctx context.Context, name string, st service.WebAppStatus) error {
	return k.putStatus(ctx, k.crPath("webapps", name), st)
}

func (k *Kube) PutWebAppBuildStatus(ctx context.Context, name string, st service.WebAppBuildStatus) error {
	return k.putStatus(ctx, k.crPath("webappbuilds", name), st)
}

func ownerRef(a service.WebAppObject) []any {
	return []any{map[string]any{"apiVersion": service.WebAppAPIVersion, "kind": "WebApp", "name": a.Name, "uid": a.UID, "controller": true}}
}

func (k *Kube) CreateWebAppBuild(ctx context.Context, owner service.WebAppObject, name string, labels map[string]string, spec service.WebAppBuildSpec) error {
	err := k.send(ctx, http.MethodPost, k.crPath("webappbuilds", ""), map[string]any{"apiVersion": service.WebAppAPIVersion, "kind": "WebAppBuild",
		"metadata": map[string]any{"name": name, "labels": labels, "ownerReferences": ownerRef(owner)}, "spec": spec})
	if isConflict(err) {
		return nil
	}
	return err
}

func (k *Kube) DeleteWebAppBuild(ctx context.Context, name string) error {
	return k.delete(ctx, k.crPath("webappbuilds", name))
}

func (k *Kube) ApplyOwned(ctx context.Context, owner service.WebAppObject, obj map[string]any) error {
	kind, _ := obj["kind"].(string)
	if kind != "ConfigMap" && kind != "HTTPRoute" {
		return fmt.Errorf("%q は入れられません", kind)
	}
	meta, _ := obj["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	// 渡されたものは変えない（呼ぶ側が、前に入れたものと比べる）
	m := map[string]any{"namespace": k.appsNamespace, "ownerReferences": ownerRef(owner)}
	for key, v := range meta {
		m[key] = v
	}
	body := map[string]any{"metadata": m}
	for key, v := range obj {
		if key != "metadata" {
			body[key] = v
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return k.do(ctx, http.MethodPatch, deployKinds[kind].objectPath(k.appsNamespace, name)+"?fieldManager="+ctlFieldManager+"&force=true", "application/apply-patch+yaml", b, nil)
}

func (k *Kube) WebAppRoutes(ctx context.Context, app string) ([]string, error) {
	api := deployKinds["HTTPRoute"]
	objs, err := k.list(ctx, api.prefix()+"/namespaces/"+url.PathEscape(k.appsNamespace)+"/"+api.resource, service.LabelWebApp+"="+app)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, o.Name)
	}
	return out, nil
}

func (k *Kube) DeleteWebAppRoute(ctx context.Context, name string) error {
	return k.delete(ctx, deployKinds["HTTPRoute"].objectPath(k.appsNamespace, name))
}

func (k *Kube) BuildJobs(ctx context.Context) ([]webapp.JobState, error) {
	var list struct {
		Items []struct {
			Metadata crMeta `json:"metadata"`
			Status   struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
					Reason string `json:"reason"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := k.get(ctx, k.jobPath("")+"?labelSelector="+url.QueryEscape(service.LabelWebAppBuild), &list); err != nil {
		return nil, err
	}
	out := make([]webapp.JobState, 0, len(list.Items))
	for _, it := range list.Items {
		j := webapp.JobState{Name: it.Metadata.Name}
		for _, c := range it.Status.Conditions {
			if c.Status != "True" {
				continue
			}
			switch c.Type {
			case "Complete":
				j.Succeeded = true
			case "Failed":
				j.Failed, j.Reason = true, c.Reason
			}
		}
		out = append(out, j)
	}
	return out, nil
}

func (k *Kube) CreateBuildJob(ctx context.Context, job map[string]any) error {
	err := k.send(ctx, http.MethodPost, k.jobPath(""), job)
	if isConflict(err) {
		return nil
	}
	return err
}

func (k *Kube) DeleteBuildJob(ctx context.Context, name string) error {
	// Background: Job と一緒に Pod も消す
	return k.delete(ctx, k.jobPath(name)+"?propagationPolicy=Background")
}

type terminated struct {
	ExitCode int    `json:"exitCode"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
}

type containerStatus struct {
	Name         string `json:"name"`
	RestartCount int    `json:"restartCount"`
	State        struct {
		Waiting *struct {
			Reason string `json:"reason"`
		} `json:"waiting"`
		Terminated *terminated `json:"terminated"`
	} `json:"state"`
	LastState struct {
		Terminated *terminated `json:"terminated"`
	} `json:"lastState"`
}

type buildPod struct {
	Metadata crMeta `json:"metadata"`
	Status   struct {
		InitContainerStatuses []containerStatus `json:"initContainerStatuses"`
		ContainerStatuses     []containerStatus `json:"containerStatuses"`
	} `json:"status"`
}

func (p buildPod) containers() []containerStatus {
	return slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses)
}

// newestPod は namespace ns の、このビルドのいちばん新しい Pod（追い出されてやり直すと、いくつかできる）
func (k *Kube) newestPod(ctx context.Context, ns, build string) (*buildPod, error) {
	var list struct {
		Items []buildPod `json:"items"`
	}
	sel := url.QueryEscape(service.LabelWebAppBuild + "=" + build)
	if err := k.get(ctx, "/api/v1/namespaces/"+url.PathEscape(ns)+"/pods?labelSelector="+sel, &list); err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, nil
	}
	p := slices.MaxFunc(list.Items, func(a, b buildPod) int { return a.Metadata.CreationTimestamp.Compare(b.Metadata.CreationTimestamp) })
	return &p, nil
}

func (k *Kube) BuildFailure(ctx context.Context, build string) (string, string, error) {
	p, err := k.newestPod(ctx, k.buildsNamespace, build)
	if err != nil || p == nil {
		return "", "", err
	}
	for _, c := range p.containers() {
		if t := c.State.Terminated; t != nil && t.ExitCode != 0 {
			msg := t.Message
			if t.Reason == "OOMKilled" {
				msg = "メモリが足りません（1.5 GiB まで）。" + msg
			}
			return c.Name, msg, nil
		}
	}
	return "", "", nil
}

// BuildLogs は 3 つのコンテナのログを、動いた順につなげる（1 つにつき末尾の 1 MiB まで）
func (k *Kube) BuildLogs(ctx context.Context, build string) (string, error) {
	return k.podLogs(ctx, k.buildsNamespace, build)
}

// ServerLogs は SSR のサーバーの、いちばん新しい Pod のログ
func (k *Kube) ServerLogs(ctx context.Context, build string) (string, error) {
	if k.serversNamespace == "" {
		return "", nil
	}
	return k.podLogs(ctx, k.serversNamespace, build)
}

func (k *Kube) podLogs(ctx context.Context, ns, build string) (string, error) {
	p, err := k.newestPod(ctx, ns, build)
	if err != nil || p == nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range p.containers() {
		if c.State.Waiting != nil {
			if r := c.State.Waiting.Reason; r != "PodInitializing" {
				fmt.Fprintf(&b, "==> %s（待っています: %s）\n", c.Name, r)
			}
			continue
		}
		var raw []byte
		path := "/api/v1/namespaces/" + url.PathEscape(ns) + "/pods/" + url.PathEscape(p.Metadata.Name) + "/log?container=" + url.QueryEscape(c.Name) +
			fmt.Sprintf("&limitBytes=%d&tailLines=5000", maxContainerLogs)
		if err := k.do(ctx, http.MethodGet, path, "", nil, &raw); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "==> %s\n%s\n", c.Name, strings.TrimRight(strings.ToValidUTF8(string(raw), "?"), "\n"))
	}
	return b.String(), nil
}

func (k *Kube) PutBuildSecret(ctx context.Context, name string, labels, data map[string]string) error {
	return k.PutSecret(ctx, k.buildsNamespace, name, labels, data)
}

func (k *Kube) DeleteBuildSecret(ctx context.Context, name string) error {
	return k.DeleteSecret(ctx, k.buildsNamespace, name)
}

func (k *Kube) EnsureBuildCache(ctx context.Context, name string, labels map[string]string) error {
	path := k.nsPath(k.buildsNamespace, "persistentvolumeclaims")
	var cur map[string]any
	if err := k.get(ctx, path+"/"+url.PathEscape(name), &cur); err == nil || !isNotFound(err) {
		return err
	}
	err := k.send(ctx, http.MethodPost, path, map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": map[string]any{"name": name, "labels": labels},
		"spec":     map[string]any{"accessModes": []string{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]string{"storage": "2Gi"}}}})
	if isConflict(err) {
		return nil
	}
	return err
}

func (k *Kube) DeleteBuildCache(ctx context.Context, name string) error {
	return k.delete(ctx, k.nsPath(k.buildsNamespace, "persistentvolumeclaims")+"/"+url.PathEscape(name))
}

// WatchWebApps は WebApp・WebAppBuild・Job・SSR のサーバーが変わるたびに知らせる（中身は渡さない。受けた側が読み直す）。
// 切れたらつなぎ直す。切れているあいだの変更は、定期の見直しが拾う
func (k *Kube) WatchWebApps(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	paths := []string{k.crPath("webapps", ""), k.crPath("webappbuilds", ""), k.jobPath("")}
	if k.serversNamespace != "" {
		paths = append(paths, deployKinds["Deployment"].collection(k.serversNamespace))
	}
	for _, path := range paths {
		go func() {
			for ctx.Err() == nil {
				_ = k.watch(ctx, path, func() {
					select {
					case ch <- struct{}{}:
					default:
					}
				})
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}
		}()
	}
	return ch
}

func (k *Kube) watch(ctx context.Context, path string, notify func()) error {
	token, err := os.ReadFile(k.tokenPath)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.base+path+"?watch=true&timeoutSeconds=300", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	// ふつうのクライアントは 10 秒で切れるので、期限のないものを使う（API サーバーが 300 秒で切る）
	res, err := (&http.Client{Transport: k.http.Transport}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("watch %s: HTTP %d", path, res.StatusCode)
	}
	dec := json.NewDecoder(res.Body)
	for {
		var ev struct {
			Type string `json:"type"`
		}
		if err := dec.Decode(&ev); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		notify()
	}
}
