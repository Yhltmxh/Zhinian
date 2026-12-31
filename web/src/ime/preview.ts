/** 手填词表的输入值与本批预览解码，许可与正文分开提交。 */
import {
  count,
  grantID,
  instant,
  invalid,
  record,
  request,
  Rejected,
} from "../api.ts";
import {
  decision,
  expectedID,
  permissions,
  receipt,
  type Permissions,
} from "../permissions.ts";

import { draftChanges, wireRows, type Entry, type Changes } from "./rows.ts";
export type { Entry } from "./rows.ts";
/** 手填和本机待办共用的纠错提示。 */
export const errors = {
  phrase:
    "请填 1 至 256 个字符的单行文本，不以 # 开头，去除首尾空白、Tab 和控制符。",
  shortcut: "短码只用 2 至 16 个连写的小写英文字母。",
  duplicate: "请取消重复勾选或修改其中一条。",
  spelling: "雾凇字表没有这个音节。请核对拼写，如「女 nv、略 lve、去 qu」。",
  han: "请填写 1 至 32 个汉字。",
  syllables: "请为每个汉字填写一个音节。",
  pinyin: "请填小写无调拼音，音节间只留一个半角空格。",
  identity: "行号重复或失效，请移除后重新添加。",
  kind: "无法识别词条类型，请移除后重新添加。",
};

/** 后台行号按未筛选的全表计数。 */
export interface Problem {
  /** 从 1 起算。 */ line: number;
  /** 仅重复勾选时标记首次选中行。 */ related?: number;
  /** 决定纠错后要返回的控件。 */ field: "text" | "code" | "row";
  /** 仅接受已知原因码。 */ reason: keyof typeof errors;
}

/** 同码提示保留实际行号，允许逐一跳回。 */
export interface Conflict {
  /** 本次发现的行。 */ line: number;
  /** 同组首行或另一表更早选用的关联行。 */ related: number;
  /** 决定展示的原因和处理办法。 */ reason:
    "shortcut" | "homophone" | "reading" | "cross";
}

/** 有错误时只显示行号、字段和更正方法。 */
export interface Preview {
  /** 预览对应的预期新版本号。 */ version: number;
  /** 与当前许可清单匹配后才展示。 */ grant: string;
  /** 到期后重新决定是否临时接收。 */ expires: string;
  /** 编辑来源可读时由后台重算的选用项差异。 */ changes?: Changes;
  /** 建议有冲突，不能使用手填保留选项。 */ blocked?: true;
  /** 有任一错误都不提供半份文件。 */ errors: Problem[];
  /** 未合并的重码提示。 */ notices: Conflict[];
  /** 选中的短语数。 */ phrases: number;
  /** 独立纯文本短语表。 */ table: string;
  /** 选中的个人词数。 */ words: number;
  /** UTF-8 文件对应的纯文本，错误时为空。 */ dictionary: string;
}

/** 只显示本地诊断文案，不复制服务器错误原文。 */
export function explain(issue: Problem) {
  return (
    (issue.related ? "与第 " + issue.related + " 行完全重复。" : "") +
    errors[issue.reason]
  );
}

function problem(v: unknown, rows: Entry[]): Problem {
  if (!record(v) || !count(v.line) || v.line < 1 || v.line > rows.length)
    return invalid();
  const { line, field, reason } = v;
  const kind = rows[line - 1]?.kind;
  if (
    reason === "duplicate" &&
    field === "row" &&
    count(v.related) &&
    v.related < line
  ) {
    const a = rows[line - 1],
      b = rows[v.related - 1];
    if (
      a?.selected &&
      b?.selected &&
      a.kind === b.kind &&
      a.text === b.text &&
      a.code === b.code
    )
      return { line, field, reason, related: v.related };
    return invalid();
  }
  if ("related" in v) return invalid();
  if (
    (kind === "word" &&
      ((field === "code" &&
        (reason === "pinyin" ||
          reason === "syllables" ||
          reason === "spelling")) ||
        (field === "text" && reason === "han"))) ||
    (kind === "phrase" &&
      ((field === "code" && reason === "shortcut") ||
        (field === "text" && reason === "phrase"))) ||
    (field === "row" && (reason === "identity" || reason === "kind"))
  )
    return { line, field, reason };
  return invalid();
}

/** 只显示能从当前两条选用行复核的冲突。 */
export function conflict(v: unknown, rows: Entry[]): Conflict {
  if (!record(v) || !count(v.line) || !count(v.related) || v.related >= v.line)
    return invalid();
  const { line, related, reason } = v;
  const a = rows[line - 1],
    b = rows[related - 1];
  if (!a?.selected || !b?.selected) return invalid();
  if (
    (reason === "shortcut" &&
      a.kind === "phrase" &&
      b.kind === "phrase" &&
      a.code === b.code &&
      a.text !== b.text) ||
    (reason === "homophone" &&
      a.kind === "word" &&
      b.kind === "word" &&
      a.code === b.code &&
      a.text !== b.text) ||
    (reason === "reading" &&
      a.kind === "word" &&
      b.kind === "word" &&
      a.code !== b.code &&
      a.text === b.text) ||
    (reason === "cross" &&
      a.kind !== b.kind &&
      a.code.replaceAll(" ", "") === b.code.replaceAll(" ", ""))
  )
    return { line, related, reason };
  return invalid();
}

// 只有通过全部格式检查，才允许出现重复行诊断或成功预览。
function verifyDuplicates(rows: Entry[], issues: Problem[]) {
  const expected = issues.filter((e) => e.reason === "duplicate");
  if (expected.length === 0 && issues.length) return;
  if (expected.length !== issues.length) return invalid();
  const first = new Map<string, number>();
  let k = 0;
  for (const [i, r] of rows.entries()) {
    if (!r.selected) continue;
    const key = JSON.stringify([r.kind, r.text, r.code]);
    const related = first.get(key);
    if (!related) first.set(key, i + 1);
    else {
      const issue = expected[k++];
      if (issue?.line !== i + 1 || issue.related !== related) return invalid();
    }
  }
  if (k !== issues.length) return invalid();
}

// 只核对回执与本次勾选相符，不纠音或替后台合并、补写短语。
function verifyOutput(
  rows: Entry[],
  dictionary: string,
  table: string,
  notices: Conflict[],
) {
  const body = dictionary.split("\n...\n");
  const phrases = table.split("\n").slice(4);
  const words = body[1]?.split("\n");
  if (body.length !== 2 || !words || phrases.pop() !== "" || words.pop() !== "")
    return invalid();
  // 首个短码还须列出在它之前录入的所有同键词。缺失或多报会改变用户作决定时看到的影响。
  const first = {
    shortcut: new Map<string, number>(),
    homophone: new Map<string, number>(),
    reading: new Map<string, number>(),
    keys: new Map<string, number[]>(),
  };
  let w = 0,
    p = 0,
    k = 0;
  for (const [i, r] of rows.entries()) {
    if (!r.selected) continue;
    const check = (reason: Conflict["reason"], related: number | undefined) => {
      if (!related) return;
      const n = notices[k++];
      if (n?.line !== i + 1 || n.related !== related || n.reason !== reason)
        return invalid();
    };
    const index = (group: Map<string, number>, key: string) => {
      const original = group.get(key);
      if (!original) group.set(key, i + 1);
      return original;
    };
    if (r.kind === "word") {
      if (words[w++] !== r.text + "\t" + r.code + "\t100") return invalid();
      check("homophone", index(first.homophone, r.code));
      check("reading", index(first.reading, r.text));
      const keys = r.code.replaceAll(" ", "");
      const group = first.keys.get(keys) ?? [];
      group.push(i + 1);
      first.keys.set(keys, group);
      check("cross", first.shortcut.get(keys));
    } else {
      if (phrases[p++] !== r.text + "\t" + r.code + "\t1") return invalid();
      const previous = index(first.shortcut, r.code);
      check("shortcut", previous);
      for (const line of first.keys.get(r.code) ?? []) {
        check("cross", line);
        if (previous) break;
      }
    }
  }
  if (k !== notices.length) return invalid();
  if (p !== phrases.length || w !== words.length) return invalid();
}

/** 行号须能定位回原草稿，预览与计数必须同批交付。 */
export function parsePreview(
  v: unknown,
  grant: string,
  rows: Entry[],
  before?: Entry[],
): Preview {
  if (!record(v) || !grantID(grant) || v.grant !== grant || !instant(v.expires))
    return invalid();
  const tables = parseTables(v, rows);
  const blocked = tables.notices.some(
    (n) =>
      (n.reason === "shortcut" || n.reason === "cross") &&
      (!!rows[n.line - 1]?.origin || !!rows[n.related - 1]?.origin),
  );
  const compare = before !== undefined && !tables.errors.length;
  if (
    (blocked ? v.blocked !== true : "blocked" in v) ||
    compare !== "changes" in v
  )
    return invalid();
  return {
    grant,
    expires: v.expires,
    ...tables,
    ...(blocked ? { blocked: true } : {}),
    ...(compare ? { changes: draftChanges(v.changes, before, rows) } : {}),
  };
}

/** 保存前和读回时共用相同的版本、诊断与输出字节约束。 */
export function parseTables(
  v: unknown,
  rows: Entry[],
): Omit<Preview, "grant" | "expires"> {
  if (
    !record(v) ||
    !count(v.version) ||
    v.version < 1 ||
    !Array.isArray(v.errors) ||
    !Array.isArray(v.notices) ||
    !count(v.phrases) ||
    typeof v.table !== "string" ||
    !count(v.words) ||
    typeof v.dictionary !== "string"
  )
    return invalid();
  const issues = v.errors.map((e: unknown) => problem(e, rows));
  for (const [i, issue] of issues.entries()) {
    if (i > 0 && issue.line <= (issues[i - 1]?.line ?? 0)) return invalid();
  }
  verifyDuplicates(rows, issues);
  const notices = v.notices.map((n: unknown) => conflict(n, rows));
  const { words, dictionary, version, phrases, table } = v;
  if (
    issues.length
      ? words !== 0 ||
        phrases !== 0 ||
        table !== "" ||
        notices.length !== 0 ||
        dictionary !== ""
      : words !== rows.filter((r) => r.selected && r.kind === "word").length ||
        phrases !==
          rows.filter((r) => r.selected && r.kind === "phrase").length ||
        !table.startsWith(
          "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n",
        ) ||
        !table.endsWith("\n") ||
        !/^# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "[1-9][0-9]*"\nsort: by_weight\nuse_preset_vocabulary: false\n\.\.\.\n/.test(
          dictionary,
        ) ||
        !dictionary.includes(`\nversion: "${version}"\n`) ||
        !dictionary.endsWith("\n")
  )
    return invalid();
  if (!issues.length) verifyOutput(rows, dictionary, table, notices);
  return {
    version,
    words,
    dictionary,
    errors: issues,
    phrases,
    table,
    notices,
  };
}

/** 只有在页面确认后调用。决定回执丢失、跨页撤销或读取异常均不自动发送词条。 */
export async function previewBatch(
  token: string,
  status: Permissions,
  rows: Entry[],
  current: (checked: Permissions, grant: string) => boolean,
  signal: AbortSignal,
  origin: {
    /** 编辑起始修订。 */ base: number;
    /** 编辑来源的读权。 */ read?: string;
    /** 只读取明确选择的旧版，base 仍核对最新修订。 */ rebuildFrom?: number;
    /** 主动选择不读取任何旧行。 */ rebuildEmpty?: true;
  } = { base: 0 },
  remember?: (id: string) => void,
  before?: Entry[],
) {
  const cmd = { ...decision(status.head), ...origin };
  if (remember) {
    // 即使接收决定或随后的预览响应丢失，取消仍能核对本页的命令归属。
    const id = await expectedID(cmd, "G");
    signal.throwIfAborted();
    remember(id);
  }
  const allowed = await receipt(
    await request("/api/ime/prepare", token, cmd, signal),
    cmd,
  );
  const checked = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  const grant = allowed.id;
  const interrupted = () =>
    new Rejected("本批许可已变化，草稿仍在。请核对后重新预览。");
  if (
    allowed.revoked ||
    allowed.current !== allowed.revision ||
    checked.head.revision !== allowed.revision ||
    checked.head.identity !== cmd.expectedIdentity ||
    !checked.grants.some(
      (g) =>
        g.id === grant &&
        g.source === "ime" &&
        g.action === "collect" &&
        Date.parse(g.time) + 15 * 60_000 > Date.now(),
    ) ||
    (origin.read !== undefined &&
      !checked.grants.some(
        (g) =>
          g.source === "ime" &&
          g.action === "read" &&
          g.imeVersion === (origin.rebuildFrom ?? origin.base) &&
          g.id === origin.read,
      )) ||
    !current(checked, grant) ||
    signal.aborted
  )
    throw interrupted();
  const v = parsePreview(
    await request(
      "/api/ime/preview",
      token,
      { grant, rows: wireRows(rows) },
      signal,
    ),
    grant,
    rows,
    before,
  );
  if (
    signal.aborted ||
    !current(checked, grant) ||
    v.version !== origin.base + 1 ||
    Date.parse(v.expires) <= Date.now()
  )
    throw interrupted();
  return { view: v, head: checked.head };
}
