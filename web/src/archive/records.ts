/** 只展示已按当前读权取得的归档，核对供用户追溯的原话与位置。 */
import {
  grantID,
  sourceInstant,
  count,
  instant,
  invalid,
  nonempty,
  record,
} from "../api.ts";
import { digest, sourceScope } from "../permissions.ts";
import type { Citation } from "./citations.ts";
import { jobID } from "../tasks/jobs.ts";

/** 核对一次真实的会话版本，供归档阅读与本地选样共用。 */
export function reference(value: unknown) {
  if (!record(value) || Object.keys(value).length !== 4) return invalid();
  const { source, collection, id, version } = value;
  const scope = sourceScope(source, collection);
  if (
    typeof id !== "string" ||
    !/^C[0-9a-f]{64}$/u.test(id) ||
    !digest(version)
  )
    return invalid();
  return { ...scope, id, version };
}

/** 同一标题可以属于不同的会话、集合或账号，切换版本时逐项核对。 */
export function sameConversation(
  left: ReturnType<typeof reference>,
  right: ReturnType<typeof reference>,
) {
  return (
    left.id === right.id &&
    left.source === right.source &&
    left.collection === right.collection
  );
}

/** 后台清单行，未授权或原文异常时都不能带标题和消息数。 */
export type Row = {
  /** 本机策略身份与会话版本组合出的阅读编号。 */
  id: string;
  /** 可查询该项结果的签收任务。 */
  jobId: string;
  /** 本批中的位置，从 1 开始。 */
  number: number;
  /** 本地签收时刻，与对话发生时间分开。 */
  submitted: string;
} & (
  | {
      /** 未获阅读许可。 */
      state: "locked";
    }
  | {
      /** 已获准但证据不可用，仍可按编号撤销。 */
      state: "unavailable";
      /** 当前阅读许可的标识。 */
      readGrant: string;
    }
  | {
      /** 可以发起一次明确的原文查询。 */
      state: "available";
      /** 可在权限清单里核对的阅读许可。 */
      readGrant: string;
      /** 经许可展示的原始标题。 */
      title: string;
      /** 当前版原话数量，应与详情一致。 */
      messages: number;
      /** 已核实的会话与视图版本。 */
      ref: ReturnType<typeof reference>;
      /** 首份、完整追加或先后待核对的并列关系。 */
      relation: "initial" | "append" | "parallel";
      /** 仅在比照版本也可读时给出对应清单编号。 */
      comparedTo?: string;
    }
);

/** 详情和同会话版本选择器只能接收已获准且核实的清单项。 */
export type Readable = Extract<
  Row,
  {
    /** 只有该状态具备原文编号和已核实的阅读许可。 */
    state: "available";
  }
>;

/** 归档按签收信息重建，无法核对的任务单列。 */
export interface Catalog {
  /** 同一版本只出现一次。 */
  rows: Row[];
  /** 无法从任务记录核实进度的任务数量。 */
  isolated: number;
}

function row(value: unknown): Row {
  if (!record(value)) return invalid();
  const { id, jobId, number, submitted, state, title, messages, readGrant } =
    value;
  if (
    !digest(id) ||
    !jobID(jobId) ||
    !count(number) ||
    number === 0 ||
    number > 1000 ||
    !instant(submitted)
  )
    return invalid();
  if (state === "locked" && Object.keys(value).length === 5)
    return { id, jobId, number, submitted, state };
  if (!grantID(readGrant)) return invalid();
  if (state === "unavailable" && Object.keys(value).length === 6)
    return { id, jobId, number, submitted, state, readGrant };
  const { relation, comparedTo } = value;
  if (
    state === "available" &&
    (relation === "initial" ||
      relation === "append" ||
      relation === "parallel") &&
    (comparedTo === undefined ||
      (relation !== "initial" && digest(comparedTo))) &&
    Object.keys(value).length === (comparedTo ? 11 : 10) &&
    nonempty(title) &&
    count(messages) &&
    messages > 0 &&
    messages <= 4096
  )
    return {
      id,
      jobId,
      number,
      submitted,
      state,
      title,
      messages,
      readGrant,
      ref: reference(value.ref),
      relation,
      ...(comparedTo ? { comparedTo } : {}),
    };
  return invalid();
}

// 比照只能指向同一会话的另一份可读版本。完整追加保留原题和全部旧消息。
function checkBasis(selected: Readable, basis?: Row) {
  if (!selected.comparedTo && !basis) return;
  if (
    basis?.state !== "available" ||
    basis.id !== selected.comparedTo ||
    basis.id === selected.id ||
    basis.ref.version === selected.ref.version ||
    !sameConversation(basis.ref, selected.ref) ||
    (selected.relation === "append" &&
      (basis.title !== selected.title || basis.messages >= selected.messages))
  )
    return invalid();
}

/** 未配对或退回无权时不能沿用旧清单。拒绝重号和不完整的可见状态。 */
export function catalog(value: unknown): Catalog {
  if (!record(value) || !Array.isArray(value.rows) || !count(value.isolated))
    return invalid();
  const rows = value.rows.map(row);
  const index = new Map(rows.map((r) => [r.id, r]));
  if (index.size !== rows.length) return invalid();
  const versions = new Set<string>();
  const checked = new Set<string>();
  for (const r of rows) {
    if (r.state !== "available") continue;
    const key = r.ref.id + r.ref.version;
    if (versions.has(key)) return invalid();
    versions.add(key);
    if (!r.comparedTo || checked.has(r.id)) continue;
    // 文件先有依据再生成新清单。即使先后不明，两份记录也不能互为保存依据。
    const path = new Set<string>();
    let current: Row | undefined = r;
    while (
      current?.state === "available" &&
      current.comparedTo &&
      !checked.has(current.id)
    ) {
      if (path.has(current.id)) return invalid();
      path.add(current.id);
      const basis: Row | undefined = index.get(current.comparedTo);
      checkBasis(current, basis);
      current = basis;
    }
    for (const id of path) checked.add(id);
  }
  return { rows, isolated: value.isolated };
}

/** 一条带原始角色和父消息关系的可追溯文本。 */
export interface Message {
  /** 导出中的消息标识。 */
  key: string;
  /** 起点为空，其他消息须指向已知消息。 */
  parent: string;
  /** 在当前原话列表中从 1 开始。 */
  position: number;
  /** 不臆测无法判明的角色。 */
  role: "user" | "assistant" | "unknown";
  /** 保留原文换行与空白，仅按文本渲染。 */
  text: string;
  /** 原始带时区时间，缺失时为空串。 */
  at: string;
}

function message(v: unknown, n: number): Message {
  if (!record(v)) return invalid();
  const { key, parent, position, role, text, at } = v;
  if (
    !nonempty(key) ||
    typeof parent !== "string" ||
    position !== n ||
    (role !== "user" && role !== "assistant" && role !== "unknown") ||
    !nonempty(text) ||
    typeof at !== "string"
  )
    return invalid();
  if (at && !sourceInstant(at)) return invalid();
  return { key, parent, position, role, text, at };
}

/** 可见末端只供用户切换阅读。在输入顺序中彼此相邻的末端可能是互斥回复。 */
export function leaves(messages: Message[]) {
  const parents = new Set(messages.map((m) => m.parent));
  return messages.filter((m) => !parents.has(m.key));
}

/** 调用方先校验每个父消息都在子消息之前。只向前查选定路径，保留原序号。 */
export function pathTo(messages: Message[], tip: string) {
  const path: Message[] = [];
  for (let i = messages.length - 1; i >= 0 && tip; i--) {
    const m = messages[i];
    if (m?.key === tip) {
      path.push(m);
      tip = m.parent;
    }
  }
  return path.reverse();
}

// 已经不能双向核实的关系只作断点展示。节点编号不能当成消息键去补全路径。
function gap(v: unknown, seen: Map<string, string>) {
  if (!record(v)) return invalid();
  const { message, relation, node } = v;
  if (
    typeof message !== "string" ||
    (message !== "" && !seen.has(message)) ||
    !nonempty(node)
  )
    return invalid();
  if (relation !== "parent" && relation !== "child" && relation !== "current")
    return invalid();
  if (
    (relation === "parent" && seen.get(message) !== "") ||
    (relation === "current" && message !== "")
  )
    return invalid();
  return { message, relation, node } as const;
}

function checkedBranch(value: unknown, messages: Message[], source: string) {
  let previous = "";
  let linear = true;
  const seen = new Map<string, string>();
  for (const m of messages) {
    if (seen.has(m.key) || (m.parent !== "" && !seen.has(m.parent)))
      return invalid();
    if (m.parent !== previous) linear = false;
    seen.set(m.key, m.parent);
    previous = m.key;
  }
  if (value === undefined && linear) return undefined;
  if (source !== "chatgpt" || !record(value) || typeof value.tip !== "string")
    return invalid();
  const tip = value.tip;
  const declared = value.declared;
  if (
    declared !== undefined &&
    (tip ||
      !nonempty(declared) ||
      !leaves(messages).some((m) => m.key === declared))
  )
    return invalid();
  const choice = { tip, ...(declared ? { declared } : {}) };
  if (value.gaps !== undefined) {
    if (tip || !Array.isArray(value.gaps) || value.gaps.length === 0)
      return invalid();
    const gaps = value.gaps.map((v: unknown) => gap(v, seen));
    const missing = gaps.filter((g) => g.relation === "current").length;
    if (missing > (declared ? 0 : 1)) return invalid();
    return { ...choice, gaps };
  }
  if (linear || (tip && !leaves(messages).some((m) => m.key === tip)))
    return invalid();
  return choice;
}

function mark(v: unknown) {
  if (!record(v) || Object.keys(v).length !== 2 || !digest(v.version))
    return invalid();
  const { change, version } = v;
  if (
    change !== "original" &&
    change !== "same" &&
    change !== "revised" &&
    change !== "added" &&
    change !== "moved"
  )
    return invalid();
  return { change, version } as const;
}

// 消息标记与消息清单一一对齐。追加必须先有完整旧段，后有新增段。
function evidence(
  value: unknown,
  count: number,
  relation: string,
  prior?: number,
) {
  if (!Array.isArray(value) || value.length !== count) return invalid();
  const marks = value.map(mark);
  if (
    new Set(marks.map((m) => m.version)).size !== count ||
    marks.some((m) => (relation === "initial") !== (m.change === "original"))
  )
    return invalid();
  if (relation === "append") {
    const start = marks.findIndex((m) => m.change === "added");
    if (
      start < 1 ||
      (prior !== undefined && prior !== start) ||
      marks.some((m, i) => m.change !== (i < start ? "same" : "added"))
    )
      return invalid();
  }
  return marks;
}

/** 详情必须对应已获阅读许可的选择编号，原文位置只作展示，不生成文件或外站链接。 */
export function original(
  value: unknown,
  selected: Row,
  basis?: Readable,
  citation?: Citation,
) {
  if (
    selected.state !== "available" ||
    !record(value) ||
    value.id !== selected.id ||
    !record(value.ref) ||
    !record(value.input)
  )
    return invalid();
  checkBasis(selected, basis);
  const ref = reference(value.ref);
  const { id, version, source, collection } = ref;
  const scope = sourceScope(source, collection);
  const relation = selected.relation;
  const file = relation === "initial" ? "对话.md" : "V" + version + ".md";
  const { title, key, location, created, projectName, projectKey } =
    value.input;
  if (
    (created !== undefined && !sourceInstant(created)) ||
    ((projectName !== undefined || projectKey !== undefined) &&
      (!nonempty(projectName) || !nonempty(projectKey))) ||
    value.input.source !== source ||
    value.input.collection !== collection ||
    !sameConversation(ref, selected.ref) ||
    selected.ref.version !== version ||
    value.relation !== relation ||
    value.path !== source + "/" + id + "/" + file ||
    title !== selected.title ||
    (!nonempty(key) &&
      !(key === "" && source === "chatgpt" && relation === "initial")) ||
    !nonempty(location) ||
    !Array.isArray(value.input.messages) ||
    value.input.messages.length !== selected.messages
  )
    return invalid();
  const messages = value.input.messages.map((v: unknown, index: number) =>
    message(v, index + 1),
  );
  const branch = checkedBranch(value.input.branch, messages, scope.source);
  if (branch && relation === "append") return invalid();
  const marks = evidence(
    value.marks,
    selected.messages,
    relation,
    basis?.messages,
  );
  if (
    citation &&
    (id !== citation.conversation ||
      version !== citation.version ||
      marks[citation.position - 1]?.version !== citation.mark)
  )
    return invalid();
  return {
    id: selected.id,
    ref,
    relation,
    marks,
    input: {
      key,
      ...scope,
      title,
      location,
      messages,
      ...(branch ? { branch } : {}),
      ...(sourceInstant(created) ? { created } : {}),
      ...(nonempty(projectName) && nonempty(projectKey)
        ? { projectName, projectKey }
        : {}),
    },
    path: value.path,
  };
}
