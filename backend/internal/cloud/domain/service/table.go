package service

import (
	"errors"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// テーブル（AWS の DynamoDB にあたるもの）。定義は Table（CRD）で、<環境>/tables/<名前>.yaml が正。
// 中身は cloud-core（internal/cloud/dynamo）が共有の PostgreSQL に置く
const (
	KindTable  = "table"
	LabelTable = "cloud.taramanji.com/table"

	MaxTableIndexes = 5
	// CoreDatabase は cloud-core が使うデータベースの名前（利用者は使えない）
	CoreDatabase = "cloud-core"
)

// KeyTypes はキーに使える型（S: 文字列、N: 数、B: バイト列）
var KeyTypes = []string{"S", "N", "B"}

var (
	attributeRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	indexNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,100}$`)
)

type KeyAttribute struct {
	Name string `yaml:"name" json:"name"`
	Type string `yaml:"type" json:"type"`
}

// TableIndex はほかの属性で引くための索引（グローバルセカンダリインデックス）
type TableIndex struct {
	Name         string        `yaml:"name" json:"name"`
	PartitionKey KeyAttribute  `yaml:"partitionKey" json:"partitionKey"`
	SortKey      *KeyAttribute `yaml:"sortKey,omitempty" json:"sortKey,omitempty"`
}

type TableSpec struct {
	PartitionKey KeyAttribute  `yaml:"partitionKey" json:"partitionKey"`
	SortKey      *KeyAttribute `yaml:"sortKey,omitempty" json:"sortKey,omitempty"`
	// TTLAttribute は消す時刻（UNIX 秒の N）を入れる属性。空なら、自動では消さない
	TTLAttribute string       `yaml:"ttlAttribute,omitempty" json:"ttlAttribute,omitempty"`
	Indexes      []TableIndex `yaml:"indexes,omitempty" json:"indexes,omitempty"`
}

type TableObject struct {
	Name string
	Spec TableSpec
}

func (s TableSpec) Normalize() TableSpec {
	trim := func(k KeyAttribute) KeyAttribute {
		return KeyAttribute{Name: strings.TrimSpace(k.Name), Type: strings.TrimSpace(k.Type)}
	}
	sortKey := func(k *KeyAttribute) *KeyAttribute {
		if k == nil || strings.TrimSpace(k.Name) == "" {
			return nil
		}
		t := trim(*k)
		return &t
	}
	s.PartitionKey, s.SortKey, s.TTLAttribute = trim(s.PartitionKey), sortKey(s.SortKey), strings.TrimSpace(s.TTLAttribute)
	var indexes []TableIndex
	for _, i := range s.Indexes {
		indexes = append(indexes, TableIndex{Name: strings.TrimSpace(i.Name), PartitionKey: trim(i.PartitionKey), SortKey: sortKey(i.SortKey)})
	}
	s.Indexes = indexes
	return s
}

func (s TableSpec) Validate(name string) error {
	// AWS の SDK が 3 文字より短い名前を断る
	if !ValidName(name) || len(name) < 3 {
		return fieldErr("name", "名前は英小文字で始め、英小文字・数字・ハイフンで 3〜40 文字にしてください")
	}
	types := map[string]string{}
	check := func(field string, pk KeyAttribute, sk *KeyAttribute) error {
		keys := []KeyAttribute{pk}
		if sk != nil {
			if sk.Name == pk.Name {
				return fieldErr(field, "パーティションキーとソートキーは、別の属性にしてください")
			}
			keys = append(keys, *sk)
		}
		for _, k := range keys {
			if !attributeRe.MatchString(k.Name) {
				return fieldErr(field, "キーの名前 %q は、英数字と _ . - で 100 文字までにしてください", k.Name)
			}
			if k.Type != "S" && k.Type != "N" && k.Type != "B" {
				return fieldErr(field, "キー %q の型は S（文字列）・N（数）・B（バイト列）から選んでください", k.Name)
			}
			if t, ok := types[k.Name]; ok && t != k.Type {
				return fieldErr(field, "属性 %q の型が、ほかのキーと違います", k.Name)
			}
			types[k.Name] = k.Type
		}
		return nil
	}
	if err := check("partition_key", s.PartitionKey, s.SortKey); err != nil {
		return err
	}
	if s.TTLAttribute != "" && (!attributeRe.MatchString(s.TTLAttribute) || s.TTLAttribute == s.PartitionKey.Name) {
		return fieldErr("ttl_attribute", "自動で消す時刻の属性 %q を使えません", s.TTLAttribute)
	}
	if len(s.Indexes) > MaxTableIndexes {
		return fieldErr("indexes", "索引は %d 個までです", MaxTableIndexes)
	}
	seen := map[string]bool{}
	for _, i := range s.Indexes {
		if !indexNameRe.MatchString(i.Name) || seen[i.Name] {
			return fieldErr("indexes", "索引の名前 %q は、英数字と _ . - で 3〜100 文字にし、重ならないようにしてください", i.Name)
		}
		seen[i.Name] = true
		if err := check("indexes", i.PartitionKey, i.SortKey); err != nil {
			return err
		}
	}
	return nil
}

type k8sTable struct {
	typeMeta `yaml:",inline"`
	Metadata objectMeta `yaml:"metadata"`
	Spec     TableSpec  `yaml:"spec"`
}

func RenderTableYAML(name string, s TableSpec) (string, error) {
	var t k8sTable
	t.APIVersion, t.Kind = WebAppAPIVersion, "Table"
	t.Metadata = objectMeta{Name: name, Labels: map[string]string{LabelKind: KindTable, LabelTable: name}}
	t.Spec = s
	return encodeDocs(t)
}

// ParseTableYAML は Table 1 つの YAML を確かめて読む。知らない項目があれば断る
func ParseTableYAML(name, src string) (TableSpec, error) {
	var zero TableSpec
	if len(src) > MaxYAMLBytes {
		return zero, fieldErr("yaml", "YAML が大きすぎます（%d KB まで）", MaxYAMLBytes>>10)
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	var t k8sTable
	if err := dec.Decode(&t); err != nil {
		return zero, fieldErr("yaml", "Table として読めません: %v", err)
	}
	if err := dec.Decode(&k8sTable{}); !errors.Is(err, io.EOF) {
		return zero, fieldErr("yaml", "Table を 1 つだけ書いてください")
	}
	if t.APIVersion != WebAppAPIVersion || t.Kind != "Table" || t.Metadata.Name != name || t.Metadata.Namespace != "" {
		return zero, fieldErr("yaml", "%s の Table %q（namespace なし）にしてください", WebAppAPIVersion, name)
	}
	spec := t.Spec.Normalize()
	if err := spec.Validate(name); err != nil {
		return zero, fieldErr("yaml", "%v", err)
	}
	return spec, nil
}
