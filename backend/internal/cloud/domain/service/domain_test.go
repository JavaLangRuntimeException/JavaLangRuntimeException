package service

import (
	"strings"
	"testing"
)

var domainTarget = APITarget{HostSuffix: "-cloud.taramanji.com", InvokerNamespace: "taramanji-cloud", AliasZone: "taramanji.com"}

func TestDomainYAML(t *testing.T) {
	for want, s := range map[string]DomainSpec{
		"host:shop-cdn-cloud.taramanji.com":              {Name: "a", TargetType: TargetCDN, Target: "shop"},
		"public:host:shop-apigw-cloud.taramanji.com":     {Name: "b", TargetType: TargetAPI, Target: "shop", Public: true},
		"host:feat-new-ui--shop-cdn-cloud.taramanji.com": {Name: "c", TargetType: TargetWebApp, Target: "shop", Branch: "feat/New_UI"},
		"public:host:images-storage-cloud.taramanji.com": {Name: "d", TargetType: TargetBucket, Target: "images", Public: true},
	} {
		y, err := RenderDomainYAML(s, domainTarget)
		if err != nil || !strings.Contains(y, "value: "+want+"\n") || !strings.Contains(y, "- "+s.Name+".taramanji.com\n") {
			t.Fatalf("%v\n%s", err, y)
		}
		if got, err := ParseDomainYAML(s.Name, y, domainTarget); err != nil || got != s {
			t.Fatalf("%+v %v", got, err)
		}
		// 渡し先・公開だけを書き換えた YAML は通さない
		if _, err := ParseDomainYAML(s.Name, strings.Replace(y, "-cloud.taramanji.com", "-cloud.example.com", 1), domainTarget); err == nil {
			t.Fatal("よそのホスト名に向けられた")
		}
		if _, err := ParseDomainYAML("other", y, domainTarget); err == nil {
			t.Fatal("名前の違うファイルで通った")
		}
	}
	for _, name := range []string{"www", "gws", "cloud", "x-cdn-cloud", "a.b", "", "blogs"} {
		if err := (DomainSpec{Name: name, TargetType: TargetCDN, Target: "shop"}).Validate(domainTarget); err == nil {
			t.Errorf("%q が使えた", name)
		}
	}
	if err := (DomainSpec{Name: "x", TargetType: TargetWebApp, Target: "shop"}).Validate(domainTarget); err == nil {
		t.Error("ブランチなしで通った")
	}
}

// 公開しても、ログインの要るホスト名は残る。公開していない YAML の形は前と変わらない
func TestPublicHosts(t *testing.T) {
	api := APISpec{Name: "shop", Routes: []APIRoute{{Path: "/", Function: "f"}}}.Normalize()
	cdn := DistributionSpec{Name: "shop", OriginType: OriginAPI, Origin: "shop"}
	for _, public := range []bool{false, true} {
		api.Public, cdn.Public = public, public
		y, err := RenderAPIYAML(api, domainTarget)
		if err != nil || strings.Contains(y, "shop-api-cloud.") != public || !strings.Contains(y, "shop-apigw-cloud.") {
			t.Fatalf("%v\n%s", err, y)
		}
		if p, err := ParseAPIYAML("shop", y, domainTarget); err != nil || p.Spec.Public != public || !p.FormEditable {
			t.Fatalf("%+v %v", p, err)
		}
		y, err = RenderDistributionYAML(cdn, domainTarget)
		if err != nil || strings.Contains(y, "shop-edge-cloud.") != public || strings.Contains(y, "public:shop") != public {
			t.Fatalf("%v\n%s", err, y)
		}
		if p, err := ParseDistributionYAML("shop", y, domainTarget); err != nil || p.Spec.Public != public || p.Spec.Origin != "shop" {
			t.Fatalf("%+v %v", p, err)
		}
	}
}
