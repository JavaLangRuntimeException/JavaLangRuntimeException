package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/core"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/logs"
)

// crObjects は共有の namespace の CRD のオブジェクト（名前 → spec）。CRD がまだないクラスターでは空
func crObjects[S any](ctx context.Context, k *Kube, resource string) (map[string]S, error) {
	var list struct {
		Items []struct {
			Metadata crMeta `json:"metadata"`
			Spec     S      `json:"spec"`
		} `json:"items"`
	}
	out := map[string]S{}
	if err := k.get(ctx, k.crPath(resource, ""), &list); err != nil {
		if isNotFound(err) {
			return out, nil
		}
		return nil, err
	}
	for _, it := range list.Items {
		if it.Metadata.DeletionTimestamp == nil {
			out[it.Metadata.Name] = it.Spec
		}
	}
	return out, nil
}

// CoreDefinitions は cloud-core が使う定義（ロール・テーブル・ロールを付けた関数）
func (k *Kube) CoreDefinitions(ctx context.Context) (core.Definitions, error) {
	var d core.Definitions
	roles, err := crObjects[service.RoleSpec](ctx, k, "iamroles")
	if err != nil {
		return d, err
	}
	for n, s := range roles {
		d.Roles = append(d.Roles, service.RoleObject{Name: n, Spec: s})
	}
	tables, err := crObjects[service.TableSpec](ctx, k, "tables")
	if err != nil {
		return d, err
	}
	for n, s := range tables {
		d.Tables = append(d.Tables, service.TableObject{Name: n, Spec: s})
	}
	if d.Streams, err = crObjects[service.StreamSpec](ctx, k, "deliverystreams"); err != nil {
		return d, err
	}
	if d.Schedules, err = crObjects[service.ScheduleSpec](ctx, k, "schedules"); err != nil {
		return d, err
	}
	if d.UserPools, err = crObjects[service.UserPoolSpec](ctx, k, "userpools"); err != nil {
		return d, err
	}
	if d.Queues, err = k.Queues(ctx); err != nil {
		return d, err
	}
	if d.Databases, err = k.postgresNames(ctx); err != nil {
		return d, err
	}
	cms, err := k.ConfigMaps(ctx, service.LabelFunction)
	if err != nil {
		return d, err
	}
	for _, cm := range cms {
		name := cm.Labels[service.LabelFunction]
		if reg, ok := service.ParseRegistration(name, cm.Data); ok && cm.Name == service.FunctionRegistrationName(name) && reg.Role != "" {
			d.Functions = append(d.Functions, core.Function{Name: name, Namespace: service.FunctionNamespace(k.env, name), Role: reg.Role})
		}
	}
	return d, nil
}

// ReviewToken は ServiceAccount のトークンを確かめ、ユーザー名を返す（無効・宛先違いなら空）
func (k *Kube) ReviewToken(ctx context.Context, token, audience string) (string, error) {
	if token == "" || len(token) > 16<<10 {
		return "", nil
	}
	b, err := json.Marshal(map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview",
		"spec": map[string]any{"token": token, "audiences": []string{audience}}})
	if err != nil {
		return "", err
	}
	var out struct {
		Status struct {
			Authenticated bool `json:"authenticated"`
			User          struct {
				Username string `json:"username"`
			} `json:"user"`
			Audiences []string `json:"audiences"`
		} `json:"status"`
	}
	if err := k.do(ctx, http.MethodPost, "/apis/authentication.k8s.io/v1/tokenreviews", "application/json", b, &out); err != nil {
		return "", err
	}
	// audiences を返さない認証方式は宛先を確かめていないので、信じない
	if !out.Status.Authenticated || len(out.Status.Audiences) != 1 || out.Status.Audiences[0] != audience {
		return "", nil
	}
	return out.Status.User.Username, nil
}

// postgresNames は PostgreSQL のデータベースの名前
func (k *Kube) postgresNames(ctx context.Context) ([]string, error) {
	cms, err := k.ConfigMaps(ctx, service.LabelDatabase)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, cm := range cms {
		name := cm.Labels[service.LabelDatabase]
		if service.ValidName(name) && cm.Name == service.DatabaseObjectName(name) && cm.Labels[service.LabelEngine] == service.EnginePostgres {
			out = append(out, name)
		}
	}
	return out, nil
}

// SnapshotPolicies は自動スナップショットの決まりと、今ある PostgreSQL のデータベース。消えたデータベースの決まりは返さない
func (k *Kube) SnapshotPolicies(ctx context.Context) (map[string]service.SnapshotSpec, []string, error) {
	names, err := k.postgresNames(ctx)
	if err != nil {
		return nil, nil, err
	}
	all, err := crObjects[service.SnapshotSpec](ctx, k, "snapshotpolicies")
	if err != nil {
		return nil, nil, err
	}
	out := map[string]service.SnapshotSpec{}
	for _, n := range names {
		if p, ok := all[n]; ok && p.Normalize().Validate(n) == nil {
			out[n] = p.Normalize()
		}
	}
	return out, names, nil
}

// LogTargets は、ログを集めるコンテナ（関数の Pod と、Web アプリの SSR のサーバー）
func (k *Kube) LogTargets(ctx context.Context) ([]logs.Target, error) {
	nss, err := k.workloadNamespaces(ctx)
	if err != nil {
		return nil, err
	}
	out := []logs.Target{}
	for _, n := range nss {
		var list struct {
			Items []struct {
				Metadata struct {
					Name   string            `json:"name"`
					Labels map[string]string `json:"labels"`
				} `json:"metadata"`
				Status struct {
					Containers []struct {
						Name  string `json:"name"`
						State struct {
							Waiting *struct{} `json:"waiting"`
						} `json:"state"`
					} `json:"containerStatuses"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := k.get(ctx, k.nsPath(n.namespace, "pods"), &list); err != nil {
			// 権限（RoleBinding）がまだない、作っている途中の namespace は、次の回に読む
			var e *apiError
			if errors.As(err, &e) && (e.status == http.StatusForbidden || e.status == http.StatusNotFound) {
				continue
			}
			return nil, err
		}
		for _, p := range list.Items {
			group := "/functions/" + n.function
			if n.namespace == k.serversNamespace {
				group = "/web/" + cmp.Or(p.Metadata.Labels[service.LabelWebApp], "server")
			}
			for _, c := range p.Status.Containers {
				// まだ始まっていないコンテナには、読むログがない
				if c.State.Waiting == nil {
					out = append(out, logs.Target{Group: group, Namespace: n.namespace, Pod: p.Metadata.Name, Container: c.Name})
				}
			}
		}
	}
	return out, nil
}

func (k *Kube) PodLogs(ctx context.Context, t logs.Target, since time.Time) ([]byte, error) {
	q := url.Values{"container": {t.Container}, "timestamps": {"true"}, "limitBytes": {"4194304"}}
	if since.IsZero() {
		q.Set("tailLines", "2000")
	} else {
		q.Set("sinceTime", since.UTC().Format(time.RFC3339))
	}
	var raw []byte
	err := k.get(ctx, k.nsPath(t.Namespace, "pods")+"/"+url.PathEscape(t.Pod)+"/log?"+q.Encode(), &raw)
	if isNotFound(err) {
		// 読む前に消えた Pod
		return nil, nil
	}
	return raw, err
}
