/** 处理结果与词表各有独立确认。拒绝和暂缓不改当前版本。 */
import type { Available } from "./notes.ts";
import { conflictName } from "./candidates.ts";
import {
  chosen,
  type Choice,
  type ReviewAction,
  type DraftActions,
  type Review,
} from "./review.ts";

/** 一批建议在本页的可操作范围。 */
interface Controls {
  /** 已核准的本批。 */ review: Review;
  /** 已打开的草稿，复核期间保留已选标记。 */ draft: DraftActions | null;
  /** 正在请求或改码后等待重核，禁止用上一次确认。 */ disabled: boolean;
}

/** 结果落盘后必须另行允许本机阅读，同一批只显示尚缺的许可。 */
function ResultActions({
  review,
  draft,
  disabled,
  allow,
}: Controls & {
  /** 一次只请求一个用途。 */ allow: (purpose: "store" | "read") => void;
}) {
  const { interrupted, saved, store, read, items, stagedUntil } = review;
  if (!stagedUntil && !interrupted && (!saved || read) && !items.length)
    return <p>本次没有建议。</p>;
  return (
    <div className="ime-review-access">
      {!!stagedUntil && (
        <p>
          原回答只暂存至{" "}
          {new Date(stagedUntil * 1000).toLocaleString("zh-CN", {
            hour12: false,
          })}
          。正式保存并允许读取后才能查看建议。拒存、到期、撤销暂存或选材失效后清除暂存文本。
        </p>
      )}
      {!saved || !store ? (
        <>
          <p>
            {interrupted
              ? "之前的保存未能核实。重新批准后，按原件恢复本批结果。"
              : saved
                ? "本批记录决定的许可已撤销。"
                : "保存核对过的原建议和选材依据，允许记录暂缓、拒绝和采用。"}{" "}
            这一步不会保存词表。
          </p>
          <button disabled={disabled} onClick={() => allow("store")}>
            {saved
              ? "允许继续记录决定"
              : interrupted
                ? "允许恢复本批结果"
                : "允许保存本批结果"}
          </button>
        </>
      ) : (
        <small>结果保存 #{store.slice(-8)}</small>
      )}
      {saved &&
        (!read ? (
          <>
            <p>本批已保存。允许本机读取后可继续逐项审阅。</p>
            <button disabled={disabled} onClick={() => allow("read")}>
              允许读取本批结果
            </button>
          </>
        ) : (
          <small>本机阅读 #{read.slice(-8)}</small>
        ))}
      {store && read && (
        <>
          <p>
            加入后仍可撤回。核对两表并保存新版才会采用。
            {review.mode !== "local"
              ? "本批每项和副本都要保留全部所选字段的许可。"
              : "本地挑词和副本都要保留所选字段的许可。"}
          </p>
          {!draft && review.compared && (
            <p className="ime-warning">
              请先打开当前版，结束重建或等待正在进行的操作完成，再加入草稿。
            </p>
          )}
          {draft?.full && (
            <p className="ime-warning">草稿已满，请先整理到 1000 行以内。</p>
          )}
        </>
      )}
    </div>
  );
}

/** 一次点击仅改变一条决定。草稿撤回包括尚未落版的修改和副本。 */
function RowActions({
  review,
  draft,
  disabled,
  index,
  decide,
}: Controls & {
  /** 本批数组下标。 */ index: number;
  /** 写入本项决定后再核对整批。 */ decide: (choice: Choice) => void;
}) {
  const item = review.items[index];
  if (!item || !review.read) return null;
  const n = index + 1;
  if (item.state === "adopted")
    return <p className="ime-origin">已采用 · 第 {item.version} 版</p>;
  const added = draft?.has(review.id, n);
  const name = "候选 " + n;
  return (
    <div className="ime-row-actions row">
      {added && draft ? (
        <>
          <span className="tag">已在草稿</span>
          <button
            aria-label={"查看" + name + " 草稿"}
            disabled={draft.locked}
            onClick={() => draft.locate(review.id, n)}
          >
            查看草稿
          </button>
          <button
            aria-label={"撤回" + name}
            disabled={disabled || draft.locked}
            onClick={() => draft.withdraw(review.id, n)}
          >
            撤回草稿选择
          </button>
        </>
      ) : (
        <>
          {item.state === "pending" ? (
            <>
              <button
                className="primary"
                aria-label={"加入" + name + " 到草稿"}
                disabled={
                  disabled ||
                  !item.ticket ||
                  !draft ||
                  draft.locked ||
                  draft.full
                }
                onClick={() => draft?.add(chosen(review, index))}
              >
                加入草稿
              </button>
              <button
                aria-label={"暂缓" + name}
                disabled={disabled || !review.store}
                onClick={() => decide("hold")}
              >
                暂缓
              </button>
            </>
          ) : (
            <>
              {item.state === "held" && (
                <span className="tag">暂缓 · 待决定</span>
              )}
              <button
                aria-label={"恢复" + name}
                disabled={disabled || !review.store}
                onClick={() => decide("resume")}
              >
                恢复审阅
              </button>
            </>
          )}
          {item.state !== "rejected" && (
            <button
              className="quiet"
              aria-label={"拒绝" + name}
              disabled={disabled || !review.store}
              onClick={() => decide("reject")}
            >
              拒绝
            </button>
          )}
        </>
      )}
    </div>
  );
}

/** 仅在复核通过后挂载。已拒绝项折叠保留，改码后撤下全部旧冲突结论。 */
export function ReviewControls({
  review,
  fields,
  codes,
  draft,
  pending,
  changed,
  edit,
  decide,
}: Omit<Controls, "disabled"> & {
  /** 按候选引用顺序排列的已获准字段。 */ fields: Available[];
  /** 未经核实的手工修订只显示在对应输入框。 */ codes: string[];
  /** 审阅决定或重查尚在等待响应。 */ pending: boolean;
  /** 编码等内容需要重新核对。 */ changed: boolean;
  /** 仅改变本页手工修订。 */ edit: (index: number, value: string) => void;
  /** 在当前审阅修订上提交单项决定。 */ decide: (action: ReviewAction) => void;
}) {
  return (
    <>
      {" "}
      <ResultActions
        review={review}
        draft={draft}
        disabled={pending || changed}
        allow={decide}
      />
      {review.items.map((item, i) => {
        const actions = (
          <RowActions
            review={review}
            draft={draft}
            disabled={changed || pending}
            index={i}
            decide={(choice) => decide({ item: i + 1, choice })}
          />
        );
        if (item.state === "rejected")
          return (
            <details key={i} className="ime-rejected">
              <summary>候选 {i + 1} · 已拒绝</summary>
              <p>
                <bdi>{item.text}</bdi> · {item.original || "原建议缺码"}
              </p>
              <p>
                出处 · <bdi>{item.source}</bdi>
              </p>
              {actions}
            </details>
          );
        return (
          <article key={i} className="ime-candidate">
            <div>
              <small>
                候选 {i + 1} · 出处 ·{" "}
                {fields[item.field - 1]?.kind === "title" ? "标题" : "标签"}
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
                  disabled={
                    pending ||
                    item.state !== "pending" ||
                    !!draft?.has(review.id, i + 1)
                  }
                  value={codes[i] ?? ""}
                  onChange={(e) => edit(i, e.currentTarget.value)}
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
                <p>改码后请重新核对</p>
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
                review.compared && <p>未发现冲突</p>
              )}
            </div>
            {actions}
          </article>
        );
      })}
    </>
  );
}
