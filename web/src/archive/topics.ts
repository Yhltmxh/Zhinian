/** 只在当前许可的清单内索引领域与标签。每次重扫从新清单重算，不缓存原文。 */
import type { Note } from "./directories.ts";

const order = new Intl.Collator("zh-Hans", { numeric: true });
const menuSize = 128;

/** 原生 option 会折叠空格。仅对容易混淆的值加引号和可见标记，选择仍使用原字段。 */
export function choiceText(text: string) {
  const none = "未分类 · 无领域";
  if (!text) return none;
  if (text !== none && !/^"|^ | $|  |[^\S ]|\p{Cf}/u.test(text)) return text;
  return JSON.stringify(text)
    .replace(
      /[^\S ]|\p{Cf}|␣/gu,
      (c) => "\\u{" + c.codePointAt(0)?.toString(16) + "}",
    )
    .replaceAll(" ", "␣");
}

/** 标题、文件位置和属性都可用于定位，搜索不涉及未打开的正文。 */
export function matches(n: Note, term: string) {
  const p = n.properties;
  return (
    !term ||
    [p.title, p.domain ?? "", n.path, ...p.aliases, ...p.tags].some((v) =>
      v.toLowerCase().includes(term),
    )
  );
}

function sorted(counts: Map<string, number>) {
  return new Map([...counts].sort(([a], [b]) => order.compare(a, b)));
}

/** 未选领域与选中未分类文件分别用 undefined 和空串。精确标签与文本搜索可叠加。 */
export function topics(
  notes: Note[],
  query: string,
  domain?: string,
  tag?: string,
) {
  const exact = query;
  const term = query.trim().toLowerCase();
  const domains = new Map<string, number>();
  const tags = new Map<string, number>();

  // 开着正文时可能从同库链接发现标签或领域已被删除。保留零项选择，避免无声地扩大范围。
  if (domain !== undefined) domains.set(domain, 0);
  if (tag !== undefined) tags.set(tag, 0);
  // 完整输入和选中值排在截取边界之前。多留两格，供未命中时补位和判断是否截断。
  if (exact) tags.set(exact, 0);
  const result = notes.filter((n) => {
    const p = n.properties;
    const group = p.domain ?? "";
    domains.set(group, (domains.get(group) ?? 0) + 1);
    if ((domain !== undefined && domain !== group) || !matches(n, term))
      return false;
    // 单库可有上万份文件。只整理有限的菜单项，检索和选中过的标签不受菜单截断影响。
    for (const value of p.tags) {
      if (tags.size < menuSize + 2 || tags.has(value)) {
        tags.set(value, (tags.get(value) ?? 0) + 1);
      }
    }
    return tag === undefined || p.tags.includes(tag);
  });
  if (exact !== tag && tags.get(exact) === 0) tags.delete(exact);
  result.sort(
    (a, b) =>
      order.compare(a.properties.title, b.properties.title) ||
      order.compare(a.path, b.path),
  );
  return {
    domains: sorted(domains),
    tags: sorted(new Map([...tags].slice(0, menuSize))),
    limited: tags.size > menuSize,
    notes: result,
  };
}
