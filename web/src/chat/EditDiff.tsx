/** 显示单条修改的前后值、来源与选中状态，并核对整版输出的冲突和差异。 */
import { Difference } from "../ime/Comparison.tsx";
import { conflictName } from "../ime/candidates.ts";
import type { Entry } from "../ime/rows.ts";
import type { editDetail } from "./work.ts";

function line(r: Entry) {
  return (
    <>
      <bdi>{r.text || "缺词面"}</bdi> · <code>{r.code || "缺码"}</code> ·{" "}
      {r.selected ? "选用" : "排除"}
    </>
  );
}

/** 待确认不代表已经采用。排除行即使不改变导出，也要展示新旧值。 */
export function EditDiff({
  change: c,
}: {
  /** 同次重读的完整变更。 */ change: NonNullable<
    ReturnType<typeof editDetail>["change"]
  >;
}) {
  return (
    <div className="edit-diff">
      {c.before && (
        <p>
          {c.action === "copy" ? "复制自" : "原行"} · {line(c.before)}
        </p>
      )}
      <p>
        拟改为 · {c.after.kind === "word" ? "个人词" : "快捷短语"} ·{" "}
        {line(c.after)}
      </p>
      {c.origin ? (
        <p>
          {c.origin.mode === "live"
            ? "DeepSeek 建议"
            : c.origin.mode === "local"
              ? "本地挑词"
              : "离线模拟建议"}{" "}
          #{c.origin.id.slice(-8)} 第 {c.origin.item} 项 · 原建议{" "}
          <bdi>{c.origin.text}</bdi> <code>{c.origin.code}</code> · 出自「
          <bdi>{c.origin.source}</bdi>」
        </p>
      ) : (
        <small>手填来源</small>
      )}
      {c.polyphonic && <p>请核对多音字「{c.polyphonic}」的读音。</p>}
      {c.issues.map((s, i) => (
        <p key={i}>{s}</p>
      ))}
      {c.conflicts.map((n, i) => (
        <p key={i}>
          {conflictName(n)} · 第 {n.line} 行 {line(n.left)} 与第 {n.related} 行{" "}
          {line(n.right)}
        </p>
      ))}
      {c.relations
        .filter(
          (r) =>
            !c.conflicts.some(
              (n) =>
                n.reason === r.reason &&
                (n.related === r.line || n.line === r.line),
            ),
        )
        .map((r, i) => (
          <p key={i}>
            {conflictName(r)} · 第 {r.line} 行 <bdi>{r.text}</bdi>{" "}
            <code>{r.code}</code>
          </p>
        ))}
      {c.blocked && (
        <p role="status">当前修改无效、没有变化或仍有建议冲突。请先更正。</p>
      )}
      {c.diff && (
        <>
          <h3>选用行差异</h3>
          <Difference changes={c.diff} />
        </>
      )}
    </div>
  );
}
