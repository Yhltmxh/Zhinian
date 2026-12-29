/** 预检选择与归档签收的本机接口。页面不持有待选的完整原文。 */
import {
  grantID,
  count,
  instant,
  sourceInstant,
  invalid,
  nonempty,
  record,
} from "../api.ts";
import { digest, expectedID, type Decision } from "../permissions.ts";
import { job, type Job } from "../tasks/jobs.ts";

/** 单个可选的预检结果。 */
export interface Option {
  /** 只在清单内提交该版本编号。 */
  id: string;
  /** 临时标题供本次选择使用。 */
  title: string;
  /** 后台核准的消息条数。 */
  messages: number;
  /** 文件导入才有的局部定位与计量。 */
  details?: ExportDetails;
}

/** 一次受时限约束的临时接收。 */
export interface Preview {
  /** 临时决定编号，不能用作永久存储许可。 */
  id: string;
  /** 到期后页面清空本批标题和勾选。 */
  expires: string;
  /** 通过结构检查并去掉同批重复项的可选会话。 */
  options: Option[];
  /** 未计入可选项的同批精确副本数。 */
  duplicates: number;
  /** 不能确认身份或内容的记录数。 */
  invalid: number;
  /** 文件预检的范围、上限和隔离统计，与演示数据分开。 */
  report?: ExportReport;
}

/** 只向后台提交确切选择，未收到回执时沿用完整原命令。 */
export interface SaveCommand extends Decision {
  /** 本次确认对应的有效预检。 */
  previewId: string;
  /** 以确认列表的顺序签收，各项只允许出现一次。 */
  selected: string[];
}

/** 短会话跨页保留未决请求，让用户自行决定何时按原键核对。 */
export interface PendingSave {
  /** 未决命令只有确认时的标识与修订，不含可读正文。 */
  saving: SaveCommand | null;
  /** 结果明确或配对到期后清空。 */
  setSaving: (command: SaveCommand | null) => void;
}

/** 单条导出选择只含显示和签收所需的元数据。 */
export interface ExportDetails {
  /** 条目号和会话序号，不是本机路径。 */
  location: string;
  /** 来源能确认的项目名，未归类为空。 */
  project: string;
  /** 原始含时区时间，缺失为空。 */
  created: string;
  /** 后台计算的签收字节数。 */
  bytes: number;
  /** 导出可核实选中路径，或只保留可见消息。单路径省略。 */
  branch?: "selected" | "unknown";
  /** 明确缺少上游会话键，变化后不能自动关联。 */
  snapshot: boolean;
  /** 同一版本已有完成回执。 */
  known: boolean;
}

/** 只统计文件中的记录，跳过文件和既有任务另列。 */
export interface ExportReport {
  /** 本次接收获准的集合。 */
  collection: number;
  /** 允许签收的最大原文总字节数。 */
  limit: number;
  /** 无法核实的既有任务数。 */
  isolated: number;
  /** 缺少关系或身份的会话数。 */
  unmatched: number;
  /** 无键且同批内容相同，全部留待匹配。 */
  ambiguous: number;
  /** 附件等暂不支持的会话数。 */
  unsupported: number;
  /** 无法识别为会话的记录数。 */
  unrecognized: number;
  /** 跳过的非 JSON 文件数。 */
  ignored: number;
}

function details(v: Record<string, unknown>): ExportDetails {
  const { location, project, created, bytes, known, branch, snapshot } = v;
  if (
    Object.keys(v).some(
      (k) =>
        ![
          "id",
          "messages",
          "title",
          "location",
          "project",
          "created",
          "bytes",
          "known",
          "snapshot",
          "branch",
        ].includes(k),
    ) ||
    !nonempty(location) ||
    !/^条目 [1-9]\d{0,3} · 会话 [1-9]\d{0,3}$/u.test(location) ||
    !count(bytes) ||
    bytes === 0 ||
    bytes > 5 << 20 ||
    (created !== undefined && !sourceInstant(created)) ||
    (project !== undefined && !nonempty(project)) ||
    (branch === "selected" && v.messages === 1) ||
    (branch !== undefined && branch !== "selected" && branch !== "unknown") ||
    (snapshot !== undefined && typeof snapshot !== "boolean") ||
    (known !== undefined && typeof known !== "boolean")
  )
    return invalid();
  return {
    location,
    project: project ?? "",
    created: created ?? "",
    bytes,
    known: known ?? false,
    snapshot: snapshot ?? false,
    ...(branch ? { branch } : {}),
  };
}

function option(v: unknown, file: boolean): Option {
  if (!record(v)) return invalid();
  const { id, title, messages } = v;
  if (
    (!file && Object.keys(v).length !== 3) ||
    !digest(id) ||
    !nonempty(title) ||
    !count(messages) ||
    messages === 0 ||
    messages > 4096
  )
    return invalid();
  return file
    ? { id, title, messages, details: details(v) }
    : { id, title, messages };
}

/** 不接收混入正文、版本重复或计数矛盾的清单。 */
export async function preview(
  value: unknown,
  original: Decision,
): Promise<Preview> {
  return parsePreview(value, await expectedID(original, "G"));
}

function parsePreview(
  value: unknown,
  expected: string,
  report?: ExportReport,
): Preview {
  if (!record(value)) return invalid();
  const { id, expires, duplicates } = value;
  const keys = ["id", "expires", "duplicates", "invalid", "options"];
  if (report) keys.push(...Object.keys(report));
  if (
    Object.keys(value).some((key) => !keys.includes(key)) ||
    !grantID(id) ||
    id !== expected ||
    !instant(expires) ||
    !count(duplicates) ||
    !count(value.invalid) ||
    !Array.isArray(value.options) ||
    value.options.length > 1000
  )
    return invalid();
  const total =
    value.options.length +
    duplicates +
    value.invalid +
    (report
      ? report.unrecognized +
        report.unmatched +
        report.unsupported +
        report.ambiguous
      : 0);
  if (total === 0 || total > 1000) return invalid();
  const options = value.options.map((v: unknown) => option(v, !!report));
  // 无键副本全部留待匹配，普通重复数必须能对应到至少一条带键记录。
  if (
    (duplicates > 0 && !options.some((entry) => !entry.details?.snapshot)) ||
    new Set(options.map((i) => i.id)).size !== options.length
  )
    return invalid();
  return {
    id,
    expires,
    duplicates,
    invalid: value.invalid,
    options,
    ...(report ? { report } : {}),
  };
}

/** 用户重新核对不明签收时可能已完工，仍需对应相同任务类别和选择条数。 */
export async function accepted(
  value: unknown,
  original: SaveCommand,
): Promise<Job> {
  const j = job(value);
  return j.kind === "import" &&
    j.items.length === original.selected.length &&
    j.id === (await expectedID(original, "J"))
    ? j
    : invalid();
}

/** 已获准接收一次的本机集合。 */
export interface UploadTicket {
  /** 后台核实的临时接收许可号。 */
  grant: string;
  /** 由用户选择的本机集合编号。 */
  collection: number;
}

/** 核对当前上传或查回的清单。 */
export function exportPreview(value: unknown, ticket: UploadTicket): Preview {
  if (!record(value)) return invalid();
  const {
    collection,
    limit,
    isolated = 0,
    ignored = 0,
    unrecognized = 0,
    unmatched = 0,
    ambiguous = 0,
    unsupported = 0,
  } = value;
  if (
    collection !== ticket.collection ||
    !count(collection) ||
    collection < 1 ||
    collection > 9999 ||
    !count(limit) ||
    limit < 1 ||
    limit > 5 << 20 ||
    !count(isolated) ||
    !count(ignored) ||
    ignored > 1024 ||
    !count(unrecognized) ||
    !count(unmatched) ||
    !count(ambiguous) ||
    ambiguous === 1 ||
    !count(unsupported)
  )
    return invalid();
  return parsePreview(value, ticket.grant, {
    collection,
    limit,
    isolated,
    ignored,
    unrecognized,
    unmatched,
    ambiguous,
    unsupported,
  });
}
