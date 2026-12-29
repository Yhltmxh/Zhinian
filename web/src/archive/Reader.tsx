/** 读取归档时的私有证据。Markdown 阅读版后来的人工批注不覆盖原话。 */
import { useEffect, useState } from "react";
import { sourceLabel } from "../permissions.ts";
import { request } from "../api.ts";
import { original, type Row } from "./records.ts";

/** 一次查询只对应一项，调用者在切换版本和权限时重新挂载。 */
interface ReaderProps {
  /** 已配对的当前页面会话。 */
  token: string;
  /** 当前清单上用户选中的一项。 */
  selected: Row;
  /** 读取失败时清除本页的受限内容。 */
  failed: (error: unknown) => void;
}

const roleName = { user: "用户", assistant: "助手", unknown: "未知角色" };

/** 原话按纯文本展示，路径和来源键不转为链接。 */
export function Reader({ token, selected, failed }: ReaderProps) {
  const [detail, setDetail] = useState<ReturnType<typeof original> | null>(
    null,
  );
  useEffect(() => {
    const active = new AbortController();
    void request("/api/archive/" + selected.id, token, undefined, active.signal)
      .then((data) => {
        if (!active.signal.aborted) setDetail(original(data, selected));
      })
      .catch((error: unknown) => {
        if (!active.signal.aborted) failed(error);
      });
    return () => active.abort();
  }, [token, selected, failed]);
  if (!detail) return <p role="status">正在读取原文…</p>;
  const { input } = detail;
  return (
    <article className="original">
      <div className="row spread">
        <span className="tag">归档原文</span>
        <small>
          {input.location} · {input.messages.length} 条消息
        </small>
      </div>
      <h2>{input.title}</h2>
      {input.source === "chatgpt" && (
        <p className="origin">
          {sourceLabel(input)} · {input.projectName ?? "未归类"}
          {input.created && (
            <>
              {" "}
              · <time dateTime={input.created}>{input.created}</time>
            </>
          )}
        </p>
      )}
      {input.messages.map((m) => (
        <section key={m.key} className="message">
          <div className="row">
            <h3 className={m.role}>{roleName[m.role]}</h3>
            <small>第 {m.position} 条</small>
            {m.at ? (
              <time dateTime={m.at}>{m.at}</time>
            ) : (
              <small>时间未提供</small>
            )}
          </div>
          <p className="plain">{m.text}</p>
        </section>
      ))}
      <details>
        <summary>来源与阅读版位置</summary>
        <p>数据目录下的 sources 资料库</p>
        <code>{detail.path}</code>
        <p>来源会话键</p>
        <code>{input.key}</code>
        {input.projectKey && (
          <>
            <p>来源项目键</p>
            <code>{input.projectKey}</code>
          </>
        )}
        <p>原文版本</p>
        <code>{detail.ref.version}</code>
        <small>
          这里显示导入时的原话，之后写在 Markdown 中的批注只保留在文件里。
        </small>
      </details>
    </article>
  );
}
