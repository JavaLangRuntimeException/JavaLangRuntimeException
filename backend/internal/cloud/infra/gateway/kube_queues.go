package gateway

import (
	"context"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// QueueObjects は共有の namespace の Queue（CRD がまだないクラスターでは空）
func (k *Kube) QueueObjects(ctx context.Context) ([]service.QueueObject, error) {
	var list struct {
		Items []struct {
			Metadata crMeta            `json:"metadata"`
			Spec     service.QueueSpec `json:"spec"`
		} `json:"items"`
	}
	if err := k.get(ctx, k.crPath("queues", ""), &list); err != nil {
		if isNotFound(err) {
			return []service.QueueObject{}, nil
		}
		return nil, err
	}
	out := make([]service.QueueObject, 0, len(list.Items))
	for _, it := range list.Items {
		if it.Metadata.DeletionTimestamp == nil {
			out = append(out, service.QueueObject{Name: it.Metadata.Name, Spec: it.Spec})
		}
	}
	return out, nil
}

// Queues はキューの名前
func (k *Kube) Queues(ctx context.Context) ([]string, error) {
	list, err := k.QueueObjects(ctx)
	out := make([]string, 0, len(list))
	for _, q := range list {
		out = append(out, q.Name)
	}
	return out, err
}
