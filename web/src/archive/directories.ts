/** 核对挂载位置、阅读许可与原文版本。相对路径只作展示和本地筛选，不能提交给后台。 */
import { count, grantID, invalid, nonempty, record } from "../api.ts";
import {
  citations,
  citationLine,
  type Citation,
  type CitationLink,
  type CitationQuery,
} from "./citations.ts";
import { digest, type Permissions } from "../permissions.ts";

/** 两个阅读范围互不包含。 */
export type Kind = "vault" | "sources";

/** 后台为本次挂载提供的选择项，许可只在当前根生效。 */
export interface Directory {
  /** 作用域与实际根同时决定，不能替代授权。 */
  id: string;
  /** 仅供辨认的末级目录名。 */
  name: string;
  /** 许可不存在时仍可选择是否授权。 */
  grant?: string;
}

function mounted(
  value: unknown,
  kind: Kind,
  status: Permissions,
): Directory | null {
  if (!record(value)) return invalid();
  if (!Object.keys(value).length) return null;
  const { id, name, grant } = value;
  if (!digest(id) || !nonempty(name) || /[\\/\p{Cc}]/u.test(name))
    return invalid();
  if (grant === undefined) return { id, name };
  if (
    !grantID(grant) ||
    !status.grants.some(
      (g) =>
        g.id === grant &&
        g.source === "markdown" &&
        g.action === "read" &&
        g.collection === kind &&
        g.count === 1,
    )
  )
    return invalid();
  return { id, name, grant };
}

/** 只接受同一轮已核准权限下的挂载结果，两个用途不能指向同一选择号。 */
export function location(value: unknown, kind: Kind, status: Permissions) {
  if (
    !record(value) ||
    !record(value.head) ||
    value.head.identity !== status.head.identity ||
    value.head.revision !== status.head.revision
  )
    return invalid();
  const vault = mounted(value.vault, "vault", status);
  const sources = mounted(value.sources, "sources", status);
  if (vault && vault.id === sources?.id) return invalid();
  return kind === "vault" ? vault : sources;
}

/** 每次完整检查或打开选定文件都重新核对同一目录授权。 */
export interface Query {
  /** 主库笔记内重新核对一条证据，与同库跳转互斥。 */
  cite?: CitationQuery;
  /** 用户切换到的库。 */
  kind: Kind;
  /** 此用途对应的目录选择号。 */
  id: string;
  /** 由当时的权限清单核实。 */
  grant: string;
  /** 省略时只允许返回导航信息。 */
  selected?: string;
  /** 点击同库链接时，后台重算来源的该处链接，防止同名目标后来出现。 */
  via?: {
    /** 开始跳转时的文件选择号。 */
    from: string;
    /** 从 1 开始且包含无法定位的条目。 */
    number: number;
  };
}

/** 原文中能识别的简单属性，均非授权依据。 */
interface Properties {
  /** 用户标题、一级标题或文件名。 */
  title: string;
  /** 属性或顶层目录。 */
  domain?: string;
  /** 用于本地筛选的标签。 */
  tags: string[];
  /** 限同库导航提示。 */
  aliases: string[];
  /** 文件里的编号只用来核对歧义。 */
  znId?: string;
  /** 属性不能可靠解析时不猜编号。 */
  uncertain?: boolean;
}

/** 本轮磁盘上实际存在且可读取的一份笔记或阅读版。 */
export interface Note {
  /** 关联当前许可、路径和完整字节。 */
  id: string;
  /** 当前实际位置。 */
  path: string;
  /** 已有可靠依据的旧位置。 */
  previous?: string;
  /** 来自当前实际正文，未读时不预取其他文件原文。 */
  properties: Properties;
  /** 保护覆盖整份文件，缺省也不代表可自动写入。 */
  protection?: "manual" | "edited" | "identity" | "unknown" | "missing";
  /** 无法自动确定归属的原因。 */
  issue?: "identity" | "duplicate" | "uncertain" | "possible";
}

function position(value: unknown): value is string {
  return (
    nonempty(value) &&
    value.length <= 4096 &&
    value
      .split("/")
      .every(
        (p) =>
          p.length > 0 &&
          !p.startsWith(".") &&
          !/[<>:"\\|?*\p{Cc}]|[ .]$/u.test(p),
      )
  );
}

/** 主库浏览和词表选材只显示库内相对 Markdown 名称。 */
export function path(value: unknown): value is string {
  return position(value) && /\.md$/iu.test(value);
}

function labels(value: unknown): value is string[] {
  return (
    Array.isArray(value) &&
    value.length <= 64 &&
    value.every(nonempty) &&
    new Set(value).size === value.length
  );
}

function validNote(value: unknown): value is Note {
  if (!record(value) || !record(value.properties)) return false;
  const { protection, issue, previous, properties: p } = value;
  return (
    digest(value.id) &&
    path(value.path) &&
    (previous === undefined || (path(previous) && previous !== value.path)) &&
    (protection === undefined ||
      protection === "edited" ||
      protection === "manual" ||
      protection === "unknown" ||
      protection === "missing" ||
      protection === "identity") &&
    (issue === undefined ||
      (protection !== undefined &&
        (issue === "duplicate" ||
          issue === "identity" ||
          issue === "uncertain" ||
          issue === "possible"))) &&
    nonempty(p.title) &&
    labels(p.tags) &&
    labels(p.aliases) &&
    (p.domain === undefined || nonempty(p.domain)) &&
    (p.uncertain === undefined || typeof p.uncertain === "boolean") &&
    (p.znId === undefined ||
      (!p.uncertain &&
        typeof p.znId === "string" &&
        /^[A-Za-z][A-Za-z0-9_-]{0,95}$/u.test(p.znId)))
  );
}

/** 同库链接只返回可验证的位置或当前选择号，本文不解析为可执行地址。 */
export interface FileLink {
  /** 选中正文中的一处原始写法。 */
  text: string;
  /** 重名和缺失均不能自动跳转。 */
  state: "note" | "attachment" | "missing" | "ambiguous";
  /** 只有可定位的笔记才有同一清单内的选择号。 */
  id?: string;
  /** 只展示附件相对位置。 */
  path?: string;
  /** 仅在原位置仍可核实时提供。 */
  moved?: boolean;
}

// 按出现顺序核对，避免把别处的路径叠在当前正文上。附件不接收可点击的版本号。
function fileLinks(
  value: unknown,
  view: DirectoryView,
  text: string,
): value is FileLink[] {
  if (!Array.isArray(value) || value.length > 128) return false;
  const targets = new Map(view.notes.map((n) => [n.id, n]));
  const files = new Set<string>();
  const utf8 = new TextEncoder();
  let offset = 0;
  for (const item of value) {
    if (
      !record(item) ||
      !nonempty(item.text) ||
      item.text.length > 4096 ||
      utf8.encode(item.text).length > 4096 ||
      /\p{Cc}/u.test(item.text)
    )
      return false;
    const start = text.indexOf(item.text, offset);
    if (start < 0) return false;
    offset = start + item.text.length;
    const { id, path: file, state, moved } = item;
    if (state === "note") {
      if (!digest(id) || file !== undefined) return false;
      const note = targets.get(id);
      if (
        !note ||
        note.issue ||
        (moved !== undefined && (moved !== true || !note.previous))
      )
        return false;
      continue;
    }
    if (id !== undefined || moved !== undefined) return false;
    if (state === "attachment") {
      if (!position(file) || path(file)) return false;
      files.add(file);
    } else if (
      (state !== "missing" && state !== "ambiguous") ||
      file !== undefined
    )
      return false;
  }
  return files.size <= view.attachments;
}

/** 已核实的目录视图。许可变化、重扫失败或离页后立即丢弃。 */
export interface DirectoryView {
  /** 执行时核实的目录与许可只用来确认响应归属。 */
  id: string;
  /** 撤权重授时失效。 */
  grant: string;
  /** 按实际位置排序的文件。 */
  notes: Note[];
  /** 附件只核对位置。 */
  attachments: number;
  /** 未检查的项，不展开目录。 */
  skipped: number;
  /** 本轮未能确认的旧映射，不推断删除。 */
  missing: number;
  /** 仅含本次明确选择的一份磁盘原文。 */
  page?: {
    /** 同一清单里的版本选择号。 */
    id: string;
    /** 未改写的 UTF-8 文本，可为空。 */
    text: string;
    /** 同库可核实的目标和定位提示。 */
    links?: FileLink[];
    /** 只限制导航条数，不裁切正文。 */
    linksLimited?: boolean;
  };
  /** 另有证据读权时才提供归档清单行。 */
  originalId?: string;
  /** 笔记所载依据，按文中顺序展示。 */
  citations?: CitationLink[];
  /** 是否还有超限的引用。 */
  citationsLimited?: boolean;
}

/** 交叉核实选择号、位置、许可和正文所属项。仅列清单的请求不得返回正文。 */
export function checkedView(
  value: unknown,
  query: Query,
  expected?: Citation,
): DirectoryView {
  if (!record(value)) return invalid();
  const { id, grant, notes, attachments, skipped, missing, page, originalId } =
    value;
  if (
    id !== query.id ||
    grant !== query.grant ||
    !count(attachments) ||
    !count(skipped) ||
    !count(missing) ||
    !Array.isArray(notes) ||
    notes.length + skipped + attachments > 20000 ||
    !notes.every(validNote) ||
    new Set(notes.map((n) => n.id)).size !== notes.length ||
    new Set(notes.map((n) => n.path)).size !== notes.length
  )
    return invalid();
  const view: DirectoryView = {
    id,
    grant,
    notes,
    attachments,
    skipped,
    missing,
  };
  const hasCitations = value.citations !== undefined;
  if (
    (hasCitations && (query.kind !== "vault" || !query.selected)) ||
    (query.cite && (query.via || !hasCitations)) ||
    (value.citationsLimited !== undefined && !hasCitations)
  )
    return invalid();
  if (query.selected === undefined) {
    if (page !== undefined || originalId !== undefined || query.via)
      return invalid();
    return view;
  }
  const selected = notes.find((n) => n.id === query.selected);
  if (
    !selected ||
    (query.via &&
      (selected.issue || !notes.some((n) => n.id === query.via?.from))) ||
    !record(page) ||
    page.id !== selected.id ||
    typeof page.text !== "string" ||
    page.text.includes("\0") ||
    page.text.length > 8 << 20
  )
    return invalid();
  view.page = { id: page.id, text: page.text };
  if (page.links !== undefined) {
    if (!fileLinks(page.links, view, page.text)) return invalid();
    view.page.links = page.links;
  }
  if (page.linksLimited !== undefined) {
    if (page.linksLimited !== true || view.page.links?.length !== 128)
      return invalid();
    view.page.linksLimited = true;
  }
  if (hasCitations) {
    view.citations = citations(value.citations, page.text, query.cite);
    // 同一版的多条消息可以共用一个许可。序号和许可都相同，也要核对点选时的坐标。
    if (query.cite) {
      const received = view.citations[query.cite.number - 1];
      if (
        !expected ||
        !received ||
        citationLine(received) !== citationLine(expected)
      )
        return invalid();
    }
    if (value.citationsLimited !== undefined) {
      if (value.citationsLimited !== true || view.citations.length !== 128)
        return invalid();
      view.citationsLimited = true;
    }
  }
  if (originalId !== undefined) {
    if (
      query.kind !== "sources" ||
      selected.issue !== undefined ||
      !digest(originalId)
    )
      return invalid();
    view.originalId = originalId;
  }
  return view;
}

/** 只缩写标准资料库长文件名，详情仍显示完整路径。 */
export function listPath(kind: Kind, file: string) {
  if (kind === "vault") return file;
  const parts =
    /^(example|chatgpt)\/C([a-f0-9]{64})\/(?:对话|V([a-f0-9]{64}))\.md$/u.exec(
      file,
    );
  if (!parts) return file;
  const source = parts[1] === "example" ? "内置样本" : "ChatGPT";
  const name = parts[3] ? "V" + parts[3].slice(0, 8) + ".md" : "对话.md";
  return source + " · #" + parts[2]?.slice(0, 8) + " · " + name;
}
