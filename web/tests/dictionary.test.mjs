/** 只用临时查词凭据复查原结果，不能在失权时继续展示部分旧内容。 */
import test from "node:test";
import assert from "node:assert/strict";
import {
  dictionary,
  localQuestion,
  follows,
  uniqueFocus,
} from "../src/chat/dictionary.ts";

const session = "a".repeat(64),
  intake = "c".repeat(64),
  ref = "b".repeat(64);
const head = { identity: "d".repeat(64), revision: 5 };
const counts = {
  words: 1,
  phrases: 1,
  excludedWords: 0,
  excludedPhrases: 0,
  pending: 0,
  held: 1,
  rejected: 0,
  adopted: 1,
};
const candidate = {
  mode: "sample",
  kind: "phrase",
  text: "PostgreSQL",
  source: "PostgreSQL",
  field: 2,
  code: "znpg",
  original: "znpg",
  state: "held",
  batch: "e".repeat(64),
  item: 2,
  against: 1,
  polyphonic: "",
  ref,
  relations: [
    {
      reason: "shortcut",
      line: 1,
      text: "知年评估",
      code: "znpg",
      candidate: false,
    },
  ],
};
const base = {
  session,
  intake,
  head,
  version: 2,
  action: "find",
  status: "ok",
  partial: false,
  counts,
  check: ref + ".YWJj",
  entries: [],
  candidates: [candidate],
  conflicts: [],
};
function parse(overrides) {
  return dictionary({ ...base, ...overrides }, session, head);
}
test("对话查询按会话、权限、来源和唯一对象复核", () => {
  const answer = parse({});
  assert.equal(uniqueFocus(answer), ref);
  assert.equal(answer.candidates[0].relations[0].reason, "shortcut");
  assert.equal(
    uniqueFocus(
      parse({
        candidates: [candidate, { ...candidate, batch: ref, ref: intake }],
      }),
    ),
    "",
  );
  for (const value of [
    { session: intake },
    { head: { ...head, revision: 6 } },
    { status: "unreadable" },
    { check: "丢失" },
    { candidates: [candidate, candidate] },
    { candidates: [{ ...candidate, source: "另一条" }] },
    { candidates: [{ ...candidate, against: 0 }] },
    { candidates: [{ ...candidate, ticket: "伪造" }] },
  ]) {
    assert.throws(() => parse(value));
  }
});
test("明确查词、改码与追问优先提示本机处理", () => {
  for (const text of [
    "我的词典现在怎么样？",
    "有没有 PostgreSQL？上次为什么没采用？",
    "查看暂缓",
    "比较第 1 版和第 2 版",
    "它的出处",
    "帮我导出最新版。",
    "把它改成 pgsql，加进词典。",
    "把刚才的短码改成 pgdb。",
    "现在呢？",
    "把知年的词面改成知春",
    "继续审阅 PostgreSQL",
    "重新选用 知年",
    "复制它",
    "把这条改成 pgdb",
    "把刚才那条改成 pgdb",
    "把知年的名称换为知春",
    "有哪些冲突",
  ])
    assert.equal(localQuestion(text), true);
  for (const text of ["只回复收到", "上一次说了什么？", "停止"])
    assert.equal(localQuestion(text), false);
});

test("查词典模式只为出处追问带上指向，不能把改码句当作编辑", () => {
  assert.ok(follows("它的出处", true));
  assert.ok(follows("上次为什么没采用？", true));
  assert.ok(!follows("麻烦把刚查到的那条短码换成 pgdb", true));
  assert.ok(!follows("把它改成 pgdb", true));
});

test("指代只限本次确已选中的对象，不把同名前缀当作它", () => {
  for (const text of [
    "麻烦把刚查到的那条短码换成 pgdb",
    "刚那条的简码我想换一个，就用 pgdb 吧",
    "把刚查到的那条的短码换成 pgdb，加进词典。",
    "把刚才找到的那一条 的简码改为「pgdb」, 加进词典",
    "请把这条建议的简码设为 pgdb",
    "帮我把上面那条的短码调整为 pgdb",
    "请帮我将刚刚找到的那一条的简码调整为「pgdb」，谢谢！",
    "劳驾，给刚才选中的这个词条换一下简码，就用 pgdb。",
    "短码改成 pgdb",
    "继续审阅这条建议",
    "排除这一条",
    "把这条改成 pgdb",
    "恢复使用 刚才那条。",
    "把刚才的短码改成 pgdb。",
    "把上面那条的词面改成知春",
  ])
    assert.ok(follows(text));
  for (const text of [
    "查短码 znpg",
    "短码 znpg",
    "把希望的短码换成 pgdb",
    "把「上面那条」的短码换成 pgdb，加进词典",
    "把刚查到的那条线路的短码换成 pgdb",
    "不要把它的短码改成 pgdb",
    "短码改成 pgdb 或 pgdc",
    "把它的短码改成 pgdb 然后导出",
    "排除 这条线路",
    "把它们的名称换为知春",
    "恢复 刚才的笔记",
    "比较第 1 版和第 2 版",
  ])
    assert.ok(!follows(text));
});
