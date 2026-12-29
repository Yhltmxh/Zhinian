/** 任务页核对本机回执与列表。命令键和原始输入不进入进度视图。 */
import { count, invalid, record } from "../api.ts";

/** 一条输入的当前结论。原因码经过配对校验，界面按本地文案解释。 */
export interface Item {
  /** 待处理、已通过、已复用、异常、已跳过。 */
  outcome: "pending" | "done" | "reused" | "failed" | "skipped";
  /** 通过或待处理时无原因。 */
  reason: "" | "duplicate" | "invalid" | "cancelled";
}

/** 已配对用户可见的进度。签收后以 ID 和修订跟踪，不凭时间推断先后。 */
export interface Job {
  /** 当前主体下的稳定任务 ID。 */
  id: string;
  /** 只接受已实现的合成演示。 */
  kind: "demo";
  /** 同一任务的落盘顺序，从 1 开始。 */
  revision: number;
  /** 终态仍需展开核对各项结果。 */
  state: "queued" | "running" | "completed" | "cancelled";
  /** 后台给出的首次签收 UTC 时刻。 */
  created: string;
  /** 最近已确认进度的 UTC 时刻。 */
  updated: string;
  /** 按签收时的固定顺序展示，位置从 1 起对外编号。 */
  items: Item[];
}

/** 损坏任务只报告总数，不让页面猜测关联或重建记录。 */
export interface JobList {
  /** 仅包括本次仍有权读取的任务。 */
  jobs: Job[];
  /** 当前需隔离核对的记录数。 */
  isolated: number;
}

function item(input: unknown): Item {
  if (!record(input)) return invalid();
  const { outcome, reason } = input;
  if (
    ((outcome === "pending" || outcome === "done") && reason === "") ||
    (outcome === "skipped" && reason === "cancelled") ||
    (outcome === "reused" && reason === "duplicate") ||
    (outcome === "failed" && reason === "invalid")
  )
    return { outcome, reason };
  return invalid();
}

// Date.parse 可将无效日期滚入下一个月。转回 UTC 比较日期与时分秒，保留原始纳秒文本。
function instant(v: unknown): v is string {
  if (
    typeof v !== "string" ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/u.test(v)
  )
    return false;
  const d = new Date(v);
  return (
    Number.isFinite(d.getTime()) &&
    d.toISOString().slice(0, 19) === v.slice(0, 19)
  );
}

/** 历史定位和回执均只接受不含路径的任务 ID。 */
export function jobID(value: unknown): value is string {
  return typeof value === "string" && /^J[0-9a-f]{64}$/u.test(value);
}

/** 任务标识必须与操作对象一致，畸形回执或自相矛盾的终态不显示为成功。 */
export function job(input: unknown, expected?: string): Job {
  if (!record(input)) return invalid();
  const { id, kind, state, revision, created, updated } = input;
  if (
    !jobID(id) ||
    (expected !== undefined && id !== expected) ||
    kind !== "demo" ||
    (state !== "queued" &&
      state !== "running" &&
      state !== "completed" &&
      state !== "cancelled") ||
    !count(revision) ||
    revision === 0 ||
    !instant(created) ||
    !instant(updated) ||
    !Array.isArray(input.items) ||
    input.items.length !== 3
  )
    return invalid();
  const items = input.items.map(item);
  let pending = false,
    skipped = 0;
  for (const i of items) {
    if (i.outcome === "pending") pending = true;
    else if (i.outcome === "skipped") skipped++;
    else if (pending || state === "queued") return invalid();
  }
  if (
    pending !== (state === "queued" || state === "running") ||
    (state === "cancelled" && !skipped) ||
    (state === "completed" && skipped === items.length)
  )
    return invalid();
  // 演示只在签收、首次领取、逐项结果和取消时推进。整批停止可一次跳过多项。
  const resolved = items.filter((i) => i.outcome !== "pending").length;
  if (state === "cancelled") {
    const processed = resolved - skipped;
    if (
      revision < (processed > 0 ? 3 + processed : 2) ||
      revision > 2 + items.length
    )
      return invalid();
  } else if (revision !== resolved + (state === "queued" ? 1 : 2))
    return invalid();
  return { id, kind, state, revision, created, updated, items };
}

/** 拒绝同一清单内的重复 ID，避免把一项的取消操作发送给其他记录。 */
export function listing(input: unknown): JobList {
  if (!record(input) || !Array.isArray(input.jobs) || !count(input.isolated))
    return invalid();
  const jobs = input.jobs.map((value: unknown) => job(value));
  if (new Set(jobs.map((j) => j.id)).size !== jobs.length) return invalid();
  return { jobs, isolated: input.isolated };
}

/** 已过时的轮询不能覆盖较新回执。清单中不再出现的项随本次读取移除。 */
export function newer(last: JobList | null, received: JobList): JobList {
  const previous = new Map(last?.jobs.map((j) => [j.id, j]));
  return {
    isolated: received.isolated,
    jobs: received.jobs.map((j) => {
      const saved = previous.get(j.id);
      return saved && saved.revision > j.revision ? saved : j;
    }),
  };
}

/** 只核对刚发出且未重放的取消命令。响应应是下一代，除指定的待办外其余进度原样保留。 */
export function cancellation(
  input: unknown,
  current: Job,
  number?: number,
): Job {
  const updated = job(input, current.id);
  if (
    updated.created !== current.created ||
    updated.kind !== current.kind ||
    updated.revision !== current.revision + 1
  )
    return invalid();
  let hits = 0;
  for (const [index, before] of current.items.entries()) {
    const after = updated.items[index];
    if (
      before.outcome === "pending" &&
      (number === undefined || index + 1 === number)
    ) {
      if (after?.outcome !== "skipped") return invalid();
      hits++;
    } else if (
      before.outcome !== after?.outcome ||
      before.reason !== after.reason
    )
      return invalid();
  }
  const state = updated.items.some((i) => i.outcome === "pending")
    ? current.state
    : number === undefined ||
        updated.items.every((i) => i.outcome === "skipped")
      ? "cancelled"
      : "completed";
  if (!hits || updated.state !== state) return invalid();
  return updated;
}
