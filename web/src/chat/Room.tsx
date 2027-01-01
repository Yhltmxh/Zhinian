/** 一次只处理一轮。预览只在可见且选择未变时有效，刷新历史不会重交命令。 */
import { useEffect, useRef, useState } from "react";
import { feedback, invalid, Rejected, request, requestKey } from "../api.ts";
import { decision, receipt, type Head } from "../permissions.ts";
import { currentKey, accessQuery } from "../models/credentials.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { useAction } from "../action.ts";
import { ReceiptIDs } from "../models/Usage.tsx";
import { refusalText, tokenCount } from "../models/jobs.ts";
import { RequestConsent } from "../models/RequestConsent.tsx";
import type { Choices } from "../models/options.ts";
import {
  chatTask,
  conversation,
  verifyPreview,
  chatDispatch,
} from "./records.ts";

import { lookup, useLookup } from "./Lookup.tsx";
import { Work, type Correction } from "./DictionaryWork.tsx";
import { localQuestion } from "./dictionary.ts";
type View = ReturnType<typeof conversation>;
type Turn = View["turns"][number];
type Preview = ReturnType<typeof verifyPreview>;
/** 同一会话内共享一次配对和许可快照。 */
interface Props {
  /** 本页配对。 */ token: string;
  /** 失配后停止等待。 */ expire: () => void;
  /** 只能展示当前许可下重读的内容。 */ view: View | null;
  /** 从已核实的清单确认本会话读权失效。 */ revoked: boolean;
  /** 占用中的导出预览不可自动换版。 */ publish:
    ((version: number) => void) | null;
  /** 导航提示。 */ mark: (value: boolean) => void;
  /** 侧栏用刚刚确认的接收修订发起下一次决定。 */ update: (
    revision: number,
  ) => void;
  /** 变更后只重读状态。 */ refresh: () => void;
}

function Message({ role, body }: { role: string; body: string }) {
  const [status, setStatus] = useState("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(body);
      setStatus("已复制");
    } catch {
      setStatus("请选中文字手动复制");
    }
  }
  return (
    <div className="chat-message">
      <div className="row">
        <strong>{role}</strong>
        <button type="button" className="quiet" onClick={() => void copy()}>
          复制{role}
        </button>
        <small role="status">{status}</small>
      </div>
      <p dir="auto">{body}</p>
    </div>
  );
}

function Review({ value: v }: { value: Preview }) {
  const p = v.recipient.profile;
  const mode = "mode" in v.recipient ? v.recipient.mode : "";
  return (
    <section className="chat-review" aria-label="本轮发送预览">
      <h3>
        本轮发送预览 · {v.step === "chat.ask" ? "普通问答" : "词典意图理解"}
      </h3>
      <p>
        {mode === "live" ? "DeepSeek 正式请求" : mode ? "离线验证" : "离线模拟"}
        ，使用
        {v.recipient.override ? "词典专用" : "全局"}设置第{" "}
        {v.recipient.revision} 版，模板 {v.template}。
        {mode === "live"
          ? "仅核对预览不会外发。"
          : "批准仅限本次，实际外发为零。"}
      </p>
      <p>
        {p.provider} · {p.account} · {p.name}
      </p>
      <small>
        {p.endpoint} · {p.protocol} · 上下文 {p.contextTokens}，输出上限{" "}
        {p.outputTokens} Token
      </small>
      {mode && (
        <p>
          {mode === "live"
            ? "批准后按上方官方端点发送。"
            : mode === "local"
              ? "当前实例仅预览，尚未连接服务。"
              : "实际接收方为本机 HTTPS 测试程序。"}
          非流式，关闭思考与工具。输出为
          {v.step === "chat.ask" ? "纯文本" : "单个 JSON 对象"}。
        </p>
      )}
      <ol>
        {v.messages.map((m, i) => (
          <li key={i}>
            <b>
              {m.role === "system"
                ? "固定指令"
                : m.role === "user"
                  ? "用户"
                  : "助手"}
            </b>
            <p dir="auto">{m.content}</p>
          </li>
        ))}
      </ol>
      {v.pending ? (
        <p role="alert">
          原请求的送达或保存状态仍待核对。请先查看任务，暂时不能重发。
        </p>
      ) : (
        v.retry && <p role="alert">同一内容曾尝试，重新批准将再发一次。</p>
      )}
    </section>
  );
}

async function preview(
  token: string,
  signal: AbortSignal,
  v: View,
  basis: Head,
  question: string,
  selected: Turn[],
  step: "chat.ask" | "dictionary.intent",
  active: () => boolean,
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
  );
  return { q, value };
}
type Checked = Awaited<ReturnType<typeof preview>> & {
  /** 只供当前页重新核对目标，不进入预览、命令、广播或持久存储。 */ attach:
    ((job: string) => void) | null;
};

function roundNumbers(turns: Turn[], history: string[]) {
  return history
    .map((id) => turns.findIndex((t) => t.job === id) + 1)
    .join("、");
}

// 发送按钮只描述已核对的预览，不从仍可编辑的勾选推断消息数。
function questionScope({ value, q }: Checked, turns: Turn[]) {
  if (value.step !== "chat.ask") return undefined;
  const context = q.history.length
    ? "含第 " + roundNumbers(turns, q.history) + " 轮完整问答"
    : "不含上文";
  return `共 ${value.messages.length} 条消息，${context}。`;
}

function working(t: Turn) {
  return t.task.state === "queued" || t.task.state === "running";
}

// null 只表示曾有选择被清空。既不保留旧轮次，也不把主动取消选择当成失效。
function clearHistorySelection(ids: string[] | null) {
  return ids?.length ? null : ids;
}

/** 暂时隐藏页面时可保留问题文字。切换会话或卸载后丢弃整份草稿。 */
export function Room({
  token,
  expire,
  view,
  mark,
  refresh,
  update,
  revoked,
  publish,
}: Props) {
  const action = useAction(expire);
  const keys = useVisibleQuery(token, expire, accessQuery, !!view?.mode);
  const local = useLookup(token, expire, view?.session.id ?? "", view?.head);
  const [route, routeTo] = useState<"auto" | "local" | "ask" | "edit">("auto");
  const [question, input] = useState("");
  const [history, choose] = useState<string[] | null>([]);
  const ids = history ?? [];
  const [correcting, setCorrecting] = useState<Correction | null>(null);
  useEffect(() => {
    if (revoked) {
      setCorrecting(null);
      input("");
      choose([]);
    }
  }, [revoked]);
  useEffect(() => {
    mark(!!question || !!correcting);
  }, [question, correcting, mark]);
  const [purpose, mode] = useState<"chat.ask" | "dictionary.intent">(
    "chat.ask",
  );
  const intent = purpose === "dictionary.intent";
  const checking =
    !intent &&
    (route === "edit" ||
      route === "local" ||
      (route === "auto" && localQuestion(question)));
  function change(next: typeof purpose, here = false) {
    routeTo(here ? "local" : "ask");
    invalidate();
    mode(next);
    choose(clearHistorySelection);
    note("");
  }
  const [checked, set] = useState<Checked | null>(null);
  const [notice, note] = useState("");
  const basis = useRef<Head | null>(null);
  const version = useRef(0);
  const [lost, track] = useState("");
  useEffect(() => {
    if (!lost || !view?.turns.some((t) => t.job === lost)) return;
    track("");
    input("");
    choose([]);
    routeTo("auto");
    mode("chat.ask");
    note("已查回本轮签收，未再次发送。");
  }, [view, lost, mark]);
  function invalidate() {
    version.current++;
    set(null);
  }
  function reset() {
    invalidate();
    input("");
    choose([]);
    routeTo("auto");
    mode("chat.ask");
  }
  useEffect(() => {
    const bus =
      typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel("zhinian-models");
    function forget() {
      version.current++;
      set(null);
    }
    bus?.addEventListener("message", forget);
    document.addEventListener("visibilitychange", forget);
    return () => {
      bus?.close();
      document.removeEventListener("visibilitychange", forget);
    };
  }, []);
  useEffect(() => {
    if (!checked) return;
    const id = window.setTimeout(
      () => {
        set(null);
        note("预览已过期，请重新核对。");
      },
      checked.value.ticket.expires * 1000 - Date.now(),
    );
    return () => window.clearTimeout(id);
  }, [checked]);
  const read = view?.session.read;
  useEffect(() => {
    // 凭据失联时撤下预览和批准。无法核实会话读权时还要清空上文选择。
    if (!read || keys.error) {
      version.current++;
      set(null);
      if (!read) choose(clearHistorySelection);
    }
  }, [read, keys.error]);
  if (!view) return <p role="status">请核对会话读取许可，等待后台确认。</p>;
  const v = view;
  const selected = v.turns.filter((t) => ids.includes(t.job) && !!t.answer);
  const live =
    checked &&
    (!v.mode ||
      (keys.data?.mode === v.mode &&
        "keyVersion" in checked.value.recipient &&
        checked.value.recipient.keyVersion ===
          currentKey(
            keys.data,
            checked.value.recipient.override,
            checked.value.recipient.revision,
          ))) &&
    checked.q.revision === v.revision &&
    checked.value.head.identity === v.head.identity &&
    checked.value.head.revision >= v.head.revision &&
    checked.q.history.length === selected.length &&
    checked.q.history.every((id, i) => id === selected[i]?.job)
      ? checked
      : null;
  const busy = v.turns.some(working);
  function reject(err: unknown) {
    invalidate();
    note(feedback(err));
    refresh();
  }
  function query(hint = "", withFocus = true) {
    invalidate();
    const original = version.current;
    const h = basis.current;
    const start =
      h && h.identity === v.head.identity && h.revision > v.head.revision
        ? h
        : v.head;
    const current = () => original === version.current && !document.hidden;
    const focus = withFocus
      ? hint
        ? local.forHint(hint, v.session.read)
        : local.focus
      : "";
    const after = local.query?.after;
    if (!hint && local.needsFocus(question)) {
      note("请先选定对象，再核对本句。");
      return;
    }
    const receive = local.begin();
    note("");
    action.submit(
      (signal) =>
        lookup(
          token,
          signal,
          v.session.id,
          start,
          question,
          focus,
          hint,
          route === "local",
          current,
          after,
        ),
      (result) => {
        if (!current() || !receive(result)) return;
        if (!hint && result.status !== "clarify") reset();
        mode("chat.ask");
        routeTo("auto");
        choose(clearHistorySelection);
      },
      reject,
    );
  }
  function review() {
    const capture =
      intent && (v.mode === "isolated" || v.mode === "live")
        ? local.capture(v.session.read)
        : null;
    const original = version.current;
    const h = basis.current;
    const start =
      h && h.identity === v.head.identity && h.revision > v.head.revision
        ? h
        : v.head;
    note("");
    action.submit(
      (signal) =>
        preview(
          token,
          signal,
          v,
          start,
          question,
          selected,
          purpose,
          () => version.current === original && !document.hidden,
        ),
      (result) => {
        basis.current = result.value.head;
        update(result.value.head.revision);
        if (original === version.current && !document.hidden)
          set({
            ...result,
            attach: capture?.(result.value.ticket.expires) ?? null,
          });
      },
      reject,
    );
  }
  function send({ value, q, attach }: Checked, choice?: Choices) {
    const delivery = chatDispatch(value, choice);
    if (!delivery || document.hidden || busy || action.pending) return;
    const { scope, ticket, retry, recipient } = value;
    const command = {
      ...q,
      ...decision(value.head),
      scope,
      ticket,
      retry,
      ...delivery,
    };
    invalidate();
    note("");
    let expected = "";
    action.submit(
      async (signal) => {
        const bytes = await crypto.subtle.digest(
          "SHA-256",
          new TextEncoder().encode(
            "dictionary-offline-v1\0" +
              command.expectedIdentity +
              "\0" +
              command.requestKey,
          ),
        );
        expected = Array.from(new Uint8Array(bytes), (n) =>
          n.toString(16).padStart(2, "0"),
        ).join("");
        if (signal.aborted || document.hidden) return invalid();
        attach?.(expected);
        return chatTask(
          await request("/api/chat/send", token, command, signal),
          recipient.profile.name,
          expected,
        );
      },
      () => {
        reset();
        note("已签收，请在本会话核对进度。");
        refresh();
      },
      (err) => {
        if (err instanceof Rejected) return reject(err);
        // 回执不明时先重读。不能把一次点击变为新的发送或自动重放。
        track(expected);
        note("未取得签收回执，请核对本会话已有轮次。未自动重发。");
        refresh();
      },
    );
  }
  function stop(t: Turn) {
    const cmd = {
      job: t.job,
      expectedRevision: t.task.revision,
      requestKey: requestKey(),
      all: true,
    };
    action.submit(
      async (signal) =>
        chatTask(
          await request("/api/chat/cancel", token, cmd, signal),
          t.task.model,
          t.job,
        ),
      () => {
        note("已请求停止。已接管的请求仍将核对送达与用量。");
        refresh();
      },
      reject,
    );
  }
  return (
    <>
      <section className="panel chat-history" aria-label="当前会话">
        <div className="row spread">
          <h2>会话 {v.session.id.slice(0, 8)}</h2>
          <small>
            {v.revision} 轮 ·{" "}
            {v.turns.some((t) => t.task.state === "paused")
              ? "缺少原尝试，用量合计暂不可用"
              : tokenCount(v.usage.all.total)}
          </small>
        </div>
        {!v.turns.length && (
          <p>
            从第一问开始。你可以输入「本次活动 A 是步行，B
            是骑车。请只回复收到」。
          </p>
        )}
        {v.turns.map((t, i) => {
          const attempt = v.usage.tasks.find((u) => u.job === t.job);
          const usage = attempt?.totals;
          return (
            <article key={t.job}>
              <div className="row spread">
                <h3>第 {i + 1} 轮</h3>
                <span className="tag">{t.task.label}</span>
              </div>
              <Message
                role={t.step === "chat.ask" ? "问题" : "意图理解原句"}
                body={t.question}
              />
              {t.hint && (
                <div className="chat-message">
                  <strong>
                    {v.mode === "live"
                      ? "DeepSeek 理解建议"
                      : v.mode === "isolated"
                        ? "本机接收的建议"
                        : "模拟建议"}{" "}
                    · 尚未执行
                  </strong>
                  <p>
                    {t.hint.action === "clarify"
                      ? "还需要说明操作和对象。"
                      : t.hint.action === "code"
                        ? "理解为把短码改成 " + t.hint.value
                        : t.hint.action === "find"
                          ? "理解为查找 " + t.hint.value
                          : "理解为查看词典概况"}
                  </p>
                  <small>
                    仅供核对。对象和版本仍须在本机确认。
                    {t.hint.action === "code" &&
                      "切换会话、换版或权限变化后，请先重新查词。"}
                  </small>
                  {(t.hint.action === "code" ||
                    t.hint.action === "find" ||
                    t.hint.action === "summary") && (
                    <button
                      disabled={action.pending || !v.session.store}
                      onClick={() => query(t.job, t.hint?.action === "code")}
                    >
                      确认理解并在本机核对
                    </button>
                  )}
                </div>
              )}
              {attempt?.reason && (
                <p>{refusalText(attempt.reason, v.mode === "live")}</p>
              )}
              {t.answer && (
                <Message
                  role={
                    v.mode === "live"
                      ? "DeepSeek 回答"
                      : v.mode === "isolated"
                        ? "本机接收的回答"
                        : "模拟回答"
                  }
                  body={t.answer}
                />
              )}
              <small>
                {t.task.model} · {new Date(t.task.created).toLocaleString()} ·{" "}
                {usage ? tokenCount(usage.total) : "尚无用量记录"}
              </small>
              <details>
                <summary>本轮范围与用量</summary>
                {attempt && <p>尝试 {attempt.attempt}</p>}
                {attempt && <ReceiptIDs entry={attempt} />}
                {attempt?.requestNumber && (
                  <p>本机请求号 {attempt.requestNumber}</p>
                )}
                <p>
                  {t.recipient.profile.provider} · {t.recipient.profile.account}{" "}
                  · {t.recipient.profile.endpoint}
                </p>
                <p>
                  上文
                  {t.history.length
                    ? "包含第 " + roundNumbers(v.turns, t.history) + " 轮"
                    : "未选择"}
                  ，本轮{t.step === "chat.ask" ? "仅问答" : "仅理解本句"}
                  。任务号 {t.job}
                </p>
                <small>
                  {v.mode === "live" ? "外发" : "离线派发"}许可 #
                  {t.task.approval.slice(-8)}
                </small>
                {usage && (
                  <p>
                    输入 {tokenCount(usage.input)} · 输出{" "}
                    {tokenCount(usage.output)} · 送达不明 {usage.uncertain} 次
                  </p>
                )}
              </details>
              {t.answer && !intent && !checking && (
                <label>
                  <input
                    type="checkbox"
                    checked={ids.includes(t.job)}
                    disabled={action.pending || busy}
                    onChange={(e) => {
                      invalidate();
                      choose(
                        e.target.checked
                          ? [...ids, t.job]
                          : ids.filter((id) => id !== t.job),
                      );
                    }}
                  />{" "}
                  选第 {i + 1} 轮作上文
                </label>
              )}
              {working(t) && (
                <button
                  disabled={t.task.cancelled || action.pending}
                  onClick={() => stop(t)}
                >
                  {t.task.cancelled ? "正在停止" : "停止"}
                </button>
              )}
            </article>
          );
        })}
      </section>
      <Work
        token={token}
        expire={expire}
        session={v.session.id}
        writable={!!v.session.store}
        local={local}
        {...(publish ? { publish } : {})}
        correction={correcting}
        edit={setCorrecting}
        advance={(h) => {
          if (
            basis.current &&
            basis.current.identity === h.identity &&
            basis.current.revision >= h.revision
          )
            return;
          if (checked && h.revision > checked.value.head.revision) invalidate();
          basis.current = h;
          update(h.revision);
        }}
      />
      {notice && <p role="status">{notice}</p>}
      {!v.session.store ? (
        <p>本机会话保存许可已撤销，不能再追加。</p>
      ) : (
        <section className="panel chat-compose">
          <div className="row spread">
            <div className="row">
              <button
                aria-pressed={!intent && !checking}
                disabled={action.pending}
                onClick={() => change("chat.ask")}
              >
                普通问答
              </button>
              <button
                aria-pressed={checking && route !== "edit"}
                disabled={action.pending}
                onClick={() => change("chat.ask", true)}
              >
                查词典
              </button>
              <button
                aria-pressed={route === "edit" && !intent}
                disabled={action.pending}
                onClick={() => {
                  change("chat.ask");
                  routeTo("edit");
                }}
              >
                改词典
              </button>
              <button
                aria-pressed={intent}
                disabled={action.pending}
                onClick={() => change("dictionary.intent")}
              >
                请模型理解本句
              </button>
            </div>
            <small>
              {checking
                ? "只在本机核对"
                : selected.length
                  ? "带上 " + selected.length + " 轮完整问答"
                  : "只发本轮"}
            </small>
          </div>
          {history === null && !intent && !checking && (
            <p role="alert">
              上文选择已清空。要引用之前的问答，请重新勾选相应轮次。
            </p>
          )}
          {intent && (
            <p>
              只理解这一句话，逐字核对新值。不会附带上文、词典、查询结果或笔记，也不会执行修改。
            </p>
          )}
          <label>
            本轮输入
            <textarea
              aria-label="本轮输入"
              rows={4}
              value={question}
              disabled={action.pending}
              onChange={(e) => {
                invalidate();
                note("");
                track("");
                input(e.target.value);
              }}
              placeholder="输入问题，换行不会发送"
            />
          </label>
          <small>
            {checking
              ? "只允许本机临时接收。不会进入问答上文或调用模型。可试「查看词典」「查找 知年」「新增个人词 知年，拼音 zhi nian」「排除 知年」。"
              : v.mode === "live"
                ? "预览仅在本机核对。签收后会保存输入并向 DeepSeek 发送本次批准的内容。"
                : v.mode
                  ? "预览只将本轮输入临时交给本机。请先配置模型和合成凭据。"
                  : "预览只将本轮输入临时交给本机。签收时保存，后台会继续处理。请先在设置中填入离线示例。"}
          </small>
          {keys.error && <p role="alert">{keys.error}</p>}
          {live && (
            <>
              <small>临时接收许可 #{live.q.intake.slice(-8)}</small>
              <Review value={live.value} />
              {(v.mode === "isolated" || v.mode === "live") &&
                !live.value.pending && (
                  <RequestConsent
                    key={live.value.ticket.seal}
                    live={v.mode === "live"}
                    purpose={purpose}
                    scope={questionScope(live, v.turns)}
                    expires={live.value.ticket.expires}
                    retry={!!live.value.retry}
                    disabled={action.pending || busy}
                    submit={(choice) => send(live, choice)}
                  />
                )}
            </>
          )}
          <div className="row">
            {checking ? (
              <button
                className="primary"
                disabled={action.pending || !question.trim()}
                onClick={() => query()}
              >
                允许接收并在本机核对
              </button>
            ) : live ? (
              <>
                {!v.mode && (
                  <button
                    className="primary"
                    disabled={action.pending || busy || live.value.pending}
                    onClick={() => send(live)}
                  >
                    模拟发送
                  </button>
                )}
                <button disabled={action.pending} onClick={invalidate}>
                  返回编辑
                </button>
              </>
            ) : (
              <button
                className="primary"
                disabled={
                  action.pending || busy || !!keys.error || !question.trim()
                }
                onClick={review}
              >
                允许接收并预览
              </button>
            )}
            {action.pending && (
              <button
                onClick={() => {
                  action.stopWaiting();
                  invalidate();
                  note("已停止页面等待。请核对是否已签收。");
                  refresh();
                }}
              >
                停止等待
              </button>
            )}
          </div>
        </section>
      )}
    </>
  );
}
