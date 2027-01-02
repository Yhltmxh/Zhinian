/** 普通问答的临时片段与已保存回答共用安全排版。模型输出不交给 HTML 解析器，不能执行动作。 */
import {
  Fragment,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ReceiptIDs, Usage } from "../models/Usage.tsx";
import { refusalText } from "../models/jobs.ts";
import type { useMaintenance } from "./Maintenance.tsx";
import type { View, Turn } from "./send.ts";
import type { chatProgress } from "./records.ts";
import { AnswerMarkdown } from "./AnswerMarkdown.ts";

/** 内容区无权改变轮次或启动请求。 */
interface Props {
  /** 同页输入与结果按发生顺序插入，不进入问答正文或复制内容。 */ book: ReturnType<
    typeof useMaintenance
  >;
  /** 空值在重查期间隐藏上个会话内容。 */ view: View | null;
  /** 当前选择的会话号，新对话为空。 */ id: string;
  /** 临时正文只可展示在同号的在途轮次。 */ partial: ReturnType<
    typeof chatProgress
  > | null;
  /** 正在提交或已签收、尚未读回同号任务的原句。 */ pending: string;
  /** 已签收时保留占位，直到后台轮次接替。 */ accepted: boolean;
  /** 操作页可以接手独立的意图建议。 */ advanced: () => void;
}

function CopyAnswer({
  text,
}: {
  /** 当前回答的 Markdown 原文。 */ text: string;
}) {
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
  partial,
  toolResult,
}: {
  /** 只附在本页收到该请求的消息中，不合并到可复制的回答。 */ toolResult: ReactNode;
  /** 同会话原轮次。 */ turn: Turn;
  /** 与轮次同一次读取的账目。 */ view: View;
  /** 尚未转为正式回答的文字，不允许复制或作为追问上文。 */ partial: string;
}) {
  const attempt = view.usage.tasks.find((v) => v.job === turn.job);
  const reply =
    turn.tools && turn.hint?.action === "message"
      ? turn.hint.value
      : turn.answer;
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
          {turn.tools && turn.hint?.action === "tool" ? (
            <>
              <p className="tool-result">
                {!toolResult && "已请求"}
                {turn.hint.value === "dictionary_query"
                  ? "查询词典"
                  : "预览词典修改"}
              </p>
              {toolResult}
            </>
          ) : reply || partial ? (
            <>
              <AnswerMarkdown text={reply || partial} />
              {turn.tools && <small>本轮未操作词典</small>}
            </>
          ) : turn.streaming ? (
            <p className="stream-status" role="status">
              正在回答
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
            {reply && <CopyAnswer text={reply} />}
            {partial && (
              <span className="stream-status" role="status">
                正在回答
              </span>
            )}
            <details>
              <summary>本轮详情</summary>
              <p>
                {turn.task.model} ·{" "}
                {new Date(turn.task.created).toLocaleString()} ·{" "}
                {turn.history.length
                  ? "带上文 " + turn.history.length + " 轮"
                  : "不含上文"}
              </p>
              {turn.tools && (
                <p>
                  本轮仅发送固定指令、工具定义和本句。修改结果以本机保存回执为准。
                </p>
              )}
              <p>
                {turn.recipient.profile.custom && (
                  <>
                    <bdi>{turn.recipient.profile.provider}</bdi> ·{" "}
                  </>
                )}
                <bdi>{turn.recipient.profile.account}</bdi> ·{" "}
                {turn.recipient.override ? "词典设置" : "全局设置"}第{" "}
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
export function Transcript({
  book,
  id,
  view,
  partial,
  pending,
  accepted,
  advanced,
}: Props) {
  const list = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  const last = view?.turns.at(-1);
  const attach = last?.hint?.action === "tool" && last.job === book.anchor;
  const local = <div className="book-log">{book.content}</div>;
  function lines(after: number) {
    return book.lines.map(
      (line, i) =>
        line.after === after && (
          <div
            key={i}
            className={line.question ? "question-text" : "book-past"}
            dir="auto"
          >
            {line.text}
          </div>
        ),
    );
  }
  useLayoutEffect(() => {
    follow.current = true;
  }, [id]);
  useLayoutEffect(() => {
    const el = list.current;
    if (el && (follow.current || pending)) el.scrollTop = el.scrollHeight;
  }, [
    id,
    last?.job,
    last?.task.revision,
    pending,
    partial?.text,
    book.scrollKey,
    book.lines.length,
  ]);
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
            <p>可以日常提问，也可以直接说「把知年加到词典，拼音 zhi nian」。</p>
          </div>
        )}
        {lines(0)}
        {view?.turns.map((t, i) => (
          <Fragment key={t.job}>
            {t.step === "chat.ask" || t.tools ? (
              <Exchange
                turn={t}
                toolResult={attach && t === last ? local : null}
                view={view}
                partial={
                  t.streaming && partial?.job === t.job ? partial.text : ""
                }
              />
            ) : (
              <button className="quiet" onClick={advanced}>
                查看词典操作 · 不参与问答上文
              </button>
            )}
            {lines(i + 1)}
          </Fragment>
        ))}
        {!attach && local}
        {pending && (
          <article className="chat-exchange">
            <p className="question-text" dir="auto">
              {pending}
            </p>
            <p role="status">
              {accepted ? "已签收，正在查询进度…" : "正在提交…"}
            </p>
          </article>
        )}
      </div>
    </div>
  );
}
