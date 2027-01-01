# taramanji cloud

自分だけが使う小さなクラウド（マネジメントコンソール・ストレージ・コンテナ / 関数 / インスタンス）。
taramanji.com・gws.taramanji.com と同じクラスター（kind）で動くが、セキュリティの境界は分けてある。

| 環境 | コンソール | 名前空間 | メトリクス |
|---|---|---|---|
| prod | https://cloud.taramanji.com | `taramanji-cloud` | あり（Datadog） |
| stg | https://cloud-stg.taramanji.com | `taramanji-cloud-stg` | なし |
| dev | https://cloud-dev.taramanji.com | `taramanji-cloud-dev` | なし |

公開する URL は 1 階層のサブドメイン（Universal SSL がそのまま使える）。サービスごとに印を付けて分け、入口ごとにログインの有無を決める:

| 入口 | ホスト名 | ログイン |
|---|---|---|
| CDN | `<名前>-cdn-cloud.taramanji.com` | あり（Cloudflare Access。自分だけ） |
| CDN（公開） | `<名前>-edge-cloud.taramanji.com` | なし（公開を選んだ CDN だけ。上のホスト名もそのまま使える） |
| API Gateway | `<名前>-apigw-cloud.taramanji.com` | あり（Cloudflare Access。自分だけ。API キーも足せる） |
| API Gateway（公開） | `<名前>-api-cloud.taramanji.com` | なし（公開を選んだ API だけ。認証を API キーにすれば、キーが要る） |
| Web アプリ | `<ブランチ>--<名前>-cdn-cloud.taramanji.com` | あり（CDN と同じ印なので、Access の設定は増えない） |
| Web アプリ（公開） | `<ブランチ>--<名前>-web-cloud.taramanji.com` | なし（公開を選んだブランチだけ。上のホスト名もそのまま使える） |
| ユーザープール | `auth-cloud.taramanji.com/<プール>` | なし（ログインの画面そのもの。届くのはログインと JWKS だけ） |
| サブドメイン | `<ラベル>.taramanji.com` | 選べる（下の「サブドメイン」） |
| 公開バケット | `<バケット>-storage-cloud.taramanji.com` | なし（公開をオンにしたバケットだけ。既定はオフ） |

印が違えばホスト名はぶつからない（末尾が -cdn・-edge・-apigw・-api・-storage・-web のどれかに決まる）。Access は `*-cdn-cloud` と `*-apigw-cloud` を守り、ほかの印は守らないので、ワイルドカード同士の優先順位に頼らない。公開の印のホスト名は、公開を選んだときだけルートと DNS ができる。

**アプリ（関数・API・CDN・バケット・データベース・キュー・Web アプリ・サブドメイン）は本番だけ**。stg・dev には基盤（コンソール・cloud-api・cloud-gw・コントローラー・ストレージ・PostgreSQL・Redis）だけを置き、基盤そのものを試すのに使う（アプリ用のリポジトリを渡さないので、コンソールからアプリは作れず、デプロイヤーも動かない。`components/nonprod`）。

Argo CD の使い方は taramanji の stg・dev と同じ: stg（`taramanji-cloud-stg`）は main を出していつも動かし、dev（`taramanji-cloud-dev`）は PR を出すと 1 台にして、その PR を閉じると 0 台に戻す（`dev-park`）。stg・dev は Rollout（カナリアなし、1 台ずつ入れ替え）で、Rollouts の画面に本番と同じように出る。

## taramanji.com から切り離しているところ

- **入口**: 専用のトンネル（`taramanji-cloud`、名前空間 `taramanji-cloud-cloudflared`）→ 専用の Gateway（`taramanji-cloud-gateway/cloud`、Envoy の Pod も別）。
  cloudflared の送信先は NetworkPolicy で cloud の Envoy とクラスターの外だけに絞り、taramanji の Gateway の Envoy からは
  cloud の Pod に届かない（`from-cloud-gateway`）。逆に taramanji のサービス（`from-gateway`）も taramanji の Envoy からしか受けない
- **ログイン**: Cloudflare Access の専用アプリ（`taramanji-cloud`）。API（cloud-api）は `Cf-Access-Jwt-Assertion` の署名・
  `iss`・`aud`（このアプリの Audience タグ）・メールアドレスを毎回確かめる（`backend/pkg/util/cfaccess`）。
  taramanji.com のセッション（`AUTH_SECRET`）や Redis は使わない
- **Secret**: taramanji の Secret は使わず、`deploy/cloud/secrets/`（git に入らない）から SealedSecret を作る
- **Argo CD**: 専用の AppProject（`taramanji-cloud`）。同期できる名前空間は taramanji-cloud の 8 つだけ、クラスター全体のリソースは Namespace だけ
- **権限**: cloud-api の ServiceAccount は読むだけ（リソースはリポジトリにコミットするだけで、入れるのはデプロイヤー）（自分の名前空間の Deployment・StatefulSet、アプリ用名前空間の枠と Pod、ノードの容量と使用量）

## アプリの容量（taramanji.com・gws に影響させない）

関数は本番のアプリ用名前空間（`taramanji-cloud-apps`）に登録し、`workloads/` で次の 3 つを縛る。

| | 縛り方 |
|---|---|
| 量 | ResourceQuota `apps`。メモリは LimitRange で requests = limits にそろえ、予約した分がそのまま実際に使える上限になる |
| 順番 | PriorityClass `cloud-workload`（-100・他を押しのけない）。メモリが足りなくなったら taramanji より先に追い出される。付けていない Pod は作れない（ResourceQuota `require-cloud-priority`） |
| 通信 | taramanji・data（Redis）・Kubernetes API・LAN には届かない。受けるのは cloud の Gateway からだけ。NodePort・LoadBalancer は作れない。Pod Security は baseline（hostPath・特権コンテナ不可） |

枠の大きさ（Mac mini の OrbStack VM は 11.7 GiB。taramanji.com・gws・基盤がおよそ 5.5 GiB を使う）:

| 環境 | メモリ | CPU（limits） | Pod | ディスク |
|---|---|---|---|---|
| prod | 2.5 GiB | 4 | 30 | 50 GiB |

2.5 GiB をアプリに渡し、2 GiB を taramanji.com・gws の伸びしろに残す（cloud-api の `CAPACITY_RESERVE_MIB`）。
VM のメモリを増やしたら `overlays/prod/workloads` の枠を広げる。

コンソールの「容量」は、この枠の残りと Mac mini 全体の実際の空き（予約分を除く）の、先に尽きる方で「S / M / L / XL のアプリがあと何個置けるか」を出す。
ストレージ（バケット）の容量は ③ で足す。

## ログイン（Cloudflare Access）

コンソール・CDN・API Gateway は Cloudflare Access の後ろに置く（stg・dev と同じ。`deploy/cloudflare/access.py`）。公開バケットと、公開を選んだ CDN・API・Web アプリだけは、別のホスト名で、ログインなしにする。

| Access のアプリ | ホスト名 |
|---|---|
| `taramanji-cloud` | `cloud`・`cloud-stg`・`cloud-dev`.taramanji.com（コンソール。API は JWT の aud も確かめる） |
| `taramanji-cloud-apps` | `*-cdn-cloud`・`*-apigw-cloud`（と `-stg`・`-dev`）.taramanji.com（CDN と API Gateway。公開バケットは守らない） |

- ブラウザで開くと Google のログインが出て、`ADMIN_EMAIL` のアカウントだけが通る。セッションは 24 時間
- CDN をブラウザ以外（curl・スクリプト）から呼ぶときは `cloudflared access curl https://<名前>-cdn-cloud.taramanji.com/`（最初にブラウザでログインする）
- API Gateway（`-apigw-cloud`）もログインの後ろなので、Webhook は受けられない（公開にすれば `-api-cloud` で受けられる）。ブラウザ以外からは `cloudflared access curl`。
  CDN の「パスごとの元」で `/api` を API に向けたときは、CDN から API への受け渡しはクラスターの中なので、もう一度ログインは要らない
- 公開バケット（`-storage-cloud`）は 1 ファイルずつの取得だけ（一覧・書き込みはできない）。5 分キャッシュ
- **レート制限**: cloud-gw が利用者（`Cf-Connecting-Ip`）ごとに 1 秒 20 回・続けて 60 回まで（`GATEWAY_RATE_PER_SEC`・`GATEWAY_RATE_BURST`）。超えたら関数を起こさずに 429。
  Pod ごとに数える（2 台なら最大で 2 倍）。Cloudflare の無料プランのレート制限はホスト名で絞れない（パスだけ）ので、cloud-gw で絞る
- **API キー**（API ごと。認証を「API キー」にしたとき）: HTTPRoute が `X-Cloud-Auth: api_key` と `X-Cloud-Api-Keys: <名前>=<SHA-256>,...` を set し、
  cloud-gw が `x-api-key` のハッシュを比べる。違えば関数を起こさずに 401。通れば `X-Api-Key-Name` を関数に渡し、`x-api-key` は渡さない。
  キーそのものは作ったときに 1 回だけ返し、どこにも保存しない（YAML の注釈 `cloud.taramanji.com/api-keys` に名前・頭・ハッシュだけ）。キーは 160 ビットの乱数なので、ハッシュから戻せない
- **CORS**（API ごと）: `X-Cloud-Cors` に許すオリジンを空白区切りで set し、cloud-gw が `Access-Control-Allow-Origin` を返す（関数の値は使わない）。プリフライトは関数を起こさずに 204
- 公開のホスト名・公開のサブドメインから来たリクエストは、CDN や Web アプリを通って API に渡っても「ログインなし」として扱い、API キーを求める（署名に、どの入口から来たかを入れてある）
- 認証・CORS のヘッダーは、API 以外のルート（CDN・公開バケット）と、設定していない API では必ず remove する（利用者が付けてきても効かない）

### 技術ブログ（blogs.taramanji.com）

記事は https://blogs.taramanji.com/admin で書いて公開する（taramanji.com 側の機能。リリースは要らない）。taramanji cloud が受け持つのはバケットだけで、ブログ用の画面や API は置かない。

| バケット | 中身 |
|---|---|
| `blog-drafts`（非公開。Storage の画面で作る） | 下書き `<スラッグ>.md`。これが正。1.5 秒ごとに自動で保存する |
| `blog`（公開） | 画像 `<スラッグ>/<名前>-<ハッシュ>.png` と、公開した記事 `posts/`（記事ごとの HTML・JSON、一覧、サイトマップ、RSS） |

- 経路: ブラウザ → taramanji の content（`/api/blog/objects/`。管理者のセッションを確かめる）→ `cloud-storage:8080`。
  content が持つのはこの 2 つのバケットのトークンだけ（`deploy/k8s/scripts/seal-blog.sh` が作る）。NetworkPolicy `to-cloud-storage-from-blog` が、本番の content からだけ通す。stg・dev の管理画面からは書けない
- `blog-drafts` は公開にしない（下書きが誰でも読めるようになる）
- 公開すると、画面が Markdown を HTML にして `posts/` に書き出す。taramanji.com の web の nginx がそれを取って返す（写しを 15 秒持つので、反映まで 15 秒ほど。バケットにつながらない間は前の写しを返す）
- 画像はドロップした時点で公開バケットに入る（下書きのうちでも、URL を知っていれば見える）
- 変更の履歴は残らない。消した記事は戻せない
- `posts/` を手で書き換えない（`index.json` から一覧を作っているので、壊すと一覧も公開もできなくなる）

### キャッシュの消去（パージ）

Cloudflare のエッジのキャッシュを、cloud-api が消す（`purge_cache`）。ブラウザが持っている分は消えない。

- 自動: ファイルを置き直した・消した（その URL だけ。`<dir>/index.html` は `<dir>/` も、SPA の CDN はホスト名ごと）、バケットの公開をやめた・バケットを消した、CDN を保存した・消した（ホスト名ごと）
- 手で: バケットの画面・CDN の編集画面の「キャッシュを消す」（RPC `PurgeCache`）
- 消すのは taramanji cloud のホスト名（`-cloud.taramanji.com` で終わるものと、サブドメイン・独自ドメイン）だけ。taramanji.com 本体のキャッシュには触れない
- トークン: `CF_PURGE_API_TOKEN`（`cloudflare.env`。なければ `CF_DNS_API_TOKEN`）に、ゾーンの **Cache Purge** の権限が要る。起動のときに、何も持っていない URL を 1 つ消して確かめ、権限がなければ使わない（コンソールにボタンが出ない）
- 無料プランの上限: ホスト名ごとは 1 分に 5 回（1 回に 100 個まで）、URL ごとは 1 秒に 800 個

### サブドメイン（Route 53 の ALIAS レコードにあたる）

`<ラベル>.taramanji.com` を、CDN・API・Web アプリのブランチ・公開バケットに向ける（`<環境>/domains/<ラベル>.yaml`。HTTPRoute `domain.<ラベル>` 1 つ）。トンネルは全部のホスト名を cloud の Envoy に送る。

- **公開するか**: サブドメインごとに選ぶ。公開のサブドメインは、公開しているものにだけ向けられる。向けているあいだは、向ける先の公開をやめる・消すことはできない（`domain_in_use`）
- **ログインあり**: ワイルドカードでは守れないので、cloud-api が Access のアプリ `taramanji-cloud-domains` に登録する。
  ログインの方法とポリシーは `taramanji-cloud-apps`（access.py が作る）と同じにする。cloud-api が触るのはこのアプリだけ
- **順番**（ログインなしで出る瞬間を作らない）: ログインありで作る・公開をやめるときは、Access に登録 → YAML を保存 → DNS。登録できなければ保存しない。
  公開にするときは、YAML を保存 → Access から外す。消すときは、YAML → DNS → Access の順で、DNS を消せなければ Access は外さない
- **使えない名前**: www・gws・stg・dev01〜03・rollouts・cloud・api などの予約した名前、`cloud` で始まる・`-cloud` を含む名前（taramanji cloud のホスト名の形）、2 階層。
  DNS は、レコードがないか、自分が作った印のあるレコードのときだけ扱う（コンソールの `cloud.taramanji.com` のように、手でトンネルに向けたレコードも乗っ取らない）
- **トークン**: `deploy/cloud/secrets/cloudflare.env` の `CF_ACCESS_API_TOKEN`（Account › Access: Apps and Policies › Edit だけ）を `seal.sh prod` で cloud-api-env に入れる。なければ、公開のサブドメインだけ作れる
- **CDN に直接付けてあった独自ドメイン**（HTTPRoute の hostnames）は、外すまでそのまま動く。コンソールでは外すことだけできる

## 関数と API Gateway

<img alt="リクエストが CDN・API Gateway・関数・RDS の順に届く" src="../../docs/images/flow-request.svg" width="100%" />

Lambda と API Gateway にあたるもの。リソースの正は、**アプリ専用のリポジトリ**（`JavaLangRuntimeException/taramanji-cloud-apps`）にある Kubernetes の YAML。

| リソース | YAML の場所 | 中身 |
|---|---|---|
| 関数 | `<環境>/functions/<名前>.yaml` | 登録の ConfigMap と、関数ごとの namespace に入る Deployment・Service。コンテナイメージを、リクエストが来たときだけ動かす |
| API | `<環境>/apis/<名前>.yaml` | HTTPRoute 1 つ。`<名前>-apigw-cloud.taramanji.com` のパスごとに、渡し先の関数を決める |

- コンソール（関数・API Gateway）のフォームか YAML で作る・変える・消すと、cloud-api がそのファイルをコミットする。クラスターには書かない
- **デプロイヤー**（cloud-ctl の中で動く）が 15 秒ごとにリポジトリを見て、変わっていたら入れる（関数は関数ごとの namespace、ほかは環境の共有の namespace）。**Argo CD は使わない**。YAML を手で書いて push しても同じ
  - 入れる前に、コンソールと同じ決まり（種類・namespace・名前・登録とのずれ）で確かめる。合わない YAML は入れず、前の版のまま動かす
  - server-side apply で入れる（関数の台数には触れない）。リポジトリから消えたものは、クラスターからも消す（自分が入れた、この環境のものだけ）
  - 結果（反映した版・コミット・時刻・状態・直近 10 件の履歴）を、共有の namespace の ConfigMap `cloud-deployments` に書く。コンソールの各画面と「Console Home」の「デプロイ」に出る
  - 5 分ごとに、変わっていなくても入れ直す（手で消された・書き換えられたものを戻す）
- 手で書き足した YAML は、フォームでは編集できない（保存すると消えるため）
- API の名前（＝ホスト名）は、同じ環境の中で重複できない（ファイル名が同じになるので、2 つ目は作れない）

**呼び出しの流れ**: Cloudflare → トンネル → cloud の Envoy → API（HTTPRoute）が `X-Cloud-Function: <関数名>` を付ける →
API Gateway（`cloud-gw`。cloud-api と同じイメージを `CLOUD_MODE=gateway` で動かす）→ 関数。

- 関数が 0 台なら、cloud-gw が 1 台にして、応答できるようになるまでリクエストを待たせる（最長 60 秒）
- 5 分（`FUNCTION_IDLE_TIMEOUT`）リクエストが来なければ、cloud-gw が 0 台に戻す。台数は YAML に書かない（デプロイヤーは台数に触れない）
- 関数は cloud-gw からしか受けない（NetworkPolicy）。`X-Cloud-Function` は HTTPRoute が上書きするので、利用者は渡し先を偽れない
- 関数の同時実行は 1 台まで（負荷に合わせて台数を増やすことは、まだしない）

リポジトリを分けているのは、コンソールのトークンが漏れても taramanji.com のマニフェスト（このリポジトリ）を書き換えられないようにするため。
プロジェクト `taramanji-cloud-apps` は、入れ先を環境の共有の namespace と関数ごとの namespace（`taramanji-cloud-fn-*` など）に、種類を Deployment・Service・ConfigMap・PersistentVolumeClaim・HTTPRoute に限る。

**インスタンスタイプ**（EC2 と同じ「系統 + 世代 . サイズ」。汎用 `t1`・コンピューティング最適化 `c1`・メモリ最適化 `r1`。`backend/internal/cloud/domain/service/instancetype.go`）:

| 名前 | 系統 | CPU | メモリ |
|---|---|---|---|
| `t1.small` | 汎用 | 0.1 | 128 MiB |
| `t1.medium` | 汎用 | 0.25 | 256 MiB |
| `t1.large` | 汎用 | 0.5 | 512 MiB |
| `t1.xlarge` | 汎用 | 1 | 1 GiB |
| `c1.small` | コンピューティング最適化 | 0.25 | 128 MiB |
| `c1.medium` | コンピューティング最適化 | 0.5 | 256 MiB |
| `c1.large` | コンピューティング最適化 | 1 | 512 MiB |
| `r1.small` | メモリ最適化 | 0.05 | 256 MiB |
| `r1.medium` | メモリ最適化 | 0.125 | 512 MiB |
| `r1.large` | メモリ最適化 | 0.25 | 1 GiB |

型を選ぶと CPU・メモリが入り、そのあと個別に変えられる（CPU 10〜1000 ミリコア、メモリ 16〜1024 MiB。上限は LimitRange の max）。
YAML ではラベル `cloud.taramanji.com/instance-type` が型、`resources` が実際の値（requests = limits）。

**監視**: 関数の Deployment の注釈で、用意した監視と通知先を選ぶ。

```yaml
metadata:
  annotations:
    cloud.taramanji.com/alerts: cpu-high,memory-high,restarts,errors
    cloud.taramanji.com/notify: mail,discord
```

本番では cloud-api がこれを Datadog のモニター（タグ `managed-by:taramanji-cloud`）にする。Datadog には必ず出て、
`mail` は SES のメール、`discord` は Discord に飛ぶ（Datadog の Webhook `taramanji-cloud-mail`・`taramanji-cloud-discord` →
Cloudflare Worker `taramanji-uptime`）。コンソールで保存・削除したときにそろえる。YAML を手で push したときは、コンソールの「監視を同期」を押す。

秘密の値（API キーなど）は環境変数に書かず、シークレット（下の「シークレット」）にしてつなぐ。データベースとバケットの接続先は「つなぐ」で入る。

## オブジェクトストレージと CDN

S3 と CloudFront にあたるもの。

| リソース | YAML の場所 | 中身 |
|---|---|---|
| バケット | `<環境>/buckets/<名前>.yaml` | ConfigMap `bucket-<名前>`（ラベル `cloud.taramanji.com/bucket`）。あることがバケットの定義。公開するときは HTTPRoute `bucket.<名前>`（`<名前>-storage-cloud.taramanji.com` の全パスをこのバケットへ）も |
| CDN | `<環境>/cdn/<名前>.yaml` | HTTPRoute 1 つ。`<名前>-cdn-cloud.taramanji.com` を、バケットか API（API Gateway）に向ける。パスごとに別の元にも向けられる（behavior） |

- **ストレージ**（`cloud-storage`。cloud のイメージを `CLOUD_MODE=storage` で動かす StatefulSet）: バケットは PVC の上のディレクトリ。
  ラベル付きの ConfigMap を 15 秒ごとに見て、バケットを作る。ConfigMap が消えても、中身のあるバケットは消さない
  - 8080（読み書き）: Bearer のトークンが要る。トークンはマスターキー（`cloud-storage-key`）から導く。届くのは cloud-api と、バケットをつないだ関数、技術ブログの content だけ
  - 8081（読むだけ）: トークンなし。届くのは CDN（cloud-gw）だけ
- **ファイルの出し入れ**: コンソールのストレージの画面から。`PUT / GET /_objects/<バケット>/<キー>` を cloud-api がストレージに渡す（Access の JWT を確かめる）。
  ダウンロードは必ずファイルとして保存させる（置いた HTML がコンソールのオリジンで動かないように）。1 つ 1 GiB まで
- **CDN**: HTTPRoute が、元（`X-Cloud-Bucket` か `X-Cloud-Api`）・キャッシュの秒数・SPA をヘッダーに付けて cloud-gw に送る。
  元が API のときは、cloud-gw がその API のホスト名（`<API>-apigw-cloud`）で cloud の Envoy（`GATEWAY_URL`）に渡し直し、API のルート・認証・CORS をそのまま当てる（CloudFront の元を API Gateway にするのと同じ）。
  そのとき `X-Cloud-Cdn`（UNIX 秒と HMAC-SHA256。鍵は `GATEWAY_INTERNAL_SECRET`、`seal.sh` が環境ごとに作る）を付け、2 回目の cloud-gw はこれが合えば API キーを求めない（CDN は Access のログインの後ろなので）。1 分より古い・ほかのホスト名宛ての署名は使わない
- 関数を CDN の元に直接はできない（API を通す）。どのルートも、自分が set しない `X-Cloud-*` のヘッダーは全部 remove する
- **パスごとの元（behavior）**: CloudFront の behavior にあたる。HTTPRoute のルールをパス（PathPrefix）ごとに分け、ルールごとに元・キャッシュ・SPA のヘッダーを付ける。
  長いパスから順に並べ、最後が既定の `/`。既定のほかに 15 個まで（rules は 16 まで）。パスは取り除かずに元に渡す。画面と API を同じホスト名にまとめると、Access のログインがそのまま使える
  - バケットが元: パスをキーにして返す（GET・HEAD だけ）。`/` で終わるパスは `index.html`。SPA にすると、ファイルがないパスに `/index.html` を返す
  - 関数が元: 関数が `Cache-Control` を付けていない GET の 200 に、キャッシュの長さを付ける
  - キャッシュするのは Cloudflare のエッジ。応答に `Cache-Control: public, max-age=<秒>` を付ける。Cloudflare の既定では、
    画像・CSS・JS などの拡張子だけがキャッシュされる（HTML もキャッシュするなら Cloudflare の Cache Rule が要る）。キャッシュの消去（パージ）は下の「キャッシュの消去」
- **ホスト名**: API と CDN は同じ名前（＝同じホスト名）を使えない
- **DNS**: API・CDN を作ると、cloud-api が Cloudflare に CNAME（`<ホスト名>` → `<トンネル ID>.cfargotunnel.com`、プロキシあり）を登録し、消すと削除する。
  扱うのは `-cloud.taramanji.com` で終わるホスト名だけ（DNS の登録は本番だけ）。消すのは自分が作った印（コメント）のあるレコードだけ。
  トークンがなければ登録せず、コンソールに手で実行するコマンドを出す

## 関数ごとの namespace（囲い）

関数は 1 つずつ別の namespace で動く（`taramanji-cloud-fn-<名前>`。アプリは本番だけ）。

- 関数の YAML は、**登録**の ConfigMap `function-<名前>`（環境の共有の namespace。CPU・メモリ・つなぐもの）と、関数の namespace に入る Deployment・Service
- コントローラー（cloud-ctl）が登録を見て、namespace と囲いを作る。**アプリ用のリポジトリからは作れない**（デプロイヤーは Deployment・Service・ConfigMap・PVC・HTTPRoute・SealedSecret しか入れない）
  - Pod Security: baseline（特権コンテナ・hostPath 不可）
  - ResourceQuota: 登録した CPU・メモリの 2 台分（入れ替えのあいだだけ 2 台）、NodePort・LoadBalancer は 0。優先度 `cloud-workload` のない Pod は作れない
  - LimitRange: コンテナ 1 つは登録した量まで
  - NetworkPolicy: 受けるのは API Gateway（cloud-gw）からだけ。出られるのは DNS・この環境の PostgreSQL / Redis / ストレージ / キュー・インターネット（LAN 不可）
  - default の ServiceAccount はトークンを持たない。cloud-gw は台数だけ、cloud-api は読むだけ（RoleBinding を namespace ごとに作る）
  - つないだデータベース・バケットの接続先と、つないだシークレットの Secret は、その関数の namespace にだけ置く
- 登録が消えたら、namespace ごと消す（自分が作った、この環境の、名前の決まりに合うものだけ）
- 関数のメモリの合計（本番 2.5 GiB）は、API Gateway が関数を起こすときに確かめる（`FUNCTION_MEMORY_CAP_MIB`）。
  超えるなら起こさず 503。コンソールの「容量」も同じ枠で数える
- 環境の共有の namespace（`taramanji-cloud-apps` など）には、API・CDN の HTTPRoute と、登録・バケット・データベースの定義（ConfigMap）、シークレット（SealedSecret と、Sealed Secrets が復号した Secret）だけを置く。Pod は 0 個

## 非公開のイメージ（GHCR・Docker Hub）

関数のイメージは、公開のものに加えて GHCR と Docker Hub の非公開のものも使える（YAML には `image` を書くだけ）。

- 認証情報は `deploy/cloud/secrets/registry-ghcr.env`・`registry-dockerhub.env`（`USERNAME=`・`TOKEN=`、git に入らない）に置き、`scripts/seal.sh prod` で SealedSecret `cloud-registry` にする
  - GHCR: classic PAT で `read:packages` だけ（fine-grained PAT はパッケージに使えない）
  - Docker Hub: Personal access token の Read-only
- コントローラーが関数の namespace ごとに Secret `cloud-registry`（`kubernetes.io/dockerconfigjson`）を置き、default の ServiceAccount の `imagePullSecrets` にする。
  使うのは kubelet だけで、関数の Pod には Kubernetes のトークンがないので Secret は読めない
- 本番だけ（アプリは本番だけ）。トークンを変えたら seal.sh prod をやり直してコミットし、同期のあと cloud-ctl を再起動する（環境変数で読むため）。全部の関数の namespace の Secret が入れ替わる

## Argo CD の画面で関数を見る（見るだけ）

関数は Argo CD を通さずにデプロイヤーが入れるが、Pod が動いているかは Argo CD の画面（いつもの画面）で見られる。

- 関数ごとに Application `taramanji-cloud-fn-<名前>`（プロジェクト `taramanji-cloud-functions`）ができ、Deployment → ReplicaSet → Pod と、登録の ConfigMap・Service が並ぶ
- 作るのは ApplicationSet `taramanji-cloud-functions`（`deploy/gitops/apps/taramanji-cloud-functions.yaml`）。関数の一覧は plugin ジェネレーターがコントローラー（cloud-ctl の `/api/v1/getparams.execute`。トークンと NetworkPolicy で Argo CD の ApplicationSet コントローラーだけ）に聞く
- Argo CD は同期しない: 自動同期なし、手での Sync もプロジェクトの sync window で止めてある。カナリア・監視もしない
- デプロイヤーは関数の YAML のものに `argocd.argoproj.io/tracking-id` を付ける（これがないと「同期していない」と出る）。台数（0 ⇄ 1）は比べない
- 関数がまだ 1 台も起きていない（0 台）ときは Pod は出ないが、Deployment は Healthy
- アプリは本番だけなので、本番だけ。トークンは `deploy/cloud/secrets/argocd-plugin-token`（`scripts/seal.sh prod` が作る）

## データベースと、関数へのつなぎ込み

サーバーレスのデータベースにあたるもの。環境ごとに共有の PostgreSQL と Redis を 1 台ずつ動かし、そこからデータベースを切り出す（サイズは選ばない）。

| リソース | YAML の場所 | 中身 |
|---|---|---|
| データベース | `<環境>/databases/<名前>.yaml` | ConfigMap `db-<名前>`（ラベル `cloud.taramanji.com/database` と `cloud.taramanji.com/engine: postgres` か `redis`） |

- **コントローラー**（`cloud-ctl`。cloud のイメージを `CLOUD_MODE=controller` で動かす）が 20 秒ごとに定義を見て、
  - PostgreSQL: ロールとデータベースを作る（ほかのデータベースのユーザーからはつなげない）
  - Redis: ACL のユーザーを作る。触れるのは `<名前>:` で始まるキーだけで、`KEYS`・`FLUSHALL`・`CONFIG` などは使えない
  - 接続先の Secret（`db-<名前>`、バケットは `bucket-<名前>`）を、それをつないだ関数の namespace にだけ作る
  - 状態（`ready` か、エラーの理由）を ConfigMap の注釈 `cloud.taramanji.com/status` に書く。コンソールはこれを読む
- **パスワードとトークン**は、マスターキー（`cloud-storage-key`）から導く。git にも、コンソールにも出ない。cloud-api は Secret を読めない
- **つなぎ方**: 関数の「つなぐ」で選ぶ（YAML では `envFrom` の `secretRef`）。接頭辞の付いた環境変数になる
  - データベース `main`: `DB_MAIN_URL`・`DB_MAIN_HOST`・`DB_MAIN_PORT`・`DB_MAIN_USER`・`DB_MAIN_PASSWORD` と、PostgreSQL は `DB_MAIN_NAME`、Redis は `DB_MAIN_PREFIX`
  - バケット `site`: `BUCKET_SITE_URL`（`http://cloud-storage.<namespace>.svc.cluster.local:8080/b/site`）と `BUCKET_SITE_TOKEN`。
    `Authorization: Bearer <TOKEN>` を付けて、`GET / PUT / DELETE <URL>/<キー>`、一覧は `GET <URL>?prefix=`
- **消すとき**: どの関数にもつながれていないものだけ消せる。定義を消すと、Secret を消してログインを止める。**中身は消さない**
  （同じ名前で作り直すと、また使える。本当に消すには、管理者で `DROP DATABASE` する）
- **メモリ**: PostgreSQL は上限 256 MiB、Redis は上限 128 MiB（`maxmemory` 96 MB。満杯になると書き込みがエラーになる）。
  関数の合計の枠とは別に、コンソールの namespace で使う。3 環境で 6 台動く
- バックアップ: 下の「スナップショット（RDS）」

## シークレット（Secrets Manager）

API キー・パスワードなど、git に平文で残したくない値を関数に渡す。

| リソース | YAML の場所 | 中身 |
|---|---|---|
| シークレット | `<環境>/secrets/<名前>.yaml` | SealedSecret `secret-<名前>`（値は `encryptedData.value` の 1 つだけ。ラベル `cloud.taramanji.com/secret`） |

- **暗号化**: cloud-api が値を受け取るとすぐ、クラスターの Sealed Secrets の公開鍵（Kubernetes API の Service プロキシから読む）で暗号化してコミットする。
  kubeseal の strict スコープと同じ形で、共有の namespace と名前に結びつく（別の名前・namespace・クラスターでは復号できない）。cloud-api は値を保存も表示もしない
- **復号**: Sealed Secrets が共有の namespace に Secret `secret-<名前>` を作る。コントローラーが、それをつないだ関数の namespace にだけ写す
- **つなぎ方**: 関数の「シークレット」で、環境変数の名前とシークレットを選ぶ（YAML では `valueFrom.secretKeyRef`。`name: secret-<名前>`・`key: value` だけ読める。登録の data の `secrets` にも名前が入る）
- **値を変える**: コンソールで上書きする。コントローラーが値の印（マスターキーの HMAC。値は推し量れない）を関数の Pod テンプレートの注釈
  `cloud.taramanji.com/secrets-version` に書くので、動いている関数は新しい値の Pod に入れ替わる（0 台なら次に起きたときから）
- **消すとき**: どの関数にもつながれていないものだけ消せる。git の履歴には暗号化したものが残るので、漏れた値は発行元で無効にする
- 「復号できません」になったら（Sealed Secrets の鍵を作り直したときなど）、値を上書きすれば直る
- 本番だけ（アプリは本番だけ）


## キュー（SQS にあたる）

<img alt="バケットに置いたファイルがキューを通って関数に届き、失敗するとやり直す" src="../../docs/images/flow-queue.svg" width="100%" />

メッセージをためて、関数を順番に呼ぶ。`CLOUD_MODE=queue` の cloud-queue（本番だけ。`overlays/prod/app/queue.yaml`）。

```
バケットの変更・関数・Web アプリ → cloud-queue → cloud-gw（0 台なら起こす）→ 関数 → 次のキュー → …
```

- **定義**: `<環境>/queues/<名前>.yaml` の `Queue`（CRD）。呼ぶ関数（`trigger`）、変更を受け取るバケット（`sources`）、やり直しの決まり。メッセージは共有の PostgreSQL のデータベース `cloud_queue` に置く。
  データベースとユーザーはコントローラーが切り出す（パスワードは `cloud-storage-key` から導く。コンソールから `cloud-queue` という名前のデータベースは作れない）
- **届き方**: 少なくとも 1 回（2 回届くことがある）。順番は守らない。関数が 2xx を返せば消し、それ以外と時間切れは 5 秒から 15 分まで間をあけてやり直す。決めた回数失敗したら「失敗した」印を付けて残す（DLQ にあたる）。
  メモリの枠が足りずに起こせなかったものは、失敗に数えない
- **関数の入口**: 関数は内向きのまま。cloud-queue が `GATEWAY_INTERNAL_SECRET` の署名を付けて cloud-gw を通す。関数には `X-Cloud-Event`・`X-Cloud-Queue`・`X-Cloud-Message-Id`・`X-Cloud-Attempt` が届く。
  外から同じ名前のヘッダーを付けても、署名がないので cloud-gw が消す
- **入れる・自分で取り出す**: 関数か SSR の Web アプリにつなぐと、`QUEUE_<名前>_URL`・`QUEUE_<名前>_TOKEN` が入る（トークンはそのキューだけ）。
  `POST <URL>`（256 KiB まで・`?delay=` は 900 秒まで）、`POST <URL>/receive?max=&wait=`、`DELETE <URL>/messages/<receipt>`
- **バケットの変更**: cloud-storage が、応答を返す前に自分のディスクに通知を書き、あとから cloud-queue に送る。cloud-queue が止まっていても、なくならない（たまりが 2 万件を超えたら捨てる）
- 止まるときは、呼んでいる途中の関数を待つ。入れ替えのあいだ 2 台になっても、取り出しは `FOR UPDATE SKIP LOCKED` で取り合うので、同じものを同時に呼ばない
- 様子を見る: `kubectl -n taramanji-cloud-apps get queues`

## AWS の SDK で使うサービス（cloud-core）

`CLOUD_MODE=core` の cloud-core（本番だけ。`overlays/prod/app/core.yaml`）が、ロール・DynamoDB・S3 と SQS の入口・RDS の IAM 認証・ログ・Firehose・スケジュール・ユーザープールをまとめて受け持つ。1 つの Pod にしているのは、メモリを節約するため（上限 256 MiB）。

| ポート | 中身 | 届くところ |
|---|---|---|
| 8080 | AWS の SDK の入口（STS・DynamoDB・S3・SQS・Logs・Firehose）と、コンソールからの操作 | 関数・cloud-api |
| 8081 | ユーザープールのログインと JWKS（`auth-cloud.taramanji.com`） | Envoy・cloud-gw。外から届くのはここだけ |
| 5432 | RDS の IAM 認証 | 関数 |

| 種類 | YAML の場所 |
|---|---|
| `IAMRole` / `Table` | `<環境>/roles/<名前>.yaml` / `<環境>/tables/<名前>.yaml` |
| `DeliveryStream` / `Schedule` | `<環境>/streams/<名前>.yaml` / `<環境>/schedules/<名前>.yaml` |
| `UserPool` / `SnapshotPolicy` | `<環境>/userpools/<名前>.yaml` / `<環境>/snapshots/<データベース名>.yaml` |

どれも CRD で、中身のデータは共有の PostgreSQL のデータベース `cloud_core` に置く（スナップショットだけは別の PVC）。

### ロール（IAM）

<img alt="関数がロールの認証情報に替えてもらい、許可のあるテーブルには書けて、許可のないバケットは断られる" src="../../docs/images/flow-role.svg" width="100%" />

- **関数に付ける**: 関数の YAML にトークンのボリュームと `AWS_ROLE_ARN` が入り、コントローラーが接続先（Secret `iam-role`。鍵は入っていない）を関数の namespace に置く。替えられるのは、その関数に付けたロールだけ
- **許可**: リクエストのたびに今の定義で確かめる（5 秒ごとに読み直す）。書いていないことは断る。Deny は Allow より強い
- **使えるもの**: `dynamodb:`（`table/`）・`s3:`（`bucket/`）・`sqs:`（`queue/`）・`rds-db:connect`（`database/`）・`logs:`（`log-group/`）・`firehose:`（`stream/`）
- **鍵**: 認証情報の秘密の鍵は `cloud-storage-key` から導き、どこにも保存しない
- **AWS との違い**: S3 は `forcePathStyle: true` が要る。マルチパート（boto3 の `upload_file` で 8 MB 超）と、SQS のメッセージ属性はない。ロールを付けられるのは関数だけ（SSR の Web アプリにはまだ付けられない）

### DynamoDB

- 1 テーブル 1 GiB（1 分ごとに数える）、1 項目 400 KB、キーの値 1024 バイト、索引 5 個。項目があるあいだはキーを変えられない

### RDS の IAM 認証

<img alt="関数が署名で作ったトークンを入口に渡し、許可を確かめてからデータベースにつながる" src="../../docs/images/flow-rds-iam.svg" width="100%" />

- 関数に入る `RDS_HOST` の 5432 に、`@aws-sdk/rds-signer` などで作った 15 分のトークンをパスワードとしてつなぐ。合わせて 30 本まで。クラスターの中だけなので TLS はない

### ログと Firehose

<img alt="関数の出力がログに集まり、Firehose でためて、1 つのファイルとしてバケットに置かれる" src="../../docs/images/flow-logs.svg" width="100%" />

- Kubernetes の API から関数と SSR のサーバーの出力を読み、`/functions/<名前>`・`/web/<名前>` に 14 日残す
- Firehose は 60〜900 秒か 1〜16 MiB たまったら、`<始まり>yyyy/mm/dd/hh/`（UTC）に置く。置けるまで消さないので、同じ記録が 2 回入ることがある

### スケジュール（EventBridge Scheduler）

<img alt="9 時になると関数を呼び、失敗したら間をあけてもう一度呼ぶ" src="../../docs/images/flow-schedule.svg" width="100%" />

- `rate(…)`・`cron(…)`・`at(…)` と時間帯。関数（cloud-gw を通す。`X-Cloud-Event: schedule`）かキューを呼び、失敗したら決めた回数までやり直す

### ユーザープール（Cognito）

<img alt="トークンなしの呼び出しは断られ、ログインしてトークンを付けると関数に届く" src="../../docs/images/flow-cognito.svg" width="100%" />

- OpenID Connect（認可コード + PKCE）。発行者は `https://auth-cloud.taramanji.com/<プール>`。パスワードは PBKDF2 のハッシュだけを持つ
- API の認証を `jwt` にすると、cloud-gw がアクセストークンを確かめ、`X-User-Id`・`X-User-Name`・`X-User-Groups` を関数に渡す（外から付けた同じヘッダーは消す）
- **メールは送らない**。アドレスの確認と、自分でのパスワードの再設定はできない（コンソールで仮のパスワードを作る）

### スナップショット（RDS）

<img alt="毎日取ったスナップショットから、新しいデータベースに戻す" src="../../docs/images/flow-snapshot.svg" width="100%" />

- 別の Pod（cloud-backup。`overlays/prod/app/backup.yaml`）が `pg_dump` で取り、PVC `cloud-snapshots`（10 GiB）に置く。手で取るほかに、`SnapshotPolicy` で毎日取れる
- 戻す先はいつも新しいデータベース。今のものは上書きしない
- **同じ Mac mini の中にある**ので、機械ごと壊れたときの備えにはならない

### テストと様子

- `CORE_TEST_DSN=postgres://… go test -p 1 ./internal/cloud/...`（なければ PostgreSQL の要るものは飛ばす）
- `kubectl -n taramanji-cloud-apps get iamroles,tables,deliverystreams,schedules,userpools,snapshotpolicies`

## Web アプリ（Amplify Hosting にあたる）

<img alt="push を見つけてビルドし、全部そろってから見せる版を切り替える" src="../../docs/images/flow-web-app.svg" width="100%" />

GitHub のブランチを、push のたびにビルドして配る。オペレーターは cloud-ctl の中（`backend/internal/cloud/webapp`）。

| リソース | 場所 | だれが作るか |
|---|---|---|
| `WebApp`（CRD） | `<環境>/webapps/<名前>.yaml` → `taramanji-cloud-apps` | コンソールがコミットし、デプロイヤーが入れる |
| `WebAppBuild`（CRD） | `taramanji-cloud-apps` | オペレーター。名前はブランチ・コミット・やり直しの印から決まるので、二重にできない。spec は変えられない（CEL） |
| Job・Secret・PVC | `taramanji-cloud-builds` | オペレーター |
| Deployment・Service・Secret（SSR のときだけ） | `taramanji-cloud-web` | オペレーター。ビルドごとに 1 組 |
| HTTPRoute・バケット `webapp-<名前>` | `taramanji-cloud-apps` | オペレーター（ownerReferences は WebApp） |

- **きっかけ**: GitHub を 30 秒ごとに `git ls-remote` と同じ読み方で見る（Webhook の入口は開けない）。Kubernetes の変更は watch で受け、15 秒ごとにも見直す
- **ビルド**: Job の 3 段。fetch（cloud のイメージ。リポジトリのトークン）→ build（`node:<版>-bookworm-slim`。利用者の環境変数とシークレットだけ）→ publish（cloud のイメージ。このアプリのバケットのトークン）。
  同時に 1 つ、20 分・メモリ 1.5 GiB まで。追い出されたときだけやり直し、コマンドの失敗はやり直さない（podFailurePolicy）
- **囲い**: Pod Security は restricted、ServiceAccount のトークンなし、受信なし、送信は DNS・インターネットの 80/443・ストレージの 8080 だけ。優先度は関数より低い `cloud-build`（-200）。
  NetworkPolicy は、Pod が動いているノード自身への通信は止められない（Kubernetes の決まり）。kubelet と API サーバーは認証で守る
  また kind では、Pod が起動してから効くまで 1 秒ほどかかるので、fetch の段が Kubernetes API に届かなくなるのを待ってから build に進む
- **切り替え**: ファイルは `sites/<ビルド>/` に置き、HTTPRoute の `X-Cloud-Bucket: webapp-<名前>/sites/<ビルド>` を書き換える。ロールバック（`pin`）も同じで、ビルドし直さない
- **SSR**（`ssr: true`）: ビルドしたものを、ビルドと同じ版の Node.js のサーバーとして動かす。Next.js の standalone・`.output`（Nuxt など）・`npm start` を自動で見分け、`startCommand` で決めることもできる。
  新しいサーバーが待ち受けたら切り替え、待ち受けなければそのビルドは失敗にして、前のものを出し続ける。リクエストがなければ 0 台になり、次のリクエストで cloud-gw が起こす。メモリは関数と同じ枠で数える。
  つないだデータベース・バケット・キューの接続先は、動いているサーバーにだけ入る（ビルドには入らない）。
  囲いは Pod Security restricted・読み取り専用のルート・トークンなし。受信は cloud-gw から、送信は DNS・インターネット・共有の PostgreSQL / Redis / ストレージ / キューだけ
- **公開**: ブランチの `public` で決める。公開したホスト名から API へは、ログインなしとして渡す（API キーがそのまま効く）
- **片付け**: ブランチごとに 10 個と、配っているもの・固定したものを残す。WebApp を消すと、finalizer が Job・キャッシュ・ファイルを消してから消える
- **入れる順番**: `cluster/`（CRD・PriorityClass・taramanji-cloud-cluster アプリ）と AppProject（`deploy/gitops/apps/taramanji-cloud-project.yaml`）が先。CRD がなくても、ほかのリソースのデプロイは止まらない
- 様子を見る: `kubectl -n taramanji-cloud-apps get webapps,webappbuilds`・`kubectl -n taramanji-cloud-builds get jobs,pods`

## 構成

```
deploy/cloud/
  platform/        全環境で 1 つ（prod の Application が持つ）: 名前空間・Gateway（cloud）・トンネル（cloudflared）
  cluster/         クラスター全体のもの（PriorityClass・ClusterRole・Web アプリとキューの CRD）。taramanji-cloud-cluster アプリ（default プロジェクト）が持つ
  base/            1 環境ぶん: cloud-api・cloud-gw（Go、backend/cmd/cloud）・console（console/ の画面）・HTTPRoute・NetworkPolicy
  builds/          Web アプリのビルドの名前空間（taramanji-cloud-builds。本番だけ）の枠・通信・権限
  servers/         SSR の Web アプリの名前空間（taramanji-cloud-web。本番だけ）の枠・通信・権限
  workloads/       1 環境ぶんのアプリ用名前空間の枠と囲い（ResourceQuota・LimitRange・NetworkPolicy）
  overlays/
    prod/          platform + app（base）+ workloads + builds + servers + sealed
    stg/ dev/      app（base。ホスト名・環境名だけ変える）+ workloads + sealed
  scripts/seal.sh  SealedSecret を作る
  secrets/         平文の入力（git に入らない）
```

`/taramanji.cloud.v1.*` は cloud-api、それ以外は console（nginx）に送る。

## はじめて動かすとき

1. **トンネル**（1 本を全環境で使う）

   ```sh
   cloudflared tunnel create taramanji-cloud
   cp ~/.cloudflared/<トンネルの ID>.json deploy/cloud/secrets/tunnel-cloud.json
   for h in cloud cloud-stg cloud-dev; do cloudflared tunnel route dns taramanji-cloud $h.taramanji.com; done
   ```

2. **Access**（`taramanji-cloud` アプリを作り、Audience タグを `deploy/cloud/secrets/access.env` に書く）

   ```sh
   python3 deploy/cloudflare/access.py
   ```

3. **Datadog**（prod のメトリクス用。なくてもコンソールはメトリクスなしで動く）
   - API キーを `deploy/cloud/secrets/datadog-api-key` に置く
   - アプリケーションキーは、スコープを `metrics_read` と `timeseries_query` だけにして作り、`deploy/cloud/secrets/datadog-app-key` に置く
   - `deploy/k8s/observability/datadog-values.yaml` を変えたので、Agent を入れ直す（taramanji-cloud-dev・taramanji-cloud-stg を監視から外し、taramanji-cloud・taramanji-cloud-apps のログを送る）

4. **SealedSecret** を作ってコミットする

   ```sh
   deploy/cloud/scripts/seal.sh prod
   deploy/cloud/scripts/seal.sh stg
   deploy/cloud/scripts/seal.sh dev
   ```

5. **DNS の自動登録とストレージ**
   - Cloudflare で API トークンを作る（権限は「ゾーン → DNS → 編集」、対象は taramanji.com だけ）。`deploy/cloud/secrets/cloudflare.env` に書く:
     `CF_DNS_API_TOKEN=...` と `CF_ZONE_ID=...`（ゾーン ID はダッシュボードの概要にある）
   - ストレージのマスターキーは `seal.sh` が環境ごとに 1 回だけ作る（`secrets/storage-master-key-<環境>`。なくすとトークンが変わるので消さない）
   - 共有の PostgreSQL / Redis の管理者のパスワードも `seal.sh` が環境ごとに 1 回だけ作る（`cloud-data-admin`。PostgreSQL は最初の起動のときの値を覚えるので、あとから変えない）
   - どれも 4 の `seal.sh` で SealedSecret になる。`cloud-storage-key`・`cloud-data-admin` がないと、cloud-storage・cloud-postgres・cloud-redis・cloud-ctl の Pod は起動しない

6. **アプリ用のリポジトリ**（関数と API を使うとき。なくてもコンソールのほかの画面は動く）
   - GitHub に private の `JavaLangRuntimeException/taramanji-cloud-apps` を作り、`prod/`・`stg/`・`dev/` に空のファイル（`.gitkeep`）を置く
   - トークン（コンソールが書き、デプロイヤーが読む）: そのリポジトリだけ・Contents の Read and write だけの fine-grained PAT を `deploy/cloud/secrets/apps-repo-token` に置き、4 の `seal.sh` を実行し直す
   - 監視を使うなら、Datadog のアプリケーションキーのスコープに `monitors_read`・`monitors_write` を足し、
     `python3 deploy/cloudflare/uptime/datadog-webhook.py <Worker の URL> <トークンのファイル>` で Webhook を作り、Worker を `npx wrangler deploy` し直す

7. **リリース**: main にマージすると build が `taramanji-cloud`・`taramanji-console` を作り、cd が stg に出す。
   本番は今までどおり `v*` のタグで出る（それまで prod のイメージは `unreleased` で、Pod は起動しない）。

## カナリア（本番）

本番の cloud-api・cloud-gw・console は、taramanji のサービスと同じく Argo Rollouts のカナリアで入れ替える（`overlays/prod/app/rollouts.yaml`）。

- `v*` のタグで新しい版が来ると、2 台のうち 1 台だけを新しい版にして止まる。rollouts.taramanji.com の画面で namespace を `taramanji-cloud` にして Promote すると、全部入れ替わる
- cloud-api は、その間ずっと Datadog で新しい版の 5xx 率を見て、5% を超えたら自動で元に戻す（AnalysisTemplate `cloud-canary-health`）
- cloud-gw は関数の応答（関数自身の 5xx・起動待ち）をそのまま返すので自動判定はしない。console は APM がないので手動の判定だけ
- 振り分けは Pod の数の比（HTTPRoute の重みは使わない）
- cloud-ctl（1 台・Recreate）、cloud-queue（1 台ずつ入れ替え）、cloud-storage・cloud-postgres・cloud-redis（StatefulSet）、関数（taramanji-cloud-fn-*）はカナリアにしない
- stg・dev はカナリアにしない（Rollout で 1 台ずつ入れ替えるだけ。taramanji の stg・dev と同じ。`components/nonprod`）

## CI / CD

- build: `backend/` の Go の変更で `cloud`、`console/` の変更で `console` のイメージを作る（`deploy/k8s/scripts/changed-services.py`）
- cd: PR → taramanji-cloud-dev（dev は 1 つだけ。1 台にして出し、PR を閉じると 0 台に戻す）、main → taramanji-cloud-stg、タグ → taramanji-cloud（prod）。
  版を書き換えるのは `deploy/k8s/scripts/set-version.sh`（cloud・console は `deploy/cloud/overlays/` を書き換える）
- lint: 3 環境のマニフェストを kubeconform で確かめ、console の生成コード・型・lint を見る。test: console の vitest
