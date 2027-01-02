/** 手动预览与普通发送共用接收、核对、签收和取消。这里只响应用户事件，不监听状态自动发送。 */
import { invalid, request, requestKey, Rejected } from "../api.ts";
import { decision, receipt, digest, type Head } from "../permissions.ts";
import { sameProfile, type Profile } from "../models/options.ts";
import {
  chatTask,
  conversation,
  verifyPreview,
  type chatDispatch,
} from "./records.ts";

/** 整段会话须按当前读权取得。 */
export type View = ReturnType<typeof conversation>;
/** 已签收的原轮次，不能用页面索引充当上文。 */
export type Turn = View["turns"][number];

/** 核对临时接收号及逐条原文。返回值只供同次发送或用户主动审阅。 */
export async function preview(
  token: string,
  signal: AbortSignal,
  v: View,
  basis: Head,
  question: string,
  selected: Turn[],
  step: "chat.ask" | "dictionary.intent",
  active: () => boolean,
  stream = false,
  tools?: {
    /** 仅在这一次请求中绑定本机目标，无指代时为空字符串。 */ subject: string;
  },
) {
  const session = v.session.id;
  const c = { ...decision(basis), session };
  const permit = await receipt(
    await request("/api/chat/input", token, c, signal),
    c,
  );
  if (
    !active() ||
    signal.aborted ||
    permit.revoked ||
    permit.revision !== permit.current
  )
    return invalid();
  const q = {
    session,
    step,
    ...(stream ? { stream: true } : {}),
    ...(tools ? { tools: true } : {}),
    ...(tools?.subject ? { subject: tools.subject } : {}),
    intake: permit.id,
    revision: v.revision,
    question,
    history: selected.map((t) => t.job),
  };
  const result = await request("/api/chat/preview", token, q, signal);
  const value = verifyPreview(
    result,
    { identity: basis.identity, revision: permit.current },
    question,
    selected,
    step,
    v.mode,
    stream,
    !!tools,
  );
  return { q, value };
}

type Prepared = Awaited<ReturnType<typeof preview>>;
type Dispatch = NonNullable<ReturnType<typeof chatDispatch>>;

/** 发送按钮只决定这个问题。已存在的失败或未决尝试需要另行处理，不能因连续聊天而重试。 */
export function directDispatch(
  value: Prepared["value"],
  profile: Profile,
  revision: number,
  keyVersion: string,
): Dispatch {
  const target = value.recipient;
  if (value.pending)
    throw new Rejected("上一笔发送尚待核对。本条未发送，请先查看原会话。");
  if (value.retry)
    throw new Rejected(
      "这条消息可能重复计费。请在「逐条预览」里核对上次结果。",
    );
  if (
    value.step !== "chat.ask" ||
    value.stream !== !profile.custom ||
    value.template !== "ask-v1" ||
    !("mode" in target) ||
    target.mode !== "live" ||
    target.override ||
    !keyVersion ||
    target.keyVersion !== keyVersion ||
    target.revision !== revision ||
    !sameProfile(target.profile, profile) ||
    value.ticket.expires * 1000 <= Date.now()
  ) {
    throw new Rejected(
      "模型、凭据或发送范围已变化。本条未发送，请核对后再试。",
    );
  }
  // 可见的本轮发送操作涵盖此次传输、平台计费和回答暂存，不创建可复用的批准。
  return { dispatch: true, charge: true, stage: true };
}

/** 词典工具只发本句。专用配置缺失或改变时不得退回其他账号。 */
export function toolDispatch(
  value: Prepared["value"],
  profile: Profile,
  revision: number,
  keyVersion: string,
  override: boolean,
): Dispatch {
  const target = value.recipient;
  if (value.retry || value.pending)
    throw new Rejected("这句话已有发送记录，请先核对原任务。");
  if (
    value.step !== "dictionary.intent" ||
    value.template !== "dictionary-tools-v2" ||
    value.stream ||
    value.messages.length !== 2 ||
    !("mode" in target) ||
    target.mode !== "live" ||
    target.override !== override ||
    !keyVersion ||
    target.keyVersion !== keyVersion ||
    target.revision !== revision ||
    profile.custom ||
    !sameProfile(target.profile, profile) ||
    value.ticket.expires * 1000 <= Date.now()
  )
    throw new Rejected("词典模型或许可已变化，本句未发送。");
  return { dispatch: true, charge: true, stage: true };
}

/** 只在第一条消息发送时创建并打开空会话。读回时若已发生其他决定，不能借其修订继续。 */
export async function startConversation(
  token: string,
  signal: AbortSignal,
  basis: Head,
) {
  const cmd = {
    ...decision(basis),
    mode: "live",
    open: true,
  };
  const id = await request("/api/chat/new", token, cmd, signal);
  if (!digest(id)) return invalid();
  const view = conversation(
    await request("/api/chat/turns", token, { session: id }, signal),
    id,
    "live",
  );
  if (
    view.revision !== 0 ||
    !view.session.store ||
    view.head.identity !== basis.identity ||
    view.head.revision !== basis.revision + 2
  )
    return invalid();
  return view;
}

/** 请求送出前把可查回的原任务号交给调用者。丢回执时按该号找原任务，不生成新命令。 */
export async function submitChat(
  token: string,
  signal: AbortSignal,
  prepared: Prepared,
  delivery: Dispatch,
  active: () => boolean,
  sending: (job: string) => void,
) {
  const { value, q } = prepared;
  const { scope, ticket, retry, recipient } = value;
  const command = {
    ...q,
    ...decision(value.head),
    scope,
    ticket,
    retry,
    ...delivery,
  };
  const bytes = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(
      "dictionary-offline-v1\0" +
        command.expectedIdentity +
        "\0" +
        command.requestKey,
    ),
  );
  const expected = Array.from(new Uint8Array(bytes), (n) =>
    n.toString(16).padStart(2, "0"),
  ).join("");
  if (signal.aborted || !active())
    throw new Rejected("页面或设置已变化。本条未发送。");
  sending(expected);
  return chatTask(
    await request("/api/chat/send", token, command, signal),
    recipient.profile.name,
    expected,
    !!recipient.profile.custom,
  );
}

/** 仅取消当前已签收轮次。传输接管后还须按原任务核对送达。 */
export async function cancelTurn(token: string, signal: AbortSignal, t: Turn) {
  const cmd = {
    job: t.job,
    expectedRevision: t.task.revision,
    requestKey: requestKey(),
    all: true,
  };
  return chatTask(
    await request("/api/chat/cancel", token, cmd, signal),
    t.task.model,
    t.job,
    !!t.task.custom,
  );
}
