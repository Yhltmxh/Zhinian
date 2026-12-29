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
import { jobID } from "../tasks/jobs.ts";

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
    }
);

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
  if (
    state === "available" &&
    Object.keys(value).length === 8 &&
    nonempty(title) &&
    count(messages) &&
    messages > 0 &&
    messages <= 4096
  )
    return { id, jobId, number, submitted, state, title, messages, readGrant };
  return invalid();
}

/** 未配对或退回无权时不能沿用旧清单。拒绝重号和不完整的可见状态。 */
export function catalog(value: unknown): Catalog {
  if (!record(value) || !Array.isArray(value.rows) || !count(value.isolated))
    return invalid();
  const rows = value.rows.map(row);
  if (new Set(rows.map((r) => r.id)).size !== rows.length) return invalid();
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

function message(v: unknown, n: number, parentKey: string): Message {
  if (!record(v)) return invalid();
  const { key, parent, position, role, text, at } = v;
  if (
    !nonempty(key) ||
    parent !== parentKey ||
    position !== n ||
    (role !== "user" && role !== "assistant" && role !== "unknown") ||
    !nonempty(text) ||
    typeof at !== "string"
  )
    return invalid();
  if (at && !sourceInstant(at)) return invalid();
  return { key, parent, position, role, text, at };
}

/** 详情必须对应已获阅读许可的选择编号，原文位置只作展示，不生成文件或外站链接。 */
export function original(value: unknown, selected: Row) {
  if (
    selected.state !== "available" ||
    !record(value) ||
    value.id !== selected.id ||
    !record(value.ref) ||
    !record(value.input)
  )
    return invalid();
  const { id, version, source, collection } = value.ref;
  const scope = sourceScope(source, collection);
  const { title, key, location, created, projectName, projectKey } =
    value.input;
  if (
    (created !== undefined && !sourceInstant(created)) ||
    ((projectName !== undefined || projectKey !== undefined) &&
      (!nonempty(projectName) || !nonempty(projectKey))) ||
    value.input.source !== source ||
    value.input.collection !== collection ||
    typeof id !== "string" ||
    !/^C[0-9a-f]{64}$/u.test(id) ||
    !digest(version) ||
    value.path !== scope.source + "/" + id + "/对话.md" ||
    title !== selected.title ||
    !nonempty(key) ||
    !nonempty(location) ||
    !Array.isArray(value.input.messages) ||
    value.input.messages.length !== selected.messages
  )
    return invalid();
  let parent = "";
  const seen = new Set<string>();
  const messages = value.input.messages.map((v: unknown, index: number) => {
    const item = message(v, index + 1, parent);
    if (seen.has(item.key)) return invalid();
    seen.add(item.key);
    parent = item.key;
    return item;
  });
  return {
    id: selected.id,
    ref: { id, version, ...scope },
    input: {
      key,
      ...scope,
      title,
      location,
      messages,
      ...(sourceInstant(created) ? { created } : {}),
      ...(nonempty(projectName) && nonempty(projectKey)
        ? { projectName, projectKey }
        : {}),
    },
    path: value.path,
  };
}
