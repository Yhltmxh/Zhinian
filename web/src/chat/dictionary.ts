/** 本机查询结果仅供当前会话展示。引用由后台验证，不接受浏览器提供的行号或来源。 */
import { count, invalid, nonempty, record } from "../api.ts";
import { digest, type Head } from "../permissions.ts";
import { difference, parseRow, withOrigins } from "../ime/rows.ts";
import { sameHead } from "../ime/versions.ts";
import { relation } from "../ime/candidates.ts";
import { conflict } from "../ime/preview.ts";

/** 只决定先显示哪个核对入口。实际查询和歧义处理都由后台执行。 */
export function localQuestion(text: string) {
  return /词典|词表|词条|短码|简码|词面|继续审阅|继续处理|重新选用|复制|拼音|快捷短语|重码|查重|导出|暂缓|候选|个人词|没采用|^(\s*)(查|有没有|看.*出处|[它这].*出处|现在呢|对比|比较|查看|列出|检查冲突|有哪些冲突|重复和冲突|把\s*(它|这条|刚才那条|.+的\s*名称)|改成|改为|新增|排除|恢复)/u.test(
    text,
  );
}

// 只判断是否可能指向本页选中的词条。礼貌语须在“把”等介词之前，不能剥去点名的词面。
function followsCode(q: string) {
  const label = q.search(/短码|简码/u);
  if (label < 0) return false;
  const change = q.slice(label + 2);
  if (
    /不|别|没|勿|如果|假如|是否|还是|取消|另/u.test(change) ||
    !/^[^a-zA-Z0-9]*(?:成|为|用|码是)(?:\s*[:：])?\s*[「“"]?[a-z0-9]+[」”"]?[，,\s]*(?:吧|啊|呀|谢谢|好吗|可以吗|行吗|加进词典|加入词典)?$/u.test(
      change,
    )
  )
    return false;
  const subject = q
    .slice(0, label)
    .replace(
      /^(?:请|麻烦|劳驾|先|希望|可否|帮忙|帮我|我想|我需要|我希望|打算|想要|现在|再|一下|[，,\s])+/u,
      "",
    )
    .replace(/^(?:给|将要|将|把|让|对)\s*/u, "");
  return /^(?:(?:(?:刚刚|刚才|刚)(?:查出来|查到|查出|查找|找到|选中|显示)?(?:的?[那这]一?[条个])?|[那这]一?[条个]|它|上面那条|这条建议)(?:短语|词条)?\s*的?)?[，,\s]*(?:改下|改一下|换一下)?\s*$/u.test(
    subject,
  );
}

/** 仅在原句指向上一条时携带本机引用。后台仍须独立识别语义并核实会话和读权。 */
export function follows(question: string, literal = false) {
  if (question.length > 2048) return false;
  const q = question
    .trim()
    .replace(/[。！!？?]+$/u, "")
    .trim();
  if (
    ["上次为什么没采用", "它的出处", "看看它的出处", "这条的出处"].includes(q)
  )
    return true;
  if (literal) return false;
  return (
    followsCode(q) ||
    /^(?:把\s*(?:它|这条|刚才那条)\s*(?:改成|改为|换成)|把\s*(?:它|这条|刚才那条|刚才|刚那条|上面那条|这一条|这条建议)\s*的\s*(?:词面|名称|拼音)|(?:排除|复制|恢复使用|恢复|重新选用|继续审阅|继续处理)\s*(?:它|这条|刚才那条|刚才|刚那条|上面那条|这一条|这条建议)$)/u.test(
      q,
    )
  );
}

function totals(v: unknown) {
  if (!record(v)) return invalid();
  const {
    words,
    phrases,
    excludedWords,
    excludedPhrases,
    held,
    pending,
    rejected,
    adopted,
  } = v;
  if (
    !count(words) ||
    !count(phrases) ||
    !count(excludedWords) ||
    !count(excludedPhrases) ||
    words + phrases + excludedWords + excludedPhrases > 1000 ||
    !count(held) ||
    !count(pending) ||
    !count(rejected) ||
    !count(adopted)
  )
    return invalid();
  return {
    words,
    phrases,
    excludedWords,
    excludedPhrases,
    held,
    pending,
    rejected,
    adopted,
  };
}

function candidate(v: unknown, version: number) {
  if (!record(v) || "ticket" in v || "selected" in v) return invalid();
  const {
    kind,
    source,
    field,
    text,
    code,
    original,
    state,
    mode,
    ref,
    against,
    item,
    batch,
    polyphonic,
    relations,
  } = v;
  if (
    (v.review !== undefined &&
      (typeof v.review !== "string" ||
        !/^[a-f0-9]{64}\.[A-Za-z0-9_-]{1,20480}$/u.test(v.review) ||
        state === "adopted")) ||
    !digest(ref) ||
    !digest(batch) ||
    !count(against) ||
    against > version ||
    !count(item) ||
    item < 1 ||
    item > 32 ||
    !count(field) ||
    field < 1 ||
    !nonempty(text) ||
    !nonempty(source) ||
    !source.includes(text) ||
    typeof code !== "string" ||
    typeof original !== "string" ||
    typeof polyphonic !== "string" ||
    !Array.isArray(relations) ||
    (kind !== "word" && kind !== "phrase") ||
    (mode !== "local" &&
      mode !== "sample" &&
      mode !== "offline" &&
      mode !== "live") ||
    (state !== "pending" &&
      state !== "held" &&
      state !== "adopted" &&
      state !== "rejected") ||
    (state === "adopted"
      ? !count(v.version) || !v.version || v.version > version
      : "version" in v)
  )
    return invalid();
  return {
    kind,
    source,
    field,
    text,
    code,
    original,
    state,
    mode,
    ref,
    against,
    item,
    batch,
    polyphonic,
    review: typeof v.review === "string" ? v.review : "",
    version: count(v.version) ? v.version : 0,
    relations: relations.map((r: unknown) =>
      relation(r, against > 0, item - 1, 32),
    ),
  } as const;
}

/** 两版均按所选行比较，未选行的变化在待办明细中核对。 */
export function changes(v: unknown) {
  if (
    !record(v) ||
    !Array.isArray(v.added) ||
    !Array.isArray(v.changed) ||
    !Array.isArray(v.removed) ||
    !Array.isArray(v.unchanged)
  )
    return invalid();
  const shared = v.changed.length + v.unchanged.length;
  return difference(v, shared + v.removed.length, shared + v.added.length);
}

const states = [
  "ok",
  "clarify",
  "no_match",
  "partial",
  "restricted",
  "unreadable",
  "missing_version",
  "absent",
];
const queries = [
  "add",
  "summary",
  "entries",
  "candidates",
  "find",
  "held",
  "rejected",
  "pending",
  "conflicts",
  "focus",
  "compare",
  "exports",
  "export",
  "clarify",
];

/** 当前授权与版本对不上时丢掉整份响应。不可读、部分可读和确实没有命中需分别说明。 */
export function dictionary(v: unknown, id: string, head: Head) {
  if (
    !record(v) ||
    !sameHead(v.head, head) ||
    !digest(id) ||
    v.session !== id ||
    !digest(v.intake)
  )
    return invalid();
  const {
    version,
    check,
    status,
    partial,
    action,
    lastExport,
    exportStatus,
    exportJob,
    from,
    to,
  } = v;
  if (
    !count(version) ||
    typeof partial !== "boolean" ||
    !nonempty(status) ||
    !states.includes(status) ||
    !nonempty(action) ||
    !queries.includes(action) ||
    !nonempty(check) ||
    !/^[a-f0-9]{64}\.[A-Za-z0-9_-]{1,2048}$/u.test(check) ||
    !Array.isArray(v.entries) ||
    v.entries.length > 1000 ||
    !Array.isArray(v.candidates) ||
    !Array.isArray(v.conflicts)
  )
    return invalid();
  const blocked = [
    "restricted",
    "unreadable",
    "missing_version",
    "clarify",
  ].includes(status);
  if (
    ((blocked || status === "no_match" || status === "partial") &&
      (v.entries.length ||
        v.candidates.length ||
        v.conflicts.length ||
        v.difference)) ||
    (blocked && v.counts !== undefined) ||
    (status === "absent" && version !== 0) ||
    (status === "partial" && !partial)
  )
    return invalid();
  const counts = v.counts === undefined ? null : totals(v.counts);
  const entries = v.entries.map((row: unknown) => {
    if (!record(row) || !digest(row.ref)) return invalid();
    const parsed = parseRow(row);
    const entry =
      row.trace === undefined ? parsed : withOrigins([parsed], [row.trace])[0];
    if (!entry) return invalid();
    return { ...entry, ref: row.ref };
  });
  const candidates = v.candidates.map((x: unknown) => candidate(x, version));
  const subjects = [...entries, ...candidates].map((x) => x.ref);
  if (
    new Set(subjects).size !== subjects.length ||
    new Set(entries.map((r) => r.id)).size !== entries.length ||
    (subjects.length && !counts) ||
    (!version && entries.length)
  )
    return invalid();
  const conflicts = v.conflicts.map((x: unknown) => conflict(x, entries));
  if (
    (lastExport !== undefined &&
      (!count(lastExport) ||
        !lastExport ||
        lastExport > version ||
        typeof exportJob !== "string" ||
        !/^E[a-f0-9]{64}$/u.test(exportJob))) ||
    (exportStatus !== undefined &&
      (typeof exportStatus !== "string" ||
        !["recorded", "review", "none", "unavailable"].includes(
          exportStatus,
        ))) ||
    (exportStatus === "recorded" && !lastExport)
  )
    return invalid();
  const compared = action === "compare" && status === "ok";
  if (
    compared
      ? !count(from) ||
        !count(to) ||
        !from ||
        !to ||
        from === to ||
        from > version ||
        to > version
      : v.difference !== undefined
  )
    return invalid();
  const diff = compared ? changes(v.difference) : null;
  return {
    session: id,
    change: requestedChange(v.change),
    intake: v.intake,
    version,
    check,
    status,
    partial,
    action,
    counts,
    entries,
    candidates,
    conflicts,
    diff,
    from: count(from) ? from : 0,
    to: count(to) ? to : 0,
    lastExport: lastExport ?? 0,
    exportStatus,
  };
}

/** 多个批次或同词多行均需由用户明确指定。 */
export function uniqueFocus(v: ReturnType<typeof dictionary>) {
  if (v.partial || v.entries.length + v.candidates.length !== 1) return "";
  return v.entries[0]?.ref ?? v.candidates[0]?.ref ?? "";
}

function requestedChange(x: unknown) {
  if (x === undefined) return null;
  if (
    !record(x) ||
    !nonempty(x.action) ||
    !["code", "text", "add", "copy", "exclude", "restore", "adopt"].includes(
      x.action,
    ) ||
    (x.kind !== undefined && x.kind !== "word" && x.kind !== "phrase") ||
    (x.text !== undefined && typeof x.text !== "string") ||
    (x.code !== undefined && typeof x.code !== "string") ||
    Object.keys(x).some((k) => !["action", "kind", "text", "code"].includes(k))
  )
    return invalid();
  return {
    action: x.action,
    ...(x.kind ? { kind: x.kind } : {}),
    ...(x.text !== undefined ? { text: x.text } : {}),
    ...(x.code !== undefined ? { code: x.code } : {}),
  };
}

/** 当前页在本句发送前保留的对象只对一次查询和一次意图理解有效。 */
interface Match {
  /** 意图签收号，空串仅在本页预览尚未提交时使用。 */ job: string;
  /** 当前会话与它的阅读许可。 */ session: string;
  /** 重授后不得沿用旧读权。 */ read: string;
  /** 本页重新查询或选择时递增。 */ generation: number;
}

/** 不含词面、行号、原句或编码。确认理解时只作为本机重新查找的依据。 */
export interface IntentFocus extends Match {
  /** 后台绑定会话、版本与词条的本机引用。 */ focus: string;
  /** 不长于本次预览。 */ expires: number;
}

/** 此处只筛掉过期或串位的指向，真实词条和读权必须在本机交接时重新核实。 */
export function hintFocus(saved: IntentFocus | null, now: Match) {
  return saved &&
    saved.job === now.job &&
    saved.session === now.session &&
    saved.read === now.read &&
    saved.generation === now.generation &&
    saved.expires * 1000 > Date.now()
    ? saved.focus
    : "";
}
