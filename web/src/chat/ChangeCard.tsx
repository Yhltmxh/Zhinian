/** 日常只展示一条实际变化，详细差异和出处复用词表审阅组件。 */
import { useState } from "react";
import { EditDiff } from "./EditDiff.tsx";
import type { editDetail } from "./work.ts";
import { conflictName } from "../ime/candidates.ts";

/** 改口后由父组件用新核对号重新挂载，不能沿用上一次冲突决定。 */
export function ChangeCard({
  detail,
  disabled,
  decide,
  stored = false,
}: {
  /** 已按当前版本和授权重算的变化。 */ detail: ReturnType<typeof editDetail>;
  /** 禁止在上一项操作期间提交。 */ disabled: boolean;
  /** 仅响应该卡片上用户亲自给出的决定。 */ decide: (
    choice: "save" | "later" | "cancel",
    keep: boolean,
  ) => void;
  /** 接手已签收的修改时不重复签收。 */ stored?: boolean;
}) {
  const [keep, agree] = useState(false);
  const c = detail.change;
  if (!c) return null;
  const { before, after, action } = c;
  const label = after.kind === "word" ? "拼音" : "短码";
  const verb =
    action === "exclude"
      ? "排除"
      : action === "restore"
        ? "恢复"
        : action === "text"
          ? "修改词面"
          : action === "code"
            ? "修改" + label
            : action === "adopt"
              ? "采用建议"
              : "新增" + (after.kind === "word" ? "个人词" : "快捷短语");
  return (
    <section className="change-card" aria-label="本次修改">
      <small>
        {verb} · {detail.base ? "第 " + detail.base + " 版" : "首版"}
        {stored ? " · 已保留" : " · 尚未保存"}
      </small>
      <h2>
        {before && before.text !== after.text && (
          <>
            <bdi>{before.text}</bdi> →{" "}
          </>
        )}
        <bdi>{after.text}</bdi>
      </h2>
      <p className="change-value">
        <span>{label}</span>
        {before && before.code !== after.code && (
          <>
            <del>{before.code}</del> →{" "}
          </>
        )}
        <code>{after.code || "待补充"}</code>
      </p>
      {action === "exclude" && <p>下次导出将不再包含这条，历史版本仍保留。</p>}
      {c.polyphonic && <p>请核对「{c.polyphonic}」的读音。</p>}
      {c.issues.map((message, i) => (
        <p key={i}>{message}</p>
      ))}
      {c.conflicts.map((pair, i) => (
        <p key={i}>
          {conflictName(pair)} · {pair.left.text}（{pair.left.code}）和{" "}
          {pair.right.text}（{pair.right.code}）
        </p>
      ))}
      {c.blocked && (
        <p>
          {!after.code && !stored
            ? "请接着输入" +
              (after.kind === "word"
                ? "拼音，例如「zhi nian」。"
                : "短码，例如「sdhf」。")
            : "请核对变化或补充缺少的内容，再继续。"}
        </p>
      )}
      {c.keep && (
        <label>
          <input
            type="checkbox"
            checked={keep}
            onChange={(e) => agree(e.target.checked)}
          />
          保留以上重码
        </label>
      )}
      <details>
        <summary>查看差异与来源</summary>
        <EditDiff change={c} />
      </details>
      <small>
        {stored ? "" : "确认会保留本次修改记录，"}另存第 {detail.base + 1}{" "}
        版，不会导出或部署。
      </small>
      <div className="row">
        <button
          className="primary"
          disabled={disabled || c.blocked || c.keep !== keep}
          onClick={() => decide("save", keep)}
        >
          确认保存
        </button>
        <button disabled={disabled} onClick={() => decide("cancel", false)}>
          取消
        </button>
        {!stored && (
          <button
            className="quiet"
            disabled={disabled}
            onClick={() => decide("later", false)}
          >
            稍后继续
          </button>
        )}
      </div>
    </section>
  );
}
