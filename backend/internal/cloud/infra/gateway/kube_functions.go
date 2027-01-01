package gateway

import (
	"context"
	"net/url"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

var _ gateway.FunctionScaler = (*Kube)(nil)

type functionDeployment struct {
	Metadata struct {
		Name        string            `json:"name"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Replicas *int32 `json:"replicas"`
		Template struct {
			Spec struct {
				Containers []struct {
					Resources struct {
						Limits quantities `json:"limits"`
					} `json:"resources"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		ReadyReplicas int32 `json:"readyReplicas"`
	} `json:"status"`
}

func (d functionDeployment) state() gateway.FunctionState {
	s := gateway.FunctionState{Name: d.Metadata.Name, Replicas: 1, Ready: d.Status.ReadyReplicas}
	if d.Spec.Replicas != nil {
		s.Replicas = *d.Spec.Replicas
	}
	if t, err := time.Parse(time.RFC3339, d.Metadata.Annotations[service.AnnotationLastRequest]); err == nil {
		s.LastRequest = t
	}
	for _, c := range d.Spec.Template.Spec.Containers {
		if m, err := parseQuantity(c.Resources.Limits["memory"], 1); err == nil {
			s.MemoryBytes += m
		}
	}
	return s
}

// functionPath は関数の Deployment（関数ごとの namespace の中の、関数と同じ名前のもの）
// Web アプリの SSR のサーバー（webapp:<ビルド>）なら、サーバー用の namespace の中の、ビルドと同じ名前のもの
func (k *Kube) functionPath(name string) string {
	if build, ok := service.SplitServer(name); ok {
		return deployKinds["Deployment"].objectPath(k.serversNamespace, build)
	}
	return "/apis/apps/v1/namespaces/" + url.PathEscape(k.functionNamespace(name)) + "/deployments/" + url.PathEscape(name)
}

func (k *Kube) Function(ctx context.Context, name string) (gateway.FunctionState, error) {
	var d functionDeployment
	if err := k.get(ctx, k.functionPath(name), &d); err != nil {
		if isNotFound(err) {
			return gateway.FunctionState{}, gateway.ErrFunctionNotFound
		}
		return gateway.FunctionState{}, err
	}
	s := d.state()
	s.Name = name
	return s, nil
}

func (k *Kube) Running(ctx context.Context) ([]gateway.FunctionState, error) {
	fns, err := k.functionNamespaces(ctx)
	if err != nil {
		return nil, err
	}
	out := []gateway.FunctionState{}
	for _, f := range fns {
		var d functionDeployment
		if err := k.get(ctx, k.functionPath(f.function), &d); err != nil {
			if isNotFound(err) {
				// namespace はあるが、Argo CD がまだ Deployment を入れていない
				continue
			}
			return nil, err
		}
		if s := d.state(); s.Replicas > 0 {
			out = append(out, s)
		}
	}
	// SSR のサーバーも、同じメモリの枠で数え、同じように 0 台に戻す
	if k.serversNamespace != "" {
		var list struct {
			Items []functionDeployment `json:"items"`
		}
		if err := k.get(ctx, deployKinds["Deployment"].collection(k.serversNamespace), &list); err != nil {
			return nil, err
		}
		for _, d := range list.Items {
			if s := d.state(); s.Replicas > 0 {
				s.Name = service.ServerPrefix + s.Name
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// Scale は scale サブリソースだけを書き換える（Deployment の中身には触れない）
func (k *Kube) Scale(ctx context.Context, name string, replicas int32) error {
	err := k.patch(ctx, k.functionPath(name)+"/scale", map[string]any{"spec": map[string]any{"replicas": replicas}}, nil)
	if isNotFound(err) {
		return gateway.ErrFunctionNotFound
	}
	return err
}

func (k *Kube) Touch(ctx context.Context, name string, at time.Time) error {
	err := k.patch(ctx, k.functionPath(name), map[string]any{"metadata": map[string]any{
		"annotations": map[string]string{service.AnnotationLastRequest: at.UTC().Format(time.RFC3339)}}}, nil)
	if isNotFound(err) {
		return gateway.ErrFunctionNotFound
	}
	return err
}
