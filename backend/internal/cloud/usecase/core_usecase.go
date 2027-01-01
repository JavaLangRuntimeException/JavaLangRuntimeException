package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/gateway"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/dynamo"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/errs"
)

func (u *ConsoleUsecaseImpl) core() (gateway.ResourceStore, gateway.CoreAdmin, error) {
	store, err := u.store()
	if err != nil {
		return nil, nil, err
	}
	if u.d.Core == nil {
		return nil, nil, errs.New(errs.ErrorTypeBadRequest, "この環境ではロールとテーブルを使えません").WithCode("core_disabled")
	}
	return store, u.d.Core, nil
}

// ---- ロール ----

func roleSpecOf(s *RoleSpec) service.RoleSpec {
	out := service.RoleSpec{}
	if s == nil {
		return out
	}
	out.Description = s.Description
	for _, st := range s.Statements {
		if st != nil {
			out.Statements = append(out.Statements, service.RoleStatement{Effect: st.Effect, Actions: st.Actions, Resources: st.Resources})
		}
	}
	return out.Normalize()
}

func (u *ConsoleUsecaseImpl) roleOf(f gateway.ResourceFile, fns []string) *Role {
	r := &Role{Spec: &RoleSpec{Name: f.Name, Statements: []*RoleStatement{}}, Arn: service.RoleARN(f.Name), Functions: append([]string{}, fns...),
		Source: &Source{Yaml: f.YAML, Revision: f.Revision, URL: u.d.Apps.URL(gateway.KindRoles, f.Name)}}
	s, err := service.ParseRoleYAML(f.Name, f.YAML)
	if err != nil {
		r.Source.Problem = err.Error()
		return r
	}
	r.Source.FormEditable = true
	r.Spec.Description = s.Description
	for _, st := range s.Statements {
		r.Spec.Statements = append(r.Spec.Statements, &RoleStatement{Effect: st.Effect, Actions: st.Actions, Resources: st.Resources})
	}
	return r
}

func roleOfFunction(f service.FunctionSpec) []string {
	if f.Role == "" {
		return nil
	}
	return []string{f.Role}
}

func (u *ConsoleUsecaseImpl) ListRoles(ctx context.Context, _ ListRolesInput) (*ListRolesOutput, error) {
	store, _, err := u.core()
	if err != nil {
		return nil, err
	}
	files, err := store.List(ctx, gateway.KindRoles)
	if err != nil {
		return nil, storeErr(err)
	}
	fns, err := u.functionSpecs(ctx)
	if err != nil {
		return nil, storeErr(err)
	}
	used := connectedBy(fns, roleOfFunction)
	out := &ListRolesOutput{Roles: []*Role{}}
	for _, f := range files {
		out.Roles = append(out.Roles, u.roleOf(f, used[f.Name]))
	}
	sort.Slice(out.Roles, func(i, j int) bool { return out.Roles[i].Spec.Name < out.Roles[j].Spec.Name })
	return out, nil
}

func (u *ConsoleUsecaseImpl) PreviewRole(_ context.Context, in PreviewRoleInput) (*PreviewRoleOutput, error) {
	if in.Spec == nil {
		in.Spec = &RoleSpec{}
	}
	s := roleSpecOf(in.Spec)
	if err := s.Validate(in.Spec.Name); err != nil {
		return nil, invalid(err)
	}
	y, err := service.RenderRoleYAML(in.Spec.Name, s)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	return &PreviewRoleOutput{Yaml: y}, nil
}

func (u *ConsoleUsecaseImpl) ApplyRole(ctx context.Context, in ApplyRoleInput) (*ApplyRoleOutput, error) {
	store, _, err := u.core()
	if err != nil {
		return nil, err
	}
	if in.Spec == nil {
		in.Spec = &RoleSpec{}
	}
	name, y := in.Spec.Name, in.Yaml
	if y != "" && service.ValidName(name) {
		if _, err := service.ParseRoleYAML(name, y); err != nil {
			return nil, invalid(err)
		}
	} else {
		p, err := u.PreviewRole(ctx, PreviewRoleInput{Spec: in.Spec})
		if err != nil {
			return nil, err
		}
		y = p.Yaml
	}
	rev, err := store.Put(ctx, gateway.KindRoles, name, y, in.Revision, u.commitMessage(ctx, verbOf(in.Revision), "role", name))
	if err != nil {
		return nil, storeErr(err)
	}
	return &ApplyRoleOutput{Role: u.roleOf(gateway.ResourceFile{Name: name, YAML: y, Revision: rev}, nil)}, nil
}

func (u *ConsoleUsecaseImpl) DeleteRole(ctx context.Context, in DeleteRoleInput) error {
	store, _, err := u.core()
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
	if used := connectedBy(fns, roleOfFunction)[in.Name]; len(used) > 0 {
		return errs.New(errs.ErrorTypeBadRequest, fmt.Sprintf("関数 %v がこのロールを使っています。先に外してください", used)).WithCode("role_in_use")
	}
	if err := store.Delete(ctx, gateway.KindRoles, in.Name, in.Revision, u.commitMessage(ctx, "delete", "role", in.Name)); err != nil {
		return storeErr(err)
	}
	return nil
}

// ---- テーブル ----

func tableKeyOf(k *TableKey) service.KeyAttribute {
	if k == nil {
		return service.KeyAttribute{}
	}
	return service.KeyAttribute{Name: k.Name, Type: k.Type}
}

func sortKeyOf(k *TableKey) *service.KeyAttribute {
	if k == nil {
		return nil
	}
	out := tableKeyOf(k)
	return &out
}

func tableKeyOut(k *service.KeyAttribute) *TableKey {
	if k == nil {
		return nil
	}
	return &TableKey{Name: k.Name, Type: k.Type}
}

func tableSpecOf(s *TableSpec) service.TableSpec {
	if s == nil {
		return service.TableSpec{}
	}
	out := service.TableSpec{PartitionKey: tableKeyOf(s.PartitionKey), SortKey: sortKeyOf(s.SortKey), TTLAttribute: s.TtlAttribute}
	for _, i := range s.Indexes {
		if i != nil {
			out.Indexes = append(out.Indexes, service.TableIndex{Name: i.Name, PartitionKey: tableKeyOf(i.PartitionKey), SortKey: sortKeyOf(i.SortKey)})
		}
	}
	return out.Normalize()
}

func (u *ConsoleUsecaseImpl) tableOf(f gateway.ResourceFile, stats map[string]gateway.TableStats) *Table {
	t := &Table{Spec: &TableSpec{Name: f.Name, PartitionKey: &TableKey{}, Indexes: []*TableIndex{}}, StatsReady: stats != nil,
		Items: stats[f.Name].Items, Bytes: stats[f.Name].Bytes,
		Source: &Source{Yaml: f.YAML, Revision: f.Revision, URL: u.d.Apps.URL(gateway.KindTables, f.Name)}}
	s, err := service.ParseTableYAML(f.Name, f.YAML)
	if err != nil {
		t.Source.Problem = err.Error()
		return t
	}
	t.Source.FormEditable = true
	t.Spec.PartitionKey, t.Spec.SortKey, t.Spec.TtlAttribute = tableKeyOut(&s.PartitionKey), tableKeyOut(s.SortKey), s.TTLAttribute
	for _, i := range s.Indexes {
		t.Spec.Indexes = append(t.Spec.Indexes, &TableIndex{Name: i.Name, PartitionKey: tableKeyOut(&i.PartitionKey), SortKey: tableKeyOut(i.SortKey)})
	}
	return t
}

func coreErr(err error) error {
	var e *gateway.TableRequestError
	if errors.As(err, &e) {
		return errs.New(errs.ErrorTypeBadRequest, e.Message).WithCode("table_request")
	}
	return errs.New(errs.ErrorTypeUpstream, "テーブルとやり取りできませんでした（作った直後なら、反映を少し待ってください）").WithCode("core_failed").WithCause(err)
}

func (u *ConsoleUsecaseImpl) ListTables(ctx context.Context, _ ListTablesInput) (*ListTablesOutput, error) {
	store, core, err := u.core()
	if err != nil {
		return nil, err
	}
	files, err := store.List(ctx, gateway.KindTables)
	if err != nil {
		return nil, storeErr(err)
	}
	// 数を読めなくても、定義の一覧は出す
	stats, err := core.Tables(ctx)
	if err != nil {
		stats = nil
	}
	out := &ListTablesOutput{Tables: []*Table{}, MaxBytes: dynamo.MaxTableBytes}
	for _, f := range files {
		out.Tables = append(out.Tables, u.tableOf(f, stats))
	}
	sort.Slice(out.Tables, func(i, j int) bool { return out.Tables[i].Spec.Name < out.Tables[j].Spec.Name })
	return out, nil
}

func (u *ConsoleUsecaseImpl) PreviewTable(_ context.Context, in PreviewTableInput) (*PreviewTableOutput, error) {
	if in.Spec == nil {
		in.Spec = &TableSpec{}
	}
	s := tableSpecOf(in.Spec)
	if err := s.Validate(in.Spec.Name); err != nil {
		return nil, invalid(err)
	}
	y, err := service.RenderTableYAML(in.Spec.Name, s)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	return &PreviewTableOutput{Yaml: y}, nil
}

// itemsIn はテーブルに残っている項目の数。数えられないときはエラー（項目があるかもしれないまま進めない）
func itemsIn(ctx context.Context, core gateway.CoreAdmin, table string) (int64, error) {
	stats, err := core.Tables(ctx)
	if err != nil {
		return 0, coreErr(err)
	}
	return stats[table].Items, nil
}

func (u *ConsoleUsecaseImpl) ApplyTable(ctx context.Context, in ApplyTableInput) (*ApplyTableOutput, error) {
	store, core, err := u.core()
	if err != nil {
		return nil, err
	}
	if in.Spec == nil {
		in.Spec = &TableSpec{}
	}
	name, y := in.Spec.Name, in.Yaml
	if y == "" || !service.ValidName(name) {
		p, err := u.PreviewTable(ctx, PreviewTableInput{Spec: in.Spec})
		if err != nil {
			return nil, err
		}
		y = p.Yaml
	}
	next, err := service.ParseTableYAML(name, y)
	if err != nil {
		return nil, invalid(err)
	}
	// 項目は前のキーで並べてあるので、項目があるままキーは変えられない
	if in.Revision != "" {
		cur, err := store.Get(ctx, gateway.KindTables, name)
		if err != nil {
			return nil, storeErr(err)
		}
		old, err := service.ParseTableYAML(name, cur.YAML)
		if err == nil && (old.PartitionKey != next.PartitionKey || !reflect.DeepEqual(old.SortKey, next.SortKey)) {
			n, err := itemsIn(ctx, core, name)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				return nil, errs.NewValidationError("partition_key", "項目があるテーブルのキーは変えられません。新しいテーブルを作って移してください").WithCode("invalid")
			}
		}
	}
	rev, err := store.Put(ctx, gateway.KindTables, name, y, in.Revision, u.commitMessage(ctx, verbOf(in.Revision), "table", name))
	if err != nil {
		return nil, storeErr(err)
	}
	return &ApplyTableOutput{Table: u.tableOf(gateway.ResourceFile{Name: name, YAML: y, Revision: rev}, nil)}, nil
}

// DeleteTable は空のテーブルを消す。項目が残っていれば、先に消してもらう（うっかり全部なくさない。同じ名前で作り直しても、前のものは出てこない）
func (u *ConsoleUsecaseImpl) DeleteTable(ctx context.Context, in DeleteTableInput) error {
	store, core, err := u.core()
	if err != nil {
		return err
	}
	if !service.ValidName(in.Name) {
		return storeErr(gateway.ErrResourceNotFound)
	}
	n, err := itemsIn(ctx, core, in.Name)
	if err != nil {
		return err
	}
	if n > 0 {
		return errs.New(errs.ErrorTypeBadRequest, fmt.Sprintf("テーブルに項目が %d 個残っています。先に全部消してください", n)).WithCode("table_not_empty")
	}
	if err := store.Delete(ctx, gateway.KindTables, in.Name, in.Revision, u.commitMessage(ctx, "delete", "table", in.Name)); err != nil {
		return storeErr(err)
	}
	return nil
}

var tableOperations = []string{"Query", "Scan", "GetItem", "PutItem", "UpdateItem", "DeleteItem"}

func (u *ConsoleUsecaseImpl) RunTable(ctx context.Context, in RunTableInput) (*RunTableOutput, error) {
	_, core, err := u.core()
	if err != nil {
		return nil, err
	}
	if !service.ValidName(in.Name) {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	if !slices.Contains(tableOperations, in.Operation) {
		return nil, errs.NewValidationError("operation", "この操作はできません").WithCode("invalid")
	}
	body := map[string]json.RawMessage{}
	if in.Body != "" && json.Unmarshal([]byte(in.Body), &body) != nil {
		return nil, errs.NewValidationError("body", "JSON として読めません").WithCode("invalid")
	}
	// 本文にほかのテーブルが書いてあっても、開いているテーブルにだけする（JSON の名前は大文字小文字を区別せずに読まれる）
	for k := range body {
		if strings.EqualFold(k, "TableName") {
			delete(body, k)
		}
	}
	if body == nil {
		body = map[string]json.RawMessage{}
	}
	body["TableName"], _ = json.Marshal(in.Name)
	b, err := json.Marshal(body)
	if err != nil {
		return nil, errs.NewInternalError(err)
	}
	out, err := core.Run(ctx, in.Operation, b)
	if err != nil {
		return nil, coreErr(err)
	}
	return &RunTableOutput{Body: string(out)}, nil
}

func (u *ConsoleUsecaseImpl) PurgeTable(ctx context.Context, in PurgeTableInput) (*PurgeTableOutput, error) {
	_, core, err := u.core()
	if err != nil {
		return nil, err
	}
	if !service.ValidName(in.Name) {
		return nil, storeErr(gateway.ErrResourceNotFound)
	}
	n, err := core.Purge(ctx, in.Name)
	if err != nil {
		return nil, coreErr(err)
	}
	return &PurgeTableOutput{Count: n}, nil
}
