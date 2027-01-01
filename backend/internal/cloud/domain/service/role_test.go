package service

import (
	"reflect"
	"strings"
	"testing"
)

func TestRoleAllows(t *testing.T) {
	r := RoleSpec{Statements: []RoleStatement{
		{Effect: EffectAllow, Actions: []string{"dynamodb:*Item", "dynamodb:Query"}, Resources: []string{"table/orders"}},
		{Effect: EffectAllow, Actions: []string{"s3:*"}, Resources: []string{"bucket/site/*"}},
		{Effect: EffectDeny, Actions: []string{"s3:DeleteObject"}, Resources: []string{"*"}},
	}}
	for _, c := range []struct {
		action, resource string
		want             bool
	}{
		{"dynamodb:GetItem", "table/orders", true}, {"dynamodb:Query", "table/orders", true},
		{"dynamodb:Scan", "table/orders", false}, {"dynamodb:GetItem", "table/orders2", false}, {"dynamodb:GetItem", "table/order", false},
		{"s3:GetObject", "bucket/site/a/b.png", true}, {"s3:GetObject", "bucket/site2/a", false},
		{"s3:DeleteObject", "bucket/site/a", false}, {"sqs:SendMessage", "queue/jobs", false},
	} {
		if got := r.Allows(c.action, c.resource); got != c.want {
			t.Errorf("%s %s = %v", c.action, c.resource, got)
		}
	}
	if (RoleSpec{}).Allows("s3:GetObject", "bucket/a/b") {
		t.Error("何も書いていないロールが許可した")
	}
	// Deny は、書いた順によらず勝つ
	d := RoleSpec{Statements: []RoleStatement{{Effect: EffectDeny, Actions: []string{"s3:*"}, Resources: []string{"*"}}, {Effect: EffectAllow, Actions: []string{"s3:*"}, Resources: []string{"*"}}}}
	if d.Allows("s3:GetObject", "bucket/a/b") {
		t.Error("Deny が負けた")
	}
}

func TestRoleYAML(t *testing.T) {
	s := RoleSpec{Description: "注文", Statements: []RoleStatement{{Actions: []string{"dynamodb:GetItem", " dynamodb:GetItem "}, Resources: []string{"table/orders"}}}}.Normalize()
	y, err := RenderRoleYAML("orders-reader", s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRoleYAML("orders-reader", y)
	if err != nil || !reflect.DeepEqual(got, s) || len(got.Statements[0].Actions) != 1 || got.Statements[0].Effect != EffectAllow {
		t.Fatalf("%+v %v", got, err)
	}
	for _, c := range [][2]string{{"effect: Allow", "effect: allow"}, {"dynamodb:GetItem", "ec2:RunInstances"}, {"dynamodb:GetItem", "*"}, {"table/orders", "bucket/orders"}, {"table/orders", "orders"}, {"description:", "extra:"}, {"name: orders-reader", "name: other"}} {
		if _, err := ParseRoleYAML("orders-reader", strings.Replace(y, c[0], c[1], 1)); err == nil {
			t.Errorf("%s → %s が通った", c[0], c[1])
		}
	}
	if n, ok := RoleNameOf(RoleARN("a-b")); !ok || n != "a-b" {
		t.Error(n, ok)
	}
}

// ロールを付けた関数の YAML は、そのままフォームに戻せる。登録とずれていれば断る
func TestFunctionRoleYAML(t *testing.T) {
	spec := FunctionSpec{Name: "work", Image: "ghcr.io/o/work:1", Port: 8080, InstanceType: "t1.small", Role: "orders"}.Normalize()
	ns := FunctionNamespace("prod", "work")
	y, err := RenderFunctionYAML(spec, ns)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseFunctionYAML("work", y, ns)
	if err != nil || !p.FormEditable || p.Spec.Role != "orders" || len(p.Spec.Env) != 0 {
		t.Fatalf("%+v %v\n%s", p, err, y)
	}
	if reg, ok := ParseRegistration("work", spec.RegistrationData()); !ok || reg.Role != "orders" {
		t.Error(reg, ok)
	}
	for name, bad := range map[string]string{
		"Deployment だけ別のロール": strings.Replace(y, RoleARN("orders"), RoleARN("admin"), 1),
		"ARN でない":            strings.Replace(y, RoleARN("orders"), "admin", 1),
		"ほかの Secret":         strings.Replace(y, "name: iam-role\n", "name: cloud-registry\n", 1),
	} {
		if bad == y {
			t.Fatal(name, "を作れていない")
		}
		if _, err := ParseFunctionYAML("work", bad, ns); err == nil {
			t.Errorf("%s が通った", name)
		}
	}
	// ロールのない関数の YAML は、前と変わらない
	spec.Role = ""
	if y, _ := RenderFunctionYAML(spec, ns); strings.Contains(y, "volume") || strings.Contains(y, "AWS_") || strings.Contains(y, "role") {
		t.Error(y)
	}
	spec.Role, spec.Env = "orders", []EnvVar{{Name: "AWS_ACCESS_KEY_ID", Value: "x"}}
	if spec.Validate() == nil {
		t.Error("アクセスキーとロールを両方書けた")
	}
}
