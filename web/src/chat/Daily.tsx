/** 正式模式的单页对话。只在用户发送时准备这一条，切窗与轮询只重查，不会重试。 */
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react";
import { feedback, record, Rejected } from "../api.ts";
import { useAction } from "../action.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { accessQuery, currentKey } from "../models/credentials.ts";
import {
  deepSeek,
  isService,
  serviceHost,
  modelQuery,
} from "../models/options.ts";
import { chatProgress, recentAnswers, type sessions } from "./records.ts";
import {
  cancelTurn,
  directDispatch,
  preview,
  startConversation,
  submitChat,
  toolDispatch,
  type Turn,
  type View,
} from "./send.ts";
import { useMaintenance } from "./Maintenance.tsx";
import { Transcript } from "./Transcript.tsx";
import { History, ContextRange } from "./ConversationControls.tsx";

/** 问答与词典操作按同一会话号、原轮次和当前读权重查。 */
interface Props extends Detour {
  /** 当前工作台配对。 */ token: string;
  /** 过期时立即卸载工作台。 */ expire: () => void;
  /** 当前选择，新对话为空。 */ id: string;
  /** 已核对的本机正式会话和策略修订。 */ list: ReturnType<
    typeof sessions
  > | null;
  /** 仅在会话读写状态与列表相符时展示。 */ view: View | null;
  /** 无法重查时给出处理入口。 */ error: string;
  /** 变更后重读会话并通知同源页面。 */ refresh: () => void;
  /** 流结束后立即查回这次签收的正式结果。 */ readAnswer: () => void;
  /** 签收成功后立即查询进度，保留同一会话已核实的上文。 */ accepted: () => void;
  /** 只选择已有会话或空白输入，不写入授权。 */ choose: (id: string) => void;
  /** 导航前保护尚未提交的草稿。 */ mark: (dirty: boolean) => void;
  /** 转到原逐条预览和手动操作。 */ advanced: () => void;
}

/** 签收回执只对原会话和这一个任务生效。 */
interface Receipt {
  /** 在请求前计算的原任务编号。 */ job: string;
  /** 网络断开时先保留原句，只读查回。 */ lost: boolean;
}

/** 未提交的原句及其范围只在当前配对的页面内保留。 */
interface Draft {
  /** 从未提交的原文或待查回的原句。 */ text: string;
  /** 本句允许的最大历史轮数。 */ limit: number;
  /** 未取得本机状态前不得再次发送。 */ waiting: Receipt | null;
}

/** 只在同次配对内往返设置时保留，返回后重新读取上文、模型与权限。 */
export interface ChatReturn {
  /** 当前打开的会话，空串表示新话题。 */ id: string;
  /** 只含未提交的输入、用户选的轮数和待查回编号。 */ current: Draft;
  /** 其他会话仍各用自己的草稿。 */ others: Map<string, Draft>;
  /** 只有从缺配置的快捷入口进入，保存成功才直接回到对话。 */ setup: boolean;
}

/** 由工作台在离开对话去设置时取一次快照。设置页不能读取内容。 */
export interface Detour {
  /** 刚从设置返回的草稿，不写入导航记录。 */ resume: ChatReturn | null;
  /** 有命令处于签收过程中时不提供可恢复的副本。 */ pause: RefObject<
    (() => ChatReturn) | null
  >;
}

/** 同一输入框按本句展示接收方和工具范围。只在用户发送时签收，结果或指代不进入问答历史。 */
export function Daily({
  token,
  expire,
  id,
  list,
  view,
  error,
  refresh,
  readAnswer,
  accepted,
  choose,
  mark,
  advanced,
  resume,
  pause,
}: Props) {
  const models = useVisibleQuery(token, expire, modelQuery);
  const credentials = useVisibleQuery(token, expire, accessQuery);
  const settings = models.data;
  const access = credentials.data;
  const keys =
    access?.mode === "live" && access.keys?.revision === settings?.revision
      ? access.keys
      : null;
  const account = settings?.profiles?.global;
  const profile = account && isService(account) ? account : null;
  const version =
    keys && profile ? currentKey(access, false, keys.revision) : "";
  const action = useAction(expire);
  const [notice, note] = useState("");
  const [drawer, showDrawer] = useState(false);
  const [range, showRange] = useState(false);
  const [limit, select] = useState(resume?.current.limit ?? 32);
  const [draft, type] = useState(() => {
    if (resume) return resume.current.text;
    const origin: unknown = history.state;
    return !id && record(origin) && origin.fromWordList === true
      ? "我的词典现在怎么样？"
      : "";
  });
  const [sending, stage] = useState("");
  const [waiting, wait] = useState<Receipt | null>(
    resume?.current.waiting ?? null,
  );
  const editor = useRef<HTMLTextAreaElement>(null);
  const drafts = useRef(resume?.others ?? new Map<string, Draft>());
  const setup = useRef(false);
  const composing = useRef(false);
  const generation = useRef(0);
  const active = list?.sessions.find((s) => s.id === id);
  const book = useMaintenance({
    token,
    expire,
    id,
    current: view,
    basis: list?.head,
    choose,
    draft,
    type,
    action,
    notify: accepted,
    note,
    focus,
  });
  const temporary = book.temporary;
  const override = !!settings?.profiles?.dictionary;
  const dictionary = settings?.profiles?.dictionary ?? profile;
  const toolKey =
    keys && dictionary && !dictionary.custom && isService(dictionary)
      ? currentKey(access, override, keys.revision)
      : "";
  // 配置缺失或专用服务不支持时，只提供本机操作。不能悄悄改用其他账号发送。
  const tools = book.scope === "tools" && !!toolKey;
  const local =
    book.scope === "local" ||
    (book.scope === "tools" && !toolKey) ||
    (book.help && !version);
  const destination = tools ? dictionary : profile;
  const turns = view?.turns ?? [];
  const busy = turns.find(
    (t) => t.task.state === "queued" || t.task.state === "running",
  );
  // 仅订阅正在阅读的这一轮。会话失效或切走时，查询钩子撤下旧文字并丢弃迟到响应。
  const job = busy?.streaming ? busy.job : "";
  const source = useMemo(
    () => ({
      path: "/api/chat/progress",
      lookup: { session: id, job },
      parse: (data: unknown) => chatProgress(data, id, job),
      channel: null,
      interval: (v: ReturnType<typeof chatProgress> | null) =>
        v?.active ? (v.text ? 100 : 200) : 600,
      timeout: "暂时无法读取回答进度。",
    }),
    [id, job],
  );
  const partial = useVisibleQuery(token, expire, source, !!job).data;
  // 末段文字不代表回答已保存。结束后立即读回任务，普通进度查询也能独立恢复。
  const ended = partial?.active === false;
  useEffect(() => {
    if (ended) readAnswer();
  }, [ended, readAnswer]);
  const visible = turns.some((t) => t.job === waiting?.job);
  // 只在读回同号任务后释放未决输入。未到达后台的请求也不由页面猜测或重放。
  useEffect(() => {
    if (!visible || !waiting) return;
    stage("");
    if (waiting.lost) {
      type("");
      select(32);
      note("已查回本轮签收，未再次发送。");
    }
    wait(null);
  }, [waiting, visible]);
  const selected = tools || local ? [] : recentAnswers(turns, limit);
  // 同一会话可以换平台，用户要在发送前看到哪些上文会随本轮交给新的接收方。
  const differentService =
    profile &&
    selected.some(
      ({ recipient: { profile: old } }) =>
        old.endpoint !== profile.endpoint ||
        old.provider !== profile.provider ||
        old.account !== profile.account ||
        old.custom !== profile.custom,
    );
  const available = turns.filter(
    (t) => t.step === "chat.ask" && !!t.answer,
  ).length;
  const ready = !!list && (!id || !!view?.session.store);
  const pending = action.pending;
  useLayoutEffect(() => {
    if (resume) editor.current?.focus({ preventScroll: true });
  }, [resume]);
  useLayoutEffect(() => {
    if (pending || temporary) return;
    pause.current = () => ({
      id,
      current: { text: draft, limit, waiting },
      others: new Map(drafts.current),
      setup: setup.current,
    });
    return () => {
      pause.current = null;
    };
  }, [pause, id, draft, limit, waiting, pending, temporary]);
  const blocked =
    drawer ||
    pending ||
    !!busy ||
    !!waiting ||
    book.pending ||
    !ready ||
    (!keys && !local);
  const hint = error || models.error || credentials.error;
  const context =
    !view && id
      ? active?.read || !list
        ? "核对上文中…"
        : "上文不可用"
      : selected.length
        ? (selected.length < available ? "仅带最近 " : "带上文 ") +
          selected.length +
          " 轮"
        : available
          ? "仅本条"
          : "不含上文";
  useEffect(() => {
    const bus =
      typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel(modelQuery.channel);
    // 即使切出后很快恢复，旧的未交接发送也必须停下。已签收的工作留在后台。
    function invalidate() {
      generation.current++;
    }
    document.addEventListener("visibilitychange", invalidate);
    bus?.addEventListener("message", invalidate);
    return () => {
      document.removeEventListener("visibilitychange", invalidate);
      bus?.close();
    };
  }, []);
  useEffect(() => {
    mark(
      temporary ||
        !!draft ||
        [...drafts.current.values()].some((d) => !!d.text),
    );
  }, [draft, mark, id, temporary]);
  function focus() {
    requestAnimationFrame(() => editor.current?.focus({ preventScroll: true }));
  }
  function switchTo(next: string) {
    if (pending) return;
    if (
      next !== id &&
      temporary &&
      !window.confirm("当前修改尚未保留。可以先点「稍后继续」。仍要切换吗？")
    )
      return;
    // 回到同一草稿不得悄悄扩大范围，尤其是已明确选择的「仅本条」。
    if (next !== id) {
      stage("");
      if (draft || limit !== 32 || waiting)
        drafts.current.set(id, { text: draft, limit, waiting });
      else drafts.current.delete(id);
      const restored = drafts.current.get(next);
      type(restored?.text ?? "");
      select(restored?.limit ?? 32);
      wait(restored?.waiting ?? null);
      drafts.current.delete(next);
      book.reset();
      choose(next);
      generation.current++;
      note("");
    }
    showRange(false);
    focus();
  }
  function send(onlyLocal = false) {
    if (
      document.hidden ||
      composing.current ||
      blocked ||
      !list ||
      !draft.trim()
    )
      return;
    showRange(false);
    if (local || (tools && onlyLocal)) {
      book.sendLocal();
      return;
    }
    if (!keys || !destination || !(tools ? toolKey : version)) return;
    const subject = tools ? book.focused : undefined;
    const epoch = generation.current;
    const unchanged = () => epoch === generation.current && !document.hidden;
    const question = draft;
    let session = id;
    let expected = "";
    stage(question);
    note("");
    action.submit(
      async (signal) => {
        const timeout = AbortSignal.any([signal, AbortSignal.timeout(30000)]);
        // 空白会话只在首问创建。现有会话读权失效时禁止改建或补授。
        const here = id
          ? view
          : await startConversation(token, timeout, list.head);
        if (!here || !here.session.store || here.mode !== "live")
          throw new Rejected("无法核实会话，请刷新。");
        session = here.session.id;
        if (!unchanged()) throw new Rejected("已切换窗口。本条未发送。");
        const checked = await preview(
          token,
          timeout,
          here,
          here.head,
          question,
          selected,
          tools ? "dictionary.intent" : "chat.ask",
          unchanged,
          !tools && !destination.custom,
          subject !== undefined ? { subject } : undefined,
        );
        const decision = tools
          ? toolDispatch(
              checked.value,
              destination,
              keys.revision,
              toolKey,
              override,
            )
          : directDispatch(checked.value, destination, keys.revision, version);
        return submitChat(
          token,
          timeout,
          checked,
          decision,
          unchanged,
          (job) => {
            expected = job;
          },
        );
      },
      (task) => {
        type("");
        select(32);
        book.submitted(task.id, subject);
        wait({ job: task.id, lost: false });
        choose(session);
        accepted();
        focus();
      },
      (reason) => {
        stage("");
        if (session && session !== id) choose(session);
        if (expected && !(reason instanceof Rejected)) {
          // 只查询原号。未取得回执也不能把本次点击变成第二次发送。
          book.submitted(expected, subject);
          wait({ job: expected, lost: true });
        } else {
          note(feedback(reason));
        }
        refresh();
        models.refresh();
        credentials.refresh();
      },
    );
  }
  function stop(turn: Turn) {
    action.submit(
      (signal) => cancelTurn(token, signal, turn),
      () => {
        note("已请求停止。已发出的消息无法保证撤回。");
        refresh();
      },
      (err) => {
        note(feedback(err));
        refresh();
      },
    );
  }
  return (
    <section className="daily" aria-label="连续对话">
      <History
        list={list}
        id={id}
        pending={pending}
        drawer={drawer}
        showDrawer={showDrawer}
        switchTo={switchTo}
        advanced={advanced}
      />
      <div className="daily-main" inert={drawer}>
        <div className="daily-top">
          <strong>
            {local
              ? "本机词典"
              : (destination?.name ??
                (!settings
                  ? "正在核对模型…"
                  : settings.revision === 0
                    ? deepSeek.name
                    : "请核对模型设置"))}
          </strong>
          {!local && !tools && profile?.custom && (
            <small>
              <bdi>{profile.provider}</bdi> · <bdi>{serviceHost(profile)}</bdi>
            </small>
          )}
        </div>
        <Transcript
          book={book}
          id={id}
          view={view}
          partial={partial}
          pending={waiting && (!view || visible) ? "" : sending}
          accepted={!!waiting}
          advanced={advanced}
        />
        <div className="chat-column daily-bottom">
          {id && !view && !error && (!list || active?.read) && (
            <p role="status">
              {waiting && !waiting.lost
                ? "已签收，正在读取本轮进度…"
                : "正在自动重查对话…"}
            </p>
          )}
          {hint && (
            <p role="alert">
              {hint}{" "}
              <button
                className="quiet"
                onClick={() => {
                  refresh();
                  models.refresh();
                  credentials.refresh();
                }}
              >
                刷新
              </button>
            </p>
          )}
          {notice && <p role="status">{notice}</p>}
          {keys && !version && !busy && !tools && !local && (
            <p role="status">
              查改词典无需配置。日常问答请先设置模型，回来可继续编辑。
            </p>
          )}
          {waiting?.lost && (
            <p role="status">
              未收到签收回执。正在核对原任务，不会自动重发。原句可复制，离开前请先保留。
              <a href="#tasks">查看任务</a>
            </p>
          )}
          {id && list && !active?.read && (
            <p role="alert">
              当前会话不可读。可以新建对话或从逐条预览核对权限。
            </p>
          )}
          {active?.read && !active.store && (
            <p role="alert">本机会话已停止保存，无法追加消息。</p>
          )}
          {range && !tools && !local && ready && keys && profile && (
            <ContextRange
              rows={turns}
              limit={limit}
              profile={profile}
              select={(n) => {
                select(n);
                showRange(false);
                focus();
              }}
            />
          )}
          <div className="daily-compose">
            <textarea
              ref={editor}
              rows={2}
              aria-label="消息"
              dir="auto"
              autoComplete="off"
              spellCheck={false}
              readOnly={
                (!!sending && !waiting) ||
                !!waiting?.lost ||
                (pending && !busy) ||
                (!!id && !view && !busy)
              }
              placeholder={busy ? "等待回答时可以先写下一条…" : "给知年发消息…"}
              value={sending && !waiting ? "" : draft}
              onChange={(e) => {
                type(e.target.value);
                note("");
              }}
              onCompositionStart={() => {
                composing.current = true;
              }}
              onCompositionEnd={() => {
                composing.current = false;
              }}
              onKeyDown={(e) => {
                if (
                  e.key !== "Enter" ||
                  e.shiftKey ||
                  e.altKey ||
                  e.ctrlKey ||
                  e.metaKey ||
                  e.nativeEvent.isComposing ||
                  e.nativeEvent.keyCode === 229 ||
                  composing.current
                )
                  return;
                e.preventDefault();
                if (!e.repeat) send();
              }}
            />
            <div className="daily-tools">
              {local ? (
                <small className="dictionary-scope">仅在本机处理</small>
              ) : tools ? (
                <button
                  type="button"
                  className="quiet scope-button"
                  onClick={() => send(true)}
                  disabled={blocked}
                >
                  只在本机处理
                </button>
              ) : (
                <button
                  className="quiet scope-button"
                  disabled={pending || !!waiting || !ready || !keys || !profile}
                  aria-expanded={range}
                  onClick={() => showRange(!range)}
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <path d="m2 7 10-5 10 5-10 5zM2 12l10 5 10-5M2 17l10 5 10-5" />
                  </svg>
                  <span>{context}</span>
                  {profile && (
                    <svg viewBox="0 0 24 24" aria-hidden="true">
                      <path d="m6 9 6 6 6-6" />
                    </svg>
                  )}
                </button>
              )}
              {busy ? (
                <button
                  disabled={pending || busy.task.cancelled}
                  onClick={() => stop(busy)}
                >
                  停止
                </button>
              ) : !version && keys && !local && !tools ? (
                <button
                  className="primary"
                  disabled={pending}
                  onClick={() => {
                    setup.current = true;
                    window.location.hash = "settings";
                  }}
                >
                  前往设置
                </button>
              ) : (
                <button
                  className="primary send-question"
                  disabled={
                    blocked || (!version && !tools && !local) || !draft.trim()
                  }
                  onClick={() => send()}
                >
                  发送
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M12 20V4M5 11l7-7 7 7" />
                  </svg>
                </button>
              )}
            </div>
          </div>
          <small className="chat-disclosure">
            {differentService && (
              <>
                <strong>
                  上文包含其他接收方的问答，将一并发送。可选「仅本条」。
                </strong>
                <br />
              </>
            )}
            {local ? (
              "本次不调用模型，修改需确认后保存"
            ) : tools && dictionary ? (
              <>
                词典工具 · 仅发送本句和工具说明至 DeepSeek{" "}
                <bdi>{dictionary.name}</bdi>（<bdi>{dictionary.account}</bdi>
                ），可能计费。回复在本机暂存核对。
              </>
            ) : profile?.custom ? (
              "问答保存在本机，发送至上方服务商可能计费"
            ) : profile || settings?.revision === 0 ? (
              "问答保存在本机，发送至 DeepSeek 可能计费"
            ) : (
              "问答保存在本机，发送至所选服务商可能计费"
            )}
          </small>
        </div>
      </div>
    </section>
  );
}
