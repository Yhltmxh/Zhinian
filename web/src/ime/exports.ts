/** 导出记录只说明独立目录的交接结果。签收号不能替代读权或作为部署证明。 */
import { count, grantID, instant, invalid, nonempty, record } from "../api.ts";
import { digest } from "../permissions.ts";

/** 只有本机分配的签收号可以用来定位原任务。 */
export function exportID(value: unknown): value is string {
  return typeof value === "string" && /^E[0-9a-f]{64}$/u.test(value);
}

function fields(
  v: Record<string, unknown>,
  required: string[],
  optional: string[] = [],
) {
  return (
    required.every((k) => k in v) &&
    Object.keys(v).every((k) => required.includes(k) || optional.includes(k))
  );
}

function progress(
  state: unknown,
  revision: number,
  reason: unknown,
  grant: unknown,
  stopping: unknown,
) {
  if (grant !== undefined && !grantID(grant)) return invalid();
  if (stopping !== undefined && stopping !== true) return invalid();
  if (state === "queued" || state === "writing" || state === "staged") {
    const step = state === "queued" ? 1 : state === "writing" ? 2 : 3;
    if (
      reason !== undefined ||
      !!grant === !!stopping ||
      !(
        revision === step ||
        (stopping === true && step > 1 && revision === step + 1)
      )
    )
      return invalid();
    return state;
  }
  if (
    state === "publishing" &&
    revision === 4 &&
    reason === undefined &&
    grant === undefined
  )
    return state;
  if (grant !== undefined || stopping !== undefined) return invalid();
  if (state === "exported" && revision === 5 && reason === undefined)
    return state;
  if (state === "cancelled" && revision >= 2 && reason === undefined)
    return state;
  if (
    state === "expired" &&
    revision >= 2 &&
    (reason === "changed" || reason === "interrupted" || reason === "withdrawn")
  )
    return state;
  if (
    state === "review" &&
    (revision === 0
      ? reason === "record"
      : reason === "changed" ||
        reason === "uncertain" ||
        reason === "withdrawn")
  )
    return state;
  return invalid();
}

/** 先确认签收号、状态、修订和可取消性一致，再取固定的展示字段。 */
export function exportJob(input: unknown) {
  if (
    !record(input) ||
    !fields(
      input,
      ["id", "target", "version", "revision", "state", "created", "updated"],
      ["reason", "grant", "stopping"],
    )
  )
    return invalid();
  const {
    id,
    target,
    version,
    revision,
    created,
    updated,
    reason,
    grant,
    stopping,
  } = input;
  if (
    !exportID(id) ||
    !digest(target) ||
    !count(version) ||
    !version ||
    !count(revision) ||
    revision > 6 ||
    !instant(created) ||
    !instant(updated)
  )
    return invalid();
  const state = progress(input.state, revision, reason, grant, stopping);
  return {
    id,
    target,
    version,
    revision,
    created,
    updated,
    state,
    ...(typeof reason === "string" ? { reason } : {}),
    ...(grantID(grant) ? { grant } : {}),
    ...(stopping === true ? { stopping: true } : {}),
  } as const;
}

/** 只表示原任务现状，暂停或已结束后没有执行凭据。 */
export type ExportJob = ReturnType<typeof exportJob>;

function destination(v: unknown) {
  if (!record(v)) return invalid();
  if (!Object.keys(v).length) return null;
  if (
    !fields(v, ["id", "name"]) ||
    !digest(v.id) ||
    !nonempty(v.name) ||
    /[\\/\p{Cc}]/u.test(v.name)
  )
    return invalid();
  return { id: v.id, name: v.name };
}

/** 只在当前目标、原记录和策略修订相符时开放预览入口。无选择时仍可查看历史。 */
export function exportPanel(value: unknown) {
  if (
    !record(value) ||
    !fields(
      value,
      ["head", "revision", "target", "latest", "blocked", "jobs"],
      ["needed"],
    )
  )
    return invalid();
  const { head, revision, latest, blocked, needed } = value;
  if (
    !record(head) ||
    !fields(head, ["identity", "revision"]) ||
    !digest(head.identity) ||
    !count(head.revision) ||
    !count(revision) ||
    revision > head.revision ||
    !Array.isArray(value.jobs) ||
    value.jobs.length > head.revision ||
    (latest !== "" && !exportID(latest))
  )
    return invalid();
  if (
    blocked !== "" &&
    blocked !== "unavailable" &&
    blocked !== "review" &&
    blocked !== "changed" &&
    blocked !== "denied" &&
    blocked !== "pending"
  )
    return invalid();
  const target = destination(value.target);
  const jobs = value.jobs.map(exportJob);
  if (
    !target !== (blocked === "unavailable") ||
    new Set(jobs.map((j) => j.id)).size !== jobs.length ||
    jobs.some((j) => j.version > revision)
  )
    return invalid();
  const here = jobs.filter((j) => j.target === target?.id);
  const last = here.find(
    (j) =>
      j.state === "exported" ||
      (j.state === "review" && j.id === latest && j.reason === "changed"),
  );
  const active = jobs.filter(
    (j) =>
      j.state === "queued" ||
      j.state === "writing" ||
      j.state === "staged" ||
      j.state === "publishing",
  );
  // 失联或旧回执损坏先于在途状态报告。原签收仍可由本进程取消。
  const reviewing = here.some((j) => j.state === "review");
  if (
    (last?.id ?? "") !== latest ||
    active.length > 1 ||
    (target && active.some((j) => j.target !== target.id)) ||
    (blocked === "pending" && (!active.length || reviewing)) ||
    (blocked === "review" && !reviewing) ||
    ((!blocked || blocked === "denied") && (reviewing || active.length)) ||
    (blocked === "changed" && active.length && !reviewing)
  )
    return invalid();
  if (
    blocked === "denied"
      ? !last || !count(needed) || last.version !== needed
      : needed !== undefined
  )
    return invalid();
  return {
    head: { identity: head.identity, revision: head.revision },
    revision,
    target,
    latest,
    blocked,
    jobs,
    ...(count(needed) ? { needed } : {}),
  };
}

/** 同一修订下的任务清单。目标号只在本进程按实际身份核实后使用。 */
export type ExportPanel = ReturnType<typeof exportPanel>;
