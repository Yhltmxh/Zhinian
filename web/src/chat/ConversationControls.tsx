/** 连续对话只展示本次可读信息。切换会话和调整上文都不发出消息。 */
import { useEffect } from "react";
import type { Profile } from "../models/options.ts";
import { recentAnswers, type sessions } from "./records.ts";
import type { Turn } from "./send.ts";

/** 仅改变下一条问题的范围。选择零轮后仍可在页面中翻阅之前的对话。 */
export function ContextRange({
  rows,
  limit,
  select,
  profile,
}: {
  /** 当前会话完整轮次。 */ rows: Turn[];
  /** 仅适用于本条的最近轮数。 */ limit: number;
  /** 修改范围后收起。 */ select: (n: number) => void;
  /** 当前模型和单次输出上限。 */ profile: Profile;
}) {
  const chosen = recentAnswers(rows, limit);
  const count = recentAnswers(rows, 32).length;
  return (
    <section className="context-range" aria-label="本条消息的上文">
      {count > 0 && (
        <div className="row">
          <button aria-pressed={limit === 32} onClick={() => select(32)}>
            自动带上文
          </button>
          {count > 1 && (
            <label>
              最近{" "}
              <select
                value={Math.min(count, limit) || ""}
                onChange={(e) => select(Number(e.target.value))}
              >
                <option disabled value="">
                  选择
                </option>
                {Array.from({ length: count }, (_, i) => (
                  <option key={i} value={i + 1}>
                    {i + 1} 轮
                  </option>
                ))}
              </select>
            </label>
          )}
          <button aria-pressed={limit === 0} onClick={() => select(0)}>
            仅本条
          </button>
        </div>
      )}
      <p>
        发送到{" "}
        {profile.custom ? <bdi>{profile.provider}</bdi> : "DeepSeek 官方"} ·{" "}
        {profile.name}，单次输出上限 {profile.outputTokens} Token。
        {profile.custom && (
          <>
            <br />
            <bdi>{profile.endpoint}</bdi>
          </>
        )}
      </p>
      <p>
        {chosen.length
          ? "固定指令、以下完整问答和当前问题将一起发送。"
          : "只发固定指令和当前问题，不会清除会话历史。"}
      </p>
      <p>
        回答在本机暂存，核对通过后保存到本会话。保存、取消、校验失败或许可失效后清除暂存文本。
      </p>
      {chosen.map((t) => (
        <div key={t.job}>
          <p dir="auto">问　{t.question}</p>
          <p dir="auto">答　{t.answer}</p>
        </div>
      ))}
    </section>
  );
}

/** 窄窗和桌面共用同一会话列表。标题仅用作显示，选择按后台会话号。 */
export function History({
  list,
  id,
  pending,
  drawer,
  showDrawer,
  switchTo,
  advanced,
}: {
  /** 已按当前读权重查的会话。 */ list: ReturnType<typeof sessions> | null;
  /** 当前选择的会话号。 */ id: string;
  /** 等待本机签收时禁止换页。 */ pending: boolean;
  /** 窄窗展开时背景消息框不可交互。 */ drawer: boolean;
  /** 收起后恢复正文操作。 */ showDrawer: (open: boolean) => void;
  /** 保留草稿和范围后切换。 */ switchTo: (next: string) => void;
  /** 切到保留逐条决定的工作区。 */ advanced: () => void;
}) {
  useEffect(() => {
    if (!drawer) return;
    const narrow = window.matchMedia("(max-width: 760px)");
    function resize() {
      if (!narrow.matches) showDrawer(false);
    }
    function escape(e: KeyboardEvent) {
      if (e.key === "Escape") showDrawer(false);
    }
    resize();
    narrow.addEventListener("change", resize);
    document.addEventListener("keydown", escape);
    return () => {
      narrow.removeEventListener("change", resize);
      document.removeEventListener("keydown", escape);
    };
  }, [drawer, showDrawer]);
  function open(next: string) {
    showDrawer(false);
    switchTo(next);
  }
  return (
    <>
      <div className="daily-mobile">
        <button
          className="quiet"
          aria-expanded={drawer}
          onClick={() => showDrawer(!drawer)}
        >
          历史会话
        </button>
        <button className="quiet" disabled={pending} onClick={() => open("")}>
          ＋ 新对话
        </button>
      </div>
      {drawer && (
        <button
          className="daily-dismiss"
          tabIndex={-1}
          aria-label="收起历史会话"
          onClick={() => showDrawer(false)}
        />
      )}
      <aside className={"daily-history" + (drawer ? " is-open" : "")}>
        <button
          className="new-thread"
          disabled={pending}
          onClick={() => open("")}
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M12 4v16M4 12h16" />
          </svg>
          新对话
        </button>
        <h2>最近对话</h2>
        <nav aria-label="可读会话">
          {list?.sessions
            .filter((s) => s.read)
            .toSorted((a, b) => Date.parse(b.created) - Date.parse(a.created))
            .map((s) => {
              const title = s.title || new Date(s.created).toLocaleString();
              return (
                <button
                  key={s.id}
                  title={title}
                  aria-current={s.id === id ? "page" : undefined}
                  disabled={pending}
                  onClick={() => open(s.id)}
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M20 13a5 5 0 0 1-5 5H9l-5 3V8a5 5 0 0 1 5-5h6a5 5 0 0 1 5 5Z" />
                  </svg>
                  <span>{title}</span>
                </button>
              );
            })}
          {list && !list.sessions.some((s) => s.read) && (
            <small>发送后会保存在这里。</small>
          )}
        </nav>
        <button
          disabled={pending}
          title="手动选择上文、查改词典和核对待办"
          className="quiet chat-advanced"
          onClick={advanced}
        >
          逐条预览
        </button>
      </aside>
    </>
  );
}
