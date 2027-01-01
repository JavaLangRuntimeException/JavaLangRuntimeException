// テーブル（DynamoDB）とロールのフォーム（純粋な関数）。決まりは backend の domain/service の table.go・role.go と同じ

export type KeyForm = { name: string; type: string };
export type IndexForm = { name: string; partition: KeyForm; sort: KeyForm };
export type TableForm = { name: string; partition: KeyForm; sort: KeyForm; ttl: string; indexes: IndexForm[] };

export const keyTypes = [
  { id: "S", label: "文字列" },
  { id: "N", label: "数" },
  { id: "B", label: "バイト列" },
] as const;

export const MAX_INDEXES = 5;

const emptyKey = (): KeyForm => ({ name: "", type: "S" });

export function emptyIndex(): IndexForm {
  return { name: "", partition: emptyKey(), sort: emptyKey() };
}

export function emptyTableForm(): TableForm {
  return { name: "", partition: { name: "id", type: "S" }, sort: emptyKey(), ttl: "", indexes: [] };
}

type Key = { name: string; type: string };
type Spec = { name: string; partitionKey?: Key; sortKey?: Key; ttlAttribute: string; indexes: readonly { name: string; partitionKey?: Key; sortKey?: Key }[] };

const keyForm = (k?: Key): KeyForm => (k ? { name: k.name, type: k.type } : emptyKey());
const keyOut = (k: KeyForm) => (k.name.trim() === "" ? undefined : { name: k.name.trim(), type: k.type });

export function tableFormOf(s: Spec): TableForm {
  return {
    name: s.name,
    partition: keyForm(s.partitionKey),
    sort: keyForm(s.sortKey),
    ttl: s.ttlAttribute,
    indexes: s.indexes.map((i) => ({ name: i.name, partition: keyForm(i.partitionKey), sort: keyForm(i.sortKey) })),
  };
}

export function tableSpecOf(f: TableForm) {
  return {
    name: f.name.trim(),
    partitionKey: keyOut(f.partition),
    sortKey: keyOut(f.sort),
    ttlAttribute: f.ttl.trim(),
    indexes: f.indexes.map((i) => ({ name: i.name.trim(), partitionKey: keyOut(i.partition), sortKey: keyOut(i.sort) })),
  };
}

const NAME_RE = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/;
const ATTR_RE = /^[A-Za-z0-9_.-]{1,100}$/;

export type TableErrors = Partial<Record<keyof TableForm, string>>;

export function tableFormErrors(f: TableForm): TableErrors {
  const e: TableErrors = {};
  const name = f.name.trim();
  if (!NAME_RE.test(name) || name.length < 3) e.name = "英小文字で始め、英小文字・数字・ハイフンで 3〜40 文字";
  const bad = (k: KeyForm, required: boolean) => (required || k.name.trim() !== "") && !ATTR_RE.test(k.name.trim());
  const same = (p: KeyForm, s: KeyForm) => s.name.trim() !== "" && p.name.trim() === s.name.trim();
  const attr = "英数字と _ . - で 100 文字まで";
  if (bad(f.partition, true)) e.partition = attr;
  if (bad(f.sort, false)) e.sort = attr;
  else if (same(f.partition, f.sort)) e.sort = "パーティションキーとは別の属性にしてください";
  if (f.ttl.trim() !== "" && !ATTR_RE.test(f.ttl.trim())) e.ttl = attr;
  const names = f.indexes.map((i) => i.name.trim());
  if (f.indexes.some((i) => !/^[A-Za-z0-9_.-]{3,100}$/.test(i.name.trim()))) e.indexes = "索引の名前は、英数字と _ . - で 3〜100 文字";
  else if (new Set(names).size !== names.length) e.indexes = "索引の名前が重なっています";
  else if (f.indexes.some((i) => bad(i.partition, true) || bad(i.sort, false) || same(i.partition, i.sort))) e.indexes = "索引のキーの名前を確かめてください";
  return e;
}

// ---- 項目 ----

/** DynamoDB の JSON（{"S":"a"}）の値 */
export type AttributeValue = Record<string, unknown>;
export type Item = Record<string, AttributeValue>;

/** 表に出す短い文字。入れ子はそのまま JSON にする */
export function valueText(v: AttributeValue | undefined): string {
  if (!v) return "";
  const [type, body] = Object.entries(v)[0] ?? ["", ""];
  if (type === "S" || type === "N") return String(body);
  if (type === "NULL") return "null";
  if (type === "BOOL") return String(body);
  return JSON.stringify(plain(v));
}

/** 型の印を外した、ふつうの JSON（見るためだけ。数は桁が落ちないように文字のまま） */
function plain(v: AttributeValue): unknown {
  const [type, body] = Object.entries(v)[0] ?? ["", null];
  if (type === "L") return (body as AttributeValue[]).map(plain);
  if (type === "M") return Object.fromEntries(Object.entries(body as Item).map(([k, x]) => [k, plain(x)]));
  if (type === "NULL") return null;
  return body;
}

/** 表の列。キーを先に、ほかは出てきた順に max 個まで */
export function columnsOf(items: readonly Item[], keys: readonly string[], max = 6): string[] {
  const rest = [...new Set(items.flatMap((i) => Object.keys(i)))].filter((k) => !keys.includes(k));
  return [...keys, ...rest].slice(0, Math.max(max, keys.length));
}

export function keyOfItem(item: Item, keys: readonly string[]): Item {
  return Object.fromEntries(keys.filter((k) => item[k]).map((k) => [k, item[k] as AttributeValue]));
}

/** 調べるときに送る DynamoDB の JSON。キーの値が空なら全部を順に読む（Scan） */
export function searchRequest(keys: { partition: KeyForm; sort?: KeyForm; index?: string }, value: string, sortFrom: string, start?: Item) {
  const base = { Limit: 50, ...(keys.index ? { IndexName: keys.index } : {}), ...(start ? { ExclusiveStartKey: start } : {}) };
  if (value === "") return { operation: "Scan", body: JSON.stringify(base) };
  const sort = keys.sort?.name ? keys.sort : undefined;
  const bySort = sort && sortFrom !== "" ? sort : undefined;
  return {
    operation: "Query",
    body: JSON.stringify({
      ...base,
      // 数は前方一致にできないので、その値から上を読む
      KeyConditionExpression: bySort ? (bySort.type === "N" ? "#p = :p AND #s >= :s" : "#p = :p AND begins_with(#s, :s)") : "#p = :p",
      ExpressionAttributeNames: { "#p": keys.partition.name, ...(bySort ? { "#s": bySort.name } : {}) },
      ExpressionAttributeValues: { ":p": { [keys.partition.type]: value }, ...(bySort ? { ":s": { [bySort.type]: sortFrom } } : {}) },
    }),
  };
}

// ---- ロール ----

/** names は対象の名前（"*" は全部）。フォームで表せない細かい許可は、raw に元のまま持ち、YAML で直す */
export type StatementForm = { effect: string; service: string; actions: string[]; names: string[]; raw?: { actions: string[]; resources: string[] } };
export type RoleForm = { name: string; description: string; statements: StatementForm[] };

export type RoleAction = { id: string; label: string; note: string; actions: string[] };
export type RoleService = { id: string; label: string; type: string; target: string; actions: RoleAction[] };

const act = (service: string, id: string, label: string, note: string, ...names: string[]): RoleAction => ({ id, label, note, actions: names.map((n) => `${service}:${n}`) });

/** ロールで使えるサービス。対象は「種類/名前」（type/name）で書く */
export const roleServices: RoleService[] = [
  {
    id: "dynamodb",
    label: "DynamoDB",
    type: "table",
    target: "テーブル",
    actions: [
      act("dynamodb", "read", "読む", "GetItem・Query・Scan など", "GetItem", "BatchGetItem", "Query", "Scan", "DescribeTable", "ConditionCheckItem"),
      act("dynamodb", "write", "書く", "PutItem・UpdateItem", "PutItem", "UpdateItem"),
      act("dynamodb", "delete", "消す", "DeleteItem", "DeleteItem"),
    ],
  },
  {
    id: "s3",
    label: "Storage（S3）",
    type: "bucket",
    target: "バケット",
    actions: [act("s3", "read", "読む", "GetObject・一覧", "GetObject", "ListBucket"), act("s3", "write", "置く", "PutObject", "PutObject"), act("s3", "delete", "消す", "DeleteObject", "DeleteObject")],
  },
  {
    id: "rds-db",
    label: "RDS",
    type: "database",
    target: "データベース",
    actions: [act("rds-db", "connect", "つなぐ", "中では全部できる", "connect")],
  },
  {
    id: "sqs",
    label: "Queues（SQS）",
    type: "queue",
    target: "キュー",
    actions: [
      act("sqs", "send", "入れる", "SendMessage", "SendMessage", "GetQueueUrl"),
      act("sqs", "receive", "取り出す", "ReceiveMessage・DeleteMessage", "ReceiveMessage", "DeleteMessage", "GetQueueAttributes"),
    ],
  },
  {
    id: "logs",
    label: "CloudWatch Logs",
    type: "log-group",
    target: "ロググループ",
    actions: [act("logs", "write", "書く", "PutLogEvents", "CreateLogGroup", "CreateLogStream", "PutLogEvents"), act("logs", "read", "読む", "FilterLogEvents", "FilterLogEvents", "GetLogEvents")],
  },
  {
    id: "firehose",
    label: "Data Firehose",
    type: "stream",
    target: "配信ストリーム",
    actions: [act("firehose", "write", "送る", "PutRecord", "PutRecord", "PutRecordBatch", "DescribeDeliveryStream")],
  },
];

export function roleService(id: string): RoleService {
  return roleServices.find((s) => s.id === id) ?? roleServices[0]!;
}

export function emptyStatement(service = "dynamodb"): StatementForm {
  return { effect: "Allow", service, actions: [...roleService(service).actions[0]!.actions], names: [] };
}

export function emptyRoleForm(): RoleForm {
  return { name: "", description: "", statements: [emptyStatement()] };
}

type RoleSpec = { name: string; description: string; statements: readonly { effect: string; actions: readonly string[]; resources: readonly string[] }[] };

/** バケットは、一覧（bucket/a）と中のファイル（bucket/a/*）の両方に許可が要る */
function resourcesOf(service: RoleService, names: readonly string[]): string[] {
  return names.flatMap((n) => (n === "*" ? ["*"] : service.type === "bucket" ? [`bucket/${n}`, `bucket/${n}/*`] : [`${service.type}/${n}`]));
}

const same = (a: readonly string[], b: readonly string[]) => a.length === b.length && a.every((x) => b.includes(x));

function statementOf(x: RoleSpec["statements"][number]): StatementForm {
  const service = roleServices.find((s) => x.actions.length > 0 && x.actions.every((a) => a.startsWith(`${s.id}:`)));
  const raw: StatementForm = { effect: x.effect, service: service?.id ?? "", actions: [...x.actions], names: [], raw: { actions: [...x.actions], resources: [...x.resources] } };
  if (!service) return raw;
  const names = [...new Set(x.resources.map((r) => (r === "*" ? "*" : r.startsWith(`${service.type}/`) ? r.slice(service.type.length + 1) : "")))].filter((n) => service.type !== "bucket" || !n.endsWith("/*"));
  const picked = service.actions.filter((a) => a.actions.every((y) => x.actions.includes(y))).flatMap((a) => a.actions);
  // 作り直して同じになるものだけを、フォームで直させる
  if (!same(picked, x.actions) || !same(resourcesOf(service, names), x.resources)) return raw;
  return { effect: x.effect, service: service.id, actions: [...x.actions], names };
}

export function roleFormOf(s: RoleSpec): RoleForm {
  return { name: s.name, description: s.description, statements: s.statements.map(statementOf) };
}

export function roleSpecOf(f: RoleForm) {
  return {
    name: f.name.trim(),
    description: f.description.trim(),
    statements: f.statements.map((s) => ({ effect: s.effect, ...(s.raw ?? { actions: s.actions, resources: resourcesOf(roleService(s.service), s.names) }) })),
  };
}

export function toggleActions(current: readonly string[], actions: readonly string[]): string[] {
  const on = actions.every((a) => current.includes(a));
  return on ? current.filter((a) => !actions.includes(a)) : [...current, ...actions.filter((a) => !current.includes(a))];
}

export type RoleErrors = Partial<Record<keyof RoleForm, string>>;

export function roleFormErrors(f: RoleForm): RoleErrors {
  const e: RoleErrors = {};
  if (!NAME_RE.test(f.name.trim())) e.name = "英小文字で始め、英小文字・数字・ハイフンで 40 文字まで";
  if (f.description.trim().length > 200) e.description = "200 文字まで";
  const s = f.statements.filter((x) => !x.raw);
  if (s.some((x) => x.actions.length === 0)) e.statements = "できることを 1 つ以上選んでください";
  else if (s.some((x) => x.names.length === 0)) e.statements = "対象を 1 つ以上選んでください";
  return e;
}
