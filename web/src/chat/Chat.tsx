/** 对话的保存、读取和本轮发送分别决定。页面只按会话编号定位，绝不从最近一条猜测。 */
import { useCallback, useMemo, useRef, useState } from "react";
import { request, invalid, feedback, record } from "../api.ts";
import { decision, digest, receipt } from "../permissions.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { useAction } from "../action.ts";
import { sessions, conversation } from "./records.ts";
import { ChatExport } from "./ChatExport.tsx";
import { Room } from "./Room.tsx";
import { Daily, type Detour } from "./Daily.tsx";

/** 切页只处理本页未提交的输入，已签收轮次留给后台。 */
interface Props extends Detour {
  /** 仅控制默认入口，正式发送前须另核对模式。 */ live: boolean;
  /** 当次配对。 */ token: string;
  /** 会话结束后清空页面。 */ expire: () => void;
  /** 仅上报是否有草稿。 */ onDirty: (dirty: boolean) => void;
}
const list = {
  path: "/api/chat/sessions",
  parse: sessions,
  channel: "zhinian-permissions",
  interval: 4000,
  timeout: "核对会话超时，请刷新。",
};

// 仅在连续对话中读取首问短句，不能把问题随通用会话列表带到词表页。
const titledList = {
  ...list,
  path: "/api/chat/history",
  parse: (value: unknown) => sessions(value, true),
  recoverAfter: 600,
};

function title(s: { id: string; created: string }) {
  return (
    new Date(s.created).toLocaleString("zh-CN", { hour12: false }) +
    " · " +
    s.id.slice(0, 8)
  );
}

/** 仅展示对应模式的会话。无读权会话始终与可打开的历史分列。 */
export function Chat({ token, expire, onDirty, live, pause, resume }: Props) {
  const [id, select] = useState(() => {
    if (resume) return resume.id;
    const origin: unknown = history.state;
    return record(origin) && digest(origin.chat) ? origin.chat : "";
  });
  const [exporting, publish] = useState(0);
  // 从词表待办按原编号接手时直达操作页。普通会话保持同一组件，切窗重查期间不丢草稿。
  const [manual, setManual] = useState(() => {
    if (resume) return false;
    const origin: unknown = history.state;
    return !!id && !(record(origin) && origin.conversation === true);
  });
  const action = useAction(expire);
  const [message, warn] = useState("");
  const recent = useRef(0);
  function update(next: number) {
    recent.current = Math.max(recent.current, next);
  }
  function failed(err: unknown) {
    warn(feedback(err) + " 请核对最新会话列表。");
    refresh();
  }
  const { data, error, refresh, poll, notify } = useVisibleQuery(
    token,
    expire,
    live && !manual ? titledList : list,
  );
  const dirty = useRef(false);
  const mark = useCallback(
    (value: boolean) => {
      dirty.current = value;
      onDirty(value);
    },
    [onDirty],
  );
  const rows = (data?.sessions ?? []).toSorted(
    (a, b) => Date.parse(b.created) - Date.parse(a.created),
  );
  const active = rows.find((s) => s.id === id);
  const source = useMemo(
    () => ({
      path: "/api/chat/turns",
      lookup: { session: id },
      parse: (v: unknown) => conversation(v, id, data?.mode),
      // 列表订阅改权通知。列表失效会同时撤下详情、停掉本轮查询。
      channel: null,
      recoverAfter: 600,
      interval: (v: ReturnType<typeof conversation> | null) =>
        v?.turns.some(
          (t) => t.task.state === "queued" || t.task.state === "running",
        )
          ? 600
          : 3000,
      timeout: "核对本轮进度超时，请刷新。",
    }),
    [id, data?.mode],
  );
  const result = useVisibleQuery(token, expire, source, !!active?.read);
  const view =
    result.data?.session.read === active?.read &&
    result.data?.session.store === active?.store
      ? result.data
      : null;
  function changed() {
    refresh();
    notify();
  }
  function accepted() {
    // 追问签收不改变会话读权。先查本轮，避免等待标题列表并重新排版整段历史。
    if (!id) return changed();
    result.poll();
    poll();
    notify();
  }
  function choose(next: string) {
    if (live && !manual)
      history.replaceState({ chat: next, conversation: true }, "", "#chat");
    mark(false);
    publish(0);
    select(next);
  }
  function discard() {
    return (
      !dirty.current ||
      window.confirm("切换将丢弃本页未提交的草稿，仍要继续吗？")
    );
  }
  function create() {
    if (!data || !discard()) return;
    warn("");
    const c = decision({
      ...data.head,
      revision: Math.max(recent.current, data.head.revision),
    });
    action.submit(
      async (signal) => {
        const key = await request(
          "/api/chat/new",
          token,
          { ...c, mode: data.mode || undefined },
          signal,
        );
        return digest(key) ? key : invalid();
      },
      (key) => {
        choose(key);
        changed();
      },
      failed,
    );
  }
  function open(key: string) {
    if (!data || !discard()) return;
    warn("");
    const c = {
      ...decision({
        ...data.head,
        revision: Math.max(recent.current, data.head.revision),
      }),
      session: key,
    };
    action.submit(
      async (signal) => {
        const r = await receipt(
          await request("/api/chat/read", token, c, signal),
          c,
        );
        if (r.revoked) return invalid();
      },
      () => {
        choose(key);
        changed();
      },
      failed,
    );
  }
  if (live && !manual)
    return (
      <Daily
        pause={pause}
        resume={resume}
        token={token}
        expire={expire}
        mark={mark}
        id={id}
        list={data?.mode === "live" ? data : null}
        view={view?.mode === "live" ? view : null}
        error={error || result.error}
        refresh={changed}
        readAnswer={result.poll}
        accepted={accepted}
        choose={choose}
        advanced={() => {
          if (discard()) {
            mark(false);
            setManual(true);
          }
        }}
      />
    );
  return (
    <section className="chat-page">
      <div className="section-title">
        <h1>对话</h1>
        {live && (
          // 旧会话命令仍在等待时不能让迟到的选择覆盖连续对话中的草稿。
          <button
            disabled={action.pending}
            onClick={() => {
              if (discard()) {
                mark(false);
                publish(0);
                setManual(false);
              }
            }}
          >
            返回连续对话
          </button>
        )}
        <button className="quiet" onClick={refresh}>
          刷新会话
        </button>
      </div>
      {error && <p role="alert">{error}</p>}
      <div className="chat-layout">
        <aside className="panel chat-sessions">
          <h2>本机会话</h2>
          {data && (
            <p>
              {data.mode === "live"
                ? "签收后在本机保存问题、所选轮次和回答。外发给所选服务商与平台计费须逐次确认。"
                : data?.mode === "local"
                  ? "在本机保存会话和词典修改。当前实例只预览模型请求。"
                  : "提交后在本机保存问题、所选轮次和离线回答。"}{" "}
              {data?.mode === "live"
                ? "请只选已获准的材料。"
                : "仅用合成材料，"}
              可在设置中撤销许可。
            </p>
          )}
          <button
            className="primary"
            disabled={!data || action.pending}
            onClick={create}
          >
            新建并允许本机保存
          </button>
          {message && <p role="alert">{message}</p>}
          {action.pending && (
            <button
              onClick={() => {
                action.stopWaiting();
                warn("已停止等待，请核对最新许可和会话。");
                refresh();
              }}
            >
              停止等待
            </button>
          )}
          <h3>可读会话</h3>
          {rows
            .filter((s) => s.read)
            .map((s) => (
              <div key={s.id}>
                <button
                  disabled={action.pending}
                  aria-current={s.id === id ? "true" : undefined}
                  onClick={() => {
                    if (s.id !== id && discard()) choose(s.id);
                  }}
                >
                  打开会话 {title(s)}
                </button>
                <small>
                  阅读许可 #{s.read.slice(-8)}{" "}
                  {s.store ? "· 保存许可 #" + s.store.slice(-8) : "· 已停存"}
                </small>
              </div>
            ))}
          {!rows.some((s) => s.read) && <small>还没有可读的会话。</small>}
          {rows.some((s) => !s.read) && (
            <>
              <h3>待读取许可</h3>
              <p>授权后可以查看这段会话的历史和后续轮次。</p>
              {rows
                .filter((s) => !s.read)
                .map((s) => (
                  <div key={s.id}>
                    <small>
                      {title(s)} · 保存许可 #{s.store.slice(-8)}
                    </small>
                    <button
                      disabled={action.pending}
                      onClick={() => open(s.id)}
                    >
                      允许读取并打开
                    </button>
                  </div>
                ))}
            </>
          )}
        </aside>
        <div className="chat-main">
          <div className="row spread">
            <span className="tag">
              {!data
                ? "会话模式待核对"
                : data.mode === "live"
                  ? "模型服务 · 逐次批准外发"
                  : data?.mode === "isolated"
                    ? "离线验证 · 本机 HTTPS 接收端"
                    : data?.mode === "local"
                      ? "离线验证 · 本机查改和预览"
                      : "离线模拟 · 不连接外部服务"}
            </span>
            <a href="#settings">模型与许可设置</a>
          </div>
          {result.error && <p role="alert">{result.error}</p>}
          {id ? (
            <fieldset className="chat-field" disabled={action.pending}>
              <Room
                key={id}
                publish={exporting ? null : publish}
                update={update}
                token={token}
                expire={expire}
                view={view}
                revoked={!!data && !active?.read}
                mark={mark}
                refresh={changed}
              />
              {exporting > 0 && (
                <ChatExport
                  token={token}
                  expire={expire}
                  version={exporting}
                  close={() => publish(0)}
                />
              )}
            </fieldset>
          ) : (
            data && (
              <section className="panel chat-start">
                {data?.mode === "local" ? (
                  <>
                    <h2>先从本机查词开始</h2>
                    <p>
                      新建会话并允许读取，输入「查看词典」。查词和修改不需要模型，保存新版前还要核对差异。
                    </p>
                    <p>
                      配置模型服务和合成凭据后，可核对待发问题和选中的上文。当前实例不会发送。
                    </p>
                  </>
                ) : (
                  <>
                    <h2>试试连续追问</h2>
                    <p>
                      新建会话并允许本机读取即可查改词典。
                      {data?.mode === "live"
                        ? "问答和理解本句需先在设置中选择服务商。只会发送逐次批准的内容，平台可能计费。"
                        : data?.mode === "isolated"
                          ? "体验问答时，先在设置中保存 DeepSeek 选项并生成合成凭据。"
                          : "体验模拟问答时，请先在设置中填入并保存离线示例。"}
                    </p>
                    <p>本次活动 A 是步行，B 是骑车。请只回复收到</p>
                    <p>收到回答后，勾选这轮问答，再问「刚才的 B 是什么？」</p>
                  </>
                )}
              </section>
            )
          )}
        </div>
      </div>
    </section>
  );
}
