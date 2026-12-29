/** 读取归档时的私有证据。Markdown 阅读版后来的人工批注不覆盖原话。 */
import { useEffect, useLayoutEffect, useState } from "react";
import { citationLine, type Citation } from "./citations.ts";
import { sourceLabel } from "../permissions.ts";
import { request } from "../api.ts";
import { leaves, original, pathTo, type Readable } from "./records.ts";

/** 一次查询只对应一项，调用者在切换版本和权限时重新挂载。 */
interface ReaderProps {
  /** 已配对的当前页面会话。 */
  token: string;
  /** 当前清单上用户选中的一项。 */
  selected: Readable;
  /** 若从主库进入，定位到引用的那条消息和已核实的上文。 */
  citation: Citation | undefined;
  /** 本次清单内获准的比照项，读权不足时不作额外查询。 */
  basis: Readable | undefined;
  /** 读取失败时清除本页的受限内容。 */
  failed: (error: unknown) => void;
}

const roleName = { user: "用户", assistant: "助手", unknown: "未知角色" };

const labels = {
  original: "",
  same: "",
  added: "新增",
  moved: "上文有变",
  revised: "修订",
};

// 让整条引用保持选中，光标留在开头，以便从“依据”二字核对复制范围。
function selectLine(input: HTMLInputElement) {
  input.setSelectionRange(0, input.value.length, "backward");
  input.scrollLeft = 0;
}

function locate(position: number) {
  const target = document.getElementById("evidence-" + position);
  target?.focus({ preventScroll: true });
  // 长消息居中会把角色、原序号和开头移出视口。优先让读者看到证据的起点。
  target?.scrollIntoView({
    block: target.offsetHeight > window.innerHeight ? "start" : "center",
  });
}

/** 原话按纯文本展示，路径和来源键不转为链接。 */
export function Reader({
  token,
  selected,
  basis,
  failed,
  citation,
}: ReaderProps) {
  const [detail, setDetail] = useState<ReturnType<typeof original> | null>(
    null,
  );
  // 切换分支只作用于此次阅读，不能替导出选择路径或授权新的处理。
  const [position, setPosition] = useState(citation?.position ?? 0);
  useEffect(() => {
    const active = new AbortController();
    void request("/api/archive/" + selected.id, token, undefined, active.signal)
      .then((data) => {
        if (!active.signal.aborted)
          setDetail(original(data, selected, basis, citation));
      })
      .catch((error: unknown) => {
        if (!active.signal.aborted) failed(error);
      });
    return () => active.abort();
  }, [token, selected, basis, failed, citation]);
  useLayoutEffect(() => {
    if (detail && citation) locate(citation.position);
  }, [detail, citation]);
  if (!detail) return <p role="status">正在读取原文…</p>;
  const { input, marks, relation } = detail;
  const { branch, messages } = input;
  const ends = branch ? leaves(messages) : [];
  // 共同上文不能决定引用者选择了哪一个后续分支。先停在这条消息，再由读者切换。
  const shared =
    citation && branch && !ends.some((m) => m.position === citation.position)
      ? citation.position
      : 0;
  const tip =
    messages[position - 1]?.key ||
    branch?.tip ||
    (ends.length === 1 ? ends[0]?.key : "") ||
    "";
  const visible = branch ? pathTo(messages, tip) : messages;
  const changes = visible.filter((m) => {
    const mark = marks[m.position - 1];
    return mark && labels[mark.change];
  });
  const first = changes[0];
  return (
    <article className="original">
      <div className="row spread">
        <span className="tag">归档原文</span>
        <small>#{detail.ref.version.slice(0, 8)}</small>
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
      {branch && (
        <div className="branch">
          {(ends.length > 1 || shared > 0) && (
            <label>
              查看分支
              <select
                value={
                  position || ends.find((m) => m.key === tip)?.position || 0
                }
                onChange={(event) =>
                  setPosition(Number(event.currentTarget.value))
                }
              >
                {!branch.tip && <option value={0}>请选择一条路径</option>}
                {shared > 0 && (
                  <option value={shared}>引用截至第 {shared} 条消息</option>
                )}
                {ends.map((m, index) => (
                  <option key={m.key} value={m.position}>
                    分支 {index + 1} · 至第 {m.position} 条
                    {m.key === branch.tip
                      ? "（所选）"
                      : m.key === branch.declared
                        ? "（指向）"
                        : ""}
                  </option>
                ))}
              </select>
            </label>
          )}
          <small role="status">
            {!branch.tip
              ? "分支未知，待核对。仅供查看，不补全缺失的上文。"
              : "沿上文显示 " +
                visible.length +
                " 条消息。切换仅影响本次阅读。"}
          </small>
          {branch.declared && (
            <small>
              导出指向消息 <bdi>{branch.declared}</bdi>，完整路径未核实。
            </small>
          )}
          {"gaps" in branch && (
            <details>
              <summary>查看 {branch.gaps.length} 处缺口</summary>
              {branch.gaps.map((g, i) => (
                <p key={i}>
                  {g.message && (
                    <>
                      消息 <bdi>{g.message}</bdi> ·{" "}
                    </>
                  )}
                  {g.relation === "parent"
                    ? "上文"
                    : g.relation === "current"
                      ? "导出所选"
                      : "后续"}
                  无法核实
                  <code>
                    <bdi>{g.node}</bdi>
                  </code>
                </p>
              ))}
            </details>
          )}
        </div>
      )}
      {relation !== "initial" && (
        <div className="version-summary">
          <strong>
            {relation === "append" ? "追加记录" : "并列版本 · 先后待核对"}
          </strong>
          <small>
            {!visible.length
              ? "选择分支后可查看这条路径的变化。"
              : (branch ? "当前路径" : "本版") +
                "有 " +
                changes.length +
                " 条消息变化。"}
            {!selected.comparedTo && "比照版本当前不可读。"}
            {relation === "parallel" && "缺少的消息不代表已删除。"}
          </small>
          {first &&
            (changes.length === 1 ? (
              <button className="quiet" onClick={() => locate(first.position)}>
                跳到第 {first.position} 条消息
              </button>
            ) : (
              <select
                aria-label="定位原话变化"
                value=""
                onChange={(event) => locate(Number(event.currentTarget.value))}
              >
                <option value="" disabled>
                  定位变化
                </option>
                {changes.map((m) => (
                  <option value={m.position} key={m.key}>
                    第 {m.position} 条 · {roleName[m.role]}
                  </option>
                ))}
              </select>
            ))}
        </div>
      )}
      {visible.map((m) => {
        const mark = marks[m.position - 1];
        if (!mark) return null;
        const label = labels[mark.change];
        return (
          <section
            key={m.key}
            className="message"
            tabIndex={-1}
            id={"evidence-" + m.position}
            aria-label={"第 " + m.position + " 条消息"}
          >
            <div className="row">
              <h3 className={m.role}>{roleName[m.role]}</h3>
              <small>第 {m.position} 条</small>
              {label && <span className="tag">{label}</span>}
              {m.at ? (
                <time dateTime={m.at}>{m.at}</time>
              ) : (
                <small>时间未提供</small>
              )}
            </div>
            <p className="plain">{m.text}</p>
            <details className="message-proof">
              <summary>消息定位</summary>
              <p>来源消息键</p>
              <code>
                <bdi>{m.key}</bdi>
              </code>
              {m.parent && (
                <>
                  <p>上文消息键</p>
                  <code>
                    <bdi>{m.parent}</bdi>
                  </code>
                </>
              )}
              <p>消息版本</p>
              <code>{mark.version}</code>
              <p>主库引用</p>
              <input
                className="citation-line"
                aria-label="主库引用"
                readOnly
                value={citationLine({
                  conversation: detail.ref.id,
                  version: detail.ref.version,
                  position: m.position,
                  mark: mark.version,
                })}
                onFocus={(e) => selectLine(e.currentTarget)}
                onClick={(e) => selectLine(e.currentTarget)}
              />
              <small>
                选中后按 Ctrl+C
                复制，单独粘贴到主库笔记的一行。可在上一行写来源标题。
              </small>
            </details>
          </section>
        );
      })}
      <details>
        <summary>来源与阅读版位置</summary>
        <p>资料库内的初始位置</p>
        <code>{detail.path}</code>
        <p>来源会话键</p>
        {input.key ? (
          <code>
            <bdi>{input.key}</bdi>
          </code>
        ) : (
          <small>
            未提供会话键。仅复用完全相同的快照，内容改变后不会自动关联。
          </small>
        )}
        {input.projectKey && (
          <>
            <p>来源项目键</p>
            <code>
              <bdi>{input.projectKey}</bdi>
            </code>
          </>
        )}
        <p>原文版本</p>
        <code>{detail.ref.version}</code>
        {input.source === "chatgpt" && (
          <small>来源为手动导出，无法确认上游当前状态。</small>
        )}
        <small>
          这里显示导入时的原话，之后写在 Markdown 中的批注只保留在文件里。
        </small>
      </details>
    </article>
  );
}
