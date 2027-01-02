/** 任务只展示本机核账信息，进度中不接受请求或回答。 */
import { count, grantID, instant, invalid, record } from "../api.ts";
import { digest, type Permissions } from "../permissions.ts";
import { allowed, type Materials } from "../ime/notes.ts";
import { serviceModel } from "./options.ts";
import { sameHead } from "../ime/versions.ts";

/** 后台业务状态与传输是否送达分别显示。 */
export const progress = {
  queued: "已签收，等待派发",
  running: "正在核对请求和回答",
  waiting_review: "已校验，可审阅",
  cancelled: "已取消，未派发",
  not_sent: "已停止，证实未发",
  unknown: "送达不明，已阻止重发",
  unverified: "缺少尝试记录，暂停核对",
  invalid: "回答未通过整批校验",
  limited: "服务限流，已暂停",
  rejected: "服务拒绝受理",
  restricted: "来源或用途已变化",
  paused: "已暂停，请重新核对批准依据",
};
function state(v: unknown): v is keyof typeof progress {
  return typeof v === "string" && Object.hasOwn(progress, v);
}
/** 核对任务和用量分组的展示标识。旧演示的疑似敏感模型名可能已换成编号。 */
export function modelName(v: unknown): v is string {
  return (
    typeof v === "string" && /^[a-zA-Z0-9][a-zA-Z0-9_./:-]{0,127}$/u.test(v)
  );
}

/** 签收、取消和列表共用同一个回执格式。从预览提交后还要核对模型和指定的复用任务。 */
export function modelJob(
  value: unknown,
  expected?: {
    /** 与回执一致的模型展示标识。 */ model: string;
    /** 提交时核对过的自定义来源。 */ custom?: boolean;
    /** 只复用时必须查回原任务。 */ existing?: string;
  },
) {
  if (
    !record(value) ||
    Object.keys(value).length !== 7 + Number("custom" in value) ||
    ("custom" in value && value.custom !== true)
  )
    return invalid();
  const {
    id,
    revision,
    approval,
    state: status,
    created,
    model,
    cancelled,
  } = value;
  if (
    !digest(id) ||
    !count(revision) ||
    !revision ||
    !grantID(approval) ||
    !state(status) ||
    !instant(created) ||
    !modelName(model) ||
    (expected &&
      (expected.model !== model ||
        !!expected.custom !== !!value.custom ||
        (expected.existing !== undefined && expected.existing !== id))) ||
    typeof cancelled !== "boolean" ||
    (status === "queued" && (revision !== 1 || cancelled)) ||
    (status === "cancelled" && (!cancelled || revision !== 2)) ||
    (status === "running" && revision !== (cancelled ? 3 : 2)) ||
    (status !== "queued" &&
      status !== "running" &&
      status !== "cancelled" &&
      revision < (cancelled ? 4 : 3))
  )
    return invalid();
  return {
    id,
    revision,
    approval,
    state: status,
    created,
    model,
    cancelled,
    ...(value.custom === true ? { custom: true } : {}),
  };
}

function reading(v: unknown, n: number) {
  if (!record(v) || Object.keys(v).length !== 4) return invalid();
  const { known, missing, conflicts, overflow } = v;
  if (
    !count(missing) ||
    missing > n ||
    !count(conflicts) ||
    conflicts > missing ||
    typeof overflow !== "boolean" ||
    typeof known !== "string" ||
    (known !== "" &&
      (!/^(0|[1-9][0-9]{0,18})$/u.test(known) ||
        BigInt(known) > 9223372036854775807n)) ||
    (known === "") !== (overflow || n === missing) ||
    (overflow && n - missing < 2)
  )
    return invalid();
  return { known, missing, conflicts, overflow };
}

/** 三个维度独立显示。缺失与明确为零在单项和总计中都要区分。 */
export function tokenCount(v: ReturnType<typeof reading>) {
  const pending = v.conflicts ? "，其中 " + v.conflicts + " 次回执冲突" : "";
  if (v.overflow) return "合计超出范围，请查看单次用量" + pending;
  if (!v.known)
    return v.missing
      ? "用量未知（" + v.missing + " 次）" + pending
      : "暂无用量";
  return v.missing
    ? "已知 " + v.known + " Token，另 " + v.missing + " 次用量未知" + pending
    : v.known + " Token";
}

/** 三个 Token 维度分别核对已知和未知。 */
export function totals(v: unknown) {
  if (
    !record(v) ||
    Object.keys(v).length !== 5 ||
    !count(v.count) ||
    !count(v.uncertain) ||
    v.uncertain > v.count
  )
    return invalid();
  return {
    count: v.count,
    uncertain: v.uncertain,
    input: reading(v.input, v.count),
    output: reading(v.output, v.count),
    total: reading(v.total, v.count),
  };
}
function grouped(v: unknown) {
  if (!record(v) || !modelName(v.model)) return invalid();
  if ("custom" in v && v.custom !== true) return invalid();
  return {
    model: v.model,
    totals: totals(v.totals),
    ...(v.custom === true ? { custom: true } : {}),
  };
}
const statuses = [
  "prepared",
  "sending",
  "not_sent",
  "received",
  "invalid",
  "limited",
  "rejected",
  "unknown",
];

/** 服务拒绝和本机清理只映射到固定提示，不展示原始错误。 */
export const refusal = {
  unavailable:
    "回答已送达，但未能正式保存，暂存已清除。再次发送有重复调用风险。",
  declined: "本批未保存，已清除暂存回答。仍可核对原请求与用量。",
  stage: "暂存许可已到期或撤销，本批未保存，已清除暂存回答。",
  source: "笔记原件或选材许可已变化，本批未保存，已清除暂存回答。",
  auth: "合成凭据未获接受。请核对账号和凭据，重新预览后另行决定。",
  balance: "模拟余额不足。实际余额请到原平台核对，知年不查询余额。",
  rate: "服务限流。已暂停同一服务的请求，不会自动重试或改用其他模型。",
};

const serviceReasons = {
  ...refusal,
  auth: "服务商未接受凭据。请核对账号和密钥，重新预览后另行决定。",
  balance: "服务商提示余额不足。请在平台核对，知年不会查询余额。",
  rate: "服务商限流。已暂停同一服务的请求，不会自动重试或改用其他模型。",
};

/** 只映射本机核过的固定原因，不能展示平台错误原文。 */
export function refusalText(reason: keyof typeof refusal, live: boolean) {
  return (live ? serviceReasons : refusal)[reason];
}

function taskUsage(v: unknown, words: boolean, live: boolean) {
  if (
    !record(v) ||
    Object.keys(v).length !==
      6 +
        Number("reason" in v) +
        Number("requestNumber" in v) +
        Number("requestDigest" in v) +
        Number("responseDigest" in v) ||
    ("responseDigest" in v && (!live || !digest(v.responseDigest))) ||
    ("requestDigest" in v && (!live || !digest(v.requestDigest))) ||
    (("responseDigest" in v || "requestDigest" in v) &&
      (v.state === "prepared" ||
        v.state === "not_sent" ||
        v.state === "sending")) ||
    (live && "requestNumber" in v) ||
    ("reason" in v &&
      !(
        (!words && v.state === "received" && v.reason === "unavailable") ||
        (words &&
          v.state === "invalid" &&
          (v.reason === "declined" ||
            v.reason === "stage" ||
            v.reason === "source")) ||
        (v.state === "rejected" &&
          (v.reason === "auth" || v.reason === "balance")) ||
        (v.state === "limited" && v.reason === "rate")
      )) ||
    ("requestNumber" in v &&
      !(
        typeof v.requestNumber === "string" &&
        /^trial-request-[1-9][0-9]{0,17}$/u.test(v.requestNumber)
      )) ||
    !digest(v.job) ||
    !digest(v.attempt) ||
    !instant(v.started) ||
    typeof v.state !== "string" ||
    !statuses.includes(v.state)
  )
    return invalid();
  const g = grouped(v);
  if (
    g.totals.count !==
      (v.state === "prepared" || v.state === "not_sent" ? 0 : 1) ||
    g.totals.uncertain !==
      (v.state === "sending" || v.state === "unknown" ? 1 : 0)
  )
    return invalid();
  return {
    ...g,
    reason:
      v.reason === "auth" ||
      v.reason === "balance" ||
      v.reason === "rate" ||
      v.reason === "unavailable" ||
      v.reason === "declined" ||
      v.reason === "stage" ||
      v.reason === "source"
        ? v.reason
        : undefined,
    requestDigest: digest(v.requestDigest) ? v.requestDigest : undefined,
    responseDigest: digest(v.responseDigest) ? v.responseDigest : undefined,
    requestNumber:
      typeof v.requestNumber === "string" ? v.requestNumber : undefined,
    job: v.job,
    attempt: v.attempt,
    started: v.started,
    state: v.state,
  } as const;
}

// 只核对同一响应中的分项和汇总。禁止把先前页面读数累加到最新一轮。
function checkTotals(
  list: { totals: ReturnType<typeof totals> }[],
  v: ReturnType<typeof totals>,
) {
  if (
    list.reduce((n, t) => n + t.totals.count, 0) !== v.count ||
    list.reduce((n, t) => n + t.totals.uncertain, 0) !== v.uncertain
  )
    return invalid();
  for (const field of ["input", "output", "total"] as const) {
    let sum = 0n,
      missing = 0,
      conflicts = 0;
    for (const t of list) {
      const value = t.totals[field];
      sum += BigInt(value.known || "0");
      missing += value.missing;
      conflicts += value.conflicts;
    }
    const r = v[field];
    const overflow =
      list.some((t) => t.totals[field].overflow) || sum > 9223372036854775807n;
    if (
      r.missing !== missing ||
      r.conflicts !== conflicts ||
      r.overflow !== overflow ||
      r.known !== (overflow || missing === v.count ? "" : String(sum))
    )
      return invalid();
  }
}

// 对应后台按任务核账的结果。正在执行的任务可能尚未登记尝试，也可能刚收到回答。
function matches(job: ReturnType<typeof modelJob>, state: string | undefined) {
  switch (job.state) {
    case "queued":
    case "paused":
    case "cancelled":
      return state === undefined;
    case "running":
      return true;
    case "not_sent":
      return state === undefined || state === "not_sent";
    case "waiting_review":
    case "restricted":
      return state === "received";
    case "unverified":
      return false;
    case "invalid":
    case "limited":
    case "rejected":
    case "unknown":
      return state === job.state;
  }
}

/** 任务号与尝试号都必须唯一。一个缺口会使汇总不可用，不能渲染为零。 */
export function modelJobs(value: unknown) {
  if (
    !record(value) ||
    Object.keys(value).length !== 5 + Number("live" in value) ||
    ("live" in value && (value.live !== true || value.simulation !== false)) ||
    !record(value.head) ||
    !digest(value.head.identity) ||
    !count(value.head.revision) ||
    typeof value.simulation !== "boolean" ||
    typeof value.gap !== "boolean" ||
    !Array.isArray(value.jobs) ||
    !record(value.usage)
  )
    return invalid();
  const jobs = value.jobs.map((v: unknown) => modelJob(v));
  const { usage, simulation, gap } = value;
  return {
    simulation,
    live: value.live === true,
    gap,
    jobs,
    usage: verifyUsage(
      usage,
      jobs,
      simulation,
      gap,
      matches,
      "words",
      value.live === true,
    ),
    head: { identity: value.head.identity, revision: value.head.revision },
  };
}

/** 由用途所属页面核对终态。汇总和尝试只从同一次查询重算。 */
export function verifyUsage<
  T extends {
    /** 签收任务号。 */ id: string;
    /** 同一次尝试的模型展示标识。 */ model: string;
    /** 只按任务签收时的来源核对。 */ custom?: boolean;
  },
>(
  usage: unknown,
  jobs: T[],
  simulation: boolean,
  gap: boolean,
  consistent: (job: T, state: string | undefined) => boolean,
  purpose: "words" | "chat",
  live: boolean,
) {
  if (
    !record(usage) ||
    Object.keys(usage).length !== 4 ||
    usage.simulation !== simulation ||
    !Array.isArray(usage.tasks) ||
    !Array.isArray(usage.models)
  )
    return invalid();
  const all = totals(usage.all),
    tasks = usage.tasks.map((v: unknown) =>
      taskUsage(v, purpose === "words", live),
    ),
    models = usage.models.map((raw: unknown) => {
      if (
        !record(raw) ||
        Object.keys(raw).length !== 2 + Number("custom" in raw)
      )
        return invalid();
      return grouped(raw);
    });
  const byID = new Map(jobs.map((j) => [j.id, j]));
  const attempts = new Map(tasks.map((t) => [t.job, t.state]));
  if (
    jobs.some((j) =>
      live ? !serviceModel(j.model, !!j.custom) : !!j.custom,
    ) ||
    byID.size !== jobs.length ||
    attempts.size !== tasks.length ||
    (!gap && jobs.some((j) => !consistent(j, attempts.get(j.id)))) ||
    new Set(tasks.map((t) => t.attempt)).size !== tasks.length ||
    tasks.some((t) => byID.get(t.job)?.model !== t.model) ||
    new Set(models.map((g) => g.model)).size !== models.length ||
    (!simulation && !live && (jobs.length || gap)) ||
    (gap && tasks.length)
  )
    return invalid();
  checkTotals(tasks, all);
  const withUsage = tasks.filter((t) => t.totals.count);
  if (new Set(withUsage.map((t) => t.model)).size !== models.length)
    return invalid();
  for (const g of models) {
    const rows = withUsage.filter((t) => t.model === g.model);
    if (
      !rows.length ||
      rows.some((t) => byID.get(t.job)?.custom) !== !!g.custom
    )
      return invalid();
    checkTotals(rows, g.totals);
  }
  return { all, tasks, models };
}

/** 只取任务的原件引用，字段文字另查获准的本批材料。 */
export function selectionFor(
  v: unknown,
  job: string,
  status: Permissions,
  live = false,
): Materials {
  if (
    !record(v) ||
    v.task !== job ||
    !digest(job) ||
    v.mode !== (live ? "live" : "offline") ||
    !sameHead(v.head, status.head) ||
    !record(v.selection)
  )
    return invalid();
  const { note, read, fields } = v.selection;
  if (
    !digest(note) ||
    !grantID(read) ||
    !Array.isArray(fields) ||
    fields.length === 0 ||
    fields.length > 65
  )
    return invalid();
  const selection = {
    note,
    read,
    fields: fields.map((f: unknown) => {
      if (!record(f) || !digest(f.id) || !grantID(f.grant)) return invalid();
      return { id: f.id, grant: f.grant };
    }),
  };
  if (
    !allowed(selection, status) ||
    new Set(selection.fields.map((f) => f.id)).size !== fields.length ||
    new Set(selection.fields.map((f) => f.grant)).size !== fields.length
  )
    return invalid();
  return selection;
}

/** 跨用途与跨模型分别加总同一组尝试。不能将两种分组相加或把未知计成零。 */
export function checkOverall(
  raw: unknown,
  byModel: unknown,
  parts: ReturnType<typeof totals>[],
  groups?: ReturnType<typeof grouped>[],
) {
  if (!Array.isArray(byModel)) return invalid();
  const overall = totals(raw);
  const models = byModel.map((m: unknown) => {
    if (!record(m) || Object.keys(m).length !== 2 + Number("custom" in m))
      return invalid();
    const group = grouped(m);
    if (!group.totals.count) return invalid();
    return group;
  });
  if (new Set(models.map((m) => m.model)).size !== models.length)
    return invalid();
  checkTotals(
    parts.map((totals) => ({ totals })),
    overall,
  );
  checkTotals(models, overall);
  if (groups) {
    if (new Set(groups.map((m) => m.model)).size !== models.length)
      return invalid();
    for (const row of models) {
      if (
        groups.some((g) => g.model === row.model && g.custom) !== !!row.custom
      )
        return invalid();
      checkTotals(
        groups.filter((m) => m.model === row.model),
        row.totals,
      );
    }
  }
  return { overall, models };
}
