/** 一次只核对一个本地片段，或整批模拟建议。改码只重算本地冲突。 */
import { useRef, useState, type KeyboardEvent } from "react";
import { useAction } from "../action.ts";
import { feedback, request, Rejected, InvalidCandidate } from "../api.ts";
import type { usePermissions } from "../usePermissions.ts";
import type { previewNote } from "./notes.ts";
import { sameHead, type History } from "./versions.ts";
import {
  candidates,
  codePoints,
  conflictName,
  type CandidateQuery,
} from "./candidates.ts";

/** 只在上级核实的预览有效时显示，换来源或失权时丢弃本次输入。 */
interface Props {
  /** 本机短会话。 */ token: string;
  /** 本次选材和许可编号。 */ selection: Awaited<
    ReturnType<typeof previewNote>
  >;
  /** 与选材共用失效通知。 */ access: ReturnType<typeof usePermissions>;
  /** 未配对时清空工作台。 */ expire: () => void;
  /** 只对照当前版本的选用项。 */ list: History | null;
  /** 重核目录和原件时保留本页编辑，撤下所有文字。 */ visible: boolean;
  /** 后台拒绝旧来源，立即要求上级重新复核。 */ recheck: () => void;
}

/** 核对后保留原查询，未重新核实的编辑不能沿用旧冲突结论。 */
interface Pending {
  /** 不含原文的片段和对照查询。 */ query: CandidateQuery;
  /** 此批合格候选，含获准阅读的对照。 */ review: ReturnType<typeof candidates>;
}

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

/** 从标题原文圈选或选完整标签。仅在指定试用实例显示固定回答入口。 */
export function CandidatePane({
  token,
  selection,
  access,
  expire,
  list,
  visible,
  recheck,
}: Props) {
  const action = useAction(expire);
  const { status, watch } = access;
  const [source, setSource] = useState(0);
  const [kind, setKind] = useState<"word" | "phrase">(
    selection.items[0]?.kind === "title" ? "word" : "phrase",
  );
  const [range, setRange] = useState<ReturnType<typeof codePoints>>(null);
  const [batch, setBatch] = useState<Pending | null>(null);
  const [codes, setCodes] = useState<string[]>([]);
  const [error, setError] = useState("");
  const result = useRef<HTMLHeadingElement>(null);
  const current = selection.items[source];
  const currentField = selection.selection.fields[source];
  if (!current || !currentField || !status || !list || !visible) return null;
  const against = {
    version: list.revision,
    read: list.versions[0]?.read ?? "",
  };
  const slice =
    current.kind === "tag"
      ? { start: 1, end: Array.from(current.text).length }
      : range;
  const shown = batch;
  const stale =
    shown &&
    (!sameHead(shown.review.head, status.head) ||
      shown.query.against.read !== against.read ||
      shown.query.against.version !== against.version);
  const changed =
    !!shown &&
    (!!stale ||
      !!error ||
      shown.review.items.some((item, i) => item.code !== codes[i]));

  function inspect(q: CandidateQuery) {
    if (!status) return;
    const valid = watch();
    const fields =
      q.mode === "local"
        ? selection.items.slice(source, source + 1)
        : selection.items;
    setError("");
    if (!q.codes) setBatch(null);
    action.submit(
      async (signal) => {
        const raw = await request(
          "/api/ime/candidates",
          token,
          q,
          AbortSignal.any([signal, AbortSignal.timeout(5000)]),
        );
        const review = candidates(raw, q, fields, status);
        if (
          !valid(status, q.selection.read) ||
          (q.codes && review.id !== batch?.review.id)
        )
          throw new Rejected("选材已变化，请重新核对。");
        return review;
      },
      (review) => {
        setBatch({ query: q, review });
        setCodes(review.items.map((v) => v.code));
        requestAnimationFrame(() => result.current?.focus());
      },
      (err) => {
        if (!(err instanceof InvalidCandidate)) recheck();
        setError(
          err instanceof Rejected
            ? feedback(err)
            : "未取得核对结果，请重新检查选材。",
        );
      },
    );
  }
  return (
    <div className="ime-picker">
      <fieldset disabled={action.pending}>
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
                setBatch(null);
                setError("");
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
                setBatch(null);
                setError("");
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
      {shown ? (
        <section className="ime-candidates" aria-label="待审词条">
          <h3 ref={result} tabIndex={-1}>
            {shown.review.mode === "sample"
              ? "模拟建议 · 固定回答"
              : "本地挑词 · 待审"}{" "}
            · {shown.review.items.length} 项
          </h3>
          {stale ? (
            <p className="ime-warning">许可或对照版已变化，请重新核对。</p>
          ) : !shown.review.compared ? (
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
          {!shown.review.items.length && <p>本次没有建议。</p>}
          {shown.review.items.map((item, i) => (
            <article key={i} className="ime-candidate">
              <div>
                <small>
                  出处 ·{" "}
                  {selection.items.find(
                    (f) =>
                      f.id === shown.query.selection.fields[item.field - 1]?.id,
                  )?.kind === "title"
                    ? "标题"
                    : "标签"}
                </small>
                <p>
                  <bdi>{item.source}</bdi>
                </p>
              </div>
              <div>
                <small>{item.kind === "word" ? "个人词" : "快捷短语"}</small>
                <p>
                  <strong>{item.text}</strong>
                </p>
                {item.original && <small>原建议 · {item.original}</small>}
                <label>
                  {item.kind === "word" ? "拼音" : "短码"}
                  <input
                    aria-label={
                      "候选 " +
                      (i + 1) +
                      (item.kind === "word" ? " 拼音" : " 短码")
                    }
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    disabled={action.pending}
                    value={codes[i] ?? ""}
                    onChange={(e) => {
                      const value = e.currentTarget.value;
                      setCodes(codes.map((c, j) => (j === i ? value : c)));
                      setError("");
                    }}
                  />
                </label>
              </div>
              <div>
                <small>本机核对</small>
                {item.kind === "word" && (
                  <p>
                    {item.polyphonic
                      ? "多音字「" + item.polyphonic + "」，请核对读音。"
                      : "请核对读音。"}
                  </p>
                )}
                {!codes[i] ? (
                  <p className="ime-warning">待补全</p>
                ) : changed ? (
                  <p>{stale ? "对照待更新" : "改码后请重新核对"}</p>
                ) : item.relations.length ? (
                  item.relations.map((r, j) => (
                    <p key={j} className="ime-warning">
                      <strong>{conflictName(r)}</strong>
                      <br />
                      {r.candidate ? "候选 " : "第 "}
                      {r.line}
                      {r.candidate ? "" : " 行"} · {r.text} · {r.code}
                    </p>
                  ))
                ) : (
                  shown.review.compared && <p>未发现冲突</p>
                )}
              </div>
            </article>
          ))}
          {error && <p role="alert">{error}</p>}
          <button
            disabled={action.pending || !changed}
            onClick={() => inspect({ ...shown.query, against, codes })}
          >
            重新核对
          </button>
        </section>
      ) : (
        error && <p role="alert">{error}</p>
      )}
    </div>
  );
}
