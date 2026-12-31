/** 统一显示本机生成的两份文件。用户文本只进入纯文本节点。 */
import type { Entry, Preview } from "./preview.ts";

const reason = {
  shortcut: "短码相同。请换码，或核对后保留多句。",
  cross: "的短码与连续拼音相同。请核对是否换码。",
  reading: "是同词异音。请核对并保留需要的读音。",
  homophone: "读音相同。两词将并列保留，请核对候选。",
};

/** 只在有对应编辑行时显示定位按钮。 */
interface TableProps {
  /** 后台返回的完整生成结果。 */ value: Pick<
    Preview,
    "words" | "phrases" | "dictionary" | "table" | "notices"
  >;
  /** 按保存时的完整行序核对已排除内容。 */ rows: Entry[];
  /** 跳回本批未筛选的行。 */ locate?: (line: number) => void;
}

/** 两表共用一版，空表也要明确说明换表的影响。 */
export function Tables({ value, rows, locate }: TableProps) {
  const excluded = rows.filter((r) => !r.selected).length;
  const { words, phrases, notices, dictionary, table } = value;
  return (
    <>
      <div className="row spread">
        <h2>两表预览</h2>
        <small>
          选用 {words + phrases} 条 · 排除 {excluded} 条
        </small>
      </div>
      {words + phrases === 0 ? (
        <p className="ime-warning">
          两表都为空。请手动撤下已有挂载，不能导出空的整批。
        </p>
      ) : (
        (words === 0 || phrases === 0) && (
          <p className="ime-warning">
            {words === 0 ? "个人词库" : "快捷短语"}
            将为空表，仅保留表头。整表替换时旧内容不再保留。
          </p>
        )
      )}
      {excluded > 0 && (
        <details className="ime-excluded">
          <summary>核对排除项（{excluded} 条）</summary>
          {rows.map(
            (row, index) =>
              !row.selected && (
                <p key={row.id}>
                  第 {index + 1} 行 ·{" "}
                  {row.kind === "word" ? "个人词" : "快捷短语"} · {row.text} ·{" "}
                  {row.code}
                </p>
              ),
          )}
        </details>
      )}
      {notices.map((n) => (
        <div
          key={n.line + "-" + n.reason + "-" + n.related}
          className="ime-warning"
        >
          <span>
            第 {n.line} 行与第 {n.related} 行
            {(n.reason === "shortcut" || n.reason === "cross") &&
            (rows[n.line - 1]?.origin || rows[n.related - 1]?.origin)
              ? "的编码冲突，涉及建议的行须换码或排除。"
              : reason[n.reason]}
          </span>
          {locate &&
            [n.line, n.related].map((line) => (
              <button key={line} className="quiet" onClick={() => locate(line)}>
                定位第 {line} 行
              </button>
            ))}
        </div>
      ))}
      <h3>个人词库 · {words} 条</h3>
      <p>zhinian.dict.yaml · 请自行核对多音字的实际读音。</p>
      <pre>{dictionary}</pre>
      <h3>快捷短语 · {phrases} 条</h3>
      <p>zhinian_phrase.txt · 请留意日期、简拼等已有触发码。</p>
      <pre>{table}</pre>
    </>
  );
}
