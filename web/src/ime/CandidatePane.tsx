/** 本地挑词只用选中的原文范围。模拟入口按本次试用实例和输入范围展示。 */
import { useState, type KeyboardEvent } from "react";
import { codePoints } from "./candidates.ts";
import type { DraftActions } from "./review.ts";
import { ReviewControls } from "./ReviewControls.tsx";
import { useReview, type ReviewScope } from "./useReview.ts";

// 部分浏览器不给只读文本框提供键盘光标。移动时按码点跨过代理对，
// 保留 Shift 选区的固定端，向左反选仍能继续扩选或缩选。
function moveSelection(event: KeyboardEvent<HTMLTextAreaElement>) {
  const { key, currentTarget: input } = event;
  if (
    event.isDefaultPrevented() ||
    event.altKey ||
    event.metaKey ||
    event.nativeEvent.isComposing
  )
    return;
  const start = input.selectionStart,
    end = input.selectionEnd;
  const backwards = input.selectionDirection === "backward";
  const focus = backwards ? start : end;
  let next: number;
  if (key === "Home") next = 0;
  else if (key === "End") next = input.value.length;
  else if (key === "ArrowLeft" && !event.ctrlKey)
    next =
      !event.shiftKey && end > start
        ? start
        : focus - (Array.from(input.value.slice(0, focus)).at(-1)?.length ?? 0);
  else if (key === "ArrowRight" && !event.ctrlKey)
    next =
      !event.shiftKey && end > start
        ? end
        : focus + (Array.from(input.value.slice(focus))[0]?.length ?? 0);
  else return;
  event.preventDefault();
  const anchor = event.shiftKey ? (backwards ? end : start) : next;
  input.setSelectionRange(
    Math.min(anchor, next),
    Math.max(anchor, next),
    next < anchor ? "backward" : "forward",
  );
}

/** 接手任务直接进入同一套审阅操作。手动圈选和直接查看固定回答只在选材时提供。 */
export function CandidatePane(
  props: ReviewScope & {
    /** 仅从原模型任务拒存本批，已保存的结果不能走此入口。 */ decline?:
      (() => void) | undefined;
    /** 等待拒存期间不能同时提交保存。 */ declining?: boolean;
    /** 只有当前工作台里的同一份草稿可接收本批建议。 */ draft: DraftActions | null;
  },
) {
  const { selection, draft } = props;
  const [source, setSource] = useState(0);
  const [kind, setKind] = useState<"word" | "phrase">(
    selection.items[0]?.kind === "title" ? "word" : "phrase",
  );
  const [range, setRange] = useState<ReturnType<typeof codePoints>>(null);

  const state = useReview(props, source);
  const current = selection.items[source];
  const currentField = selection.selection.fields[source];
  if (!state || !current || !currentField) return null;
  const {
    pending,
    against,
    shown,
    restricted,
    changed,
    inspect,
    result,
    error,
  } = state;
  const slice =
    current.kind === "tag"
      ? { start: 1, end: Array.from(current.text).length }
      : range;

  const picker = props.initial ? null : (
    <fieldset disabled={pending}>
      <legend>本地挑词</legend>
      <div className="row">
        <label>
          挑词来源
          <select
            aria-label="挑词来源"
            value={source}
            onChange={(e) => {
              const index = Number(e.currentTarget.value);
              setSource(index);
              setKind(
                selection.items[index]?.kind === "tag" ? "phrase" : "word",
              );
              setRange(null);
              state.clear();
            }}
          >
            {selection.items.map((item, i) => (
              <option value={i} key={item.id}>
                {item.kind === "title" ? "标题" : "标签"} · {item.text}
                {selection.items.some(
                  (o, j) =>
                    i !== j && o.kind === item.kind && o.text === item.text,
                )
                  ? " · 第 " + (i + 1) + " 项"
                  : ""}
              </option>
            ))}
          </select>
        </label>
        <label>
          加入哪张表
          <select
            aria-label="加入哪张表"
            value={kind}
            onChange={(e) => {
              setKind(e.currentTarget.value === "word" ? "word" : "phrase");
              state.clear();
            }}
          >
            <option value="word">个人词库</option>
            <option value="phrase">快捷短语</option>
          </select>
        </label>
      </div>
      {current.kind === "title" ? (
        <label>
          从标题中选择原文
          <textarea
            readOnly
            rows={2}
            aria-label="从标题中选择原文"
            value={current.text}
            onKeyDown={moveSelection}
            onSelect={(e) => {
              const input = e.currentTarget;
              setRange(
                codePoints(
                  input.value,
                  input.selectionStart,
                  input.selectionEnd,
                ),
              );
            }}
          />
          <small>
            {slice
              ? "已选「" +
                Array.from(current.text)
                  .slice(slice.start - 1, slice.end)
                  .join("") +
                "」"
              : "拖选连续文字，或按住 Shift 用方向键选择。"}
          </small>
        </label>
      ) : (
        <p>标签按完整原文选用。</p>
      )}
      <div className="row">
        <button
          disabled={!slice}
          onClick={() => {
            if (slice)
              inspect({
                mode: "local",
                selection: { ...selection.selection, fields: [currentField] },
                pick: { kind, ...slice },
                against,
              });
          }}
        >
          本地挑词
        </button>
        {selection.simulation && (
          <>
            <button
              onClick={() =>
                inspect({
                  mode: "sample",
                  selection: selection.selection,
                  against,
                })
              }
            >
              查看模拟建议
            </button>
            <small>隔离试用 · 固定回答，未调用模型</small>
          </>
        )}
      </div>
    </fieldset>
  );
  return (
    <div className="ime-picker">
      {picker}
      {shown ? (
        <section className="ime-candidates" aria-label="待审词条">
          <h3 ref={result} tabIndex={-1}>
            {shown.review.mode === "live"
              ? "DeepSeek 建议 · 待审"
              : shown.review.mode === "offline"
                ? selection.simulation
                  ? "离线模拟建议 · 固定回答"
                  : "离线验证 · 本机接收的建议"
                : shown.review.mode === "sample"
                  ? "模拟建议 · 固定回答"
                  : "本地挑词 · 待审"}{" "}
            {!restricted && shown.review.items.length > 0
              ? " · " + shown.review.items.length + " 项"
              : ""}
          </h3>
          {restricted ? (
            <p className="ime-warning">
              {state.denied
                ? "无法核实对照版来源，请先核对许可。"
                : "本批状态需要重新核对，旧建议已隐藏。"}
            </p>
          ) : (
            <>
              {!shown.review.compared ? (
                <p className="ime-warning">
                  第 {against.version}{" "}
                  版未授权读取，无法核对冲突。请先允许读取并打开该版，再核对候选。
                </p>
              ) : (
                <p>
                  {against.version
                    ? "对照第 " + against.version + " 版的选用项"
                    : "尚未保存第一版"}{" "}
                  · 不自动加入词表
                </p>
              )}
              <ReviewControls
                review={shown.review}
                draft={draft}
                fields={state.fields}
                codes={state.codes}
                changed={changed}
                pending={pending || !!props.declining}
                edit={state.edit}
                decide={state.decide}
              />
              {!!shown.review.stagedUntil &&
                !shown.review.interrupted &&
                props.decline && (
                  <button
                    type="button"
                    className="stop"
                    disabled={pending || props.declining}
                    onClick={props.decline}
                  >
                    不保存，清除本批暂存
                  </button>
                )}
            </>
          )}

          {error && <p role="alert">{error}</p>}
          <button disabled={pending || !changed} onClick={state.refresh}>
            重新核对
          </button>
        </section>
      ) : (
        error && <p role="alert">{error}</p>
      )}
    </div>
  );
}
