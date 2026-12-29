/** 本地选样只往返可读版本的标识与范围，消息文本不随推荐返回。 */
import {
  count,
  grantID,
  invalid,
  nonempty,
  record,
  sourceInstant,
} from "../api.ts";
import { digest, sourceScope, type Head } from "../permissions.ts";
import { reference, sameConversation } from "./records.ts";

/** 手选目标。层级 1 保留原文，不加入本批。 */
interface Pick {
  /** 绑定本机的版本号。 */
  id: string;
  /** 2 为摘要，3 为主题建议。 */
  level: 2 | 3;
}

/** 所有条件都随查询提交。手选必须原样保留，不能默认为重新推荐。 */
export interface SampleQuery {
  /** 权限和分类的本机身份。 */
  expectedIdentity: string;
  /** 本批开始时的权限修订。 */
  expectedRevision: number;
  /** 推荐与精确选择互斥。 */
  mode: "recommend" | "manual";
  /** 只限制推荐数量。 */
  count: number;
  /** 可选起始日，含当天。 */
  after: string;
  /** 可选结束日，含当天。 */
  before: string;
  /** 当前有效项目的指纹。 */
  project: string;
  /** 限定一个会话时给出稳定编号。 */
  conversation: string;
  /** 在标题和当前路径查找的优先词。 */
  keyword: string;
  /** 优先领域，只影响顺序。 */
  priority: string;
  /** 这些会话的全部版本均临时排除。 */
  excluded: string[];
  /** 精确版本及目标。 */
  selected: Pick[];
  /** 再次核对时带回原范围摘要。 */
  check: string;
}

/** 初次打开只看本地候选，移除限制后也不能自动把新内容纳入本批。 */
export function initialQuery(head: Head): SampleQuery {
  return {
    expectedIdentity: head.identity,
    expectedRevision: head.revision,
    mode: "manual",
    count: 5,
    after: "",
    before: "",
    project: "",
    conversation: "",
    keyword: "",
    priority: "",
    excluded: [],
    selected: [],
    check: "",
  };
}

/** 手动归属不得通过不可见格式区分，后台仍独立校验。 */
export function categoryName(v: unknown): v is string {
  return (
    typeof v === "string" &&
    (v === "" ||
      ([...v].length <= 128 &&
        v.trim() === v &&
        /[^\p{M} ]/u.test(v) &&
        !/[\p{C}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\p{Variation_Selector}\u2800]/u.test(
          v,
        ) &&
        !/[\p{Zs}]/u.test(v.replaceAll(" ", ""))))
  );
}

async function hash(s: string) {
  const bytes = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(s),
  );
  return Array.from(new Uint8Array(bytes), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
}

/** 选样状态作为筛选条件时仍保留拒绝原因。 */
export const stateNames = {
  /** 允许本机选择，未取得外发批准。 */
  ready: "可选",
  /** 命中持久拒绝规则。 */
  only: "只归档",
  /** 不能排除命中限制。 */
  unknown: "归属待核",
  /** 缺分支依据。 */
  branch: "路径待核",
  /** 临时主动排除。 */
  excluded: "本批排除",
  /** 不符合会话、日期或项目条件。 */
  outside: "范围外",
} as const;

/** 只归档规则必须明确指定一种现有范围。 */
export const ruleNames = {
  /** 仅同一稳定会话。 */
  conversation: "整个会话",
  /** 来源提供的稳定项目，保留集合边界。 */
  project: "来源项目",
  /** 同集合内手动指定的项目。 */
  manual: "本地项目",
  /** 跨来源手动分类。 */
  domain: "同一领域",
  /** 同一账号集合。 */
  collection: "整个集合",
  /** 包括本来源全部集合。 */
  source: "整个来源",
} as const;

function stateOf(s: unknown): keyof typeof stateNames {
  if (typeof s !== "string" || !Object.hasOwn(stateNames, s)) return invalid();
  return s as keyof typeof stateNames;
}

/** 从已知名称映射回后台认可的规则种类。 */
export function ruleKind(s: unknown): keyof typeof ruleNames {
  if (typeof s !== "string" || !Object.hasOwn(ruleNames, s)) return invalid();
  return s as keyof typeof ruleNames;
}

function target(v: unknown): 1 | 2 | 3 {
  if (v === 1 || v === 2 || v === 3) return v;
  return invalid();
}

async function row(v: unknown, q: SampleQuery) {
  if (
    !record(v) ||
    Object.keys(v).length !== 12 ||
    !record(v.category) ||
    Object.keys(v.category).length !== 2
  )
    return invalid();
  const {
    id,
    title,
    created,
    sourceProject,
    sourceId,
    project,
    characters,
    hit,
  } = v;
  const ref = reference(v.ref),
    level = target(v.level),
    state = stateOf(v.state);
  const local = v.category.project,
    domain = v.category.domain;
  if (
    !digest(id) ||
    !nonempty(title) ||
    (created !== "" && !sourceInstant(created)) ||
    !categoryName(local) ||
    !categoryName(domain) ||
    typeof sourceProject !== "string" ||
    (sourceProject !== "" && !nonempty(sourceProject)) ||
    (sourceId !== "" && !digest(sourceId)) ||
    (sourceProject === "") !== (sourceId === "") ||
    (project !== "" && !digest(project)) ||
    (!local && project !== sourceId) ||
    (local && !project) ||
    !count(characters) ||
    typeof hit !== "boolean" ||
    (state === "ready"
      ? characters === 0
      : characters !== 0 || level !== 1 || hit)
  )
    return invalid();
  if (
    id !==
    (await hash(
      "catalog\0" + q.expectedIdentity + (await hash(ref.id + ref.version)),
    ))
  )
    return invalid();
  const day = created.slice(0, 10);
  const outside = !!(
    (q.project && q.project !== project) ||
    (q.conversation && q.conversation !== ref.id) ||
    ((q.after || q.before) &&
      (!day || day < q.after || (q.before && day > q.before)))
  );
  if (
    state !== "only" &&
    state !== "unknown" &&
    ((state === "excluded") !== q.excluded.includes(ref.id) ||
      (state !== "excluded" && (state === "outside") !== outside))
  )
    return invalid();
  return {
    id,
    title,
    created,
    sourceProject,
    sourceId,
    project,
    characters,
    hit,
    ref,
    state,
    level,
    category: { project: local, domain },
  };
}

/** 一个可读的确切版本，不含原始正文。 */
export type SampleRow = Awaited<ReturnType<typeof row>>;

function rule(v: unknown, rows: Map<string, SampleRow>) {
  if (!record(v) || Object.keys(v).length !== 6) return invalid();
  const by = ruleKind(v.by);
  const { source, collection, example, id, matches } = v;
  if (
    !grantID(id) ||
    !count(matches) ||
    matches > rows.size ||
    typeof source !== "string" ||
    typeof collection !== "string" ||
    typeof example !== "string" ||
    (matches === 0) !== (example === "")
  )
    return invalid();
  if (by === "domain") {
    if (source || collection) return invalid();
  } else if (by === "source") {
    if (collection || (source !== "example" && source !== "chatgpt"))
      return invalid();
  } else sourceScope(source, collection);
  const sample = rows.get(example);
  if (
    matches &&
    (!sample ||
      sample.state !== "only" ||
      (source && sample.ref.source !== source) ||
      (collection && sample.ref.collection !== collection) ||
      (by === "domain" && !sample.category.domain) ||
      (by === "manual" && !sample.category.project) ||
      (by === "project" && !sample.sourceId))
  )
    return invalid();
  return { id, by, source, collection, matches, example, sample };
}

// 只重建后台字段顺序固定的 ASCII 清单。标题、排序、统计和未入选版本不参与摘要。
function item(v: unknown, rows: Map<string, SampleRow>) {
  if (!record(v) || Object.keys(v).length !== 5) return invalid();
  const { id, path, step } = v;
  const level = target(v.level);
  if (
    !digest(id) ||
    !digest(path) ||
    level === 1 ||
    step !== (level === 2 ? "summary" : "topic")
  )
    return invalid();
  const r = rows.get(id),
    ref = reference(v.ref);
  if (
    !r ||
    r.level !== level ||
    r.state !== "ready" ||
    !sameConversation(r.ref, ref) ||
    r.ref.version !== ref.version
  )
    return invalid();
  return { id, level, ref, path, step };
}

/** 核对当前修订、手选归属和本次清单摘要，拒绝夹带、自动补位或把旧结果交给新操作。 */
export async function sampleView(v: unknown, q: SampleQuery) {
  if (
    !record(v) ||
    Object.keys(v).length !== 9 ||
    !record(v.head) ||
    Object.keys(v.head).length !== 2 ||
    !Array.isArray(v.rows) ||
    !Array.isArray(v.rules) ||
    !Array.isArray(v.items)
  )
    return invalid();
  const { locked, unavailable, isolated, checked } = v;
  const { identity, revision } = v.head;
  if (
    identity !== q.expectedIdentity ||
    revision !== q.expectedRevision ||
    !count(locked) ||
    !count(unavailable) ||
    !count(isolated) ||
    checked !== !!q.check ||
    (q.check && v.digest !== q.check) ||
    v.items.length > 1000 ||
    v.rules.length > revision
  )
    return invalid();
  const rows = await Promise.all(v.rows.map((entry: unknown) => row(entry, q)));
  const byID = new Map(rows.map((r) => [r.id, r]));
  const rules = v.rules.map((entry: unknown) => rule(entry, byID));
  const items = v.items.map((entry: unknown) => item(entry, byID));
  if (
    byID.size !== rows.length ||
    new Set(rules.map((r) => r.id)).size !== rules.length ||
    items.length !== rows.filter((r) => r.level !== 1).length ||
    items.some((x, i) => i > 0 && x.id <= (items[i - 1]?.id ?? "")) ||
    new Set(items.map((x) => x.ref.id)).size !== items.length
  )
    return invalid();
  if (q.mode === "manual") {
    const picks = new Map(q.selected.map((p) => [p.id, p.level]));
    if (
      picks.size !== items.length ||
      items.some((x) => picks.get(x.id) !== x.level)
    )
      return invalid();
  } else if (items.length > q.count || items.some((x) => x.level !== 2))
    return invalid();
  const expected = items.length
    ? await hash(
        "local-sample-v1\0" + JSON.stringify([{ identity, revision }, items]),
      )
    : "";
  if (v.digest !== expected) return invalid();
  return {
    rows,
    items,
    rules,
    digest: expected,
    locked,
    unavailable,
    isolated,
    checked,
  };
}

/** 只在当前页面和修订中使用的选样状态。 */
export type SampleView = Awaited<ReturnType<typeof sampleView>>;

/** 在原列表中调整一个会话的目标，切换版本时移出同会话旧版。 */
export function withLevel(
  q: SampleQuery,
  s: SampleView,
  r: SampleRow,
  level: 1 | 2 | 3,
): SampleQuery {
  const next = excludeConversation(q, s, r.ref.id);
  if (level !== 1) {
    if (r.state !== "ready") return invalid();
    next.selected.push({ id: r.id, level });
  }
  return { ...next, excluded: q.excluded };
}

/** 临时排除整条会话或撤去先前的排除。两种操作均清除原清单的核对状态。 */
export function excludeConversation(
  q: SampleQuery,
  s: SampleView,
  id: string,
): SampleQuery {
  const selected = s.items
    .filter((x) => x.ref.id !== id)
    .map(({ id, level }) => ({ id, level }));
  const excluded = q.excluded.includes(id)
    ? q.excluded.filter((x) => x !== id)
    : [...q.excluded, id];
  return { ...q, mode: "manual", selected, excluded, check: "" };
}
