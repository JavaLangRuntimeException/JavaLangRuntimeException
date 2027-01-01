import type { ReactNode } from "react";
import type { ServiceId } from "@/lib/nav";
import { FlowScene } from "@/components/Flow";
import { ArchitectureDiagram, C, Code, H2, Note, P, Steps, Table, To, UL } from "@/components/Doc";

export type Article = {
  slug: string;
  title: string;
  /** 一覧に出す 1〜2 文 */
  summary: string;
  /** 読む・手を動かす目安（分） */
  minutes: number;
  /** 一覧のアイコン */
  icon: ServiceId;
  kind: "concept" | "tutorial" | "reference";
  /** ページ内の見出し（右の目次） */
  toc: { id: string; label: string }[];
  body: () => ReactNode;
};

const cdnHost = <C>&lt;名前&gt;-cdn-cloud.taramanji.com</C>;
const apiHost = <C>&lt;名前&gt;-apigw-cloud.taramanji.com</C>;
const storageHost = <C>&lt;バケット&gt;-storage-cloud.taramanji.com</C>;

export const articles: Article[] = [
  {
    slug: "overview",
    title: "taramanji cloud のしくみ",
    summary: "何ができて、リクエストがどこを通り、設定がどこに保存されるか。最初に読むページです。",
    minutes: 5,
    icon: "guide",
    kind: "concept",
    toc: [
      { id: "what", label: "何ができるか" },
      { id: "flow", label: "リクエストの流れ" },
      { id: "entry", label: "入口ごとのログイン" },
      { id: "yaml", label: "設定は YAML で残る" },
      { id: "env", label: "環境（本番・stg・dev）" },
      { id: "names", label: "名前と URL" },
    ],
    body: () => (
      <>
        <H2 id="what">何ができるか</H2>
        <P>
          taramanji cloud は、家の Mac mini の上で動く、自分専用の小さなクラウドです。AWS の Lambda・API Gateway・S3・CloudFront・RDS・DynamoDB・ElastiCache
          ・IAM ロール・Cognito・Amplify Hosting・Route 53・SQS・EventBridge Scheduler・CloudWatch Logs・Data Firehose にあたるものを、このコンソールから作れます。
        </P>
        <Table
          rows={[
            ["サービス", "AWS でいうと", "できること"],
            [<To to="/functions">関数</To>, "Lambda", "コンテナイメージを、リクエストが来たときだけ動かす"],
            [<To to="/apis">API Gateway</To>, "API Gateway", "ホスト名とパスを、関数に結びつけて公開する"],
            [<To to="/storage">ストレージ</To>, "S3", "ファイルを置くバケット"],
            [<To to="/cdn">CDN</To>, "CloudFront", "バケットや API Gateway を出し、Cloudflare にキャッシュさせる。自分だけか公開かを選べる"],
            [<To to="/webapps">Web アプリ</To>, "Amplify Hosting", "GitHub のブランチを、push のたびにビルドして配る（SSR も）"],
            [<To to="/domains">サブドメイン</To>, "Route 53", "taramanji.com のサブドメインを、上のどれかに向ける"],
            [<To to="/queues">キュー</To>, "SQS", "メッセージをためて、関数を順番に呼ぶ"],
            [<To to="/rds">RDS</To>, "RDS", "PostgreSQL のデータベースを切り出して、関数につなぐ。スナップショットも取れる"],
            [<To to="/dynamodb">DynamoDB</To>, "DynamoDB", "キーで引くテーブル。AWS の SDK がそのまま使える"],
            [<To to="/elasticache">ElastiCache</To>, "ElastiCache", "Redis を切り出して、関数につなぐ"],
            [<To to="/roles">IAM Roles</To>, "IAM", "関数が、どのテーブル・バケット・データベースに何をしてよいかを決める"],
            [<To to="/cognito">Cognito</To>, "Cognito", "アプリの利用者を登録させ、ログインさせる"],
            [<To to="/scheduler">EventBridge Scheduler</To>, "EventBridge Scheduler", "決まった時刻や間隔で、関数を呼ぶ"],
            [<To to="/logs">CloudWatch Logs</To>, "CloudWatch Logs", "関数の出力を集めて、さがす"],
            [<To to="/firehose">Data Firehose</To>, "Data Firehose", "記録をためて、まとめてバケットに置く"],
          ]}
        />
        <P>1 つのアプリは、1 つのリポジトリから作るイメージを 1 つの関数で動かし、1 つのホスト名で公開する、という単位を想定しています。</P>

        <H2 id="flow">リクエストの流れ</H2>
        <FlowScene name="request" />
        <P>裏側まで含めると、次のようになっています。</P>
        <ArchitectureDiagram />
        <UL>
          <li>
            利用者は CDN（{cdnHost}）・API Gateway（{apiHost}）・公開バケット（{storageHost}）にアクセスします。Cloudflare が証明書と DNS を受け持ち、トンネルで家のクラスターに届けます。
          </li>
          <li>
            API Gateway（<C>cloud-gw</C>）が、その名前の API か CDN の設定を見て、渡し先の関数かバケットを決めます。CDN の元が API のときは、その API のホスト名で入口（Envoy）に渡し直すので、API のルート・認証・CORS がそのまま効きます。
          </li>
          <li>関数が 0 台なら、ここで 1 台に起こしてから渡します。しばらくリクエストが来なければ、また 0 台に戻します。</li>
          <li>
            関数は 1 つずつ別の namespace で動き、つないだデータベースとバケットだけを使えます。ほかの関数の中身、taramanji.com のサービス、家の LAN
            には届きません。
          </li>
        </UL>
        <H2 id="entry">入口ごとのログイン</H2>
        <P>ホスト名はサービスごとに分かれていて、ログインが要るかどうかも入口で決まります（AWS で CloudFront は署名付き、API Gateway・S3 は単体で使えるのと同じ考え方）。</P>
        <Table
          rows={[
            ["入口", "ホスト名", "ログイン", "向いている使い方"],
            ["コンソール", <C>cloud.taramanji.com</C>, "あり（自分だけ）", "管理"],
            ["CDN", cdnHost, "あり（自分だけ）", "自分だけのアプリ。画面と /api をパスごとの元でまとめる"],
            ["API Gateway", apiHost, "あり（自分だけ）", "API を単体で使う。ブラウザ以外からは cloudflared access curl"],
            ["CDN（公開）", <C>&lt;名前&gt;-edge-cloud.taramanji.com</C>, "なし（誰でも）", "人に見せるもの。公開を選んだ CDN だけ"],
            ["API Gateway（公開）", <C>&lt;名前&gt;-api-cloud.taramanji.com</C>, "なし（API キーは付けられる）", "Webhook、ほかの人や CI が呼ぶ API。公開を選んだ API だけ"],
            ["Web アプリ", <C>&lt;ブランチ&gt;--&lt;名前&gt;-cdn-cloud.taramanji.com</C>, "あり（自分だけ）", "作っている途中のサイト、自分用の画面"],
            ["Web アプリ（公開）", <C>&lt;ブランチ&gt;--&lt;名前&gt;-web-cloud.taramanji.com</C>, "なし（誰でも）", "人に見せるサイト。公開を選んだブランチだけ"],
            ["公開バケット", storageHost, "なし（誰でも）", "画像やサイトの配信。公開をオンにしたバケットだけ"],
            ["サブドメイン", <C>&lt;ラベル&gt;.taramanji.com</C>, "選べる", "覚えやすい名前で出す"],
          ]}
        />
        <Note kind="warn" title="公開したものは、誰でも届きます">
          公開を選んだバケット・CDN・API・Web アプリは、URL を知っている人なら誰でも使えます（ファイルの一覧は出ません）。秘密のファイルは置かないでください。
          公開していないものは、開くと Google のログインが出て、管理者のアカウントだけが通ります。ブラウザ以外から呼ぶときは <C>cloudflared access curl</C> を使います。
        </Note>

        <H2 id="yaml">設定は YAML で残る</H2>
        <P>
          コンソールで作ったものは、すべて Kubernetes の YAML として、リポジトリ <C>JavaLangRuntimeException/taramanji-cloud-apps</C> にコミットされます。
          クラスターに入れるのはコントローラー（デプロイヤー）で、15 秒ごとにリポジトリを見て入れます。Argo CD では入れませんが、Argo CD の画面では関数ごとの Pod が動いているかを見られます（<C>taramanji-cloud-fn-&lt;名前&gt;</C>。見るだけ）。入れた結果は各画面の「デプロイ」と、Console Home の「デプロイ」で見られます。
        </P>
        <UL>
          <li>変更の履歴が git に残り、いつでも前の版に戻せます。</li>
          <li>YAML を手で書いて push しても、コンソールで作ったものと同じように扱われます。</li>
          <li>
            各画面の「YAML」タブで、保存される YAML を確かめたり、直接直したりできます。詳しくは <To to="/guide/yaml">YAML で管理する</To>。
          </li>
        </UL>

        <H2 id="env">環境（本番・stg・dev）</H2>
        <P>
          コンソールは環境ごとに 1 つずつあり、右上のバッジで、今どの環境にいるかがわかります。アプリ（関数・API・CDN・バケット・データベース）を作れるのは本番だけです。
          stg・dev は taramanji cloud そのもの（コンソール・API Gateway など）を試すための環境で、アプリは置きません。
        </P>
        <Table
          rows={[
            ["環境", "コンソール", "公開する URL", "監視（Datadog）"],
            ["本番", <C>cloud.taramanji.com</C>, <C>&lt;名前&gt;-cdn / -apigw / -storage-cloud.taramanji.com</C>, "あり"],
            ["stg", <C>cloud-stg.taramanji.com</C>, "なし（アプリは本番だけ）", "なし"],
            ["dev", <C>cloud-dev.taramanji.com</C>, "なし（アプリは本番だけ）", "なし"],
          ]}
        />

        <H2 id="names">名前と URL</H2>
        <P>
          名前は英小文字で始め、英小文字・数字・ハイフンで 40 文字までです。あとから変えられません。名前はホスト名の先頭になります（<C>&lt;名前&gt;-cdn-cloud</C>・
          <C>&lt;名前&gt;-apigw-cloud</C>・<C>&lt;バケット&gt;-storage-cloud</C>）。API と CDN は同じ名前を使えません。DNS は作ったとき（バケットは公開したとき）に自動で登録され、消すと削除されます。
        </P>
      </>
    ),
  },
  {
    slug: "first-function",
    title: "はじめての関数を公開する",
    summary: "コンテナイメージから関数を作り、API Gateway で URL を付けて、ブラウザから呼ぶまで。",
    minutes: 10,
    icon: "functions",
    kind: "tutorial",
    toc: [
      { id: "image", label: "1. イメージを用意する" },
      { id: "function", label: "2. 関数を作る" },
      { id: "api", label: "3. API で公開する" },
      { id: "call", label: "4. 呼んでみる" },
      { id: "auth", label: "5. API キーと CORS" },
      { id: "cold", label: "0 台からの起動について" },
    ],
    body: () => (
      <>
        <H2 id="image">1. イメージを用意する</H2>
        <P>
          関数は、HTTP を受けるコンテナイメージです。言語は何でもかまいません。決まったポートで HTTP を受け、<C>GET</C> などのリクエストに応えるだけです。
          イメージは公開されているもの（GitHub の Packages を public にしたものなど）を使います。
        </P>
        <Code lang="Node.js（server.js）">{`
import http from "node:http";

http
  .createServer((req, res) => {
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ hello: "taramanji cloud", path: req.url }));
  })
  .listen(8080);
`}</Code>
        <Code lang="Dockerfile">{`
FROM node:24-alpine
WORKDIR /app
COPY server.js .
USER node
EXPOSE 8080
CMD ["node", "server.js"]
`}</Code>
        <Note title="起動が速いほど、最初のリクエストが速く返ります">
          関数は使われていないとき 0 台なので、最初のリクエストはコンテナの起動を待ちます。小さなイメージ（alpine・distroless など）にすると待ち時間が短くなります。
        </Note>

        <H2 id="function">2. 関数を作る</H2>
        <Steps>
          <li>
            <To to="/functions">関数</To> を開き、「関数を作る」を押します。
          </li>
          <li>
            名前（例: <C>hello</C>）、イメージ（例: <C>ghcr.io/&lt;owner&gt;/hello:v1</C>）、ポート（例: <C>8080</C>）を入れます。
          </li>
          <li>
            インスタンスタイプを選びます。まずは <C>t1.small</C>（0.1 CPU / 128 MiB）で十分です。足りなければあとから上げられます。
          </li>
          <li>「作る」を押します。YAML がリポジトリにコミットされ、1 分ほどで状態が「待機中（0 台）」になります。</li>
        </Steps>

        <H2 id="api">3. API で公開する</H2>
        <P>関数を作っただけでは、外からは呼べません。API Gateway でホスト名を付けます。</P>
        <Steps>
          <li>
            <To to="/apis">API Gateway</To> を開き、「API を作る」を押します。
          </li>
          <li>
            名前（例: <C>hello</C>）を入れます。<C>https://hello-apigw-cloud.taramanji.com</C> で呼べるようになります（ログインあり）。
          </li>
          <li>
            ルートは最初から <C>/ → hello</C> が入っています。そのまま「作る」を押します。DNS も自動で登録されます。
          </li>
        </Steps>
        <P>
          パスごとに別の関数へ渡すこともできます。たとえば <C>/api → api</C> と <C>/ → web</C> にすると、<C>/api</C> で始まるリクエストだけが api に、
          それ以外は web に行きます（長いパスが先に当たります）。
        </P>

        <H2 id="call">4. 呼んでみる</H2>
        <P>
          ブラウザで <C>https://hello-apigw-cloud.taramanji.com/</C> を開きます。API Gateway は Cloudflare Access の後ろにあるので、最初に Google のログインが出ます。
          ターミナルから呼ぶときは <C>cloudflared access curl</C> を使います（最初の 1 回はブラウザでログインします）。
        </P>
        <Code lang="sh">{`cloudflared access curl https://hello-apigw-cloud.taramanji.com/`}</Code>
        <P>
          最初の 1 回は関数の起動を待つので、数秒かかります。2 回目からはすぐ返ります。関数の画面で、状態が「実行中」に変わるのを確かめてください。
        </P>
        <Note kind="warn" title="外部のサービスからは呼べません">
          API Gateway はログインの後ろにあるので、GitHub や Stripe などの Webhook は届きません（Access のサービストークンが要ります）。
          自分だけが使うなら、API を「API キー」にして、ブラウザからは CDN の「パスごとの元」で <C>/api</C> をこの API に向けてください。CDN（ログイン済み）を通ったリクエストには API キーが要りません（<To to="/guide/static-site">静的なサイトをバケットと CDN で配る</To>）。
        </Note>

        <H2 id="auth">5. API キーと CORS</H2>
        <P>API Gateway はログインの後ろにありますが、さらにキーを求めることもできます。API の画面の「認証」を「API キー」にします（AWS の API Gateway の API キーと同じ考え方）。</P>
        <Steps>
          <li>API の画面で「認証」を「API キー」にして保存します。</li>
          <li>
            下の「API キー」で名前（例: <C>ci</C>）を入れて「キーを作る」を押します。<C>tck_</C> で始まるキーが 1 回だけ出るので、コピーします（あとから見ることはできません）。
          </li>
          <li>呼ぶときに、ヘッダー <C>x-api-key</C> でキーを送ります。</li>
        </Steps>
        <Code lang="sh">{`curl -H "x-api-key: tck_..." https://hello-apigw-cloud.taramanji.com/`}</Code>
        <UL>
          <li>キーが違う・ないときは、API Gateway が関数を起こさずに 401 を返します。</li>
          <li>
            通ったときは、キーの名前が <C>X-Api-Key-Name</C> で関数に届きます（キーそのものは届きません）。YAML にはキーのハッシュだけが残ります。
          </li>
          <li>キーは 5 個まで。入れ替えるときは、新しいキーを作って呼ぶ側を変えてから、古いキーを消します。</li>
          <li>ブラウザの JavaScript に書いたキーは誰でも見られます。ブラウザから呼ぶ API の利用者の確認は、関数側（ログインなど）で行ってください。</li>
        </UL>
        <P>
          ほかのホスト名の画面（公開バケットの <C>https://site-storage-cloud.taramanji.com</C> など）からブラウザで呼ぶときは、「CORS」に画面のオリジンを書きます。
          API Gateway が <C>Access-Control-Allow-Origin</C> を返し、プリフライト（<C>OPTIONS</C>）にも関数を起こさずに答えます。
        </P>

        <H2 id="cold">0 台からの起動について</H2>
        <UL>
          <li>5 分リクエストが来ないと、関数は 0 台に戻ります。メモリと CPU は、ほかの関数や taramanji.com に回ります。</li>
          <li>0 台のときのリクエストは、起動を最長 60 秒待ちます。間に合わなければ 503 を返します。</li>
          <li>今は 1 つの関数につき 1 台までです。負荷に合わせて台数は増えません。</li>
          <li>関数には、利用者が見ているホスト名（Host ヘッダー）と、<C>X-Forwarded-For</C> などがそのまま届きます。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "static-site",
    title: "静的なサイトをバケットと CDN で配る",
    summary: "ビルドしたファイルをバケットに置き、CDN でホスト名とキャッシュを付けて公開します。SPA にも対応します。",
    minutes: 8,
    icon: "cdn",
    kind: "tutorial",
    toc: [
      { id: "bucket", label: "1. バケットを作る" },
      { id: "upload", label: "2. ファイルを置く" },
      { id: "cdn", label: "3. CDN を作る" },
      { id: "paths", label: "4. API を同じホスト名にまとめる" },
      { id: "domain", label: "5. 公開する・サブドメインを付ける" },
      { id: "cache", label: "キャッシュのしくみ" },
      { id: "purge", label: "キャッシュの消去" },
    ],
    body: () => (
      <>
        <FlowScene name="staticSite" />
        <H2 id="bucket">1. バケットを作る</H2>
        <Steps>
          <li>
            <To to="/storage">ストレージ</To> を開き、「バケットを作る」を押します。
          </li>
          <li>
            名前（例: <C>site</C>）を入れて「作る」を押します。1 分ほどで状態が「使用可能」になります。
          </li>
        </Steps>

        <H2 id="upload">2. ファイルを置く</H2>
        <P>
          バケットの名前を押して開き、ビルドしたフォルダー（<C>dist</C> など）の中身を、枠にドラッグ&ドロップします。フォルダーの中の構造のまま、今いるフォルダーの下に置かれます。
          「ファイルを選ぶ」「フォルダーを選ぶ」でも置けます。<C>index.html</C> が一番上に来るように置いてください。1 つのファイルは 1 GiB までです。
        </P>
        <Note>
          <C>.</C> で始まるファイル（<C>.env</C>・<C>.git/</C>・<C>.DS_Store</C> など）は置きません（<C>.well-known/</C> だけは置きます）。秘密のファイルを公開バケットに置き間違えないためです。
        </Note>

        <H2 id="cdn">3. CDN を作る</H2>
        <Steps>
          <li>
            <To to="/cdn">CDN</To> を開き、「CDN を作る」を押します。
          </li>
          <li>
            名前（例: <C>www</C>）を入れ、元に「バケット」と <C>site</C> を選びます。
          </li>
          <li>
            画面側でルーティングするサイト（React Router など）なら、「ファイルがないパスに index.html を返す（SPA）」に印を付けます。
          </li>
          <li>キャッシュの長さを選び、「作る」を押します。</li>
        </Steps>
        <P>
          <C>https://www-cdn-cloud.taramanji.com</C> でサイトが見られます（ログインあり）。<C>/</C> で終わるパスは、その下の <C>index.html</C> を返します。
        </P>
        <Note title="誰にでも見せるサイトなら">
          CDN を作らずに、バケットの画面で「公開する」を押す方法もあります。<C>https://site-storage-cloud.taramanji.com/</C> で、ログインなしで配られます（5 分キャッシュ。SPA の設定はありません）。
        </Note>

        <H2 id="paths">4. API を同じホスト名にまとめる（パスごとの元）</H2>
        <P>
          画面（バケット）と API（API Gateway）を、同じ <C>https://www-cdn-cloud.taramanji.com</C> から出せます。CloudFront の behavior と同じ考え方で、パスごとに元を分けます。
          同じホスト名なので、画面から <C>fetch("/api/...")</C> と呼ぶだけで、Cloudflare Access のログインもそのまま使えます（別のホスト名にすると、ログインの Cookie が届きません）。
        </P>
        <Steps>
          <li>CDN の編集画面の「パスごとの元」で「パスを足す」を押します。</li>
          <li>
            パスに <C>/api</C> を入れ、元に「API」と使う API を選びます。キャッシュは「キャッシュしない」にします。
          </li>
          <li>「保存」を押します。15 秒ほどで、<C>/api</C> で始まるパスだけが API に届き、API のルートで関数に渡ります。</li>
        </Steps>
        <UL>
          <li>長いパスが先に当たります。どれにも当たらないパスは、既定の元（上の「元」）に行きます。</li>
          <li>
            パスはそのまま元に渡ります。<C>/api/users</C> なら、API にも <C>/api/users</C> が届きます（<C>/api</C> は取り除きません）。
          </li>
          <li>
            ログインの要る CDN を通ったリクエストには、API キーは要りません（API Gateway が、CDN から来たことを署名で確かめます）。公開の CDN を通ったものと、API の URL に直接来たものには、API の設定どおり API キーを求めます。
          </li>
          <li>関数には、ログインした人の JWT（<C>Cf-Access-Jwt-Assertion</C>）と、CDN のホスト名（<C>X-Forwarded-Host</C>）が届きます。</li>
          <li>既定のほかに 15 個まで足せます。行ごとに、元・キャッシュの長さ・SPA を決められます。</li>
        </UL>

        <H2 id="domain">5. 公開する・サブドメインを付ける</H2>
        <P>
          CDN の編集画面の「見られる人」を「公開」にすると、ログインなしの <C>&lt;名前&gt;-edge-cloud.taramanji.com</C> が増えます。<C>https://shop.taramanji.com</C> のような名前を付けるときは、<To to="/domains">Domains</To> で CDN に向けます。API・Web アプリ・公開バケットにも同じように向けられます。
        </P>
        <UL>
          <li>サブドメインごとに「自分だけ」か「公開」を選べます。公開のサブドメインは、公開しているものにだけ向けられます。</li>
          <li>「自分だけ」なら、先に Cloudflare Access に登録してから DNS を作ります。ログインなしで見える瞬間はありません。</li>
          <li>使えるのは <C>&lt;ラベル&gt;.taramanji.com</C>（1 階層）だけです。www・gws・stg・cloud など、taramanji.com が使っている名前や、ほかの DNS レコードがある名前は使えません。</li>
          <li>サブドメインが向いているあいだは、向いている先を消せません。先にサブドメインを変えてください。</li>
        </UL>

        <H2 id="cache">キャッシュのしくみ</H2>
        <UL>
          <li>
            CDN は応答に <C>Cache-Control: public, max-age=&lt;秒&gt;</C> を付けます。キャッシュするのは Cloudflare のエッジです。
          </li>
          <li>Cloudflare の既定では、画像・CSS・JS などの拡張子だけがキャッシュされ、HTML はキャッシュされません。</li>
          <li>ないパスの 404 はキャッシュさせません。あとからファイルを置けば、すぐ見えます。</li>
          <li>
            ファイル名にハッシュが付くビルド（Vite など）なら、長め（1 日〜1 年）にして問題ありません。同じ名前で中身を変えるなら、短め（5 分）にします。
          </li>
        </UL>
        <H2 id="purge">キャッシュの消去</H2>
        <UL>
          <li>
            ファイルを置き直したとき・消したとき、バケットの公開をやめたとき、CDN を保存したとき・消したときは、Cloudflare のエッジのキャッシュを自動で消します。
          </li>
          <li>今すぐ全部消したいときは、バケットの画面か CDN の編集画面の「キャッシュを消す」を押します。</li>
          <li>
            消せるのは Cloudflare に残った分だけです。ブラウザが持っている分は、キャッシュの長さが切れるまで見えることがあります（確かめるときはシークレットウィンドウで開きます）。
          </li>
          <li>Cloudflare の無料プランでは、ホスト名ごとの消去は 1 分に 5 回までです。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "web-app",
    title: "GitHub のサイトを push で公開する",
    summary: "リポジトリとブランチを選ぶと、push のたびにビルドして URL に出す。だれに見せるかはブランチごとに選べます。",
    minutes: 10,
    icon: "webapps",
    kind: "tutorial",
    toc: [
      { id: "what", label: "何をしてくれるか" },
      { id: "create", label: "1. Web アプリを作る" },
      { id: "ssr", label: "サーバーで動かす（SSR）" },
      { id: "visibility", label: "2. だれに見せるか選ぶ" },
      { id: "build", label: "3. ビルドを見る" },
      { id: "rollback", label: "前のビルドに戻す" },
      { id: "backend", label: "API とつなぐ" },
      { id: "private", label: "非公開のリポジトリ" },
      { id: "how", label: "しくみ" },
      { id: "cannot", label: "できないこと" },
    ],
    body: () => (
      <>
        <H2 id="what">何をしてくれるか</H2>
        <P>
          AWS の Amplify Hosting にあたります。GitHub のブランチを 30 秒ごとに見て、新しいコミットがあればビルドし、成功したら URL の中身を切り替えます。失敗したときは、前のビルドを出し続けます。
          React・Vue（Vite）・Astro・Next.js の静的書き出しなど、ファイルに書き出せるサイトと素の HTML のほか、Next.js・Nuxt・SvelteKit のようにサーバーで動かすもの（SSR）も置けます。
        </P>
        <FlowScene name="webApp" />

        <H2 id="create">1. Web アプリを作る</H2>
        <Steps>
          <li>
            <To to="/webapps">Web Apps</To> を開き、「Web アプリを作る」を押します。
          </li>
          <li>
            名前（例: <C>shop</C>）と、GitHub のリポジトリ（<C>owner/name</C>）を入れます。
          </li>
          <li>ブランチの名前を確かめて「作る」を押します。ビルドの欄は、空のままで動くことがほとんどです。</li>
        </Steps>
        <P>
          1 つのリポジトリにアプリがいくつかあるときは、「アプリの場所」にそのディレクトリを入れます。画面側でルーティングしないサイト（Astro など）では、「SPA」を外してください。
        </P>

        <H2 id="ssr">サーバーで動かす（SSR）</H2>
        <P>「動かし方」を「サーバー（SSR）」にすると、ビルドしたものを Node.js で動かします。Next.js の standalone、Nuxt などの <C>.output</C>、<C>package.json</C> の <C>start</C> は自動で見つけます。</P>
        <UL>
          <li>新しいサーバーが動き始めてから切り替えます。起動しなければ、そのビルドは「失敗」になり、前のものを出し続けます。</li>
          <li>リクエストがしばらくないと 0 台になり、次のリクエストで起きます。そのときは数秒待ちます。</li>
          <li>「つなぐ」で選んだデータベース・バケット・キューの接続先が、動いているサーバーの環境変数に入ります。ビルドのあいだは使えません。</li>
          <li>自分で書いたサーバーは、環境変数 <C>PORT</C> のポートで待ち受けてください。ファイルに書いたものは残りません。</li>
        </UL>

        <H2 id="visibility">2. だれに見せるか選ぶ</H2>
        <Table
          rows={[
            ["選び方", "URL", "見られる人"],
            ["自分だけ（はじめの設定）", <C>main--shop-cdn-cloud.taramanji.com</C>, "ログインした管理者だけ"],
            ["公開（上の URL に加えて）", <C>main--shop-web-cloud.taramanji.com</C>, "URL を知っている人はだれでも"],
          ]}
        />
        <P>ブランチごとに選べます。たとえば main は公開、作っている途中のブランチは自分だけ、とできます。あとから切り替えられます。公開をやめると、公開の URL だけが使えなくなります。短い名前を付けたいときは、<To to="/domains">Domains</To> でブランチに向けます。</P>

        <H2 id="build">3. ビルドを見る</H2>
        <P>
          Web アプリの名前を押すと、ビルドの一覧とログが出ます。ビルドは 1 つずつ動くので、ほかが動いているあいだは「待っています」になります。待っているあいだに次の push が来たら、古いほうは飛ばします。
        </P>

        <H2 id="rollback">前のビルドに戻す</H2>
        <P>
          一覧の「これに戻す」を押すと、ビルドし直さずに、そのビルドに戻ります。戻したブランチは、そのビルドに固定されます。新しい push でビルドはしますが、切り替わりません。「固定をやめて最新にする」で元の動きに戻ります。
        </P>

        <H2 id="backend">API とつなぐ</H2>
        <P>
          サーバーの処理は <To to="/guide/first-function">関数</To> と API で作り、「API に渡すパス」で <C>/api</C> などをその API に向けます。画面と同じホスト名なので、CORS の設定は要りません。
        </P>
        <Note kind="warn" title="公開したサイトの API も、だれでも呼べます">
          公開したブランチの <C>/api</C> は、ログインなしで届きます。呼ばせたくない API は API キーを付けるか、つながないでください。API キーを画面の中に書くと、だれでも読めます。
        </Note>

        <H2 id="private">非公開のリポジトリ</H2>
        <Steps>
          <li>GitHub で fine-grained personal access token を作ります。対象はそのリポジトリだけ、権限は Contents の Read-only だけにします。</li>
          <li>
            <To to="/secrets">Secrets Manager</To> に、そのトークンを入れたシークレットを作ります。
          </li>
          <li>Web アプリの「リポジトリのトークン」で、それを選びます。</li>
        </Steps>
        <Note kind="warn" title="ビルドに渡した値は、サイトに埋め込まれることがあります">
          環境変数もシークレットも、ビルドがファイルに書き込めば、サイトを見られる人が読めます。<C>VITE_</C> や <C>NEXT_PUBLIC_</C> で始まる名前は、必ず埋め込まれるものと考えてください。
        </Note>

        <H2 id="how">しくみ</H2>
        <UL>
          <li>
            定義は <C>&lt;環境&gt;/webapps/&lt;名前&gt;.yaml</C> の <C>WebApp</C>、1 回分のビルドは <C>WebAppBuild</C> です。どちらも Kubernetes に足した独自の種類（CRD）で、コントローラーの中のオペレーターが見ています。
          </li>
          <li>ビルドは Job で、取得 → ビルド → 配置の 3 段に分かれます。リポジトリのトークンは取得だけ、置き場のトークンは配置だけが持ち、ビルドのコマンド（と npm の依存）には渡りません。</li>
          <li>できたファイルはビルドごとに別の場所に置き、URL の向き先（HTTPRoute）を変えて切り替えます。切り替えの途中で、新旧のファイルが混ざりません。</li>
        </UL>

        <H2 id="cannot">できないこと</H2>
        <UL>
          <li>サーバーは Node.js だけで、1 つのブランチに 1 台です。ほかの言語は、コンテナにして関数で動かしてください。</li>
          <li>GitHub のほかからは取り込めません。手元のファイルを置くだけなら、<To to="/guide/static-site">バケットと CDN</To> を使ってください。</li>
          <li>プルリクエストごとのプレビューは自動では作りません。見たいブランチを足してください。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "queue",
    title: "ファイルを置いたら関数を動かす",
    summary: "バケット → キュー → 関数 → キュー → 関数 とつなぎ、失敗したときにやり直すまで。",
    minutes: 10,
    icon: "queues",
    kind: "tutorial",
    toc: [
      { id: "why", label: "キューは何のためか" },
      { id: "create", label: "1. キューを作る" },
      { id: "function", label: "2. 関数で受け取る" },
      { id: "chain", label: "3. 次の関数に渡す" },
      { id: "fail", label: "失敗したとき" },
      { id: "pull", label: "自分で取り出す" },
      { id: "care", label: "気をつけること" },
    ],
    body: () => (
      <>
        <H2 id="why">キューは何のためか</H2>
        <P>
          キューは、メッセージをためておく場所です。入れる側は、すぐに次のことができます。受け取る側の関数は、自分のペースで 1 つずつ処理します。関数が失敗しても、メッセージは残っているのでやり直せます。AWS の SQS にあたります。
        </P>
        <FlowScene name="queue" />

        <H2 id="create">1. キューを作る</H2>
        <Steps>
          <li>
            <To to="/queues">Queues</To> を開き、「キューを作る」を押します。名前は、例えば <C>uploads</C> にします。
          </li>
          <li>「バケットの変更を入れる」でバケットを足します。「始まり」を <C>img/</C> にすると、そのフォルダーのファイルだけになります。</li>
          <li>「呼ぶ関数」で、動かしたい関数を選びます。</li>
        </Steps>

        <H2 id="function">2. 関数で受け取る</H2>
        <P>ファイルを置くと、関数にこの JSON が <C>POST</C> で届きます。2xx を返すと終わりで、メッセージは消えます。</P>
        <Code lang="json">{`{"event":"created","bucket":"in","key":"img/a.png","size":5120,"at":"2027-01-01T03:07:53Z"}`}</Code>
        <P>
          この呼び出しはクラスターの中だけを通ります。関数を API Gateway で外に出す必要はありません。キューから来たかどうかは <C>X-Cloud-Event</C> で分かります（外から同じヘッダーを付けても届きません）。ファイルの中身を読むには、関数の「つなぐ」でバケットもつなぎます。
        </P>

        <H2 id="chain">3. 次の関数に渡す</H2>
        <P>もう 1 つキュー（例: <C>results</C>）を作り、次の関数を呼ぶようにします。はじめの関数の「つなぐ」で <C>results</C> を選ぶと、入れるための URL とトークンが環境変数に入ります。</P>
        <Code lang="js">{`await fetch(process.env.QUEUE_RESULTS_URL, {
  method: "POST",
  headers: { Authorization: "Bearer " + process.env.QUEUE_RESULTS_TOKEN, "Content-Type": "application/json" },
  body: JSON.stringify({ key, width }),
});`}</Code>

        <H2 id="fail">失敗したとき</H2>
        <UL>
          <li>関数が 2xx のほかを返すか、「処理を待つ秒数」を過ぎると、少し間をあけてやり直します。間は、失敗するたびに長くなります（5 秒から 15 分まで）。</li>
          <li>「あきらめる回数」だけ失敗したら、「失敗したメッセージ」に移ります。理由も残ります。関数を直してから「全部やり直す」を押してください。</li>
          <li>メモリの枠が足りなくて関数を起こせなかったときは、失敗に数えません。空くまで待ちます。</li>
        </UL>

        <H2 id="pull">自分で取り出す</H2>
        <P>「呼ぶ関数」を選ばなければ、つないだ関数や Web アプリが、好きなときに取り出せます。使い方はキューの画面の「関数・Web アプリから使う」にあります。</P>

        <H2 id="care">気をつけること</H2>
        <UL>
          <li>同じメッセージが 2 回届くことがあります。<C>X-Cloud-Message-Id</C> を見るなどして、2 回処理しても困らないようにしてください。</li>
          <li>順番どおりに届くとは限りません。</li>
          <li>受け取ったバケットと同じバケットにファイルを書くと、そのファイルでまた呼ばれます。書く先は別のバケットにしてください。</li>
          <li>メッセージは 256 KiB までです。大きなものはバケットに置き、名前だけを入れます。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "dynamodb",
    title: "ロールを付けて DynamoDB を使う",
    summary: "テーブルとロールを作り、関数から AWS の SDK で読み書きするまで。鍵は使いません。",
    minutes: 8,
    icon: "tables",
    kind: "tutorial",
    toc: [
      { id: "table", label: "1. テーブルを作る" },
      { id: "role", label: "2. ロールを作る" },
      { id: "attach", label: "3. 関数に付ける" },
      { id: "code", label: "4. SDK で使う" },
      { id: "how", label: "鍵なしで使えるしくみ" },
      { id: "limits", label: "AWS との違い" },
    ],
    body: () => (
      <>
        <FlowScene name="role" />
        <H2 id="table">1. テーブルを作る</H2>
        <P>
          <To to="/dynamodb">DynamoDB</To> で「テーブルを作る」を押し、名前（例: <C>orders</C>）とキーを決めます。キーは項目を見分ける属性です。ユーザーごとに注文を並べたいなら、パーティションキーを <C>user</C>（文字列）、ソートキーを <C>no</C>（数）にします。
        </P>

        <H2 id="role">2. ロールを作る</H2>
        <P>
          <To to="/roles">IAM Roles</To> で「ロールを作る」を押し、<C>orders</C> を「読む」「書く」ことを許します。書いていないことは、できません。
        </P>

        <H2 id="attach">3. 関数に付ける</H2>
        <P>
          <To to="/functions">関数</To>の設定の「ロール」で選んで保存します。
        </P>

        <H2 id="code">4. SDK で使う</H2>
        <P>コードに、URL も鍵も書きません。AWS で動かすときと同じです。</P>
        <Code lang="js">{`import { DynamoDBClient } from "@aws-sdk/client-dynamodb";
import { DynamoDBDocumentClient, PutCommand, QueryCommand } from "@aws-sdk/lib-dynamodb";

const db = DynamoDBDocumentClient.from(new DynamoDBClient({}));

await db.send(new PutCommand({ TableName: "orders", Item: { user: "a", no: 1, total: 1200 } }));
const { Items } = await db.send(new QueryCommand({
  TableName: "orders",
  KeyConditionExpression: "#u = :u",
  ExpressionAttributeNames: { "#u": "user" },
  ExpressionAttributeValues: { ":u": "a" },
}));`}</Code>

        <H2 id="how">鍵なしで使えるしくみ</H2>
        <UL>
          <li>関数には、自分が誰かを示す短い期限のトークンだけが入ります。SDK はそれを、ロールの認証情報（1 時間）に自分で替えます。</li>
          <li>リクエストのたびに、署名とロールの許可を確かめます。許可を減らす・ロールを外すと、10 秒ほどで効きます。</li>
          <li>付いていないロールには替えられません。ほかの関数のトークンでも替えられません。</li>
        </UL>

        <H2 id="limits">AWS との違い</H2>
        <UL>
          <li>テーブルは、SDK からは作れません。この画面か YAML で作ります。</li>
          <li>1 テーブル 1 GiB、1 項目 400 KB、キーの値は 1024 バイトまでです。</li>
          <li>ストリームと PartiQL、古い書き方（KeyConditions など）はありません。</li>
          <li>ロールを付けられるのは関数だけです（Web アプリにはまだ付けられません）。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "roles",
    title: "ロールで RDS・バケット・キューを使う",
    summary: "AWS の SDK のまま、パスワードも鍵も書かずに使います。サービスごとの書き方と、AWS との違い。",
    minutes: 8,
    icon: "roles",
    kind: "tutorial",
    toc: [
      { id: "choose", label: "「つなぐ」との違い" },
      { id: "rds", label: "RDS につなぐ" },
      { id: "s3", label: "バケットを使う" },
      { id: "sqs", label: "キューに入れる" },
      { id: "diff", label: "AWS との違い" },
    ],
    body: () => (
      <>
        <H2 id="choose">「つなぐ」との違い</H2>
        <P>関数からデータを使う道は 2 つあります。どちらを選んでも、ほかの関数からは使えません。</P>
        <Table
          rows={[
            ["", "つなぐ", "ロール"],
            ["関数に入るもの", "接続先とパスワードの環境変数", "短い期限の名札だけ"],
            ["細かさ", "つないだものは全部できる", "「読むだけ」「置くだけ」を選べる"],
            ["変えたとき", "関数を入れ直す", "10 秒ほどで効く"],
            ["向いているもの", "ふつうのライブラリで、すぐ使いたいとき", "AWS の SDK で書いたコード。あとで AWS に移すとき"],
          ]}
        />
        <P>
          ロールの作り方と付け方は、<To to="/guide/dynamodb">DynamoDB の記事</To>と同じです。許可を足すときに「サービス」を選びます。
        </P>

        <H2 id="rds">RDS につなぐ</H2>
        <FlowScene name="rdsIam" />
        <P>
          ロールで RDS の「つなぐ」を許すと、関数に <C>RDS_HOST</C> が入ります。データベースの名前とユーザー名は同じで、<C>-</C> は <C>_</C> にします（<C>shop-db</C> なら <C>shop_db</C>）。
        </P>
        <Code lang="js">{`import { Signer } from "@aws-sdk/rds-signer";
import pg from "pg";

const signer = new Signer({ hostname: process.env.RDS_HOST, port: 5432, username: "main" });

const pool = new pg.Pool({
  host: process.env.RDS_HOST,
  user: "main",
  database: "main",
  password: () => signer.getAuthToken(), // つなぐたびに、新しいトークンを作る
  max: 3,
});`}</Code>
        <Note kind="warn" title="接続は少なめに">
          この道で同時につなげるのは、全部の関数を合わせて 30 本です。関数 1 つで 3 本くらいにしてください。
        </Note>

        <H2 id="s3">バケットを使う</H2>
        <Code lang="js">{`import { S3Client, PutObjectCommand } from "@aws-sdk/client-s3";

const s3 = new S3Client({ forcePathStyle: true }); // ここだけ AWS と違う
await s3.send(new PutObjectCommand({ Bucket: "photos", Key: "a.png", Body: file }));`}</Code>

        <H2 id="sqs">キューに入れる</H2>
        <Code lang="js">{`import { SQSClient, GetQueueUrlCommand, SendMessageCommand } from "@aws-sdk/client-sqs";

const sqs = new SQSClient({});
const { QueueUrl } = await sqs.send(new GetQueueUrlCommand({ QueueName: "uploads" }));
await sqs.send(new SendMessageCommand({ QueueUrl, MessageBody: JSON.stringify({ key: "a.png" }) }));`}</Code>

        <H2 id="diff">AWS との違い</H2>
        <UL>
          <li>S3 は <C>forcePathStyle: true</C> が要ります。大きなファイルを分けて送る方法（マルチパート）は使えないので、boto3 の <C>upload_file</C> は 8 MB を超えると失敗します。</li>
          <li>boto3 で S3 の署名付き URL を作るときは、<C>signature_version=&quot;s3v4&quot;</C> を指定します。URL は関数の中だけで使えます。</li>
          <li>SQS のメッセージ属性は使えません。中身（JSON）に入れてください。</li>
          <li>RDS にはクラスターの中だけでつなぐので、TLS は使いません（<C>sslmode=require</C> だとつながりません）。</li>
          <li>ロールを付けられるのは関数だけです。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "logs",
    title: "ログを読んで、ファイルに残す",
    summary: "関数の出力を CloudWatch Logs でさがし、Data Firehose でバケットにまとめて置くまで。",
    minutes: 6,
    icon: "logs",
    kind: "tutorial",
    toc: [
      { id: "flow", label: "全体の流れ" },
      { id: "write", label: "1. 出力する" },
      { id: "read", label: "2. さがす" },
      { id: "keep", label: "3. ファイルに残す" },
      { id: "send", label: "関数から直接送る" },
      { id: "care", label: "気をつけること" },
    ],
    body: () => (
      <>
        <H2 id="flow">全体の流れ</H2>
        <FlowScene name="logs" />

        <H2 id="write">1. 出力する</H2>
        <P>標準出力に書くだけです。1 行が 1 件になるので、あとでさがしやすいよう、1 行の JSON にしておくと便利です。</P>
        <Code lang="js">{`console.log(JSON.stringify({ level: "info", event: "order_created", orderId: 42 }));`}</Code>

        <H2 id="read">2. さがす</H2>
        <P>
          <To to="/logs">CloudWatch Logs</To> を開くと、関数は <C>/functions/&lt;名前&gt;</C>、SSR の Web アプリは <C>/web/&lt;名前&gt;</C> に分かれています。含む文字と範囲でさがせます。行を押すと、JSON を並べ直して見せます。
        </P>

        <H2 id="keep">3. ファイルに残す</H2>
        <P>ログは 14 日で消えます。残しておきたいものは、ストリームを作ってバケットに流します。</P>
        <Steps>
          <li>
            <To to="/firehose">Data Firehose</To> で「ストリームを作る」を押し、置き先のバケットを選びます。
          </li>
          <li>「流し込むログ」で、残したいロググループを選びます。</li>
          <li>
            保存すると、<C>logs/2027/01/31/09/…gz</C> のように、時間ごとのフォルダーにファイルがたまっていきます（時刻は UTC）。待てないときは「今すぐ書き出す」を押します。
          </li>
        </Steps>

        <H2 id="send">関数から直接送る</H2>
        <P>ロールで Data Firehose の「送る」を許すと、ログに出さずに記録だけを送れます。アクセスの記録や、分析に使う行に向いています。</P>
        <Code lang="js">{`import { FirehoseClient, PutRecordCommand } from "@aws-sdk/client-firehose";

const firehose = new FirehoseClient({});
await firehose.send(new PutRecordCommand({
  DeliveryStreamName: "access-log",
  Record: { Data: Buffer.from(JSON.stringify({ path: "/", ms: 12 }) + "\\n") }, // 改行は自分で付ける
}));`}</Code>

        <H2 id="care">気をつけること</H2>
        <UL>
          <li>パスワードやトークンを出力しないでください。そのまま残ります。</li>
          <li>同じ記録が 2 回ファイルに入ることがあります。数えるときは、ID で重なりを除いてください。</li>
          <li>置けなかったときは、消さずにやり直します。理由はストリームの画面に出ます。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "schedule",
    title: "決まった時刻に関数を動かす",
    summary: "毎朝の集計や、10 分ごとの見回りを作ります。失敗したときのやり直しと、試し方。",
    minutes: 5,
    icon: "schedules",
    kind: "tutorial",
    toc: [
      { id: "flow", label: "全体の流れ" },
      { id: "create", label: "1. 作る" },
      { id: "receive", label: "2. 関数で受け取る" },
      { id: "try", label: "3. 試す" },
      { id: "when", label: "「いつ」の書き方" },
    ],
    body: () => (
      <>
        <H2 id="flow">全体の流れ</H2>
        <FlowScene name="schedule" />

        <H2 id="create">1. 作る</H2>
        <Steps>
          <li>
            <To to="/scheduler">EventBridge Scheduler</To> で「スケジュールを作る」を押します。
          </li>
          <li>「いつ」で、一定の間隔・毎日・毎週から選びます。下に「次は…」と出るので、思ったとおりか確かめます。</li>
          <li>「呼ぶもの」で関数とパスを選びます。時間のかかる処理なら、キューに入れるほうが安全です。</li>
        </Steps>

        <H2 id="receive">2. 関数で受け取る</H2>
        <P>
          決めたパスに、「渡す中身」が <C>POST</C> で届きます。2xx を返すと成功です。外から呼ばれたのと区別するには、<C>X-Cloud-Event</C> が <C>schedule</C> かを見ます（外から同じヘッダーを付けても届きません）。
        </P>
        <Code lang="js">{`app.post("/jobs/report", async (req, res) => {
  if (req.get("X-Cloud-Event") !== "schedule") return res.sendStatus(404);
  await makeReport();
  res.sendStatus(204);
});`}</Code>

        <H2 id="try">3. 試す</H2>
        <P>その時刻まで待たなくても、「今すぐ実行」で動かせます。結果と失敗した理由は「実行の結果」に出ます。</P>

        <H2 id="when">「いつ」の書き方</H2>
        <P>「式で書く」では、AWS と同じ式が使えます。</P>
        <Table
          rows={[
            ["式", "意味"],
            [<C>rate(10 minutes)</C>, "10 分ごと"],
            [<C>cron(0 9 ? * MON-FRI *)</C>, "平日の 9:00"],
            [<C>cron(0 0 1 * ? *)</C>, "毎月 1 日の 0:00"],
            [<C>at(2027-01-31T09:00:00)</C>, "一回だけ"],
          ]}
        />
        <Note>同じ回が 2 度動くこともまれにあります。2 回動いても困らない作りにしてください。</Note>
      </>
    ),
  },
  {
    slug: "cognito",
    title: "アプリにログインを付ける",
    summary: "利用者の登録とログインの画面を用意し、ログインした人だけが API を呼べるようにします。",
    minutes: 10,
    icon: "userpools",
    kind: "tutorial",
    toc: [
      { id: "flow", label: "全体の流れ" },
      { id: "pool", label: "1. ユーザープールを作る" },
      { id: "api", label: "2. API で確かめる" },
      { id: "app", label: "3. アプリからログインする" },
      { id: "fn", label: "4. 関数で、だれかを知る" },
      { id: "care", label: "気をつけること" },
    ],
    body: () => (
      <>
        <H2 id="flow">全体の流れ</H2>
        <FlowScene name="cognito" />

        <H2 id="pool">1. ユーザープールを作る</H2>
        <P>
          <To to="/cognito">Cognito</To> で「ユーザープールを作る」を押し、アプリの ID（例: <C>web</C>）と、ログインのあとに戻る URL を決めます。ここに書いた URL にしか戻りません。
        </P>

        <H2 id="api">2. API で確かめる</H2>
        <P>
          <To to="/apis">API Gateway</To> の「認証」で「ログイン（Cognito）」を選び、ユーザープールを選びます。トークンがない・期限切れ・別のプールのものは、関数を起こさずに 401 になります。アプリが別のホスト名なら、CORS にも足してください。
        </P>

        <H2 id="app">3. アプリからログインする</H2>
        <P>標準の OpenID Connect（PKCE）なので、ふつうのライブラリが使えます。</P>
        <Code lang="js">{`import { UserManager } from "oidc-client-ts";

const users = new UserManager({
  authority: "https://auth-cloud.taramanji.com/members", // 画面の「発行者」
  client_id: "web",
  redirect_uri: location.origin + "/callback",
  scope: "openid email",
});

await users.signinRedirect();                          // ログインのボタン
const user = await users.signinRedirectCallback();     // /callback の画面で
await fetch("https://shop-api-cloud.taramanji.com/me", {
  headers: { Authorization: "Bearer " + user.access_token }, // ID トークンではない
});`}</Code>

        <H2 id="fn">4. 関数で、だれかを知る</H2>
        <Table
          rows={[
            ["ヘッダー", "中身"],
            [<C>X-User-Id</C>, "変わらない ID。データベースにはこれを保存する"],
            [<C>X-User-Name</C>, "メールアドレス"],
            [<C>X-User-Groups</C>, "グループ（, 区切り）。管理者だけの処理などに使う"],
          ]}
        />
        <P>外から同じヘッダーを付けても、API Gateway が取り除きます。</P>

        <H2 id="care">気をつけること</H2>
        <UL>
          <li>メールは送りません。アドレスが本人のものかは確かめられないので、知っている人だけに使わせるなら「だれでも自分で登録できる」を外し、利用者をここで足してください。</li>
          <li>パスワードを忘れた人には、画面で仮のパスワードを作って伝えます。</li>
          <li>止めた人・消した人も、もう渡したトークンは期限（はじめは 60 分）まで使えます。急ぐときに備えて、短めにもできます。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "snapshots",
    title: "データベースを、前の状態に戻す",
    summary: "RDS のスナップショットを毎日取り、消してしまった行を取り戻すまで。",
    minutes: 5,
    icon: "rds",
    kind: "tutorial",
    toc: [
      { id: "flow", label: "全体の流れ" },
      { id: "take", label: "1. 取る" },
      { id: "restore", label: "2. 戻す" },
      { id: "care", label: "気をつけること" },
    ],
    body: () => (
      <>
        <H2 id="flow">全体の流れ</H2>
        <FlowScene name="snapshot" />

        <H2 id="take">1. 取る</H2>
        <P>
          <To to="/rds">RDS</To> でデータベースを開き、「スナップショット」の「毎日取る」で時刻と残す日数を決めます。大きな変更の前には、「今すぐ取る」を押しておきます。
        </P>

        <H2 id="restore">2. 戻す</H2>
        <Steps>
          <li>戻したい時刻の「戻す」を押し、新しいデータベースの名前を決めます。今のデータベースは変わりません。</li>
          <li>「戻しました」と出たら、関数のつなぎ先を新しいほうに変えるか、要る行だけを写します。</li>
          <li>使い終わったほうのデータベースを消します。</li>
        </Steps>

        <H2 id="care">気をつけること</H2>
        <UL>
          <li>戻せるのは、スナップショットを取った時刻の状態だけです（1 秒前、のようには戻せません）。</li>
          <li>スナップショットは同じ Mac mini の中にあります。機械ごと壊れたときの備えにはなりません。</li>
          <li>Redis と DynamoDB のスナップショットはありません。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "connect",
    title: "データベースとバケットをつなぐ",
    summary: "PostgreSQL・Redis・バケットを関数につなぎ、環境変数で受け取った接続先を使うまで。",
    minutes: 10,
    icon: "rds",
    kind: "tutorial",
    toc: [
      { id: "create", label: "1. データベースを作る" },
      { id: "attach", label: "2. 関数につなぐ" },
      { id: "env", label: "入る環境変数" },
      { id: "postgres", label: "PostgreSQL を使う" },
      { id: "redis", label: "Redis を使う" },
      { id: "bucket", label: "バケットを使う" },
      { id: "delete", label: "消すとき" },
    ],
    body: () => (
      <>
        <H2 id="create">1. データベースを作る</H2>
        <Steps>
          <li>
            <To to="/rds">RDS</To>（PostgreSQL）か <To to="/elasticache">ElastiCache</To>（Redis）を開き、「作る」を押します。
          </li>
          <li>
            エンジン（PostgreSQL か Redis）を選び、名前（例: <C>main</C>）を入れて「作る」を押します。
          </li>
          <li>20 秒ほどで状態が「使用可能」になります。</li>
        </Steps>
        <P>サイズは選びません。環境ごとに 1 台ある PostgreSQL / Redis から、そのデータベース専用のユーザーとパスワードを切り出します。</P>

        <H2 id="attach">2. 関数につなぐ</H2>
        <Steps>
          <li>関数の名前を押して開きます。</li>
          <li>「つなぐ」で、データベースやバケットに印を付けます。</li>
          <li>「保存する」を押します。関数が次に起きたときから、接続先が環境変数で入ります。</li>
        </Steps>
        <Note title="パスワードはどこにも出ません">
          接続先は Kubernetes の Secret として関数に渡ります。git の YAML にも、このコンソールにも、パスワードやトークンは出ません。
        </Note>

        <H2 id="env">入る環境変数</H2>
        <P>
          名前は大文字にし、ハイフンを <C>_</C> にしたものが入ります（<C>main-db</C> → <C>MAIN_DB</C>）。
        </P>
        <Table
          rows={[
            ["つないだもの", "環境変数"],
            [
              "PostgreSQL main",
              <>
                <C>DB_MAIN_URL</C>・<C>DB_MAIN_HOST</C>・<C>DB_MAIN_PORT</C>・<C>DB_MAIN_USER</C>・<C>DB_MAIN_PASSWORD</C>・<C>DB_MAIN_NAME</C>
              </>,
            ],
            [
              "Redis cache",
              <>
                <C>DB_CACHE_URL</C>・<C>DB_CACHE_HOST</C>・<C>DB_CACHE_PORT</C>・<C>DB_CACHE_USER</C>・<C>DB_CACHE_PASSWORD</C>・<C>DB_CACHE_PREFIX</C>
              </>,
            ],
            [
              "バケット site",
              <>
                <C>BUCKET_SITE_URL</C>・<C>BUCKET_SITE_TOKEN</C>
              </>,
            ],
          ]}
        />

        <H2 id="postgres">PostgreSQL を使う</H2>
        <P>
          <C>DB_&lt;名前&gt;_URL</C> をそのままドライバーに渡せます。自分のデータベースの中では、表を作るなど何でもできます。
        </P>
        <Code lang="Node.js（pg）">{`
import pg from "pg";

const pool = new pg.Pool({ connectionString: process.env.DB_MAIN_URL });
await pool.query("CREATE TABLE IF NOT EXISTS notes (id serial PRIMARY KEY, body text)");
const { rows } = await pool.query("SELECT * FROM notes ORDER BY id DESC LIMIT 10");
`}</Code>

        <H2 id="redis">Redis を使う</H2>
        <P>
          Redis は共有なので、キーは必ず <C>DB_&lt;名前&gt;_PREFIX</C>（<C>cache:</C> など）で始めます。ほかの接頭辞のキーは読み書きできません。
          <C>KEYS</C>・<C>FLUSHALL</C>・<C>CONFIG</C> などの管理用のコマンドも使えません（一覧は <C>SCAN</C> を使います）。
        </P>
        <Code lang="Node.js（redis）">{`
import { createClient } from "redis";

const redis = createClient({ url: process.env.DB_CACHE_URL });
await redis.connect();
const prefix = process.env.DB_CACHE_PREFIX; // "cache:"
await redis.set(prefix + "greeting", "hello", { EX: 60 });
`}</Code>

        <H2 id="bucket">バケットを使う</H2>
        <P>
          <C>Authorization: Bearer &lt;TOKEN&gt;</C> を付けて、<C>&lt;URL&gt;/&lt;キー&gt;</C> を読み書きします。キーは <C>/</C> で区切ったパスです。
        </P>
        <Table
          rows={[
            ["したいこと", "リクエスト"],
            ["置く", <C>PUT &lt;URL&gt;/&lt;キー&gt;（本文がファイルの中身）</C>],
            ["取り出す", <C>GET &lt;URL&gt;/&lt;キー&gt;</C>],
            ["消す", <C>DELETE &lt;URL&gt;/&lt;キー&gt;</C>],
            ["一覧", <C>GET &lt;URL&gt;?prefix=&lt;先頭&gt;（JSON。1,000 件まで）</C>],
          ]}
        />
        <Code lang="Node.js（fetch）">{`
const base = process.env.BUCKET_SITE_URL;
const auth = { Authorization: \`Bearer \${process.env.BUCKET_SITE_TOKEN}\` };

await fetch(\`\${base}/uploads/hello.txt\`, { method: "PUT", headers: auth, body: "hello" });
const text = await (await fetch(\`\${base}/uploads/hello.txt\`, { headers: auth })).text();
const { objects } = await (await fetch(\`\${base}?prefix=uploads/\`, { headers: auth })).json();
`}</Code>

        <H2 id="delete">消すとき</H2>
        <UL>
          <li>関数がつないでいるデータベース・バケットは消せません。先に関数の「つなぐ」から外します。</li>
          <li>データベースを消しても、ログインを止めるだけで中身は残ります。同じ名前で作り直すと、また使えます。</li>
          <li>バケットは、中身を全部消してからでないと消せません。</li>
        </UL>
        <Note kind="warn" title="バックアップはまだありません">大事なデータは、関数から定期的に書き出すなどして、自分でも残してください。</Note>
      </>
    ),
  },
  {
    slug: "secrets",
    title: "API キーやパスワードを関数に渡す",
    summary: "シークレットを作って関数の環境変数につなぐ。値は暗号化して置かれ、git にも画面にも平文では出ません。",
    minutes: 5,
    icon: "secrets",
    kind: "tutorial",
    toc: [
      { id: "why", label: "なぜシークレットにするか" },
      { id: "create", label: "1. シークレットを作る" },
      { id: "attach", label: "2. 関数につなぐ" },
      { id: "rotate", label: "値を変える" },
      { id: "how", label: "しくみ" },
      { id: "delete", label: "消すとき" },
    ],
    body: () => (
      <>
        <H2 id="why">なぜシークレットにするか</H2>
        <P>
          関数の「環境変数」に書いた値は、YAML としてリポジトリ（git）に残ります。API キーやパスワードをそこに書くと、リポジトリを読める人・履歴に残ったものから漏れます。
          シークレットにすると、git には暗号化したものだけが残り、値はクラスターの中でだけ復号されて、つないだ関数にだけ渡ります。
        </P>
        <Note kind="warn" title="もう環境変数に書いてしまった値は">
          git の履歴に残っています。シークレットに移したうえで、発行元（Anthropic のコンソールなど）でキーを作り直し、古いキーを無効にしてください。
        </Note>

        <H2 id="create">1. シークレットを作る</H2>
        <Steps>
          <li>
            <To to="/secrets">Secrets Manager</To> を開き、「シークレットを作る」を押します。
          </li>
          <li>
            名前（例: <C>anthropic-api-key</C>）と値を入れて「作る」を押します。値はこのあと二度と表示されません。
          </li>
          <li>数秒〜数十秒で状態が「使用可能」になります（クラスターが復号できた印です）。</li>
        </Steps>

        <H2 id="attach">2. 関数につなぐ</H2>
        <Steps>
          <li>関数の名前を押して開きます。</li>
          <li>
            「シークレット」の「シークレットをつなぐ」を押し、環境変数の名前（例: <C>ANTHROPIC_API_KEY</C>）と、シークレットを選びます。
          </li>
          <li>「保存する」を押します。関数の中では、ふつうの環境変数として読めます。</li>
        </Steps>
        <Code lang="Node.js">{`
const apiKey = process.env.ANTHROPIC_API_KEY;
`}</Code>
        <P>1 つのシークレットを、複数の関数や、1 つの関数の複数の環境変数につなげます。1 つの関数につなげるのは 20 個までです。</P>

        <H2 id="rotate">値を変える</H2>
        <P>
          シークレットを開いて「値を上書きする」に新しい値を入れます。つないでいる関数は、動いていれば 1 分ほどで新しい値の Pod に入れ替わります（0 台なら、次に起きたときから新しい値です）。
          関数の YAML は変わりません。
        </P>

        <H2 id="how">しくみ</H2>
        <UL>
          <li>
            コンソールは値を受け取るとすぐ、クラスターの Sealed Secrets の公開鍵で暗号化し、<C>&lt;環境&gt;/secrets/&lt;名前&gt;.yaml</C>（SealedSecret）としてコミットします。値そのものは保存しません。
          </li>
          <li>暗号は、この環境の共有の namespace とシークレットの名前に結びついています。YAML を別の名前や別のクラスターに写しても復号できません。</li>
          <li>
            クラスターの中で Sealed Secrets が復号し、コントローラーが、つないだ関数の namespace にだけ Secret（<C>secret-&lt;名前&gt;</C>）を置きます。ほかの関数からは読めません。
          </li>
          <li>
            関数の YAML には、<C>valueFrom.secretKeyRef</C> でシークレットの名前だけが書かれます。
          </li>
        </UL>
        <Code lang="関数の YAML（抜粋）">{`
env:
  - name: ANTHROPIC_API_KEY
    valueFrom:
      secretKeyRef:
        name: secret-anthropic-api-key
        key: value
`}</Code>

        <H2 id="delete">消すとき</H2>
        <UL>
          <li>関数がつないでいるシークレットは消せません。先に関数の「シークレット」から外します。</li>
          <li>消しても、git の履歴には暗号化したものが残ります（クラスターの鍵がなければ読めません）。漏れた値は、消すだけでなく発行元で無効にしてください。</li>
        </UL>
      </>
    ),
  },
  {
    slug: "yaml",
    title: "YAML で管理する",
    summary: "コンソールが書く YAML の置き場と形。手で書いて push する方法と、その決まりごと。",
    minutes: 6,
    icon: "guide",
    kind: "reference",
    toc: [
      { id: "where", label: "置き場" },
      { id: "function", label: "関数の YAML" },
      { id: "rules", label: "手で書くときの決まり" },
      { id: "form", label: "フォームで編集できないとき" },
    ],
    body: () => (
      <>
        <H2 id="where">置き場</H2>
        <P>
          リポジトリ <C>JavaLangRuntimeException/taramanji-cloud-apps</C> の、環境ごとのディレクトリに置かれます。<C>main</C> に push すると、
          15 秒ほどでコントローラーがクラスターに入れます。決まりに合わない YAML は入れず、前の版のまま動かして、理由を「デプロイ」に出します。
        </P>
        <Table
          rows={[
            ["リソース", "場所", "中身"],
            ["関数", <C>&lt;環境&gt;/functions/&lt;名前&gt;.yaml</C>, "Deployment・Service"],
            ["API", <C>&lt;環境&gt;/apis/&lt;名前&gt;.yaml</C>, "HTTPRoute"],
            ["バケット", <C>&lt;環境&gt;/buckets/&lt;名前&gt;.yaml</C>, "ConfigMap"],
            ["CDN", <C>&lt;環境&gt;/cdn/&lt;名前&gt;.yaml</C>, "HTTPRoute"],
            ["テーブル", <C>&lt;環境&gt;/tables/&lt;名前&gt;.yaml</C>, "Table（CRD）"],
            ["ロール", <C>&lt;環境&gt;/roles/&lt;名前&gt;.yaml</C>, "IAMRole（CRD）"],
            ["配信ストリーム", <C>&lt;環境&gt;/streams/&lt;名前&gt;.yaml</C>, "DeliveryStream（CRD）"],
            ["スケジュール", <C>&lt;環境&gt;/schedules/&lt;名前&gt;.yaml</C>, "Schedule（CRD）"],
            ["ユーザープール", <C>&lt;環境&gt;/userpools/&lt;名前&gt;.yaml</C>, "UserPool（CRD）"],
            ["毎日のスナップショット", <C>&lt;環境&gt;/snapshots/&lt;名前&gt;.yaml</C>, "SnapshotPolicy（CRD）"],
            ["RDS・ElastiCache", <C>&lt;環境&gt;/databases/&lt;名前&gt;.yaml</C>, "ConfigMap"],
            ["Web アプリ", <C>&lt;環境&gt;/webapps/&lt;名前&gt;.yaml</C>, "WebApp（taramanji cloud の CRD）"],
            ["シークレット", <C>&lt;環境&gt;/secrets/&lt;名前&gt;.yaml</C>, "SealedSecret（暗号化した値）"],
          ]}
        />

        <H2 id="function">関数の YAML</H2>
        <P>
          フォームで作ると、次のような YAML になります。1 つ目の ConfigMap は「登録」で、環境の共有の namespace に入ります。コントローラーはこれを見て、
          関数ごとの namespace（<C>taramanji-cloud-fn-&lt;名前&gt;</C>）と、その囲いを作ります。Deployment と Service は、その namespace に入ります。
          監視・つなぐものは、注釈と envFrom に入ります。
        </P>
        <Code lang="prod/functions/hello.yaml">{`
apiVersion: v1
kind: ConfigMap
metadata:
  name: function-hello
  labels:
    cloud.taramanji.com/function: hello
    cloud.taramanji.com/kind: function
data:
  buckets: ""
  cpuMillis: "100"
  databases: main
  memoryMiB: "128"
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: hello
  namespace: taramanji-cloud-fn-hello
  labels:
    app.kubernetes.io/name: hello
    cloud.taramanji.com/app: hello
    cloud.taramanji.com/instance-type: t1.small
    cloud.taramanji.com/kind: function
  annotations:
    cloud.taramanji.com/alerts: cpu-high,errors
spec:
  selector:
    matchLabels:
      cloud.taramanji.com/app: hello
  template:
    metadata:
      labels:
        app.kubernetes.io/name: hello
        cloud.taramanji.com/app: hello
        cloud.taramanji.com/kind: function
    spec:
      priorityClassName: cloud-workload
      automountServiceAccountToken: false
      enableServiceLinks: false
      securityContext:
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: app
          image: ghcr.io/owner/hello:v1
          ports:
            - name: http
              containerPort: 8080
          envFrom:
            - prefix: DB_MAIN_
              secretRef:
                name: db-main
          resources:
            requests:
              cpu: 100m
              memory: 128Mi
            limits:
              cpu: 100m
              memory: 128Mi
          securityContext:
            allowPrivilegeEscalation: false
---
apiVersion: v1
kind: Service
metadata:
  name: hello
  namespace: taramanji-cloud-fn-hello
  labels:
    app.kubernetes.io/name: hello
    cloud.taramanji.com/app: hello
    cloud.taramanji.com/kind: function
spec:
  selector:
    cloud.taramanji.com/app: hello
  ports:
    - name: http
      port: 80
      targetPort: http
`}</Code>

        <H2 id="rules">手で書くときの決まり</H2>
        <UL>
          <li>
            GHCR・Docker Hub の非公開のイメージは、<C>image</C> に書くだけで使えます（<C>imagePullSecrets</C> は書きません。関数の namespace に、読み取り専用の認証情報が自動で置かれます）。
          </li>
          <li>
            関数の YAML の Deployment・Service・ConfigMap などは <C>metadata.namespace: taramanji-cloud-fn-&lt;名前&gt;</C> に入れます。登録の ConfigMap（<C>function-&lt;名前&gt;</C>）と、API・CDN・バケット・データベースの YAML には namespace を書きません。
          </li>
          <li>登録の data（CPU・メモリ・つなぐもの）は、Deployment と同じ値にします。ずれていると「YAML に問題」になります。</li>
          <li>
            置けるのは Deployment・Service・ConfigMap・PersistentVolumeClaim（関数）と HTTPRoute（API・CDN）、SealedSecret（シークレット）だけです。平文の Secret は置けません。
          </li>
          <li>
            中のオブジェクトの名前は、ファイルの名前か <C>&lt;名前&gt;-…</C> で始めます。
          </li>
          <li>
            関数の Pod には <C>priorityClassName: cloud-workload</C> が要ります。<C>spec.replicas</C> は書きません（台数は API Gateway が決めます）。
          </li>
          <li>メモリは requests と limits を同じ値にします。CPU 1、メモリ 1 GiB までです。</li>
          <li>
            envFrom で読めるのは、つないだデータベース（<C>db-&lt;名前&gt;</C>）とバケット（<C>bucket-&lt;名前&gt;</C>）の Secret だけです。
          </li>
          <li>
            <C>valueFrom.secretKeyRef</C> で読めるのは、シークレット（<C>name: secret-&lt;名前&gt;</C>・<C>key: value</C>）だけです。登録の data の <C>secrets</C> にも、その名前を書きます。
          </li>
          <li>シークレットの YAML は、コンソールで作るのが前提です（値の暗号化はコンソールがします）。手で書くときは、コンソールが作る形から変えられません。</li>
        </UL>
        <P>決まりに合わない YAML は、一覧に「YAML に問題」と出ます。push する前に、コンソールの「YAML」タブに貼って保存すると、その場で確かめられます。</P>

        <H2 id="form">フォームで編集できないとき</H2>
        <P>
          ConfigMap を足すなど、フォームにない項目を手で足した YAML は、フォームで保存すると消えてしまうので、YAML タブでしか編集できません。
          フォームに戻したいときは、足した部分を消して push し直します。
        </P>
      </>
    ),
  },
  {
    slug: "limits",
    title: "大きさ・監視・制限",
    summary: "インスタンスタイプ、置ける量、監視のしくみと、まだできないこと。",
    minutes: 5,
    icon: "capacity",
    kind: "reference",
    toc: [
      { id: "types", label: "インスタンスタイプ" },
      { id: "quota", label: "置ける量" },
      { id: "alerts", label: "監視" },
      { id: "isolation", label: "囲い" },
      { id: "todo", label: "まだできないこと" },
    ],
    body: () => (
      <>
        <H2 id="types">インスタンスタイプ</H2>
        <P>
          名前は EC2 と同じ「系統 + 世代 . サイズ」です。汎用の <C>t1</C>、CPU が多い <C>c1</C>（計算・変換など向け）、メモリが多い <C>r1</C>（データを多く持つ処理・キャッシュ向け）があります。
          型を選ぶと CPU とメモリが入り、そのあと個別に変えられます（CPU 10〜1000 ミリコア、メモリ 16〜1024 MiB）。変えたものは一覧に「カスタム」と出ます。
        </P>
        <Table
          rows={[
            ["名前", "系統", "CPU", "メモリ"],
            [<C>t1.small</C>, "汎用", "0.1", "128 MiB"],
            [<C>t1.medium</C>, "汎用", "0.25", "256 MiB"],
            [<C>t1.large</C>, "汎用", "0.5", "512 MiB"],
            [<C>t1.xlarge</C>, "汎用", "1", "1 GiB"],
            [<C>c1.small</C>, "コンピューティング最適化", "0.25", "128 MiB"],
            [<C>c1.medium</C>, "コンピューティング最適化", "0.5", "256 MiB"],
            [<C>c1.large</C>, "コンピューティング最適化", "1", "512 MiB"],
            [<C>r1.small</C>, "メモリ最適化", "0.05", "256 MiB"],
            [<C>r1.medium</C>, "メモリ最適化", "0.125", "512 MiB"],
            [<C>r1.large</C>, "メモリ最適化", "0.25", "1 GiB"],
          ]}
        />
        <P>メモリの上限に届くと、関数は再起動されます（OOMKilled）。</P>

        <H2 id="quota">置ける量</H2>
        <P>
          関数が使えるメモリの合計は、本番 2.5 GiB です（アプリは本番だけ）。動いている関数だけが数に入るので、0 台の関数は場所を取りません。
          関数を起こすと合計が枠を超えるときは、起こさずに 503 を返します（ほかの関数が 0 台に戻ると、また起こせます）。
          あとどれだけ置けるかは <To to="/capacity">容量</To> で見られます。
        </P>
        <P>
          メモリが足りなくなったときは、taramanji.com より先に、この cloud の関数が止められます（優先度を低くしてあります）。
        </P>

        <H2 id="alerts">監視</H2>
        <P>関数の編集画面の「監視」で、用意した監視を選べます。本番では Datadog のモニターになり、Datadog の画面に出ます。</P>
        <UL>
          <li>CPU の使いすぎ・メモリの使いすぎ・再起動の繰り返し・エラーの増加（5xx が 5% を超えた）</li>
          <li>YAML を手で push したときは、関数の画面の「監視を同期」を押すと、モニターが YAML に合わせて作り直されます。</li>
        </UL>
        <Note kind="warn" title="通知先は空のままにしてください">
          通知先（メール・Discord）の宛先はまだ用意していないので、選ぶとモニターを作れずにエラーになります。今は Datadog の画面で見る形です。
        </Note>

        <H2 id="isolation">囲い</H2>
        <UL>
          <li>CDN（{cdnHost}）と API Gateway（{apiHost}）は Cloudflare Access の後ろにあり、使えるのは管理者のアカウントだけです。公開を選んだものには、ログインなしのホスト名が別に付きます。</li>
          <li>
            関数は 1 つずつ別の namespace（<C>taramanji-cloud-fn-&lt;名前&gt;</C>）で動きます。namespace と囲い（量の上限・通信の制限・Pod Security・権限）は
            コントローラーが作り、YAML のリポジトリからは作れません。
          </li>
          <li>データベースとバケットの接続先（パスワード・トークン）は、それをつないだ関数の namespace にだけ置かれます。ほかの関数からは読めません。</li>
          <li>関数は、API Gateway からのリクエストだけを受けます。ほかの関数から直接は呼べないので、<To to="/guide/queue">キュー</To>を通します。</li>
          <li>関数から出られるのは、つないだデータベース・バケット・キューと、インターネットだけです。taramanji.com のサービス・Kubernetes の API・家の LAN には届きません。</li>
          <li>特権コンテナ・hostPath・NodePort は使えません。</li>
          <li>Web アプリのビルドは、ビルドだけの namespace（<C>taramanji-cloud-builds</C>）で、関数より低い優先度で動きます。同時に 1 つ、1 回 20 分・メモリ 1.5 GiB までです。</li>
        </UL>

        <H2 id="todo">まだできないこと</H2>
        <UL>
          <li>負荷に合わせて関数の台数を増やす（今は 1 台まで）</li>
          <li>自分で決める秘密の環境変数、GHCR・Docker Hub 以外の非公開のイメージ</li>
          <li>データベースのスナップショットを、Mac mini の外に置くこと（今は同じ機械の中）</li>
          <li>利用者へのメール（登録の確認・パスワードを忘れたとき）、二段階のログイン、Google などでのログイン</li>
          <li>Web アプリの、プルリクエストごとのプレビュー</li>
          <li>taramanji.com のほかのドメイン、2 階層のサブドメイン</li>
          <li>順番を守るキュー（FIFO）</li>
          <li>公開バケットの署名付き URL（期限付きで非公開のファイルを渡す）</li>
        </UL>
      </>
    ),
  },
];

export const kindLabel: Record<Article["kind"], string> = { concept: "しくみ", tutorial: "チュートリアル", reference: "リファレンス" };

export function articleOf(slug: string | undefined): Article | undefined {
  return articles.find((a) => a.slug === slug);
}
