/** 候选只用已选字段作出处，核对结果严格绑定阅读许可、词表修订和本次改码。 */
import { count, grantID, invalid, nonempty, record } from "../api.ts";
import { digest, type Permissions } from "../permissions.ts";
import { allowed, type Available, type Materials } from "./notes.ts";
import { readable, sameHead, type VersionRef } from "./versions.ts";

/** 浏览器以 UTF-16 记录选区，后台使用从 1 起、包含两端的码点序号。 */
export function codePoints(text: string, a: number, b: number) {
  if (!count(a) || !count(b) || b <= a || b > text.length) return null;
  const chars = Array.from(text);
  let offset = 0,
    start = 0;
  for (const [i, c] of chars.entries()) {
    if (a === offset) start = i + 1;
    offset += c.length;
    if (b === offset && start) return { start, end: i + 1 };
  }
  return null;
}

/** 本地选择只有一个字段，模拟回答使用本批全部字段。 */
export type WordInput = {
  /** 已获批的部分或全部字段。 */ selection: Materials;
} & (
  | {
      /** 用户手选标题片段或完整标签。 */ mode: "local";
      /** 类型和用户选中的码点位置。 */ pick: {
        /** 进入个人词库或快捷短语。 */ kind: "word" | "phrase";
        /** 选区首个码点，从 1 起。 */ start: number;
        /** 包含选区末尾的码点。 */ end: number;
      };
    }
  | {
      /** 只触发后台预置的合成回答。 */
      mode: "sample";
    }
  | {
      /** 已派发并由原任务持有的结果，正式与试用按独立集合核权。 */ mode:
        "offline" | "live";
      /** 原签收号只供本地按权查回。 */ task: string;
    }
);

/** 改码不改变处理步骤或原建议。 */
export type CandidateQuery = WordInput & {
  /** 读权为空时不核对已保存的条目。 */ against: VersionRef;
  /** 只有人工改码时才传，按整批原序排列。 */ codes?: string[];
};

const reasons = {
  shortcut: "短码重复",
  cross: "短码与全拼冲突",
  duplicate: "词条完全重复",
  homophone: "同音词",
  reading: "同词不同读音",
};

/** 核对对象可以是当前可读版的一行或另一条待审建议。 */
export interface Relation {
  /** 后台沿用手填判定，页面不另作查重。 */ reason: keyof typeof reasons;
  /** 从 1 起的原始行号。 */ line: number;
  /** 区分本批和对照版。 */ candidate: boolean;
  /** 仅在对应读权有效时展示。 */ text: string;
  /** 对照时的拼音或短码。 */ code: string;
}

/** 只映射提示，不改变冲突结论或预填采用决定。 */
export function conflictName(r: Pick<Relation, "reason">) {
  return reasons[r.reason];
}

/** 对照原版或本批的行号必须在可核实的范围内。 */
export function relation(
  value: unknown,
  compared: boolean,
  index: number,
  total: number,
): Relation {
  if (!record(value)) return invalid();
  const { line, reason, candidate, text, code } = value;
  if (
    !count(line) ||
    line < 1 ||
    typeof candidate !== "boolean" ||
    !nonempty(text) ||
    !nonempty(code) ||
    (candidate
      ? line > total || line === index + 1
      : !compared || line > 1000) ||
    (reason !== "shortcut" &&
      reason !== "cross" &&
      reason !== "duplicate" &&
      reason !== "homophone" &&
      reason !== "reading")
  )
    return invalid();
  return { line, reason, candidate, text, code };
}

function checkedCode(value: unknown): value is string {
  return (
    typeof value === "string" && value.length <= 256 && /^[a-z ]*$/u.test(value)
  );
}

// 保存、阅读与字段用途分别核实。未保存或结果中断时不存在可用的结果许可。
function resultAccess(
  v: Record<string, unknown>,
  mode: WordInput["mode"],
  status: Permissions,
) {
  const { saved, interrupted, read, store, revision } = v;
  function valid(id: unknown, action: "read" | "store"): id is string {
    return (
      id === "" ||
      (grantID(id) &&
        status.grants.some(
          (g) =>
            g.source === "ime-result" &&
            g.collection === mode &&
            g.action === action &&
            g.id === id,
        ))
    );
  }
  if (
    typeof saved !== "boolean" ||
    typeof interrupted !== "boolean" ||
    !count(revision) ||
    !valid(read, "read") ||
    !valid(store, "store") ||
    (saved && interrupted) ||
    (!saved && (read || store)) ||
    (!read && revision !== 0)
  )
    return invalid();
  const until = v.stagedUntil;
  if (
    "stagedUntil" in v &&
    ((mode !== "offline" && mode !== "live") ||
      saved ||
      !count(until) ||
      !until ||
      until * 1000 <= Date.now() ||
      !status.grants.some(
        (g) =>
          g.source === "model-response" &&
          g.collection === "dictionary.suggest" &&
          g.action === "store" &&
          g.expires === until,
      ))
  )
    return invalid();
  return {
    saved,
    interrupted,
    read,
    store,
    revision,
    stagedUntil: count(until) ? until : 0,
  };
}

// 临时凭据只供原候选带入草稿。页面不解签，后台仍须按凭据核对原件与决定。
function disposition(
  value: Record<string, unknown>,
  against: VersionRef,
  access: ReturnType<typeof resultAccess>,
  eligible: boolean,
) {
  const { state, version, ticket } = value;
  const { read, store, revision } = access;
  if (
    (state !== "pending" &&
      state !== "held" &&
      state !== "rejected" &&
      state !== "adopted") ||
    (state !== "pending" && (!read || !revision)) ||
    (state === "adopted"
      ? !count(version) || version < 1 || version > against.version
      : "version" in value)
  )
    return invalid();
  const canAdd = !!read && !!store && eligible && state === "pending";
  if (
    canAdd
      ? typeof ticket !== "string" ||
        !/^[0-9a-f]{64}\.[A-Za-z0-9_-]{1,20480}$/u.test(ticket)
      : "ticket" in value
  )
    return invalid();
  return {
    state,
    ...(typeof ticket === "string" ? { ticket } : {}),
    ...(count(version) ? { version } : {}),
  } as const;
}

// 本地建议只允许用户圈出的原文。列表不能借原件中别处的同名词替换所选片段。
function candidate(
  value: unknown,
  q: CandidateQuery,
  fields: Available[],
  index: number,
  total: number,
  compared: boolean,
  access: ReturnType<typeof resultAccess>,
) {
  if (!record(value) || "selected" in value) return invalid();
  const { field, source, text, kind, code, original, polyphonic, relations } =
    value;
  if (
    !count(field) ||
    field === 0 ||
    !nonempty(source) ||
    !nonempty(text) ||
    !source.includes(text) ||
    (kind !== "word" && kind !== "phrase") ||
    !checkedCode(code) ||
    !checkedCode(original) ||
    code !== (q.codes?.[index] ?? original) ||
    typeof polyphonic !== "string" ||
    (polyphonic !== "" &&
      (kind !== "word" ||
        polyphonic
          .split("、")
          .some(
            (r, i, all) =>
              Array.from(r).length !== 1 ||
              !text.includes(r) ||
              all.indexOf(r) !== i,
          ))) ||
    !Array.isArray(relations)
  )
    return invalid();
  const f = fields[field - 1];
  if (!f || source !== f.text || (f.kind === "tag" && text !== source))
    return invalid();
  if (
    q.mode === "local" &&
    (original !== "" ||
      kind !== q.pick.kind ||
      text !==
        Array.from(source)
          .slice(q.pick.start - 1, q.pick.end)
          .join(""))
  )
    return invalid();
  const checked = relations.map((r: unknown) =>
    relation(
      r,
      compared && q.against.version > 0 && !!q.against.read,
      index,
      total,
    ),
  );
  const eligible =
    compared &&
    !!code &&
    !checked.some(
      (r) =>
        r.reason === "duplicate" ||
        r.reason === "shortcut" ||
        r.reason === "cross",
    );
  return {
    field,
    source,
    text,
    kind,
    code,
    original,
    polyphonic,
    relations: checked,
    ...disposition(value, q.against, access, eligible),
  } as const;
}

// 处理步骤号不含当前许可和临时选择号。逐项对照回显，防止同文不同来源的响应串位。
function sameInput(value: Record<string, unknown>, q: WordInput) {
  const { selection, pick } = value;
  if (
    !record(selection) ||
    selection.note !== q.selection.note ||
    selection.read !== q.selection.read
  )
    return false;
  const { fields } = selection;
  return (
    Array.isArray(fields) &&
    fields.length === q.selection.fields.length &&
    fields.every(
      (f: unknown, i: number) =>
        record(f) &&
        f.id === q.selection.fields[i]?.id &&
        f.grant === q.selection.fields[i]?.grant,
    ) &&
    (q.mode === "offline" || q.mode === "live"
      ? digest(q.task) && value.task === q.task
      : !("task" in value)) &&
    (q.mode !== "local"
      ? !("pick" in value)
      : record(pick) &&
        pick.kind === q.pick.kind &&
        pick.start === q.pick.start &&
        pick.end === q.pick.end)
  );
}

/** 任一条错引、未获准的冲突内容或不明决定使本批不能展示。 */
export function candidates(
  value: unknown,
  q: CandidateQuery,
  fields: Available[],
  status: Permissions,
) {
  const { selection, mode, against } = q;
  if (
    !record(value) ||
    !sameHead(value.head, status.head) ||
    !digest(value.id) ||
    value.mode !== mode ||
    !sameInput(value, q) ||
    !record(value.against) ||
    value.against.version !== against.version ||
    value.against.read !== against.read ||
    (against.read !== "" && !readable(status, against)) ||
    value.compared !== (against.version === 0 || against.read !== "") ||
    !allowed(selection, status) ||
    fields.length !== selection.fields.length ||
    !fields.every(
      (f, i) =>
        f.id === selection.fields[i]?.id &&
        f.grant === selection.fields[i]?.grant,
    ) ||
    !Array.isArray(value.items) ||
    value.items.length > 32 ||
    (mode === "local" && fields.length !== 1)
  )
    return invalid();
  const access = resultAccess(value, mode, status);
  const total = value.items.length,
    compared = value.compared;
  const hidden =
    !!access.stagedUntil ||
    access.interrupted ||
    (access.saved && !access.read);
  if (
    hidden
      ? total !== 0
      : (mode === "local" && total !== 1) ||
        (q.codes && q.codes.length !== total)
  )
    return invalid();
  const items = value.items.map((v: unknown, i: number) =>
    candidate(v, q, fields, i, total, compared, access),
  );
  for (const c of items)
    for (const r of c.relations) {
      if (r.candidate) {
        const other = items[r.line - 1];
        if (!other || other.code !== r.code || other.text !== r.text)
          return invalid();
      }
    }
  return {
    head: status.head,
    id: value.id,
    mode,
    against,
    compared,
    items,
    ...access,
  };
}
