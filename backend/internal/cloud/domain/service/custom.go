package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// あとから足したサービス（配信ストリーム・スケジュール・ユーザープール・スナップショット）の定義。
// どれも CRD 1 つ・YAML 1 つで、形の確かめ方は同じ。種類ごとに違うのは中身（spec）の決まりだけ

// CustomSpec は CRD の spec。Normalize は型ごとに持つ（CustomKind が呼ぶ）
type CustomSpec interface{ Validate(name string) error }

// CustomKind は定義の種類 1 つ
type CustomKind struct {
	// Kind は CRD の kind、Resource はその複数形、Label は画面とデプロイヤーが種類を見分けるラベルの値
	Kind, Resource, Label string
	// decode は yaml.Node を、知らない項目を断って読み、整えて返す
	decode     func(dec *yaml.Decoder) (k8sCustomHead, CustomSpec, error)
	decodeJSON func(src []byte) (CustomSpec, error)
}

// DecodeCustomJSON は画面のフォームの JSON を読む。知らない項目があれば断る
func DecodeCustomJSON(k CustomKind, src []byte) (CustomSpec, error) { return k.decodeJSON(src) }

type k8sCustomHead struct {
	typeMeta
	Metadata objectMeta
}

type k8sCustom[S any] struct {
	typeMeta `yaml:",inline"`
	Metadata objectMeta `yaml:"metadata"`
	Spec     S          `yaml:"spec"`
}

type normalizer[S any] interface {
	CustomSpec
	Normalize() S
}

func customKind[S normalizer[S]](kind, resource, label string) CustomKind {
	return CustomKind{Kind: kind, Resource: resource, Label: label, decode: func(dec *yaml.Decoder) (k8sCustomHead, CustomSpec, error) {
		var c k8sCustom[S]
		err := dec.Decode(&c)
		return k8sCustomHead{c.typeMeta, c.Metadata}, c.Spec.Normalize(), err
	}, decodeJSON: func(src []byte) (CustomSpec, error) {
		var s S
		dec := json.NewDecoder(bytes.NewReader(src))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return s, fieldErr("spec", "定義を読めません: %v", err)
		}
		return s.Normalize(), nil
	}}
}

// CustomKinds はリポジトリのディレクトリ → 種類
var CustomKinds = map[string]CustomKind{
	"streams":   customKind[StreamSpec]("DeliveryStream", "deliverystreams", "stream"),
	"schedules": customKind[ScheduleSpec]("Schedule", "schedules", "schedule"),
	"userpools": customKind[UserPoolSpec]("UserPool", "userpools", "user-pool"),
	"snapshots": customKind[SnapshotSpec]("SnapshotPolicy", "snapshotpolicies", "snapshot-policy"),
}

// RenderCustomYAML は定義を Kubernetes の YAML（CRD 1 つ）にする
func RenderCustomYAML(k CustomKind, name string, spec CustomSpec) (string, error) {
	var c k8sCustom[CustomSpec]
	c.APIVersion, c.Kind = WebAppAPIVersion, k.Kind
	c.Metadata = objectMeta{Name: name, Labels: map[string]string{LabelKind: k.Label}}
	c.Spec = spec
	return encodeDocs(c)
}

// ParseCustomYAML は CRD 1 つの YAML を確かめて読む。知らない項目があれば断る
func ParseCustomYAML(k CustomKind, name, src string) (CustomSpec, error) {
	if len(src) > MaxYAMLBytes {
		return nil, fieldErr("yaml", "YAML が大きすぎます（%d KB まで）", MaxYAMLBytes>>10)
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	head, spec, err := k.decode(dec)
	if err != nil {
		return nil, fieldErr("yaml", "%s として読めません: %v", k.Kind, err)
	}
	if err := dec.Decode(&yaml.Node{}); !errors.Is(err, io.EOF) {
		return nil, fieldErr("yaml", "%s を 1 つだけ書いてください", k.Kind)
	}
	if head.APIVersion != WebAppAPIVersion || head.Kind != k.Kind || head.Metadata.Name != name || head.Metadata.Namespace != "" {
		return nil, fieldErr("yaml", "%s の %s %q（namespace なし）にしてください", WebAppAPIVersion, k.Kind, name)
	}
	if err := spec.Validate(name); err != nil {
		return nil, fieldErr("yaml", "%v", err)
	}
	return spec, nil
}

func validName(name string) error {
	if !ValidName(name) {
		return fieldErr("name", "名前は英小文字で始め、英小文字・数字・ハイフンで 40 文字までにしてください")
	}
	return nil
}
