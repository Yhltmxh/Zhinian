/** 预检选择与归档签收的本机接口。页面不持有待选的完整原文。 */
import { grantID, count, instant, invalid, nonempty, record } from "../api.ts";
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

function option(v: unknown): Option {
  if (!record(v)) return invalid();
  const { id, title, messages } = v;
  if (
    Object.keys(v).length !== 3 ||
    !digest(id) ||
    !nonempty(title) ||
    !count(messages) ||
    messages === 0 ||
    messages > 4096
  )
    return invalid();
  return { id, title, messages };
}

/** 不接收混入正文、版本重复或计数矛盾的清单。 */
export async function preview(
  value: unknown,
  original: Decision,
): Promise<Preview> {
  if (!record(value)) return invalid();
  const { id, expires, duplicates } = value;
  if (
    !grantID(id) ||
    id !== (await expectedID(original, "G")) ||
    !instant(expires) ||
    !count(duplicates) ||
    !count(value.invalid) ||
    !Array.isArray(value.options) ||
    value.options.length > 1000 ||
    (!value.options.length && (duplicates > 0 || !value.invalid))
  )
    return invalid();
  const options = value.options.map(option);
  if (new Set(options.map((i) => i.id)).size !== options.length)
    return invalid();
  return { id, expires, duplicates, invalid: value.invalid, options };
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
