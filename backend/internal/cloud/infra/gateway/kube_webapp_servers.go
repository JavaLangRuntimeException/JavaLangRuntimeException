package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/webapp"
)

// Web アプリの SSR のサーバー（サーバー用の namespace の Deployment・Service・Secret）

func (k *Kube) Servers(ctx context.Context) ([]webapp.ServerState, error) {
	if k.serversNamespace == "" {
		return nil, nil
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				Replicas *int32 `json:"replicas"`
			} `json:"spec"`
			Status struct {
				ReadyReplicas int32 `json:"readyReplicas"`
				Conditions    []struct {
					Type   string `json:"type"`
					Reason string `json:"reason"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := k.get(ctx, deployKinds["Deployment"].collection(k.serversNamespace)+"?labelSelector="+url.QueryEscape(service.LabelWebAppBuild), &list); err != nil {
		return nil, err
	}
	out := make([]webapp.ServerState, 0, len(list.Items))
	for _, it := range list.Items {
		s := webapp.ServerState{Name: it.Metadata.Name, WebApp: it.Metadata.Labels[service.LabelWebApp], Replicas: 1, Ready: it.Status.ReadyReplicas > 0}
		if it.Spec.Replicas != nil {
			s.Replicas = *it.Spec.Replicas
		}
		for _, c := range it.Status.Conditions {
			if c.Type == "Progressing" && c.Reason == "ProgressDeadlineExceeded" {
				s.TimedOut = true
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// ApplyServer は Deployment か Service を server-side apply で入れる。replicas は書かない（台数は cloud-gw が決める。作ったときは 1 台）
func (k *Kube) ApplyServer(ctx context.Context, obj map[string]any) error {
	kind, _ := obj["kind"].(string)
	meta, _ := obj["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	if (kind != "Deployment" && kind != "Service") || name == "" || k.serversNamespace == "" {
		return fmt.Errorf("%q は入れられません", kind)
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	return k.do(ctx, http.MethodPatch, deployKinds[kind].objectPath(k.serversNamespace, name)+"?fieldManager="+ctlFieldManager+"&force=true", "application/apply-patch+yaml", b, nil)
}

func (k *Kube) DeleteServer(ctx context.Context, build string) error {
	if err := k.delete(ctx, deployKinds["Deployment"].objectPath(k.serversNamespace, build)+"?propagationPolicy=Background"); err != nil {
		return err
	}
	return k.delete(ctx, deployKinds["Service"].objectPath(k.serversNamespace, build))
}

// ServerCrash は、起動してもすぐ落ちるのを 2 回くり返したサーバーの、最後の言葉
func (k *Kube) ServerCrash(ctx context.Context, build string) (crashed bool, message string, err error) {
	p, err := k.newestPod(ctx, k.serversNamespace, build)
	if err != nil || p == nil {
		return false, "", err
	}
	for _, c := range p.containers() {
		t := c.LastState.Terminated
		if t == nil {
			t = c.State.Terminated
		}
		if t == nil || c.RestartCount < 2 {
			continue
		}
		if t.Reason == "OOMKilled" {
			return true, "メモリが足りません。大きさを上げてください。" + t.Message, nil
		}
		return true, t.Message, nil
	}
	return false, "", nil
}

func (k *Kube) PutServerSecret(ctx context.Context, name string, labels, data map[string]string) error {
	return k.PutSecret(ctx, k.serversNamespace, name, labels, data)
}

func (k *Kube) DeleteServerSecret(ctx context.Context, name string) error {
	if k.serversNamespace == "" {
		return nil
	}
	return k.DeleteSecret(ctx, k.serversNamespace, name)
}
