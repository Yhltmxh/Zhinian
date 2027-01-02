/** 对照最终阅读结构，回答中的链接、图片和 HTML 都没有执行入口。 */
import test from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { AnswerMarkdown } from "../src/chat/AnswerMarkdown.ts";

function render(text) {
  return renderToStaticMarkup(createElement(AnswerMarkdown, { text }));
}

test("标题、段落、换行、强调和引用按语义呈现", () => {
  const html = render(
    "## 改码\n\n**新码**是 `sh`。\n*试用* ~~旧码~~\n\n> 已确认 &amp; 保存\n\n---",
  );
  assert.match(html, /<h2>改码<\/h2>/u);
  assert.match(html, /<strong>新码<\/strong>是 <code>sh<\/code>。<br\/>/u);
  assert.match(html, /<em>试用<\/em> <del>旧码<\/del>/u);
  assert.match(html, /<blockquote><p>已确认 &amp; 保存<\/p><\/blockquote>/u);
  assert.ok(html.includes("<hr/>"));
});

test("嵌套列表、任务和表格保留结构，任务标记不可操作", () => {
  const html = render(
    "3. 主项\n   - 子项\n\n- [x] 完成\n- [ ] 待办\n\n| 名称 | 数量 |\n| --- | ---: |\n| **知年** | 2 |",
  );
  assert.match(html, /<ol start="3"><li>主项<ul><li>子项<\/li><\/ul>/u);
  assert.match(render("0. 开始"), /<ol start="0">/u);
  assert.ok(html.includes("☑ 完成") && html.includes("☐ 待办"));
  assert.ok(!html.includes("<input"));
  assert.match(html, /<table><thead><tr><th[^>]*>名称<\/th>/u);
  assert.match(html, /<td[^>]*><strong>知年<\/strong><\/td>/u);
});

test("只有引用定义时也能读到原文", () => {
  const text = "[资料]: https://example.invalid/source";
  assert.ok(render(text).includes(text));
});

// 高亮允许加入 span，去掉这些标记后还要逐字核对原文。
function codeBody(html) {
  return html
    .match(/<code>([\s\S]*?)<\/code>/u)?.[1]
    ?.replace(/<\/?span[^>]*>/gu, "");
}

test("代码保持原样，未闭合围栏也不解析其中的标签和强调", () => {
  const html = render("```ts\nconst value = a < b;\n  **原样**\n<img src=x>");
  assert.equal(
    codeBody(html),
    "const value = a &lt; b;\n  **原样**\n&lt;img src=x&gt;",
  );
  assert.doesNotMatch(html, /<(?:img|strong)\b/u);
});

test("按围栏首个语言标记高亮，兼容别名、大小写和额外说明", () => {
  for (const [lang, code, token] of [
    ["TS title=example.ts", "const x: number = 42", "keyword"],
    ["py", "def hello():\n    return 42", "keyword"],
    ["go", "func main() {}", "keyword"],
    ["json", '{"ok":true}', "attr"],
    ["sql", "SELECT name FROM items", "keyword"],
    ["powershell", "Get-ChildItem -Path .", "built_in"],
  ]) {
    const html = render("~~~" + lang + "\n" + code + "\n~~~");
    assert.ok(html.includes('class="hljs-' + token + '"'), lang);
    assert.equal(codeBody(html), code.replaceAll('"', "&quot;"));
    assert.ok(!html.includes("example.ts"));
  }
  assert.doesNotMatch(render("`const x = 1`"), /hljs-/u);
});

test("HTML 语法只着色，无语言、未知标记和大代码块保留文本", () => {
  const code =
    '<img src="https://example.invalid/image"><script>alert(1)</script>';
  const html = render("```html\n" + code + "\n```");
  assert.match(html, /hljs-tag/u);
  assert.doesNotMatch(html, /<(?:img|script)\b/u);
  for (const lang of ["", "made-up", "constructor", "__proto__", 'js"<img>']) {
    const raw = render("```" + lang + "\n" + code + "\n```");
    assert.doesNotMatch(raw, /hljs-|<(?:img|script)\b/u);
    assert.equal(codeBody(raw), codeBody(html));
  }
  const large = "const x = 1;\n".repeat(3000);
  const body = render("~~~js\n" + large + "~~~");
  assert.doesNotMatch(body, /hljs-/u);
  assert.equal(codeBody(body), large.trimEnd());
});

test("HTML、链接、引用式图片和自动链接只产生可读文本", () => {
  const html = render(
    '[看这里](https://example.invalid/a) ![图例][pic] <https://example.invalid>\n\n[pic]: https://example.invalid/track\n\n<img src="https://example.invalid/a">\n\n<script>test()</script>',
  );
  assert.doesNotMatch(
    html,
    /<(?:a|img|script|iframe|link|form|input)\b|\shref=/u,
  );
  assert.ok(
    html.includes("看这里") && html.includes("https://example.invalid/a"),
  );
  assert.ok(html.includes("图例") && html.includes("&lt;script&gt;"));
});
