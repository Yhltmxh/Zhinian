/** 用户每次决定只执行一项写入。收到许可后仍须独立确认整版，丢回执只读清单。 */
import {
  count,
  grantID,
  invalid,
  record,
  Rejected,
  request,
  requestKey,
} from "../api.ts";
import {
  decision,
  digest,
  expectedID,
  permissions,
  type Head,
} from "../permissions.ts";
import { ensureReadable, history, sameHead } from "../ime/versions.ts";
import { lookup, type useLookup } from "./Lookup.tsx";
import { editDetail, prepared, type Target } from "./work.ts";

type Detail = ReturnType<typeof editDetail>;
type Query = NonNullable<ReturnType<typeof useLookup>["query"]>;

/** 明确恢复或改变候选决定。仅重新核查原对象，不会复用原命令的批准来保存词表。 */
export async function reviewChoice(
  token: string,
  signal: AbortSignal,
  query: Query,
  review: string,
  choice: string,
) {
  const key = requestKey();
  const r = await request(
    "/api/chat/review",
    token,
    { session: query.session, review, choice, requestKey: key },
    signal,
  );
  if (
    !record(r) ||
    r.requestKey !== key ||
    !count(r.revision) ||
    !digest(r.ref) ||
    document.hidden ||
    signal.aborted
  )
    throw new Rejected("请重新查询候选状态，确认原决定是否生效。");
  const original = choice === "resume" ? query.repeat : null;
  return lookup(
    token,
    signal,
    query.session,
    query.head,
    original?.question ?? "它的出处",
    r.ref,
    original?.hint ?? "",
    original?.mode ?? "",
    () => !signal.aborted && !document.hidden,
  );
}

/** 只有用户要求核对整表时才占用原词表的限时预览。 */
export async function prepareWork(
  token: string,
  signal: AbortSignal,
  v: Detail,
  release: string,
) {
  if (!v.change || v.change.blocked) return invalid();
  const cmd = {
    ...decision(v.head),
    ...v.target,
    check: v.change.check,
    ...(release ? { release } : {}),
  };
  const raw = await request("/api/chat/prepare", token, cmd, signal);
  const offer = prepared(raw, v, await expectedID(cmd, "G"));
  if (
    offer.head.identity !== v.head.identity ||
    offer.head.revision !== v.head.revision + 1
  )
    return invalid();
  return offer;
}

/** 按本次核对提交原词表入口，不接受整表或浏览器给出的出处。 */
export async function saveWork(
  token: string,
  signal: AbortSignal,
  v: Detail,
  offer: ReturnType<typeof prepared>,
  keep: boolean,
) {
  if (
    !v.change ||
    v.change.keep !== keep ||
    v.change.blocked ||
    !sameHead(v.head, offer.head) ||
    v.change.check !== offer.check ||
    Date.parse(offer.expires) <= Date.now()
  )
    return invalid();
  const cmd = {
    ...decision(offer.head),
    grant: offer.grant,
    edit: v.target,
    check: offer.check,
    keep,
  };
  const saved = await request("/api/ime/save", token, cmd, signal);
  if (
    !record(saved) ||
    saved.version !== v.base + 1 ||
    !grantID(saved.grant) ||
    saved.grant !== (await expectedID(cmd, "G"))
  )
    return invalid();
  return {
    version: saved.version,
    head: { identity: offer.head.identity, revision: offer.head.revision + 1 },
  };
}

/** 保存回执不能代替新版读权。先核实该版仍为最新，用户另准读取后才查回刚提交的那一行。 */
export async function reopenSaved(
  token: string,
  signal: AbortSignal,
  target: Target,
  version: number,
  head: Head,
) {
  const access = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  if (!sameHead(access.head, head)) return invalid();
  const versions = history(
    await request("/api/ime/history", token, undefined, signal),
    access,
  );
  const latest = versions.versions[0];
  if (!latest || latest.version !== version || document.hidden)
    throw new Rejected("最新版本已变化，请到词表页核对历史。");
  const { checked } = await ensureReadable(
    token,
    access,
    latest,
    () => !document.hidden,
    signal,
  );
  return lookup(
    token,
    signal,
    target.session,
    checked.head,
    "现在呢？",
    "",
    "",
    "",
    () => !document.hidden && !signal.aborted,
    target.id,
  );
}
