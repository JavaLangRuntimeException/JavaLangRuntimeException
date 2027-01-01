package service

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func shopApp() WebAppSpec {
	return WebAppSpec{Repository: "https://github.com/me/shop.git", TokenSecret: "gh", AppRoot: "./web/", SPA: true,
		Env: []WebAppEnv{{Name: "VITE_API", Value: "/api"}}, Secrets: []WebAppSecret{{Name: "CMS_KEY", Secret: "cms"}},
		APIs:     []WebAppAPI{{Path: "/api/", API: "shop"}},
		Branches: []WebAppBranch{{Name: "main", Public: true, AutoBuild: true}, {Name: "feat/New_UI", AutoBuild: true}}}.Normalize()
}

func TestWebAppRoundTrip(t *testing.T) {
	s := shopApp()
	if s.Repository != "me/shop" || s.AppRoot != "web" || s.NodeVersion != DefaultNodeVersion || s.APIs[0].Path != "/api" {
		t.Fatalf("normalize: %+v", s)
	}
	y, err := RenderWebAppYAML("shop", s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseWebAppYAML("shop", y)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("%v\n%+v\n%+v", err, got, s)
	}
	for name, bad := range map[string]string{
		"知らない項目":    strings.Replace(y, "spa: true", "spaa: true", 1),
		"別の名前":      strings.Replace(y, "name: shop", "name: other", 1),
		"2 つ目がある":   y + "---\n" + y,
		"別の種類":      strings.Replace(y, "kind: WebApp", "kind: Secret", 1),
		"namespace": strings.Replace(y, "metadata:\n", "metadata:\n  namespace: default\n", 1),
	} {
		if bad == y {
			t.Fatalf("%s: 置き換わっていない\n%s", name, y)
		}
		if _, err := ParseWebAppYAML("shop", bad); err == nil {
			t.Errorf("%s: 通ってしまう", name)
		}
	}
}

func TestWebAppValidate(t *testing.T) {
	if err := shopApp().Validate("shop"); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*WebAppSpec){
		"リポジトリ":     func(s *WebAppSpec) { s.Repository = "evil.com/a/b" },
		"上の階層":      func(s *WebAppSpec) { s.AppRoot = "../x" },
		"途中の ..":    func(s *WebAppSpec) { s.OutputDir = "a/../../x" },
		"絶対パス":      func(s *WebAppSpec) { s.OutputDir = "/etc" },
		"node の版":   func(s *WebAppSpec) { s.NodeVersion = "24; rm" },
		"予約の環境変数":   func(s *WebAppSpec) { s.Env = []WebAppEnv{{Name: "CLOUD_APP_DIR", Value: "/"}} },
		"環境変数の重複":   func(s *WebAppSpec) { s.Secrets[0].Name = "VITE_API" },
		"API に /":   func(s *WebAppSpec) { s.APIs[0].Path = "/" },
		"ブランチなし":    func(s *WebAppSpec) { s.Branches = nil },
		"同じホスト名":    func(s *WebAppSpec) { s.Branches[0].Name = "feat-new-ui" },
		"ブランチの ..":  func(s *WebAppSpec) { s.Branches[0].Name = "a..b" },
		"別のブランチの固定": func(s *WebAppSpec) { s.Branches[0].Pin = "shop-feat-new-ui-00000000" },
	} {
		s := shopApp()
		edit(&s)
		if s.Validate("shop") == nil {
			t.Errorf("%s: 通ってしまう", name)
		}
	}
	for _, n := range []string{"a--b", strings.Repeat("a", 29), "Shop", ""} {
		if shopApp().Validate(n) == nil {
			t.Errorf("名前 %q が通ってしまう", n)
		}
	}
}

// どんな名前でも、ホスト名のラベルは 63 文字まで。公開しないブランチは Access が守る印を使う
func TestWebAppHosts(t *testing.T) {
	target := APITarget{HostSuffix: "-cloud.taramanji.com"}
	s := shopApp()
	if got := s.Hosts("shop", target); strings.Join(got, " ") != "main--shop-cdn-cloud.taramanji.com main--shop-web-cloud.taramanji.com feat-new-ui--shop-cdn-cloud.taramanji.com" {
		t.Fatalf("%v", got)
	}
	long := WebAppHost(strings.Repeat("a", maxWebAppName), WebAppBranch{Name: strings.Repeat("b", 90)}, target)
	if label, _, _ := strings.Cut(long, "."); len(label) > 63 {
		t.Fatalf("%d 文字: %s", len(label), long)
	}
	if n := WebAppBuildName(strings.Repeat("a", maxWebAppName), strings.Repeat("b", 90), "c", "", false); len(n) > 63 || !ValidBuildName(n) {
		t.Fatalf("build: %s", n)
	}
	if b := WebAppBucket(strings.Repeat("a", maxWebAppName)); !ValidName(b) {
		t.Fatalf("bucket: %s", b)
	}
}

func TestWebAppRoute(t *testing.T) {
	target := APITarget{HostSuffix: "-cloud.taramanji.com", InvokerNamespace: "taramanji-cloud"}
	s := shopApp()
	render := func(i int) string {
		r, err := WebAppRoute("shop", s, s.Branches[i], "shop-main-1", false, target)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(r)
		return string(b)
	}
	public, private := render(0), render(1)
	if !strings.Contains(public, `"webapp-shop/sites/shop-main-1"`) || !strings.Contains(public, `"public:shop"`) {
		t.Fatalf("public: %s", public)
	}
	// 公開しないブランチは Access の後ろなので、CDN と同じくログイン済みとして API に渡す
	if strings.Contains(private, "public:") || !strings.Contains(private, "feat-new-ui--shop-cdn-cloud.taramanji.com") {
		t.Fatalf("private: %s", private)
	}
}
