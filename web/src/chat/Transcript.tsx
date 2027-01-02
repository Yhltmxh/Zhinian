/** 只呈现已核实的普通问答。原始文本不交给 HTML 解析器，模型输出不能执行动作。 */
import { useLayoutEffect, useRef, useState } from "react";
import { ReceiptIDs, Usage } from "../models/Usage.tsx";
import { refusalText } from "../models/jobs.ts";
import type { View, Turn } from "./send.ts";

/** 内容区无权改变轮次或启动请求。 */
interface Props {
  /** 空值在重查期间隐藏上个会话内容。 */ view: View | null;
  /** 当前选择的会话号，新对话为空。 */ id: string;
  /** 提交后未取得本机回执的原句。 */ pending: string;
  /** 操作页可以接手独立的意图建议。 */ advanced: () => void;
}

function CopyAnswer({ text }: { /** 当前可见的纯文本回答。 */ text: string }) {
  const [notice, note] = useState("");
  return (
    <button
      type="button"
      className="quiet copy-answer"
      aria-label="复制回答"
      onClick={() => {
        if (!navigator.clipboard) return note("请选中文字复制");
        void navigator.clipboard.writeText(text).then(
          () => note("已复制"),
          () => note("请选中文字复制"),
        );
      }}
    >
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <rect x="8" y="8" width="12" height="13" rx="2" />
        <path d="M15 5V3H4v13h1" />
      </svg>
      <span role="status">{notice || "复制"}</span>
    </button>
  );
}

/** 已签收轮次与原回执配对显示，缺用量时不补零。 */
function Exchange({
  turn,
  view,
}: {
  /** 同会话原轮次。 */ turn: Turn;
  /** 与轮次同一次读取的账目。 */ view: View;
}) {
  const attempt = view.usage.tasks.find((v) => v.job === turn.job);
  return (
    <article className="chat-exchange">
      <p className="question-text" dir="auto">
        {turn.question}
      </p>
      <div className="answer-line">
        <svg
          viewBox="0 0 32 32"
          className="answer-logo"
          aria-label="知年"
          role="img"
        >
          <rect width="32" height="32" rx="9" fill="currentColor" />
          <path
            d="M7 9c4 0 7 1.6 9 4v12c-2-2.4-5-4-9-4zM25 9c-4 0-7 1.6-9 4v12c2-2.4 5-4 9-4z"
            fill="none"
            stroke="white"
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
          <path d="M16 10c.1-3.3 2-5 5-5-.2 2.9-2 4.6-5 5" fill="#e6c87f" />
        </svg>
        <div className="answer-content">
          {turn.answer ? (
            <p className="answer-text" dir="auto">
              {turn.answer}
            </p>
          ) : (
            <p role="status">
              <span>{turn.task.label}</span>
              {turn.task.cancelled && " · 已请求停止"}
            </p>
          )}
          {attempt?.reason && (
            <p role="alert">{refusalText(attempt.reason, true)}</p>
          )}
          <div className="answer-tools">
            {turn.answer && <CopyAnswer text={turn.answer} />}
            <details>
              <summary>本轮详情</summary>
              <p>
                {turn.task.model} ·{" "}
                {new Date(turn.task.created).toLocaleString()} ·{" "}
                {turn.history.length
                  ? "带上文 " + turn.history.length + " 轮"
                  : "不含上文"}
              </p>
              <p>
                {turn.recipient.profile.custom && (
                  <>
                    <bdi>{turn.recipient.profile.provider}</bdi> ·{" "}
                  </>
                )}
                <bdi>{turn.recipient.profile.account}</bdi> · 全局设置第{" "}
                {turn.recipient.revision} 版 · 输出上限{" "}
                {turn.recipient.profile.outputTokens} Token
              </p>
              <p>{turn.recipient.profile.endpoint}</p>
              {attempt ? (
                <>
                  <Usage value={attempt.totals} />
                  <p>尝试 {attempt.attempt}</p>
                  <ReceiptIDs entry={attempt} />
                </>
              ) : (
                <p>尚无用量记录。</p>
              )}
            </details>
          </div>
        </div>
      </div>
    </article>
  );
}

/** 新回答在阅读末尾时跟随，向上阅读时不抢滚动位置。 */
export function Transcript({ id, view, pending, advanced }: Props) {
  const list = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  const last = view?.turns.at(-1);
  useLayoutEffect(() => {
    follow.current = true;
  }, [id]);
  useLayoutEffect(() => {
    const el = list.current;
    if (el && (follow.current || pending)) el.scrollTop = el.scrollHeight;
  }, [id, last?.job, last?.task.revision, pending]);
  return (
    <div
      className="chat-log"
      ref={list}
      onScroll={(e) => {
        const el = e.currentTarget;
        follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 64;
      }}
    >
      <div className="chat-column">
        {!id && !pending && (
          <div className="chat-greeting">
            <h1>今天想聊点什么？</h1>
            <p>新对话从这里开始，不带其他会话的内容。</p>
          </div>
        )}
        {view?.turns.map((t) =>
          t.step === "chat.ask" ? (
            <Exchange key={t.job} turn={t} view={view} />
          ) : (
            <button key={t.job} className="quiet" onClick={advanced}>
              查看词典操作 · 不参与问答上文
            </button>
          ),
        )}
        {id && view && !view.turns.length && !pending && (
          <p>输入第一条消息，开始这段对话。</p>
        )}
        {pending && (
          <article className="chat-exchange">
            <p className="question-text" dir="auto">
              {pending}
            </p>
            <p role="status">正在提交…</p>
          </article>
        )}
      </div>
    </div>
  );
}
