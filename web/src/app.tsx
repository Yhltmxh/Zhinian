/** 工作台外壳管理短会话和页面焦点。刷新后必须重新配对。 */
import { StrictMode, useCallback, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { pair, ticket } from "./api.ts";
import { useAction } from "./action.ts";
import type { SaveCommand } from "./sources/selection.ts";
import { LocalDecisions } from "./LocalDecisions.tsx";
import { Sources } from "./sources/Sources.tsx";
import { Archive } from "./archive/Archive.tsx";
import type { BackupCommand } from "./tasks/backups.ts";
import { Tasks } from "./tasks/Tasks.tsx";
import { Messages } from "./messages/Messages.tsx";
import { useMessages } from "./messages/useMessages.ts";
import { reminderBadge } from "./messages/references.ts";
import { useReminders } from "./settings/useReminders.ts";
import { Chat } from "./chat/Chat.tsx";
import type { ChatReturn } from "./chat/Daily.tsx";
import { Workbench } from "./ime/Workbench.tsx";
import { Settings } from "./settings/Settings.tsx";
import { useStop } from "./settings/Stop.tsx";

function Brand() {
  return (
    <div className="brand">
      <svg width="32" height="32" viewBox="0 0 32 32" aria-hidden="true">
        <rect width="32" height="32" rx="9" fill="currentColor" />
        <path
          d="M7 9c4 0 7 1.6 9 4v12c-2-2.4-5-4-9-4zM25 9c-4 0-7 1.6-9 4v12c2-2.4 5-4 9-4z"
          fill="none"
          stroke="white"
          strokeWidth="1.7"
          strokeLinejoin="round"
        />
        <path d="M16 10c.1-3.3 2-5 5.5-5-.2 2.9-2 4.6-5.5 5" fill="#e6c87f" />
      </svg>
      <span>知年</span>
    </div>
  );
}

/** 交换短码成功后交给外壳，不将凭据传给导航或保存到浏览器。 */
interface PairProps {
  /** 会话失效后说明重新配对的原因。 */
  reason: string;
  /** 仅在后台返回有效会话后切换到工作台。 */
  onPair: (session: Awaited<ReturnType<typeof pair>>) => void;
}

function Pair({ reason, onPair }: PairProps) {
  const [code, setCode] = useState("");
  const [hint, setHint] = useState(reason);
  const field = useRef<HTMLInputElement>(null);
  const action = useAction();
  useEffect(() => {
    field.current?.focus();
  }, [action.error, hint]);
  return (
    <main className="welcome">
      <section className="pairing" aria-labelledby="pair-title">
        <Brand />
        <h1 id="pair-title">连接本机工作台</h1>
        <p>在知年启动窗口查看 8 位配对码。配对码仅可使用一次，2 分钟内有效。</p>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            setHint("");
            action.submit((signal) => pair(code, signal), onPair);
          }}
        >
          <label htmlFor="pair-code">配对码</label>
          <input
            id="pair-code"
            ref={field}
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            maxLength={8}
            required
            placeholder="8 位字母或数字"
            value={code}
            onChange={(event) =>
              setCode(event.target.value.trim().toUpperCase())
            }
          />
          {action.error ? (
            <p role="alert">{action.error}</p>
          ) : (
            hint && <p role="status">{hint}</p>
          )}
          <button
            className="primary"
            disabled={code.length !== 8 || action.pending}
          >
            {action.pending ? "正在连接…" : "进入工作台"}
          </button>
          <button
            type="button"
            className="quiet"
            disabled={action.pending}
            onClick={() => {
              setCode("");
              action.submit(ticket, () => {
                setHint("新配对码已显示在启动窗口。");
                field.current?.focus();
              });
            }}
          >
            获取新配对码
          </button>
        </form>
      </section>
      <p className="footnote">仅限本机访问 · 刷新后重新配对</p>
    </main>
  );
}

const pages = [
  ["sources", "数据源"],
  ["archive", "归档"],
  ["chat", "对话"],
  ["ime", "词表"],
  ["tasks", "任务"],
  ["messages", "消息中心"],
  ["settings", "设置"],
] as const;

function currentPage(live: boolean) {
  return (
    pages.find(([id]) => window.location.hash === "#" + id)?.[0] ??
    (live ? "chat" : "sources")
  );
}

function App() {
  const [session, setSession] = useState<Awaited<
    ReturnType<typeof pair>
  > | null>(null);
  const [reason, setReason] = useState("");
  const expire = useCallback(() => {
    setReason("本次配对已过期，请获取新配对码。");
    setSession(null);
  }, []);
  const { stop, notice } = useStop(session?.token ?? "", expire);
  // 从浏览器返回缓存还原时也不能展示曾经配对的内容。
  useEffect(() => {
    const clear = () => {
      setSession(null);
      setReason("请重新配对后查看。");
    };
    window.addEventListener("pagehide", clear);
    return () => window.removeEventListener("pagehide", clear);
  }, []);
  if (notice)
    return (
      <main className="welcome">
        <section className="pairing" role="status">
          <Brand />
          <h1>{notice[0]}</h1>
          <p>{notice[1]}</p>
        </section>
      </main>
    );
  if (!session) return <Pair reason={reason} onPair={setSession} />;
  return <Workspace {...session} expire={expire} stop={stop} />;
}

/** 只有当前配对有效时才挂载工作台。退出时一起销毁在途查询、签收选择和提醒。 */
interface WorkspaceProps {
  /** 配对时选择的首页。发送时另核实模式、设置和许可。 */ live: boolean;
  /** 配对取得的本机会话，不进入导航记录。 */
  token: string;
  /** 收到过期响应时卸载整个工作台。 */
  expire: () => void;
  /** 外壳在停服等待期间也能接收最终回执。 */
  stop: () => void;
}

function Workspace({ token, expire, stop, live }: WorkspaceProps) {
  const [page, setPage] = useState(() => currentPage(live));
  const imeDirty = useRef(false);
  const chatDirty = useRef(false);
  const pause = useRef<(() => ChatReturn) | null>(null);
  const [resume, keep] = useState<ChatReturn | null>(null);
  const markChat = useCallback((dirty: boolean) => {
    chatDirty.current = dirty;
  }, []);
  const markDirty = useCallback((dirty: boolean) => {
    imeDirty.current = dirty;
  }, []);
  useEffect(() => {
    // 对话去设置时依然可能有未发送的内容，刷新和关闭仍须提醒。
    function closing(e: BeforeUnloadEvent) {
      if (chatDirty.current) {
        e.preventDefault();
        e.returnValue = true;
      }
    }
    window.addEventListener("beforeunload", closing);
    return () => window.removeEventListener("beforeunload", closing);
  }, []);
  useEffect(() => {
    // 对话只在重新挂载时接收草稿，不能让以后离开其他模块时再恢复旧副本。
    if (page === "chat") keep(null);
    const show = () => {
      const next = currentPage(live);
      if (page === next) return;
      const saved = next === "settings" ? pause.current?.() : null;
      if (!saved && next !== "chat" && chatDirty.current) {
        if (
          !window.confirm(
            "还有未提交的对话内容。离开将丢失本页草稿，仍要离开吗？",
          )
        ) {
          history.replaceState(null, "", "#" + page);
          return;
        }
        chatDirty.current = false;
      }
      if (next !== "ime" && imeDirty.current) {
        // 站内导航不会触发 beforeunload，返回或前进也得在卸载草稿前询问。
        if (
          !window.confirm(
            "词表有未保存的内容。离开将丢失本页改动，仍要离开吗？",
          )
        ) {
          history.replaceState(null, "", "#ime");
          return;
        }
        imeDirty.current = false;
      }
      if (next !== "chat") keep(saved ?? null);
      setPage(next);
    };
    window.addEventListener("hashchange", show);
    return () => window.removeEventListener("hashchange", show);
  }, [live, page]);
  // 本次配对内保留待核对的签收决定。切页丢弃临时标题和原文，不自动重放。
  const [backup, setBackup] = useState<BackupCommand | null>(null);
  const [saving, setSaving] = useState<SaveCommand | null>(null);
  const reminders = useReminders(token, expire);
  const enabled = reminders.data?.enabled === true;
  const inbox = useMessages(
    token,
    expire,
    page === "messages" ? "center" : enabled ? "badge" : "off",
  );
  const badge = enabled ? reminderBadge(inbox.data) : null;
  // 只把不透明的任务号放入当前导航记录。刷新或返回均须等配对后再读。
  function openTask(id: string) {
    history.pushState({ task: id }, "", "#tasks");
    setPage("tasks");
  }
  return (
    <>
      <header className="topbar">
        <div>
          <Brand />
          <nav aria-label="工作台">
            {pages.map(([id, label]) => (
              <a
                key={id}
                href={"#" + id}
                aria-current={page === id ? "page" : undefined}
                aria-label={id === "messages" ? label : undefined}
                aria-describedby={
                  id === "messages" && badge ? "todo-count" : undefined
                }
              >
                {label}
                {id === "messages" && badge && (
                  <span
                    className="todo-count"
                    id="todo-count"
                    role="status"
                    title={badge.label}
                    aria-label={badge.label}
                  >
                    {badge.text}
                  </span>
                )}
              </a>
            ))}
          </nav>
          <span className="online">仅限本机</span>
        </div>
      </header>
      <LocalDecisions>
        <main className="workspace">
          {page === "chat" ? (
            <Chat
              token={token}
              live={live}
              expire={expire}
              onDirty={markChat}
              pause={pause}
              resume={resume}
            />
          ) : page === "ime" ? (
            <Workbench
              live={live}
              token={token}
              expire={expire}
              onDirty={markDirty}
            />
          ) : page === "settings" ? (
            <Settings
              token={token}
              expire={expire}
              stop={stop}
              reminders={reminders}
              returnToChat={!!resume?.setup}
            />
          ) : page === "messages" ? (
            <Messages
              inbox={inbox}
              open={(item) => {
                if (item.kind !== "ime" && item.kind !== "backup")
                  return openTask(item.id);
                history.pushState({ [item.kind]: item.id }, "", "#tasks");
                setPage("tasks");
              }}
            />
          ) : page === "tasks" ? (
            <Tasks
              token={token}
              expire={expire}
              backup={backup}
              setBackup={setBackup}
            />
          ) : page === "archive" ? (
            <Archive token={token} expire={expire} openTask={openTask} />
          ) : (
            <Sources
              saving={saving}
              setSaving={setSaving}
              token={token}
              expire={expire}
              openTask={openTask}
            />
          )}
        </main>
      </LocalDecisions>
    </>
  );
}

const root = document.getElementById("root");
if (root)
  createRoot(root).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
