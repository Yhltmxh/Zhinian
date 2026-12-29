/** 只识别当前主库笔记内的版本坐标，原话必须另外查询并核对响应归属。 */
import {
  count,
  grantID,
  invalid,
  nonempty,
  record,
  sourceInstant,
} from "../api.ts";
import { digest } from "../permissions.ts";

/** 这些字段可作为普通文本放入主库，与会话标题、显示名称及本机路径无关。 */
export interface Citation {
  /** 稳定会话号含来源和集合。 */
  conversation: string;
  /** 指向消息顺序和分支关系已确定的一版。 */
  version: string;
  /** 这版消息序号，从 1 开始。 */
  position: number;
  /** 消息自身的版本，在原始清单中复核。 */
  mark: string;
}

/** 用户可手动复制这一整行，不会自动写入主库。 */
export function citationLine(point: Citation) {
  return (
    "依据 " +
    point.conversation +
    "@V" +
    point.version +
    "/M" +
    point.position +
    "@" +
    point.mark
  );
}

/** 选择本页的一条引用，不提交路径或笔记内的文字。 */
export interface CitationQuery {
  /** 引用列表从 1 开始，包含暂时不可用的项。 */
  number: number;
  /** 引用出现时该证据版本的在用读权。 */
  grant: string;
}

function quote(value: unknown) {
  if (!record(value)) return invalid();
  const { title, role, text, at } = value;
  if (
    !nonempty(title) ||
    !nonempty(text) ||
    (role !== "user" && role !== "assistant" && role !== "unknown") ||
    (at !== "" && !sourceInstant(at))
  )
    return invalid();
  return { title, role, text, at } as const;
}

/** 未查询的条目只使用笔记已有的信息。 */
export interface CitationLink extends Citation {
  /** 有此项时才提供核对入口，点击时由后台再判权。 */
  grant?: string;
  /** 只在确认此条消息时交付。 */
  quote?: ReturnType<typeof quote>;
  /** 随原话提供打开这一版的选择号。 */
  originalId?: string;
}

/** 按正文出现顺序核对，每一条都必须能在文件中找到。具体语法和版本身份由后台判定。 */
export function citations(
  raw: unknown,
  text: string,
  want?: CitationQuery,
): CitationLink[] {
  if (
    !Array.isArray(raw) ||
    raw.length === 0 ||
    raw.length > 128 ||
    (want &&
      (!Number.isInteger(want.number) ||
        want.number < 1 ||
        want.number > raw.length ||
        !grantID(want.grant)))
  )
    return invalid();
  let offset = 0;
  return raw.map((item: unknown, i) => {
    if (!record(item)) return invalid();
    const { conversation, version, position, mark, grant, originalId } = item;
    if (
      typeof conversation !== "string" ||
      !/^C[a-f0-9]{64}$/u.test(conversation) ||
      !digest(version) ||
      !count(position) ||
      position < 1 ||
      position > 4096 ||
      !digest(mark)
    )
      return invalid();
    const link: CitationLink = { conversation, version, position, mark };
    const line = citationLine(link);
    const found = text.indexOf(line, offset);
    if (found < 0) return invalid();
    offset = found + line.length;
    if (grant !== undefined) {
      if (!grantID(grant)) return invalid();
      link.grant = grant;
    }
    if (want?.number === i + 1 && link.grant) {
      if (want.grant !== link.grant || !digest(originalId)) return invalid();
      link.quote = quote(item.quote);
      link.originalId = originalId;
    } else if (item.quote !== undefined || originalId !== undefined)
      return invalid();
    return link;
  });
}
