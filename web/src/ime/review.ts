/** 按当前修订发出一次明确决定。任何失败均只允许重查结果，不自动重交。 */
import { invalid, record, request, requestKey, Rejected } from "../api.ts";
import {
  decision,
  permissions,
  receipt,
  type Permissions,
} from "../permissions.ts";
import {
  candidates,
  type CandidateQuery,
  type WordInput,
} from "./candidates.ts";
import type { Available } from "./notes.ts";
import type { Entry } from "./rows.ts";

/** 回执、展示和下一条命令均以同批原查询为准。 */
export type Review = ReturnType<typeof candidates>;

/** 对本批结果的独立决定，不含版本采用。 */
export type Choice = "hold" | "reject" | "resume";

/** 只交给已打开并可继续编辑的版本。 */
export interface DraftActions {
  /** 仍保留已加入标记，核实或提交期间禁止改变草稿。 */ locked: boolean;
  /** 已有未保存建议时允许整项撤回，副本随原候选一起移除。 */ has: (
    id: string,
    item: number,
  ) => boolean;
  /** 当前行数已经达到本次上限。 */ full: boolean;
  /** 用户明确选用，加入内存行。 */ add: (row: Entry) => void;
  /** 切到草稿中本项所在的表并定位首行。 */ locate: (
    id: string,
    item: number,
  ) => void;
  /** 撤回未保存的本项，不能作用于保存版。 */ withdraw: (
    id: string,
    item: number,
  ) => void;
}

/** 新建议和应用内复制沿用同一出处。临时行号的随机部分使副本可以单独编辑。 */
export function derivedID(reference: string) {
  return "s" + reference.slice(0, 32) + requestKey();
}

/** 原建议字段只作追溯，实际行带本次核对后的编码。 */
export function chosen(review: Review, index: number): Entry {
  const entry = review.items[index];
  if (!entry?.ticket) return invalid();
  const { ticket, kind, text, code, source, original } = entry;
  return {
    id: derivedID(ticket),
    kind,
    text,
    code,
    selected: true,
    origin: {
      reference: ticket,
      id: review.id,
      item: index + 1,
      mode: review.mode,
      source,
      text,
      code: original,
    },
  };
}

/** 只取来源和步骤。复核时不重发编辑中的编码，保存时也不能把改码写回原建议。 */
export function reviewInput(q: CandidateQuery): WordInput {
  const { selection } = q;
  return q.mode === "local"
    ? { selection, mode: q.mode, pick: q.pick }
    : q.mode === "offline" || q.mode === "live"
      ? { selection, mode: q.mode, task: q.task }
      : { selection, mode: "sample" };
}

/** 一次点击只表达一项授权或审阅决定。 */
export type ReviewAction =
  | "store"
  | "read"
  | {
      /** 该项在原建议内从 1 起的位置。 */ item: number;
      /** 只影响本项的决定。 */ choice: Choice;
    };

/** 结果保存及阅读用独立修订，单项决定使用审阅修订。收到正确回执后再按权重查原批次。 */
export async function decideReview(
  token: string,
  status: Permissions,
  q: CandidateQuery,
  fields: Available[],
  review: Review,
  action: ReviewAction,
  current: (status: Permissions, grant: string) => boolean,
  signal: AbortSignal,
) {
  const stale = () => new Rejected("本批许可或审阅状态已变化，请重新核对。");
  if (!current(status, q.selection.read)) throw stale();
  const scope = { ...reviewInput(q), id: review.id };
  let checked = status;
  let revision = review.revision;
  let expected = "";
  if (typeof action === "string") {
    const cmd = { ...decision(status.head), ...scope };
    const path =
      action === "store" ? "/api/ime/save-result" : "/api/ime/read-result";
    const r = await receipt(await request(path, token, cmd, signal), cmd);
    checked = permissions(
      await request("/api/permissions", token, undefined, signal),
    );
    if (
      r.revoked ||
      r.current !== r.revision ||
      checked.head.revision !== r.revision ||
      checked.head.identity !== status.head.identity ||
      !current(checked, r.id)
    )
      throw stale();
    expected = r.id;
  } else {
    const cmd = {
      ...scope,
      revision,
      read: review.read,
      store: review.store,
      requestKey: requestKey(),
      ...action,
    };
    const r = await request("/api/ime/review", token, cmd, signal);
    revision++;
    if (
      !record(r) ||
      r.requestKey !== cmd.requestKey ||
      r.revision !== revision
    )
      return invalid();
  }
  if (!current(checked, q.selection.read) || signal.aborted) throw stale();
  const value = candidates(
    await request("/api/ime/candidates", token, q, signal),
    q,
    fields,
    checked,
  );
  if (
    !current(checked, q.selection.read) ||
    !value.saved ||
    value.id !== review.id ||
    signal.aborted
  )
    throw stale();
  if (typeof action === "string") {
    if (value[action] !== expected) throw stale();
  } else {
    const state = { hold: "held", reject: "rejected", resume: "pending" }[
      action.choice
    ];
    if (
      value.revision !== revision ||
      value.items[action.item - 1]?.state !== state ||
      value.read !== review.read ||
      value.store !== review.store
    )
      throw stale();
  }
  return value;
}
