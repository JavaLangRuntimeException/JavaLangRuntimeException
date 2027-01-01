import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ConsoleService } from "./gen/taramanji/cloud/v1/console_pb";
import { client } from "./transport";
import { uploadAll, type UploadItem } from "@/lib/upload";

export const consoleApi = client(ConsoleService);

export type MetricsRange = "1h" | "1d" | "7d";

/** 概要（環境・ログイン中の人・部品の状態）。ヘッダーと各画面で共有する */
export function useOverview() {
  return useQuery({
    queryKey: ["console", "overview"],
    queryFn: ({ signal }) => consoleApi.getOverview({}, { signal }),
    staleTime: 30_000,
    refetchInterval: 60_000,
  });
}

/** メトリクス。metricsEnabled が false の環境では呼ばない（呼ぶと failed_precondition） */
export function useMetrics(range: MetricsRange, enabled: boolean) {
  return useQuery({
    queryKey: ["console", "metrics", range],
    queryFn: ({ signal }) => consoleApi.getMetrics({ range }, { signal }),
    enabled,
    staleTime: 30_000,
    refetchInterval: 60_000,
    placeholderData: (prev) => prev,
  });
}

/** 容量（この環境の枠・Mac mini 全体・あと置けるアプリ）。全環境で使える。デプロイの前に見るので短めの間隔で読み直す */
export function useCapacity() {
  return useQuery({
    queryKey: ["console", "capacity"],
    queryFn: ({ signal }) => consoleApi.getCapacity({}, { signal }),
    staleTime: 15_000,
    refetchInterval: 30_000,
  });
}

/** 関数と API で選べるもの（インスタンスタイプ・用意した監視・通知先）。ほぼ変わらないので長く持つ */
export function useHostingOptions() {
  return useQuery({
    queryKey: ["console", "hosting", "options"],
    queryFn: ({ signal }) => consoleApi.getHostingOptions({}, { signal }),
    staleTime: 5 * 60_000,
  });
}

const functionsKey = ["console", "functions"] as const;
const apisKey = ["console", "apis"] as const;

/** 関数の一覧（リポジトリの YAML + クラスターでの状態）。反映待ち・起動中が変わるのを見るので短めに読み直す */
export function useFunctions(enabled: boolean) {
  return useQuery({
    queryKey: functionsKey,
    queryFn: ({ signal }) => consoleApi.listFunctions({}, { signal }),
    enabled,
    staleTime: 10_000,
    refetchInterval: 20_000,
  });
}

/** API の一覧（ホスト名とルート） */
export function useApis(enabled: boolean) {
  return useQuery({
    queryKey: apisKey,
    queryFn: ({ signal }) => consoleApi.listApis({}, { signal }),
    enabled,
    staleTime: 30_000,
  });
}

const bucketsKey = ["console", "buckets"] as const;
const cdnKey = ["console", "cdn"] as const;
const objectsKey = (bucket: string, prefix: string) => ["console", "objects", bucket, prefix] as const;

/** バケットの一覧（リポジトリの YAML + ストレージでの使用量）。反映待ちが変わるのを見るので短めに読み直す */
export function useBuckets(enabled: boolean) {
  return useQuery({
    queryKey: bucketsKey,
    queryFn: ({ signal }) => consoleApi.listBuckets({}, { signal }),
    enabled,
    staleTime: 10_000,
    refetchInterval: 20_000,
  });
}

export function useObjects(bucket: string, prefix: string) {
  return useQuery({
    queryKey: objectsKey(bucket, prefix),
    queryFn: ({ signal }) => consoleApi.listObjects({ bucket, prefix }, { signal }),
    placeholderData: (prev) => prev,
  });
}

/** CDN の一覧（ホスト名と元） */
export function useDistributions(enabled: boolean) {
  return useQuery({
    queryKey: cdnKey,
    queryFn: ({ signal }) => consoleApi.listDistributions({}, { signal }),
    enabled,
    staleTime: 30_000,
  });
}

const databasesKey = ["console", "databases"] as const;

/** データベースの一覧（リポジトリの YAML + コントローラーが書いた状態）。作成中が使用可能に変わるのを見るので短めに読み直す */
export function useDatabases(enabled: boolean) {
  return useQuery({
    queryKey: databasesKey,
    queryFn: ({ signal }) => consoleApi.listDatabases({}, { signal }),
    enabled,
    staleTime: 10_000,
    refetchInterval: 20_000,
  });
}

export function useDatabaseMutations() {
  const qc = useQueryClient();
  const refresh = () => void qc.invalidateQueries({ queryKey: databasesKey });
  return {
    create: useMutation({ mutationFn: (req: { name: string; engine: string }) => consoleApi.createDatabase(req), onSuccess: refresh }),
    remove: useMutation({ mutationFn: (req: { name: string; revision: string }) => consoleApi.deleteDatabase(req), onSuccess: refresh }),
  };
}

const secretsKey = ["console", "secrets"] as const;

/** シークレットの一覧（名前・状態・つないでいる関数。値は返らない）。作成中が使用可能に変わるのを見るので短めに読み直す */
export function useSecrets(enabled: boolean) {
  return useQuery({
    queryKey: secretsKey,
    queryFn: ({ signal }) => consoleApi.listSecrets({}, { signal }),
    enabled,
    staleTime: 10_000,
    refetchInterval: 20_000,
  });
}

/** 値は送ったら手元に残さない（キャッシュにも入れない。応答にも値は入っていない） */
export function useSecretMutations() {
  const qc = useQueryClient();
  const refresh = () => void qc.invalidateQueries({ queryKey: secretsKey });
  return {
    create: useMutation({ mutationFn: (req: { name: string; value: string }) => consoleApi.createSecret(req), onSuccess: refresh }),
    update: useMutation({ mutationFn: (req: { name: string; value: string; revision: string }) => consoleApi.updateSecret(req), onSuccess: refresh }),
    remove: useMutation({ mutationFn: (req: { name: string; revision: string }) => consoleApi.deleteSecret(req), onSuccess: refresh }),
  };
}

const webAppsKey = ["console", "webapps"] as const;
const webAppBuildsKey = (name: string) => ["console", "webapp-builds", name] as const;

/** Web アプリの一覧（リポジトリの YAML + オペレーターが書いた様子） */
export function useWebApps(enabled: boolean) {
  return useQuery({
    queryKey: webAppsKey,
    queryFn: ({ signal }) => consoleApi.listWebApps({}, { signal }),
    enabled,
    staleTime: 5_000,
    refetchInterval: 10_000,
  });
}

/** 1 つの Web アプリのビルド（新しい順）。動いている様子を見るので短めに読み直す */
export function useWebAppBuilds(name: string) {
  return useQuery({
    queryKey: webAppBuildsKey(name),
    queryFn: ({ signal }) => consoleApi.listWebAppBuilds({ name }, { signal }),
    staleTime: 3_000,
    refetchInterval: 5_000,
  });
}

/** ビルドのログ。動いているあいだ（live）だけ読み直す */
export function useWebAppBuildLog(name: string, build: string, live: boolean, server = false) {
  return useQuery({
    queryKey: ["console", "webapp-log", name, build, live, server],
    queryFn: ({ signal }) => consoleApi.getWebAppBuildLog({ name, build, server }, { signal }),
    refetchInterval: live ? 3_000 : false,
    placeholderData: (prev, q) => (q?.queryKey[3] === build && q.queryKey[5] === server ? prev : undefined),
  });
}

export function useWebAppMutations() {
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: webAppsKey });
    void qc.invalidateQueries({ queryKey: ["console", "webapp-builds"] });
    void qc.invalidateQueries({ queryKey: secretsKey });
  };
  return {
    apply: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.applyWebApp>[0]) => consoleApi.applyWebApp(req), onSuccess: refresh }),
    remove: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteWebApp>[0]) => consoleApi.deleteWebApp(req), onSuccess: refresh }),
    rebuild: useMutation({ mutationFn: (req: { name: string; branch: string }) => consoleApi.rebuildWebApp(req), onSuccess: refresh }),
    pin: useMutation({ mutationFn: (req: { name: string; branch: string; build: string }) => consoleApi.pinWebAppBuild(req), onSuccess: refresh }),
  };
}

const domainsKey = ["console", "domains"] as const;
const queuesKey = ["console", "queues"] as const;

/** サブドメインの一覧 */
export function useDomains(enabled: boolean) {
  return useQuery({ queryKey: domainsKey, queryFn: ({ signal }) => consoleApi.listDomains({}, { signal }), enabled, staleTime: 15_000 });
}

export function useDomainMutations() {
  const qc = useQueryClient();
  const refresh = () => void qc.invalidateQueries({ queryKey: domainsKey });
  return {
    apply: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.applyDomain>[0]) => consoleApi.applyDomain(req), onSuccess: refresh }),
    remove: useMutation({ mutationFn: (req: { name: string; revision: string }) => consoleApi.deleteDomain(req), onSuccess: refresh }),
  };
}

/** キューの一覧（リポジトリの YAML + 今のメッセージの数） */
export function useQueues(enabled: boolean) {
  return useQuery({ queryKey: queuesKey, queryFn: ({ signal }) => consoleApi.listQueues({}, { signal }), enabled, staleTime: 3_000, refetchInterval: 5_000 });
}

/** キューのメッセージ（新しい順に 50 件。見るだけで、取り出さない） */
export function useQueueMessages(name: string, dead: boolean) {
  return useQuery({
    queryKey: ["console", "queue-messages", name, dead],
    queryFn: ({ signal }) => consoleApi.listQueueMessages({ name, dead }, { signal }),
    staleTime: 2_000,
    refetchInterval: 5_000,
  });
}

export function useQueueMutations() {
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: queuesKey });
    void qc.invalidateQueries({ queryKey: ["console", "queue-messages"] });
    void qc.invalidateQueries({ queryKey: functionsKey });
  };
  return {
    apply: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.applyQueue>[0]) => consoleApi.applyQueue(req), onSuccess: refresh }),
    remove: useMutation({ mutationFn: (req: { name: string; revision: string }) => consoleApi.deleteQueue(req), onSuccess: refresh }),
    send: useMutation({ mutationFn: (req: { name: string; body: string }) => consoleApi.sendQueueMessage(req), onSuccess: refresh }),
    redrive: useMutation({ mutationFn: (req: { name: string }) => consoleApi.redriveQueue(req), onSuccess: refresh }),
    purge: useMutation({ mutationFn: (req: { name: string; dead: boolean }) => consoleApi.purgeQueue(req), onSuccess: refresh }),
  };
}

/** デプロイの様子（コントローラーがリポジトリの YAML を入れた結果と履歴）。保存のあと 15 秒ほどで変わるので短めに読み直す */
export function useDeployments() {
  return useQuery({
    queryKey: ["console", "deployments"],
    queryFn: ({ signal }) => consoleApi.listDeployments({}, { signal }),
    staleTime: 5_000,
    refetchInterval: 10_000,
  });
}

/** オブジェクトを置く。Connect ではなく HTTP の PUT（同じオリジンなので Access の Cookie が付く） */
export async function uploadObject(bucket: string, key: string, file: File): Promise<void> {
  const res = await fetch(objectUrl(bucket, key), { method: "PUT", body: file, headers: { "Content-Type": "application/octet-stream" } });
  if (!res.ok) throw new Error(res.status === 413 ? "ファイルが大きすぎます" : res.status === 400 ? "この名前では置けません" : `アップロードできませんでした（HTTP ${res.status}）`);
}

/** オブジェクトを取り出す URL（ファイルとして保存される） */
export function objectUrl(bucket: string, key: string): string {
  return `/_objects/${encodeURIComponent(bucket)}/${key.split("/").map(encodeURIComponent).join("/")}`;
}

/** バケット・オブジェクト・CDN の変更。終わったら一覧を読み直す */
export function useStorageMutations() {
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: bucketsKey });
    void qc.invalidateQueries({ queryKey: cdnKey });
    void qc.invalidateQueries({ queryKey: ["console", "objects"] });
  };
  return {
    createBucket: useMutation({ mutationFn: (req: { name: string; public: boolean }) => consoleApi.createBucket(req), onSuccess: refresh }),
    updateBucket: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.updateBucket>[0]) => consoleApi.updateBucket(req), onSuccess: refresh }),
    deleteBucket: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteBucket>[0]) => consoleApi.deleteBucket(req), onSuccess: refresh }),
    deleteObject: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteObject>[0]) => consoleApi.deleteObject(req), onSuccess: refresh }),
    upload: useMutation({
      // items のパスはバケットの中のキー（planUpload で今いるフォルダーを付けたもの）。少しずつ並べて置く。
      // 置いたあと、同じ名前の古いファイルが Cloudflare のエッジに残らないよう、その URL のキャッシュを消す（purge が false なら消さない）。
      // 返り値はキャッシュを消せなかった理由（空なら問題なし）
      mutationFn: async ({ bucket, items, onProgress, purge }: { bucket: string; items: UploadItem[]; onProgress: (done: number, total: number) => void; purge: boolean }) => {
        await uploadAll(items, (it) => uploadObject(bucket, it.path, it.file), onProgress);
        if (!purge) return "";
        const problems: string[] = [];
        for (let i = 0; i < items.length; i += 100) {
          const res = await consoleApi.purgeCache({ kind: "bucket", name: bucket, keys: items.slice(i, i + 100).map((it) => it.path) });
          if (res.problem) problems.push(res.problem);
        }
        return problems[0] ?? "";
      },
      onSettled: refresh,
    }),
    purgeCache: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.purgeCache>[0]) => consoleApi.purgeCache(req) }),
    applyDistribution: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.applyDistribution>[0]) => consoleApi.applyDistribution(req), onSuccess: refresh }),
    deleteDistribution: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteDistribution>[0]) => consoleApi.deleteDistribution(req), onSuccess: refresh }),
  };
}

/** 保存・削除・監視の同期。終わったら一覧と容量を読み直す（API を変えると、関数の「渡している API」も変わる） */
export function useComputeMutations() {
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: functionsKey });
    void qc.invalidateQueries({ queryKey: apisKey });
    void qc.invalidateQueries({ queryKey: ["console", "databases"] });
    void qc.invalidateQueries({ queryKey: ["console", "buckets"] });
    void qc.invalidateQueries({ queryKey: secretsKey });
    void qc.invalidateQueries({ queryKey: ["console", "capacity"] });
  };
  return {
    applyFunction: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.applyFunction>[0]) => consoleApi.applyFunction(req), onSuccess: refresh }),
    deleteFunction: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteFunction>[0]) => consoleApi.deleteFunction(req), onSuccess: refresh }),
    applyApi: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.applyApi>[0]) => consoleApi.applyApi(req), onSuccess: refresh }),
    deleteApi: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteApi>[0]) => consoleApi.deleteApi(req), onSuccess: refresh }),
    createApiKey: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.createApiKey>[0]) => consoleApi.createApiKey(req), onSuccess: refresh }),
    deleteApiKey: useMutation({ mutationFn: (req: Parameters<typeof consoleApi.deleteApiKey>[0]) => consoleApi.deleteApiKey(req), onSuccess: refresh }),
    syncAlerts: useMutation({ mutationFn: () => consoleApi.syncAlerts({}) }),
  };
}
