/** 任务页只展示进度和用量。打开原会话后才能读取问题及回答。 */
import { useAction } from "../action.ts";
import { request, requestKey } from "../api.ts";
import { refusalText } from "../models/jobs.ts";
import { Usage, ReceiptIDs } from "../models/Usage.tsx";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { chatJobs, chatTask } from "./records.ts";

type Panel = ReturnType<typeof chatJobs>;
type Task = Panel["jobs"][number]["task"];
const active = (task: Task) =>
  task.state === "running" || task.state === "queued";
const source = {
  path: "/api/chat/jobs",
  parse: chatJobs,
  channel: "zhinian-permissions",
  interval: (p: Panel | null) =>
    p?.jobs.some((j) => active(j.task))
      ? 800
      : p?.simulation === false && !p.live
        ? 60000
        : 5000,
  timeout: "核对问答和用量超时。",
};

/** 按启动模式分别显示进度与三种用途合计。单一任务仅在自己的一组中列明细。 */
export function ChatTasks({
  token,
  expire,
}: {
  /** 当次配对。 */ token: string;
  /** 配对结束后隐藏进度。 */ expire: () => void;
}) {
  const { data, error, refresh } = useVisibleQuery(token, expire, source);
  const action = useAction(expire);
  const warning = data?.cleanupPending ? (
    <p role="alert">
      本机暂存清理或正式结果仍需核对，后台会重查。请检查存储状态，保留现场。
    </p>
  ) : null;
  if (!data?.simulation && !data?.live)
    return error ? <p role="alert">{error}</p> : warning;
  function stop(t: Task) {
    const c = {
      job: t.id,
      requestKey: requestKey(),
      expectedRevision: t.revision,
      all: true,
    };
    action.submit(
      async (signal) =>
        chatTask(
          await request("/api/chat/cancel", token, c, signal),
          t.model,
          t.id,
          !!t.custom,
        ),
      refresh,
    );
  }
  function open(session: string, conversation: boolean) {
    history.pushState({ chat: session, conversation }, "", "#chat");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  }
  const title = data.live ? "模型调用与对话任务" : "离线调用与对话任务";
  const purposes = [
    ["普通问答", data.questions.all],
    ["词典意图理解", data.intent.all],
    ["笔记词条建议", data.words],
  ] as const;
  return (
    <section className="panel chat-progress" aria-label={title}>
      <div className="row spread">
        <h2>{title}</h2>
        <button className="quiet" onClick={refresh}>
          {data.live ? "核对本机回执" : "核对模拟用量"}
        </button>
      </div>
      {warning}
      {data.gap ? (
        <p role="alert">任务缺少原尝试记录。仅列进度，用量合计暂不可用。</p>
      ) : (
        <>
          <p>
            {data.live ? "正式请求 · 按本机回执统计" : "仅模拟"} · 三种用途共{" "}
            {data.overall.count} 次。未接管的任务不计数。
          </p>
          <Usage value={data.overall} />
          <div className="chat-totals">
            {purposes.map(([label, v]) => (
              <div key={label}>
                <h3>
                  {label} · {v.count} 次
                </h3>
                <Usage value={v} />
              </div>
            ))}
          </div>
          {data.models.length > 0 && (
            <details>
              <summary>按模型查看同一批用量</summary>
              {data.models.map((m) => (
                <p key={m.model}>
                  {m.model} · {m.totals.count} 次 <Usage value={m.totals} />
                </p>
              ))}
            </details>
          )}
        </>
      )}
      {action.error && <p role="alert">{action.error}</p>}
      {data.jobs.map((j) => {
        const t = j.task;
        const group = j.step === "chat.ask" ? data.questions : data.intent;
        const u = group.tasks.find((row) => row.job === t.id);
        return (
          <div key={t.id} className="chat-activity">
            <div>
              <strong>
                {j.tools
                  ? "词典工具"
                  : j.step === "chat.ask"
                    ? "普通问答"
                    : "词典意图理解"}{" "}
                · {t.label}
              </strong>
              <p>
                {t.model} · {new Date(t.created).toLocaleString()} · 许可 #
                {t.approval.slice(-8)}
              </p>
              {u && <Usage value={u.totals} />}
              {u?.reason && <p>{refusalText(u.reason, data.live)}</p>}
              {u?.requestNumber && <small>本机请求号 {u.requestNumber}</small>}
              <details>
                <summary>任务与尝试编号</summary>
                <p>任务 {t.id}</p>
                {u && <p>尝试 {u.attempt}</p>}
                {u && <ReceiptIDs entry={u} />}
              </details>
            </div>
            {j.session ? (
              <div className="row">
                <button
                  onClick={() =>
                    open(
                      j.session,
                      data.live && (j.step === "chat.ask" || j.tools),
                    )
                  }
                >
                  打开原会话
                </button>
                {active(t) && (
                  <button
                    disabled={action.pending || t.cancelled}
                    onClick={() => stop(t)}
                  >
                    停止
                  </button>
                )}
              </div>
            ) : (
              <small>无原会话阅读许可</small>
            )}
          </div>
        );
      })}
    </section>
  );
}
