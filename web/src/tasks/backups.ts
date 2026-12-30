/** 核对备份许可、单次签收和成品回执。校验结果只代表发布时，不据此推断可恢复。 */
import { count, grantID, instant, invalid, nonempty, record } from "../api.ts";
import { location } from "../archive/directories.ts";
import {
  digest,
  expectedID,
  type Decision,
  type Permissions,
} from "../permissions.ts";

/** 仅在用户确认时冻结这一份范围。未选择的库不传选择号。 */
export interface BackupCommand extends Decision {
  /** 当前启动固定的树外目录。 */
  target: string;
  /** 主库磁盘文件的选择号。 */
  vault?: string;
  /** 资料库磁盘文件的选择号，包含已有批注。 */
  sources?: string;
  /** 是否另带所选库的支持附件。 */
  attachments: boolean;
  /** 是否另带获准的私有记录。 */
  history: boolean;
}

function summary(value: unknown, size: number) {
  if (!record(value)) return invalid();
  const {
    vault,
    sources,
    records,
    bytes,
    skipped,
    excluded,
    oversize,
    unselected,
    restricted,
    unverified,
  } = value;
  if (
    !count(vault) ||
    !count(sources) ||
    !count(records) ||
    vault + sources + records > 50000 ||
    !count(bytes) ||
    bytes >= size ||
    !count(skipped) ||
    !count(excluded) ||
    !count(oversize) ||
    !count(unselected) ||
    !count(restricted) ||
    !count(unverified) ||
    Math.max(skipped, excluded, oversize, unselected, restricted, unverified) >
      0x7fffffff
  )
    return invalid();
  return {
    vault,
    sources,
    records,
    bytes,
    skipped,
    excluded,
    oversize,
    unselected,
    restricted,
    unverified,
  };
}

function reason(value: unknown) {
  switch (value) {
    case "withdrawn":
    case "interrupted":
    case "changed":
    case "target":
    case "limit":
    case "storage":
    case "verification":
      return value;
    default:
      return invalid();
  }
}

/** 消息引用和备份回执共用同一编号格式，不能用路径或目录选择号代替。 */
export function backupID(value: unknown): value is string {
  return typeof value === "string" && /^B[0-9a-f]{64}$/u.test(value);
}

/** 每一代的必要字段不同。只有完整的第五代成功回执才显示成品与摘要。 */
export function backupJob(value: unknown) {
  if (!record(value)) return invalid();
  const {
    id,
    target,
    vault,
    sources,
    attachments,
    history,
    revision,
    created,
    updated,
    cutoff,
    state,
    review,
    report,
    reviewed,
    grant,
    digest: sum,
    size,
  } = value;
  if (
    !backupID(id) ||
    !digest(target) ||
    typeof vault !== "boolean" ||
    typeof sources !== "boolean" ||
    (!vault && !sources) ||
    typeof attachments !== "boolean" ||
    typeof history !== "boolean" ||
    typeof review !== "boolean" ||
    !instant(created) ||
    !instant(updated) ||
    !count(revision) ||
    revision < 1 ||
    revision > 5
  )
    return invalid();
  const stage = state === "failed" ? revision - 1 : revision;
  if (stage === 1 ? cutoff !== undefined : !instant(cutoff)) return invalid();
  const base = {
    id,
    target,
    vault,
    sources,
    attachments,
    history,
    revision,
    created,
    updated,
    cutoff: instant(cutoff) ? cutoff : undefined,
    review,
  };
  if (state !== "failed" && (review || value.reason !== undefined))
    return invalid();
  if (
    (report !== undefined && (!review || !digest(report))) ||
    (reviewed !== undefined && typeof reviewed !== "boolean") ||
    (reviewed === true && !digest(report))
  )
    return invalid();
  if (
    value.stopping !== undefined &&
    (typeof value.stopping !== "boolean" ||
      state === "failed" ||
      state === "verified")
  )
    return invalid();
  if (state === "verified") {
    if (
      revision !== 5 ||
      grant !== undefined ||
      !digest(sum) ||
      !count(size) ||
      !size ||
      size > 512 << 20
    )
      return invalid();
    const stats = summary(value.summary, size);
    if (
      (stats.vault && !vault) ||
      (stats.sources && !sources) ||
      (stats.records && !history)
    )
      return invalid();
    return { ...base, state, digest: sum, size, summary: stats } as const;
  }
  if (sum !== undefined || size !== undefined || value.summary !== undefined)
    return invalid();
  if (state === "failed") {
    if (revision < 2 || grant !== undefined) return invalid();
    // 旧回执或人工记录损坏时没有指纹。保留失败提示，不能据此新增确认。
    return {
      ...base,
      state,
      reason: reason(value.reason),
      report,
      reviewed: reviewed === true,
    } as const;
  }
  if (
    !grantID(grant) ||
    !(
      (state === "queued" && revision === 1) ||
      (state === "preparing" && revision === 2) ||
      (state === "copying" && revision === 3) ||
      (state === "sealed" && revision === 4)
    )
  )
    return invalid();
  return { ...base, state, grant, stopping: value.stopping === true } as const;
}

/** 不同进度的字段按状态区分，只有执行中的任务带可撤销编号。 */
export type BackupJob = ReturnType<typeof backupJob>;

/** 对照本页冻结的选择核对回执，原请求重交可直接取回终态。 */
export async function backupReceipt(value: unknown, cmd: BackupCommand) {
  const j = backupJob(value);
  if (
    j.target !== cmd.target ||
    j.attachments !== cmd.attachments ||
    j.history !== cmd.history ||
    j.vault !== !!cmd.vault ||
    j.sources !== !!cmd.sources ||
    j.id !== (await expectedID(cmd, "B")) ||
    ("grant" in j && j.grant !== (await expectedID(cmd, "G")))
  )
    return invalid();
  return j;
}

function destination(value: unknown) {
  if (!record(value)) return invalid();
  if (!Object.keys(value).length) return null;
  const { id, name } = value;
  if (
    !digest(id) ||
    !nonempty(name) ||
    /[\\/\p{Cc}]/u.test(name) ||
    value.grant !== undefined
  )
    return invalid();
  return { id, name };
}

/** 只有查询时的修订仍匹配、读权可核实时才让用户确认。未挂载时仍能看历史。 */
export function backupPanel(value: unknown, status: Permissions) {
  if (!record(value) || !count(value.isolated) || !Array.isArray(value.jobs))
    return invalid();
  const vault = location(value, "vault", status);
  const sources = location(value, "sources", status);
  const target = destination(value.target);
  if (target && (target.id === vault?.id || target.id === sources?.id))
    return invalid();
  const jobs = value.jobs.map(backupJob);
  if (new Set(jobs.map((j) => j.id)).size !== jobs.length) return invalid();
  // 单次许可只能对应同一份回执，不能把目录阅读或其他用途误送给撤销入口。
  const used = new Set(status.grants.map((g) => g.id));
  for (const j of jobs) {
    if (!("grant" in j)) continue;
    if (used.has(j.grant)) return invalid();
    used.add(j.grant);
  }
  return {
    head: status.head,
    vault,
    sources,
    target,
    jobs,
    isolated: value.isolated,
  };
}

/** 可展示的范围与签收记录共同绑定当前许可修订。 */
export type BackupPanel = ReturnType<typeof backupPanel>;

/** 同一身份和编号下不让旧进度覆盖新回执。隔离或缺失的记录不从旧列表补回。 */
export function newerBackups(
  previous: BackupPanel | null,
  current: BackupPanel,
): BackupPanel {
  if (!previous || previous.head.identity !== current.head.identity)
    return current;
  const prior = new Map(previous.jobs.map((j) => [j.id, j]));
  return {
    ...current,
    jobs: current.jobs.map((j) => {
      const old = prior.get(j.id);
      return old && old.revision > j.revision ? old : j;
    }),
  };
}
