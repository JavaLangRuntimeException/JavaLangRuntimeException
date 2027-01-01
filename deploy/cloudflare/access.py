#!/usr/bin/env python3
"""
dev / stg、本番の管理画面（/admin）、Argo Rollouts の画面、taramanji cloud のコンソールを Cloudflare Access で守る。何度実行しても同じ結果になる。
Cloudflare の入口で Google ログインを求め、ADMIN_EMAIL のアカウント（shuta.tanahashi@taramanji.com）だけを通す（GKE なら IAP にあたる）。
--otp を付けると、Google の代わりにワンタイム PIN（そのメールアドレスに届くコード）にする。Google 側が使えないときの逃げ道。
--with-otp を付けると、Google とワンタイム PIN のどちらでも入れる（ログイン画面で選ぶ）。Google の設定を確かめる間に使う。

  python3 deploy/cloudflare/access.py ~/Downloads/cf-access-token.txt [--otp | --with-otp]

必要なもの:
  - API トークン（ファイルで渡す。中身は表示しない）。権限: Account › Access: Apps and Policies › Edit、
    Account › Access: Organizations, Identity Providers, and Groups › Edit
  - Zero Trust の初期設定（チーム名の決定）が済んでいること
  - Google ログイン（既定）のとき: Google の OAuth クライアント（taramanji-calendar-sync）の「承認済みのリダイレクト URI」に
    https://<チーム名>.cloudflareaccess.com/cdn-cgi/access/callback を足してあること
ADMIN_EMAIL（と Google の OAuth クライアントの ID・シークレット）は deploy/k8s/secrets/prod/identity.env から読む。
taramanji cloud のコンソールのアプリ（taramanji-cloud）の Audience タグとチームのドメインは deploy/cloud/secrets/access.env に書く
（コンソールの API が JWT の aud・iss を確かめるのに使う。deploy/cloud/scripts/seal.sh が読む）。
"""
import json
import os
import sys
import urllib.error
import urllib.request

ACCOUNT = os.environ.get("CF_ACCOUNT_ID", "f952fdc8cd122331a587b1ff4fdac99d")
API = f"https://api.cloudflare.com/client/v4/accounts/{ACCOUNT}/access"
HERE = os.path.dirname(os.path.abspath(__file__))
SECRETS = os.path.join(HERE, "..", "k8s", "secrets", "prod", "identity.env")
CLOUD_ACCESS_ENV = os.path.join(HERE, "..", "cloud", "secrets", "access.env")
CLOUD_APP = "taramanji-cloud"

ALLOWED = "shuta.tanahashi@taramanji.com"

APPS = {
    "taramanji-dev01": ["dev01.taramanji.com", "dev01-gws.taramanji.com", "dev01-blogs.taramanji.com"],
    "taramanji-dev02": ["dev02.taramanji.com", "dev02-gws.taramanji.com", "dev02-blogs.taramanji.com"],
    "taramanji-dev03": ["dev03.taramanji.com", "dev03-gws.taramanji.com", "dev03-blogs.taramanji.com"],
    "taramanji-stg": ["stg.taramanji.com", "stg-gws.taramanji.com", "stg-blogs.taramanji.com"],
    # 本番の管理画面。画面のログインの前に Cloudflare で止める（/admin 配下と、gws・blogs の管理画面）
    # /api/auth/signin/access は管理画面のログイン（Access のトークンをアプリのセッションに替える口）。Access を通してトークンを付けさせる
    "taramanji-admin": ["taramanji.com/admin", "taramanji.com/admin/*", "www.taramanji.com/admin", "www.taramanji.com/admin/*",
                        "gws.taramanji.com/admin", "gws.taramanji.com/admin/*",
                        "blogs.taramanji.com/admin", "blogs.taramanji.com/admin/*",
                        "taramanji.com/api/auth/signin/access", "www.taramanji.com/api/auth/signin/access",
                        "gws.taramanji.com/api/auth/signin/access", "blogs.taramanji.com/api/auth/signin/access"],
    # Argo Rollouts の画面（本番のカナリアの Promote / Abort）。画面自体にログインがないので必ずここで守る
    "taramanji-rollouts": ["rollouts.taramanji.com"],
    # taramanji cloud のコンソール（全環境）。taramanji.com とは別のアプリにして Audience タグを分ける
    # （コンソールの API は自分のアプリの JWT しか受け付けない）。公開する関数・CDN の URL は、下の taramanji-cloud-apps で守る
    CLOUD_APP: ["cloud.taramanji.com", "cloud-stg.taramanji.com", "cloud-dev.taramanji.com"],
    # taramanji cloud の CDN（<名前>-cdn-cloud）と API Gateway（<名前>-apigw-cloud）。自分だけが使うので守る。
    # 関数には Access の JWT（Cf-Access-Jwt-Assertion）が付いて届く。ブラウザ以外から呼ぶときは `cloudflared access curl`。
    # 公開バケット（<バケット>-storage-cloud）と、公開を選んだ CDN（-edge-cloud）・API（-api-cloud）・Web アプリ（-web-cloud）は守らない（ログインなし）。
    # *-cloud.taramanji.com でまとめて守ると storage も入ってしまうので、印（-cdn-cloud・-apigw-cloud）で絞る
    "taramanji-cloud-apps": ["*-cdn-cloud.taramanji.com", "*-cdn-cloud-stg.taramanji.com", "*-cdn-cloud-dev.taramanji.com",
                             "*-apigw-cloud.taramanji.com", "*-apigw-cloud-stg.taramanji.com", "*-apigw-cloud-dev.taramanji.com"],
}


def load_env(path):
    d = {}
    for line in open(path):
        if "=" in line and not line.startswith("#"):
            k, v = line.rstrip("\n").split("=", 1)
            d[k] = v
    return d


def call(token, method, path, body=None):
    req = urllib.request.Request(API + path, method=method, data=None if body is None else json.dumps(body).encode(),
                                 headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=30) as res:
            return json.load(res)["result"]
    except urllib.error.HTTPError as e:
        sys.exit(f"Cloudflare API {method} {path}: HTTP {e.code} {e.read().decode()[:600]}")


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    token = open(os.path.expanduser(sys.argv[1])).read().strip()
    use_google = "--otp" not in sys.argv[2:]
    env = load_env(SECRETS)
    emails = [e.strip() for e in env["ADMIN_EMAIL"].split(",") if e.strip()]
    if emails != [ALLOWED]:
        sys.exit(f"ADMIN_EMAIL が {ALLOWED} だけになっていない（{len(emails)} 件）。identity.env を確かめる")

    org = call(token, "GET", "/organizations")
    team = org.get("auth_domain", "")
    print("Zero Trust のチーム:", team)

    # ログイン方法（IdP）
    idps = call(token, "GET", "/identity_providers")
    if use_google:
        print("Google の OAuth クライアントのリダイレクト URI に必要:", f"https://{team}/cdn-cgi/access/callback")
        idp_body = {"name": "Google", "type": "google",
                    "config": {"client_id": env["GOOGLE_CLIENT_ID"], "client_secret": env["GOOGLE_CLIENT_SECRET"]}}
    else:
        idp_body = {"name": "One-time PIN", "type": "onetimepin", "config": {}}
    idp = next((i for i in idps if i["type"] == idp_body["type"]), None)
    idp = call(token, "PUT", f"/identity_providers/{idp['id']}", idp_body) if idp else call(token, "POST", "/identity_providers", idp_body)
    allowed = [idp["id"]]
    if use_google and "--with-otp" in sys.argv[2:]:
        otp = next((i for i in idps if i["type"] == "onetimepin"), None) or call(
            token, "POST", "/identity_providers", {"name": "One-time PIN", "type": "onetimepin", "config": {}})
        allowed.append(otp["id"])
        print("ワンタイム PIN も使える（ログイン画面で選ぶ）")
    print("IdP:", idp_body["name"], idp["id"])

    # 本人だけを通すポリシー（使い回せるポリシー）
    policies = call(token, "GET", "/policies")
    pol = next((p for p in policies if p["name"] == "taramanji-admins"), None)
    pol_body = {"name": "taramanji-admins", "decision": "allow",
                "include": [{"email": {"email": e}} for e in emails], "session_duration": "24h"}
    pol = call(token, "PUT", f"/policies/{pol['id']}", pol_body) if pol else call(token, "POST", "/policies", pol_body)
    print("ポリシー: taramanji-admins（", len(emails), "件のメールアドレス）")

    # アプリ（環境ごとに 1 つ。本体と gws の 2 つのホスト名を入れる）
    apps = call(token, "GET", "/apps")
    for name, hosts in APPS.items():
        body = {
            "name": name, "type": "self_hosted",
            "domain": hosts[0],
            "destinations": [{"type": "public", "uri": h} for h in hosts],
            "allowed_idps": allowed,
            # 方法が 1 つならログイン画面を飛ばしてそのまま Google へ
            "auto_redirect_to_identity": len(allowed) == 1,
            "session_duration": "24h",
            "app_launcher_visible": False,
            "policies": [{"id": pol["id"], "precedence": 1}],
        }
        cur = next((a for a in apps if a.get("name") == name), None)
        if cur:
            app = call(token, "PUT", f"/apps/{cur['id']}", body)
            print("更新:", name, hosts)
        else:
            app = call(token, "POST", "/apps", body)
            print("作成:", name, hosts)
        if name == CLOUD_APP:
            os.makedirs(os.path.dirname(CLOUD_ACCESS_ENV), exist_ok=True)
            with open(CLOUD_ACCESS_ENV, "w") as f:
                f.write(f"CF_ACCESS_AUD={app['aud']}\nCF_ACCESS_TEAM_DOMAIN=https://{team}\n")
            os.chmod(CLOUD_ACCESS_ENV, 0o600)
            print("  Audience タグを書いた:", os.path.relpath(CLOUD_ACCESS_ENV))


if __name__ == "__main__":
    main()
