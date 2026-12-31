/** 按原进度区分需要用户处理的待办和普通结果，任何入口都只定位原记录。 */
import { useEffect, useRef } from "react";
import { partialMessages, type MessageRef } from "./references.ts";
import type { useMessages } from "./useMessages.ts";

const kinds = {
  demo: "合成预检",
  import: "会话归档",
  backup: "本地备份",
  ime: "词表导出",
};
const results = {
  paused: "已暂停",
  review: "待核对",
  completed: "已结束",
  cancelled: "已停止",
  failed: "未完成",
  verified: "已校验",
  exported: "已导出，待手动部署",
  expired: "未发布",
};
const date = new Intl.DateTimeFormat("zh-CN", {
  dateStyle: "medium",
  timeStyle: "short",
  hour12: false,
});

/** 只使用本次配对取得的签收记录引用。 */
interface MessagesProps {
  /** 与工作台待办数共用同一份查询结果。关闭提醒不影响本页查询。 */
  inbox: ReturnType<typeof useMessages>;
  /** 只请求定位，原任务页负责读取现有进度与判断后续操作。 */
  open: (item: MessageRef) => void;
}

function hint(item: MessageRef) {
  switch (item.event) {
    case "paused":
      return "请核对本机授权，再决定是否继续归档。";
    case "exported":
      return "核对这次导出的版本、两份文件和手动部署步骤。";
    case "expired":
      return "查看停止原因。再次导出需要重新确认。";
    case "review":
      if (item.kind === "ime")
        return "请保留词表目录和原件，暂勿复制或重新导出。";
      return "请保留原目标中的文件，核对备份现场。";
    case "failed":
      return "查看中断原因与下一步。";
    case "verified":
      return "查看发布时的校验结果和缺项。";
    case "completed":
      return "查看各项的处理结果。";
    case "cancelled":
      return "已处理的结果仍保留。";
  }
}

/** 消息正文由固定结果码生成。清单不完整时明确说明已核实的范围。 */
export function Messages({ inbox, open }: MessagesProps) {
  const { data, error, refresh } = inbox;
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    title.current?.focus();
  }, []);
  const partial = data && partialMessages(data);

  function group(label: string, items: MessageRef[]) {
    return (
      <section className="panel message-group" aria-label={label}>
        <h2>
          {label} <small>{items.length} 条</small>
        </h2>
        {!items.length ? (
          <p>
            {partial
              ? "当前可核实的记录中没有" + label + "。"
              : "暂无" + label + "。"}
          </p>
        ) : (
          <ul>
            {items.map((item) => (
              <li key={item.id}>
                <button
                  type="button"
                  className="message-row"
                  onClick={() => open(item)}
                >
                  <span className="message-info">
                    <span className="row">
                      <strong>{kinds[item.kind]}</strong>
                      <span className="tag">{results[item.event]}</span>
                    </span>
                    <span>{hint(item)}</span>
                    <small>
                      <time dateTime={item.updated}>
                        {date.format(new Date(item.updated))}
                      </time>{" "}
                      · #{item.id.slice(-8)}
                    </small>
                  </span>
                  <span className="message-link">
                    {item.kind === "backup"
                      ? "查看备份"
                      : item.kind === "ime"
                        ? "查看导出"
                        : "查看任务"}{" "}
                    <span aria-hidden="true">→</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>
    );
  }

  return (
    <section className="messages">
      <div className="section-title row spread">
        <div>
          <h1 ref={title} tabIndex={-1}>
            消息中心
          </h1>
          <p>打开消息可查看原记录。是否继续处理，由你决定。</p>
        </div>
        <button onClick={refresh}>刷新消息</button>
      </div>
      {error ? (
        <p role="alert">{error} 请稍后刷新消息。</p>
      ) : !data ? (
        <p role="status">正在核对消息…</p>
      ) : (
        <>
          {partial && (
            <div role="alert" className="message-warning">
              {data.jobsUnavailable && (
                <p>暂时无法核对任务，请检查本机存储。</p>
              )}
              {data.imeUnavailable && (
                <p>暂时无法核实词表导出，请保留原件并检查本机存储。</p>
              )}
              {data.backupsUnavailable && (
                <p>暂时无法核对备份，请检查原目标、权限和存储。</p>
              )}
              {data.isolatedJobs > 0 && (
                <p>{data.isolatedJobs} 条任务记录已隔离，请保留本机数据。</p>
              )}
              {data.isolatedBackups > 0 && (
                <p>
                  {data.isolatedBackups}{" "}
                  条备份记录已隔离，请保留记录和备份文件。
                </p>
              )}
            </div>
          )}
          {group("待办", data.todos)}
          {group("普通消息", data.updates)}
        </>
      )}
    </section>
  );
}
