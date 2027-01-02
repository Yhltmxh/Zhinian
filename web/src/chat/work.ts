/** 只接受与当前会话、任务修订和核对结果吻合的待办。展示差异与签收命令分开。 */
import {
  count,
  grantID,
  instant,
  invalid,
  nonempty,
  record,
  request,
} from "../api.ts";
import { digest, type Decision, type Head } from "../permissions.ts";
import {
  parseEditableRow,
  parseRow,
  withOrigins,
  type Entry,
} from "../ime/rows.ts";
import { conflict, errors } from "../ime/preview.ts";
import { relation } from "../ime/candidates.ts";
import { changes } from "./dictionary.ts";

function checkedHead(v: unknown) {
  if (!record(v) || !digest(v.identity) || !count(v.revision)) return invalid();
  return { identity: v.identity, revision: v.revision };
}

/** 待办在本次会话里的不可替换引用。 */
export type Target = {
  /** 由用户明示的会话。 */ session: string;
  /** 从首次签收时生成。 */ id: string;
  /** 纠正或取消会改变修订。 */ revision: number;
};

/** 只接受原会话的待办状态，已保存必须有下一版的回执。 */
export function editStatus(value: unknown, session: string) {
  if (
    !record(value) ||
    value.session !== session ||
    !digest(session) ||
    !digest(value.id) ||
    !count(value.revision) ||
    !value.revision ||
    !count(value.base) ||
    !nonempty(value.state) ||
    !["pending", "cancelled", "saved", "stale", "restricted"].includes(
      value.state,
    )
  )
    return invalid();
  const { id, revision, state, base, receipt } = value;
  let version = 0;
  if (state === "saved") {
    if (
      !record(receipt) ||
      !grantID(receipt.grant) ||
      receipt.version !== base + 1
    )
      return invalid();
    version = base + 1;
  } else if (receipt !== undefined) return invalid();
  return { target: { session, id, revision }, base, state, version };
}

/** 清单可含已取消或已保存项，不能把同一号的两次修订当成两个待办。 */
export function workList(v: unknown, id: string) {
  if (
    !record(v) ||
    v.session !== id ||
    !Array.isArray(v.items) ||
    (v.preview !== undefined && !grantID(v.preview))
  )
    return invalid();
  const items = v.items.map((item: unknown) => editStatus(item, id));
  if (new Set(items.map((i) => i.target.id)).size !== items.length)
    return invalid();
  return { head: checkedHead(v.head), items, preview: v.preview ?? "" };
}

function same(a: Entry, b: Entry) {
  return (
    a.id === b.id &&
    a.kind === b.kind &&
    a.text === b.text &&
    a.code === b.code &&
    a.selected === b.selected
  );
}

function actualDifference(v: unknown, before: Entry | null, after: Entry) {
  const diff = changes(v);
  if (diff.changed.length + diff.added.length + diff.removed.length > 1)
    return invalid();
  if (!before || before.id !== after.id || !before.selected) {
    if (
      diff.changed.length ||
      diff.removed.length ||
      diff.added.length !== Number(after.selected) ||
      diff.added.some((r) => !same(r, after))
    )
      return invalid();
  } else if (!after.selected) {
    if (!diff.removed[0] || !same(diff.removed[0], before)) return invalid();
  } else if (!same(before, after)) {
    const pair = diff.changed[0];
    if (!pair || !same(pair.before, before) || !same(pair.after, after))
      return invalid();
  } else if (diff.changed.length || diff.added.length || diff.removed.length)
    return invalid();
  return diff;
}

function pair(raw: unknown) {
  if (
    !record(raw) ||
    !count(raw.line) ||
    !count(raw.related) ||
    raw.line > 1000 ||
    raw.related >= raw.line ||
    raw.related < 1
  )
    return invalid();
  const left = parseRow(raw.left),
    right = parseRow(raw.right);
  const verified = conflict({ line: 2, related: 1, reason: raw.reason }, [
    right,
    left,
  ]);
  return {
    reason: verified.reason,
    line: raw.line,
    related: raw.related,
    left,
    right,
  };
}

function describe(raw: unknown) {
  if (
    !record(raw) ||
    !nonempty(raw.reason) ||
    !Object.hasOwn(errors, raw.reason) ||
    !count(raw.line) ||
    !raw.line
  )
    return invalid();
  return errors[raw.reason as keyof typeof errors];
}

/** 失效或已保存的待办不带词条。可确认状态还须核对原行、来源、选用差异和全部重码。 */
export function editDetail(v: unknown, wanted: Target) {
  if (!record(v)) return invalid();
  const s = editStatus(v, wanted.session);
  if (
    s.target.id !== wanted.id ||
    s.target.revision !== wanted.revision ||
    !Array.isArray(v.errors) ||
    !Array.isArray(v.conflicts) ||
    !Array.isArray(v.relations) ||
    typeof v.blocked !== "boolean" ||
    typeof v.keep !== "boolean"
  )
    return invalid();
  const head = checkedHead(v.head);
  if (s.state !== "pending") {
    if (
      [
        "before",
        "after",
        "trace",
        "check",
        "changes",
        "polyphonic",
        "action",
      ].some((k) => k in v) ||
      v.errors.length ||
      v.conflicts.length ||
      v.relations.length ||
      v.blocked ||
      v.keep
    )
      return invalid();
    return { ...s, head, change: null };
  }
  if (
    !record(v.after) ||
    !digest(v.check) ||
    !nonempty(v.action) ||
    !["text", "code", "add", "copy", "adopt", "restore", "exclude"].includes(
      v.action,
    ) ||
    (v.polyphonic !== undefined && typeof v.polyphonic !== "string")
  )
    return invalid();
  const before = v.before === undefined ? null : parseRow(v.before);
  const after = v.blocked ? parseEditableRow(v.after) : parseRow(v.after);
  if (
    (before &&
      (v.action === "copy"
        ? before.id === after.id
        : before.id !== after.id)) ||
    (before && before.kind !== after.kind) ||
    (!before && v.action !== "add" && !v.trace)
  )
    return invalid();
  const origin =
    v.trace === undefined
      ? undefined
      : withOrigins([after], [v.trace])[0]?.origin;
  const issues = v.errors.map(describe);
  const conflicts = v.conflicts.map(pair);
  const keep = conflicts.some(
    (n) => n.reason === "shortcut" || n.reason === "cross",
  );
  if (
    v.keep !== (keep && !v.blocked) ||
    (issues.length && !v.blocked) ||
    (!v.blocked && before && same(before, after))
  )
    return invalid();
  const relations = v.relations.map((r: unknown) => relation(r, true, 0, 0));
  const diff = issues.length
    ? null
    : actualDifference(v.changes, before, after);
  if (!diff && v.changes !== undefined) return invalid();
  return {
    ...s,
    head,
    change: {
      before,
      after,
      origin,
      check: v.check,
      blocked: v.blocked,
      keep: v.keep,
      polyphonic: v.polyphonic ?? "",
      conflicts,
      issues,
      relations,
      diff,
      action: v.action,
    },
  };
}

/** 许可须与原来的核对号、明确的授权键和授权时刻相符。 */
export function prepared(
  v: unknown,
  result: ReturnType<typeof editDetail>,
  expected: string,
) {
  if (
    !record(v) ||
    !result.change ||
    result.change.blocked ||
    v.check !== result.change.check ||
    !grantID(v.grant) ||
    v.grant !== expected ||
    !instant(v.expires) ||
    Date.parse(v.expires) <= Date.now()
  )
    return invalid();
  return {
    grant: v.grant,
    check: result.change.check,
    head: checkedHead(v.head),
    expires: v.expires,
  };
}

/** 与后台按同一会话和首次命令键定位待办。只用于核对回执，不能替代权限或证明已签收。 */
export async function editID(session: string, key: string) {
  const input = new TextEncoder().encode(
    "dictionary-work-v1\0" + session + "\0" + key,
  );
  const bytes = new Uint8Array(await crypto.subtle.digest("SHA-256", input));
  return Array.from(bytes, (n) => n.toString(16).padStart(2, "0")).join("");
}

/** 仅在用户点击签收后获取待办专用接收号。预览词典和普通问答的接收号均不能代用。 */
export async function changeWork(
  token: string,
  signal: AbortSignal,
  session: string,
  head: Head,
  command: Record<string, unknown>,
  original: Decision,
  expected: string,
) {
  const intake = await request(
    "/api/chat/edit-input",
    token,
    { session, head },
    signal,
  );
  if (!digest(intake) || signal.aborted || document.hidden) return invalid();
  const v = await request(
    "/api/chat/change",
    token,
    { ...command, ...original, session, intake },
    signal,
  );
  if (
    !record(v) ||
    v.session !== session ||
    !digest(v.id) ||
    !count(v.revision) ||
    v.revision !== (count(command.revision) ? command.revision + 1 : 1) ||
    v.id !== expected
  )
    return invalid();
  return { session, id: v.id, revision: v.revision };
}
