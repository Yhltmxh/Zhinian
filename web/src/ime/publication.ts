/** 只从用户选定且已获权的保存版准备一次导出。命令不含正文和文件路径。 */
import { invalid, record, request, Rejected } from "../api.ts";
import {
  decision,
  digest,
  expectedID,
  type Permissions,
} from "../permissions.ts";
import { exportJob } from "./exports.ts";
import { difference } from "./compare.ts";
import { parseTables, type Entry } from "./preview.ts";
import {
  readable,
  readVersion,
  type Opened,
  type VersionRef,
} from "./versions.ts";

/** 已在同一目标发布的回执。编号本身不给阅读权限。 */
interface Prior extends VersionRef {
  /** 历次发布的独立签收号。 */ id: string;
}

/** 输入来自本轮导出清单和明确选择，首次与未知不能携带旧基准。 */
export interface ExportSelection {
  /** 进程启动时核实过的目录选择号。 */ target: string;
  /** 编辑历史的最新修订，回退也要核对。 */ revision: number;
  /** 本次输出所选保存版，与页面草稿分离。 */ output: VersionRef;
  /** 同一目标最近一次发布，只作核对。 */ last: Prior | null;
  /** 用户选择的部署口径。 */ mode: "first" | "unknown" | "checked";
  /** 只有用户核实挂载的一对文件后才有值。 */ baseline: Prior | null;
}

/** 预览和确认均核对所有来源。即使在另一页重授同一版本，旧响应也已失效。 */
export function checkReadings(
  status: Permissions,
  scope: ExportSelection,
  current: (s: Permissions, id: string) => boolean,
  signal: AbortSignal,
) {
  for (const ref of [scope.output, scope.last, scope.baseline]) {
    if (
      ref &&
      (!readable(status, ref) || !current(status, ref.read) || signal.aborted)
    )
      throw new Rejected("词表权限已变化，请重新核对版本和导出目录。");
  }
}

// 数量一致仍可能是另一对版本。分别按稳定行号核对两端，排除行不得出现在差异里。
function checkRows(source: Opened, rows: Entry[]) {
  const selected = new Map(
    source.rows.filter((r) => r.selected).map((r) => [r.id, r]),
  );
  if (selected.size !== rows.length) return invalid();
  for (const row of rows) {
    const entry = selected.get(row.id);
    if (
      !entry ||
      entry.kind !== row.kind ||
      entry.text !== row.text ||
      entry.code !== row.code
    )
      return invalid();
  }
}

function checkedChanges(value: unknown, base: Opened | null, output: Opened) {
  if (!base) {
    if (value !== undefined) return invalid();
    return null;
  }
  const changes = difference(
    value,
    base.words + base.phrases,
    output.words + output.phrases,
  );
  const { added, removed, changed, unchanged } = changes;
  checkRows(base, [...removed, ...unchanged, ...changed.map((c) => c.before)]);
  checkRows(output, [...added, ...unchanged, ...changed.map((c) => c.after)]);
  return changes;
}

/** 只在点击预览时打开需比较的版本，先核实每一项读权，绝不代用户授权。 */
export async function previewExport(
  token: string,
  status: Permissions,
  scope: ExportSelection,
  current: (s: Permissions, id: string) => boolean,
  signal: AbortSignal,
) {
  checkReadings(status, scope, current, signal);
  const { revision, mode, target, baseline, last } = scope;
  if ((mode === "checked") !== !!baseline) return invalid();
  const { version, read } = scope.output;
  const query = {
    ...decision(status.head),
    revision,
    target,
    output: { version, read },
    mode,
    last: last?.id ?? "",
    baseline: baseline?.id ?? "",
  };
  const output = await readVersion(
    token,
    status,
    scope.output,
    revision,
    current,
    signal,
  );
  if (!output.words && !output.phrases)
    throw new Rejected("两表都为空，不能导出。已有挂载请手动撤下。");
  const base = baseline
    ? baseline.version === version
      ? output
      : await readVersion(token, status, baseline, revision, current, signal)
    : null;
  checkReadings(status, scope, current, signal);
  const result = await request(
    "/api/ime/exports/preview",
    token,
    query,
    signal,
  );
  const id = await expectedID(query, "E");
  checkReadings(status, scope, current, signal);
  if (
    !record(result) ||
    !record(result.query) ||
    !digest(result.ticket) ||
    result.id !== id ||
    result.lastVersion !== (last?.version ?? 0) ||
    result.baselineVersion !== (baseline?.version ?? 0)
  )
    return invalid();
  const { output: ref, ...echo } = result.query;
  if (
    !record(ref) ||
    Object.keys(ref).length !== 2 ||
    ref.version !== version ||
    ref.read !== read ||
    Object.keys(echo).length !== Object.keys(query).length - 1 ||
    Object.entries(query).some(([k, v]) => k !== "output" && echo[k] !== v)
  )
    return invalid();
  // 预览的版号只在已核对的 query.output 上。文件头仍须匹配这个版号。
  if ("version" in result) return invalid();
  const tables = parseTables({ ...result, version }, output.rows);
  if (
    tables.errors.length ||
    tables.dictionary !== output.dictionary ||
    tables.table !== output.table
  )
    return invalid();
  const changes = checkedChanges(result.changes, base, output);
  const keep = output.notices.some(
    (n) => n.reason === "shortcut" || n.reason === "cross",
  );
  return { id, query, ticket: result.ticket, output, changes, keep };
}

/** 本页正在核对的整对文件和单次决定。配对、目标、权限或选择变化后卸载。 */
export type ExportPreview = Awaited<ReturnType<typeof previewExport>>;

/** 只发送刚核对的命令与原票据。回执缺失时交给签收列表核查，不在此处重试。 */
export async function submitExport(
  token: string,
  value: ExportPreview,
  keep: boolean,
  signal: AbortSignal,
) {
  if (keep !== value.keep) throw new Rejected("请先核对短码冲突，再确认导出。");
  const { query, ticket, id } = value;
  const job = exportJob(
    await request(
      "/api/ime/exports",
      token,
      { ...query, ticket, keep },
      signal,
    ),
  );
  if (
    job.id !== id ||
    job.version !== query.output.version ||
    job.target !== query.target
  )
    return invalid();
  return job;
}
