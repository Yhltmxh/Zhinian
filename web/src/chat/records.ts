/** 会话历史用轮次标识，完整正文由后台重读。临时进度独立核对，不能成为历史。 */
import { count, grantID, instant, invalid, nonempty, record } from "../api.ts";
import { digest, type Head } from "../permissions.ts";
import {
  recipient,
  protocolDispatch,
  serviceModel,
  type Choices,
} from "../models/options.ts";
import type { Mode } from "../models/credentials.ts";
import {
  progress,
  verifyUsage,
  checkOverall,
  totals,
  modelName,
} from "../models/jobs.ts";
import { sameHead } from "../ime/versions.ts";

function head(v: unknown) {
  if (!record(v) || !digest(v.identity) || !count(v.revision)) return invalid();
  return { identity: v.identity, revision: v.revision };
}
function session(v: unknown, titles = false) {
  if (
    !record(v) ||
    Object.keys(v).length !== ("title" in v ? 5 : 4) ||
    ("title" in v &&
      (!titles ||
        !v.read ||
        !nonempty(v.title) ||
        Array.from(v.title).length > 32)) ||
    !instant(v.created) ||
    !digest(v.id) ||
    (!grantID(v.store) && v.store !== "") ||
    (!grantID(v.read) && v.read !== "") ||
    (!v.store && !v.read) ||
    v.store === v.read
  )
    return invalid();
  return {
    id: v.id,
    created: v.created,
    read: v.read,
    store: v.store,
    title: nonempty(v.title) ? v.title : "",
  };
}

/** 仅连续对话申请首问标题，其余会话选择入口不接收任何问题内容。 */
export function sessions(v: unknown, titles = false) {
  if (
    !record(v) ||
    typeof v.simulation !== "boolean" ||
    !Array.isArray(v.sessions) ||
    (titles && v.mode !== "live") ||
    (v.simulation
      ? "mode" in v
      : v.mode !== "local" && v.mode !== "isolated" && v.mode !== "live")
  )
    return invalid();
  const list = v.sessions.map((s: unknown) => session(s, titles));
  if (new Set(list.map((s) => s.id)).size !== list.length) return invalid();
  return {
    head: head(v.head),
    simulation: v.simulation,
    sessions: list,
    mode: (v.mode ?? "") as Mode,
  };
}

const states = { ...progress, completed: "已回答" };
type State = Exclude<keyof typeof states, "waiting_review" | "unverified">;
function isState(state: unknown): state is State {
  return (
    typeof state === "string" &&
    Object.hasOwn(states, state) &&
    state !== "waiting_review" &&
    state !== "unverified"
  );
}

/** 签收和停止都按原轮次核对，不将等待中的请求当作回答。 */
export function chatTask(
  v: unknown,
  model: string,
  id?: string,
  custom?: boolean,
) {
  if (
    !record(v) ||
    Object.keys(v).length !== 7 + Number("custom" in v) ||
    ("custom" in v && v.custom !== true) ||
    (custom !== undefined && !!v.custom !== custom) ||
    !digest(v.id) ||
    (id !== undefined && v.id !== id) ||
    !count(v.revision) ||
    !v.revision ||
    !grantID(v.approval) ||
    !isState(v.state) ||
    !instant(v.created) ||
    v.model !== model ||
    typeof v.cancelled !== "boolean"
  )
    return invalid();
  const { state, revision, cancelled } = v;
  if (
    (state === "queued" && (revision !== 1 || cancelled)) ||
    (state === "cancelled" && (!cancelled || revision !== 2)) ||
    (state === "running" && revision !== (cancelled ? 3 : 2)) ||
    (state !== "queued" && state !== "running" && revision < 2) ||
    (state === "completed" && cancelled)
  )
    return invalid();
  return {
    id: v.id,
    revision,
    state,
    model,
    cancelled,
    created: v.created,
    approval: v.approval,
    label: states[state],
    ...(v.custom === true ? { custom: true } : {}),
  };
}

function matches(task: ReturnType<typeof chatTask>, state: string | undefined) {
  switch (task.state) {
    case "completed":
    case "restricted":
      return state === "received";
    case "paused":
    case "cancelled":
    case "queued":
      return state === undefined;
    case "not_sent":
      return state === undefined || state === "not_sent";
    case "running":
      return true;
    case "invalid":
    case "limited":
    case "rejected":
    case "unknown":
      return task.state === state;
  }
}

function hint(v: unknown, text: string, tools: boolean) {
  if (!record(v)) return invalid();
  if (tools) {
    if (
      Object.keys(v).length === 2 &&
      v.action === "message" &&
      nonempty(v.value)
    ) {
      return { action: v.action, value: v.value };
    }
    if (
      Object.keys(v).length !== 2 ||
      v.action !== "tool" ||
      (v.value !== "dictionary_query" && v.value !== "dictionary_update")
    )
      return invalid();
    return { action: v.action, value: v.value };
  }
  if (
    Object.keys(v).length === 1 &&
    (v.action === "clarify" || v.action === "summary")
  )
    return { action: v.action, value: "" };
  if (
    Object.keys(v).length !== 2 ||
    (v.action !== "find" && v.action !== "code") ||
    !nonempty(v.value) ||
    !text.includes(v.value)
  )
    return invalid();
  return { action: v.action, value: v.value };
}
function turn(v: unknown, completed: string[], mode: Mode) {
  if (
    !record(v) ||
    !digest(v.job) ||
    !nonempty(v.question) ||
    !Array.isArray(v.history) ||
    (v.step !== "chat.ask" && v.step !== "dictionary.intent") ||
    Object.keys(v).length !==
      ("answer" in v || "hint" in v ? 7 : 6) +
        Number("streaming" in v) +
        Number("tools" in v)
  )
    return invalid();
  const intent = v.step === "dictionary.intent";
  const tools = "tools" in v;
  if (tools && v.tools !== true) return invalid();
  const target = recipient(v.recipient, intent, mode);
  const task = chatTask(
    v.task,
    target.profile.name,
    v.job,
    !!target.profile.custom,
  );
  const answer = v.answer;
  const done = task.state === "completed";
  if (
    ("streaming" in v &&
      (v.streaming !== true ||
        mode !== "live" ||
        intent ||
        target.profile.custom ||
        task.state !== "running" ||
        task.cancelled)) ||
    (done && !intent ? !nonempty(answer) : answer !== undefined) ||
    (intent && v.history.length) ||
    "hint" in v !== (done && intent)
  )
    return invalid();
  if (tools && (!intent || mode !== "live" || target.profile.custom))
    return invalid();
  const proposal = intent && done ? hint(v.hint, v.question, tools) : null;
  let last = -1;
  const history = v.history.map((id: unknown) => {
    if (!digest(id)) return invalid();
    const index = completed.indexOf(id, last + 1);
    if (index < 0) return invalid();
    last = index;
    return id;
  });
  if (nonempty(answer)) completed.push(v.job);
  return {
    tools,
    hint: proposal,
    job: v.job,
    question: v.question,
    streaming: v.streaming === true,
    answer: nonempty(answer) ? answer : "",
    history,
    step: v.step,
    recipient: target,
    task,
  };
}

/** 只显示同一轮的片段或接替它的正式原文。复制与上文仍等整轮核对完成。 */
export function chatProgress(v: unknown, session: string, job: string) {
  if (
    !record(v) ||
    Object.keys(v).length !== 4 + Number("answer" in v) ||
    !digest(session) ||
    !digest(job) ||
    v.session !== session ||
    v.job !== job ||
    typeof v.active !== "boolean" ||
    typeof v.text !== "string" ||
    (!v.active && v.text !== "") ||
    ("answer" in v && (v.active || !nonempty(v.answer)))
  )
    return invalid();
  const text = nonempty(v.answer) ? v.answer : v.text;
  if (text.includes("\0") || new TextEncoder().encode(text).length > 64 * 1024)
    return invalid();
  return { job, active: v.active, text };
}

/** 已签收轮次、可见回答和本会话的用量必须一一对应。 */
export function conversation(v: unknown, id: string, mode: Mode = "") {
  if (
    !record(v) ||
    !count(v.revision) ||
    ("edits" in v && v.edits !== true) ||
    !Array.isArray(v.turns) ||
    v.revision !== v.turns.length
  )
    return invalid();
  const current = session(v.session);
  if (current.id !== id || !current.read) return invalid();
  const completed: string[] = [];
  const turns = v.turns.map((t: unknown) => turn(t, completed, mode));
  const usage = verifyUsage(
    v.usage,
    turns.map((t) => t.task),
    mode !== "live",
    false,
    matches,
    "chat",
    mode === "live",
  );
  return {
    session: current,
    edits: v.edits === true,
    mode,
    head: head(v.head),
    revision: v.revision,
    turns,
    usage,
  };
}

/** 在已核实的会话内取最近的完整普通问答，保持原顺序。零轮须显式返回空集。 */
export function recentAnswers(turns: ReturnType<typeof turn>[], limit: number) {
  if (!Number.isSafeInteger(limit) || limit < 0) return invalid();
  return limit === 0
    ? []
    : turns
        .filter(
          (t) =>
            t.step === "chat.ask" && t.task.state === "completed" && !!t.answer,
        )
        .slice(-Math.min(32, limit));
}

/** 将固定指令以外的每一条消息与当前选择逐字核对。更改后必须重新预览。 */
export function verifyPreview(
  v: unknown,
  expected: Head,
  text: string,
  selected: Pick<ReturnType<typeof turn>, "question" | "answer">[],
  step: "chat.ask" | "dictionary.intent" = "chat.ask",
  mode: Mode = "",
  stream = false,
  tools = false,
) {
  if (tools && (step !== "dictionary.intent" || mode !== "live" || stream))
    return invalid();
  const template = tools
    ? "dictionary-tools-v2"
    : step === "chat.ask"
      ? "ask-v1"
      : mode
        ? "intent-v3"
        : "intent-v1";
  if (
    !record(v) ||
    v.step !== step ||
    v.template !== template ||
    Object.keys(v).length !== ("retry" in v ? 9 : 8) + Number(stream) ||
    (stream
      ? v.stream !== true || mode !== "live" || step !== "chat.ask"
      : "stream" in v) ||
    (step === "dictionary.intent" && selected.length > 0) ||
    !sameHead(v.head, expected) ||
    !digest(v.scope) ||
    !record(v.ticket) ||
    Object.keys(v.ticket).length !== 2 ||
    !digest(v.ticket.seal) ||
    !count(v.ticket.expires) ||
    typeof v.pending !== "boolean" ||
    ("retry" in v && !digest(v.retry)) ||
    !Array.isArray(v.messages) ||
    v.messages.length !== selected.length * 2 + 2
  )
    return invalid();
  const now = Math.floor(Date.now() / 1000);
  if (v.ticket.expires <= now || v.ticket.expires > now + 900) return invalid();
  const expectedText = [
    ...selected.flatMap((t) => [t.question, t.answer]),
    text,
  ];
  const messages = v.messages.map((m: unknown, i: number) => {
    const role = i === 0 ? "system" : i % 2 ? "user" : "assistant";
    if (
      !record(m) ||
      Object.keys(m).length !== 2 ||
      m.role !== role ||
      !nonempty(m.content) ||
      (i > 0 && m.content !== expectedText[i - 1])
    )
      return invalid();
    return { role, content: m.content };
  });
  const target = recipient(v.recipient, step === "dictionary.intent", mode);
  if ((stream || tools) && target.profile.custom) return invalid();
  return {
    step,
    stream,
    template,
    head: expected,
    scope: v.scope,
    pending: v.pending,
    retry: digest(v.retry) ? v.retry : undefined,
    ticket: { seal: v.ticket.seal, expires: v.ticket.expires },
    messages,
    recipient: target,
  };
}

function activity(v: unknown) {
  if (
    !record(v) ||
    Object.keys(v).length !== 3 + Number("tools" in v) ||
    ("tools" in v &&
      (v.tools !== true ||
        !digest(v.session) ||
        v.step !== "dictionary.intent")) ||
    !record(v.task) ||
    !modelName(v.task.model) ||
    (!digest(v.session) && v.session !== "") ||
    (v.step !== "chat.ask" && v.step !== "dictionary.intent")
  )
    return invalid();
  return {
    task: chatTask(v.task, v.task.model),
    tools: v.tools === true,
    session: v.session,
    step: v.step,
  };
}

/** 任务页只收进度和数字，同一任务不得同时作为问答和词典理解。 */
export function chatJobs(v: unknown) {
  if (
    !record(v) ||
    Object.keys(v).length !==
      10 + Number("cleanupPending" in v) + Number("live" in v) ||
    ("live" in v && (v.live !== true || v.simulation !== false)) ||
    ("cleanupPending" in v && v.cleanupPending !== true) ||
    typeof v.gap !== "boolean" ||
    typeof v.simulation !== "boolean" ||
    !Array.isArray(v.jobs)
  )
    return invalid();
  const jobs = v.jobs.map(activity);
  if (new Set(jobs.map((j) => j.task.id)).size !== jobs.length)
    return invalid();
  const group = (raw: unknown, step: string) =>
    verifyUsage(
      raw,
      jobs.filter((j) => j.step === step).map((j) => j.task),
      v.simulation === true,
      v.gap === true,
      matches,
      "chat",
      v.live === true,
    );
  const questions = group(v.questions, "chat.ask"),
    intent = group(v.intent, "dictionary.intent");
  const words = totals(v.words);
  const attempts = [...questions.tasks, ...intent.tasks];
  if (new Set(attempts.map((t) => t.attempt)).size !== attempts.length)
    return invalid();
  const notes = checkOverall(v.words, v.wordModels, [words]);
  const summary = checkOverall(
    v.overall,
    v.models,
    [questions.all, intent.all, words],
    [...questions.models, ...intent.models, ...notes.models],
  );
  if (
    (((!v.simulation && !v.live) || v.gap) && summary.overall.count) ||
    summary.models.some((g) =>
      v.live ? !serviceModel(g.model, !!g.custom) : !!g.custom,
    ) ||
    (!v.gap && jobs.some((j) => j.task.state === "paused"))
  )
    return invalid();
  return {
    head: head(v.head),
    simulation: v.simulation,
    live: v.live === true,
    gap: v.gap,
    cleanupPending: v.cleanupPending === true,
    jobs,
    questions,
    intent,
    words,
    ...summary,
  };
}

/** 只能从当次核过的接收方生成派发决定。只预览实例不能靠传入勾选启用派发。 */
export function chatDispatch(
  plan: ReturnType<typeof verifyPreview>,
  choice?: Choices,
) {
  if (plan.pending || plan.ticket.expires * 1000 <= Date.now()) return null;
  if (!("mode" in plan.recipient)) return choice ? null : { dispatch: true };
  if (plan.retry && !choice?.retry) return null;
  return protocolDispatch(plan.recipient.mode, choice);
}
