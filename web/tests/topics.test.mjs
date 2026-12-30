/** 领域与标签按笔记计数，不从文本相似性推测归属或合并同名文件。 */
import test from "node:test";
import assert from "node:assert/strict";
import { topics, choiceText } from "../src/archive/topics.ts";

function note(path, domain, tags = [], title = "TCP 连接管理", aliases = []) {
  return { path, properties: { title, aliases, domain, tags } };
}
const a = note("网络/a.md", "网络", ["TCP", "超时"], undefined, ["连接关闭"]);
const b = note("网络/b.md", "网络", ["TCP/IP", "超时"], "DNS");
const c = note("习题/a.md", "习题", ["TCP"]);
const free = note("草稿.md", undefined, ["tcp"]);
const named = note("特殊.md", "未分类");
const notes = [b, c, a, free, named];

test("只读领域按实际字段计数，无领域和同名字段分别可达", () => {
  const copy = structuredClone(notes);
  const result = topics(notes, "");
  assert.equal(result.domains.get("网络"), 2);
  assert.equal(result.domains.size, 4);
  assert.deepEqual(topics(notes, "", "").notes, [free]);
  assert.deepEqual(topics(notes, "", "未分类").notes, [named]);
  assert.deepEqual(notes, copy);
});

test("标签精确匹配，可和领域、别名、路径组合，外改后不沿用旧计数", () => {
  const result = topics(notes, "", "网络", "TCP");
  assert.deepEqual(result.notes, [a]);
  assert.equal(result.tags.get("超时"), 2);
  assert.equal(result.tags.get("TCP"), 1);
  assert.equal(result.tags.has("tcp"), false);
  assert.deepEqual(topics(notes, " 关闭 ", "网络", "超时").notes, [a]);
  assert.deepEqual(topics(notes, "A.md", undefined, "TCP").notes, [a, c]);
  assert.deepEqual(topics(notes, "DNS", "网络", "TCP").notes, []);
  assert.deepEqual(topics([b], "", "网络", "TCP").notes, []);
  assert.deepEqual(topics([c], "", "网络").notes, []);
});

test("标签过多时限制菜单长度，输入词后仍能到达末项", () => {
  const many = Array.from({ length: 200 }, (_, i) =>
    note(i + ".md", "笔记", ["标签" + i]),
  );
  assert.equal(topics(many, "").limited, true);
  assert.equal(topics(many, "").tags.size, 128);
  assert.equal(topics(many, "标签199").tags.get("标签199"), 1);
  assert.equal(topics(many, "", "笔记", "标签199").tags.get("标签199"), 1);
  assert.deepEqual(topics(many, "", "笔记", "标签199").notes, [many.at(-1)]);
});

test("许多相似标签中完整输入可选中末项，菜单不增长", () => {
  const many = Array.from({ length: 160 }, (_, i) =>
    note(i + ".md", "网络", ["报文" + i]),
  );
  const one = note("1.md", "网络", ["报文"]);
  const all = [...many, one];
  const result = topics(all, "报文");
  assert.equal(result.tags.size, 128);
  assert.equal(result.tags.get("报文"), 1);
  assert.deepEqual(topics(all, "报文", "网络", "报文").notes, [one]);
  assert.deepEqual([...topics([one], "连").tags], [["报文", 1]]);
});

test("原生菜单中空白、未分类和字面标记不会折叠成同一名称", () => {
  const inputs = [
    "",
    "未分类 · 无领域",
    '"未分类 · 无领域"',
    "A B",
    "A  B",
    "A\u00a0B",
    "A␣␣B",
    '"A␣␣B"',
    "A B ",
    " A B",
    "A\u200b B",
    "A\\u200b B",
  ];
  const labels = inputs.map((x) => choiceText(x).trim().replace(/ +/gu, " "));
  assert.equal(new Set(labels).size, inputs.length);
  assert.equal(choiceText("TCP 连接"), "TCP 连接");
});

test("完整输入包含空格的属性标签时菜单仍有准确选项", () => {
  const many = Array.from({ length: 150 }, (_, i) =>
    note(i + ".md", "网络", ["报文" + i]),
  );
  const special = note("末尾.md", "网络", [" 报文 "]);
  const all = [...many, special, note("另一份.md", "网络", ["报文"])];
  const result = topics(all, " 报文 ");
  assert.equal(result.tags.get(" 报文 "), 1);
  assert.deepEqual(topics(all, " 报文 ", "网络", " 报文 ").notes, [special]);
});

test("检索标题时不为不存在的同名标签挤掉末个有效选项", () => {
  const notes = Array.from({ length: 128 }, (_, i) =>
    note(i + ".md", "文库", ["T" + i], "书"),
  );
  const result = topics(notes, "书");
  assert.equal(result.tags.size, 128);
  assert.equal(result.tags.get("T127"), 1);
  assert.equal(result.limited, false);
  const more = topics([...notes, note("加.md", "文库", ["T128"], "书")], "书");
  assert.equal(more.limited, true);
});
