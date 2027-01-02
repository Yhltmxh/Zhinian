/** 只排版已核实的助手文字。解析器提供语法结构，标签和属性由本地逐项选择。 */
import { Lexer, type MarkedToken, type Token, type Tokens } from "marked";
import { createElement as h, memo, type ReactNode } from "react";
import { codeBlock } from "./codeBlock.ts";

const entities = new Map([
  ["amp", "&"],
  ["lt", "<"],
  ["gt", ">"],
  ["quot", '"'],
  ["apos", "'"],
  ["nbsp", "\u00a0"],
]);

// 只在普通文字内展开常见实体。结果仍作为 React 文本，不交给 HTML 解析器。
function literal(text: string) {
  return text.replace(
    /&(amp|lt|gt|quot|apos|nbsp|#\d{1,7}|#x[\da-f]{1,6});/giu,
    (all: string, name: string) => {
      if (!name.startsWith("#")) return entities.get(name) ?? all;
      const n = Number(name.slice(1).replace(/^x/iu, "0x"));
      return n > 0 && n <= 0x10ffff && (n < 0xd800 || n > 0xdfff)
        ? String.fromCodePoint(n)
        : all;
    },
  );
}

// 使用无扩展的内置词法器。超深嵌套或异常结构整条退回原文，避免保留半截答案。
function nodes(tokens: Token[], depth = 0): ReactNode[] {
  if (depth > 48) throw new RangeError();
  const children = (list: Token[]) => nodes(list, depth + 1);
  const cells = (row: Tokens.TableCell[]) =>
    row.map((cell, key) =>
      h(
        cell.header ? "th" : "td",
        { key, "data-align": cell.align },
        children(cell.tokens),
      ),
    );
  return tokens.map((token, key): ReactNode => {
    const t = token as MarkedToken;
    switch (t.type) {
      case "space":
      case "def":
        return null;
      case "text":
        return t.tokens ? children(t.tokens) : literal(t.text);
      case "escape":
      case "html":
        return t.text;
      case "paragraph":
        return h("p", { key }, children(t.tokens));
      case "heading":
        return h("h" + t.depth, { key }, children(t.tokens));
      case "blockquote":
      case "strong":
      case "em":
      case "del":
        return h(t.type, { key }, children(t.tokens));
      case "hr":
      case "br":
        return h(t.type, { key });
      case "code":
        return codeBlock(key, t.text, t.lang);
      case "codespan":
        return h("code", { key }, t.text);
      case "list":
        return t.ordered
          ? h(
              "ol",
              { key, start: t.start === "" ? 1 : t.start },
              children(t.items),
            )
          : h("ul", { key }, children(t.items));
      case "list_item":
        return h(
          "li",
          { key, className: t.task ? "task-item" : undefined },
          children(t.tokens),
        );
      case "checkbox":
        return t.checked ? "☑ " : "☐ ";
      case "table":
        return h(
          "div",
          { key, className: "answer-table" },
          h(
            "table",
            null,
            h("thead", null, h("tr", null, cells(t.header))),
            h(
              "tbody",
              null,
              t.rows.map((row, i) => h("tr", { key: i }, cells(row))),
            ),
          ),
        );
      case "link":
        // 即使链接指向本机也不创建可点击目标，用户能同时核对显示名和地址。
        return h(
          "span",
          { key, className: "answer-reference" },
          children(t.tokens),
          t.href && t.text !== t.href && !t.autolink ? `（${t.href}）` : null,
        );
      case "image":
        return h(
          "span",
          { key, className: "answer-reference" },
          t.text ? `〔图片 · ${t.text}〕` : "〔图片〕",
        );
      default:
        return token.raw;
    }
  });
}

/** 回答不变时复用阅读视图，输入草稿和任务刷新无需重新解析历史。 */
export const AnswerMarkdown = memo(function AnswerMarkdown({
  text,
}: {
  /** 当前可读的临时片段或完整回答。复制和上文只取调用方已保存的原文。 */ text: string;
}) {
  let body: ReactNode;
  try {
    const parts = nodes(Lexer.lex(text, { gfm: true, breaks: true }));
    // 单独一组引用定义不会生成可见节点，仍应让用户读到原文。
    body = parts.every((part) => part === null) ? text : parts;
  } catch {
    body = text;
  }
  return h("div", { className: "answer-text", dir: "auto" }, body);
});
