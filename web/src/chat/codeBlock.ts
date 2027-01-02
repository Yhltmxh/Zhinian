/** 只注册内嵌语法。模型给出的语言名不参与加载脚本、生成标签或拼接样式。 */
import { createElement as h, type ReactNode } from "react";
import { common, createLowlight } from "lowlight";
import powershell from "highlight.js/lib/languages/powershell";

const syntax = createLowlight({ ...common, powershell });
type Parts = ReturnType<typeof syntax.highlight>["children"];

// 只接受语法树的文本和着色用 span，其他结构让整块退回纯文本。
function paint(parts: Parts, depth = 0): ReactNode[] {
  if (depth > 48) throw new RangeError();
  return parts.map((part, key) => {
    if (part.type === "text") return part.value;
    if (part.type !== "element" || part.tagName !== "span")
      throw new TypeError();
    const classes = part.properties.className;
    const className = Array.isArray(classes)
      ? classes
          .filter((c) => typeof c === "string" && /^hljs-[\w-]+$/u.test(c))
          .join(" ")
      : undefined;
    return h("span", { key, className }, paint(part.children, depth + 1));
  });
}

/** 保留代码原文。只读围栏首项，未标注、未收录或过长的代码不做高亮猜测。 */
export function codeBlock(key: number, text: string, info?: string) {
  const language = info?.trim().split(/\s+/u, 1)[0]?.toLowerCase();
  if (language && text.length <= 32 * 1024 && syntax.registered(language)) {
    try {
      const tree = syntax.highlight(language, text);
      return h(
        "pre",
        { key, "data-language": language },
        h("code", null, paint(tree.children)),
      );
    } catch {
      // 单块语法异常不影响同一回答中的其他段落。
    }
  }
  return h("pre", { key }, h("code", null, text));
}
