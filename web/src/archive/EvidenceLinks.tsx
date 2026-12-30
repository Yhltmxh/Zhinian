/** 按笔记中出现的顺序核对单条原始依据。只展示本次主动选取的一项。 */
import type { Citation, CitationLink, CitationQuery } from "./citations.ts";

/** 每次点击都从主库重读本次文件版本，不能从笔记接收本机地址。 */
interface EvidenceProps {
  /** 笔记里的文字线索，可能尚无可用的原话。 */
  items: CitationLink[];
  /** 是否还有未列出的引用。 */
  limited: boolean;
  /** 使用会话版本的独立读权核对单条消息。 */
  check: (request: CitationQuery) => void;
  /** 转到另行验权的会话版本列表。 */
  original: (id: string, citation: Citation) => void;
}

/** 未挂载和无权读取的目标使用相同提示，不公开标题、发言者或时间。 */
export function EvidenceLinks({
  items,
  limited,
  check,
  original,
}: EvidenceProps) {
  const index = items.findIndex((item) => item.quote);
  const selected = items[index];
  const quote = selected?.quote;
  const id = selected?.originalId;
  return (
    <section className="file-links citations" aria-label="原话依据">
      <h3>
        原话依据 <small>{items.length} 处</small>
      </h3>
      <ul>
        {items.map(({ conversation, version, position, grant }, i) => (
          <li key={i}>
            <span>
              第 {i + 1} 处 · {conversation.slice(0, 8)} · V
              {version.slice(0, 7)}
            </span>
            {grant ? (
              <button
                className="quiet"
                aria-label={`核对第 ${position} 条（第 ${i + 1} 处引用）`}
                onClick={() => check({ number: i + 1, grant })}
                aria-current={items[i] === selected ? "true" : undefined}
              >
                核对第 {position} 条
              </button>
            ) : (
              <small>第 {position} 条 · 来源暂不可用</small>
            )}
          </li>
        ))}
      </ul>
      {limited && <small>这里只列出前 128 处引用。</small>}
      {items.some((item) => !item.grant) && (
        <small>可核对资料库挂载、会话阅读许可及笔记中的定位行。</small>
      )}
      {selected && quote && id && (
        <section
          className="citation-result"
          tabIndex={-1}
          aria-label="归档原话"
        >
          <div className="row spread">
            <strong>
              <bdi>{quote.title}</bdi>
            </strong>
            <button
              className="quiet"
              onClick={() =>
                original(id, {
                  conversation: selected.conversation,
                  version: selected.version,
                  position: selected.position,
                  mark: selected.mark,
                })
              }
            >
              打开这版会话
            </button>
          </div>
          <small>
            第 {index + 1} 处依据 · 第 {selected.position} 条 ·{" "}
            {quote.role === "user"
              ? "用户"
              : quote.role === "assistant"
                ? "助手"
                : "未知角色"}{" "}
            · {quote.at || "时间未提供"}
          </small>
          <p className="plain" dir="auto">
            {quote.text}
          </p>
        </section>
      )}
    </section>
  );
}
