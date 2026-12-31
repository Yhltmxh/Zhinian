/** 校验出处映射与核对状态，页面不自行生成词表冲突。 */
import assert from "node:assert/strict";
import test from "node:test";
import { candidates, codePoints } from "../src/ime/candidates.ts";

const head = { identity: "f".repeat(64), revision: 4 };
const read = "G" + "1".repeat(64),
  grant = "G" + "2".repeat(64),
  use = "G" + "3".repeat(64);
const status = {
  head,
  grants: [
    { id: read, source: "markdown", collection: "vault" },
    { id: grant, source: "ime", action: "read", imeVersion: 1 },
    { id: use, source: "ime-note", collection: "tag" },
  ],
};
const selection = {
  note: "5".repeat(64),
  read,
  fields: [{ id: "a".repeat(64), grant: use }],
};
const opts = [
  { id: selection.fields[0].id, grant: use, kind: "tag", text: "PostgreSQL" },
];
const against = { version: 1, read: grant };
const q = {
  selection,
  mode: "local",
  pick: { start: 1, end: 10, kind: "phrase" },
  against,
  codes: ["znpg"],
};
const conflict = {
  line: 1,
  reason: "shortcut",
  candidate: false,
  text: "知年评估",
  code: "znpg",
};
const item = {
  field: 1,
  kind: "phrase",
  source: "PostgreSQL",
  text: "PostgreSQL",
  original: "",
  code: "znpg",
  polyphonic: "",
  relations: [conflict],
};
const result = {
  head,
  selection,
  pick: q.pick,
  mode: "local",
  id: "9".repeat(64),
  against,
  compared: true,
  items: [item],
};

test("按码点映射浏览器选区，禁止截断代理对或使用空片段", () => {
  assert.deepEqual(codePoints("🙂重庆银行接口", 2, 6), { start: 2, end: 5 });
  for (const [a, b] of [
    [1, 2],
    [0, 1],
    [0, 0],
    [-1, 1],
    [2, 99],
    [2, 1],
  ])
    assert.equal(codePoints("🙂重庆", a, b), null);
});

test("核对候选、来源、读权、编码及对照版，不能把未读取的词表说成无冲突", () => {
  const v = candidates(result, q, opts, status);
  assert.deepEqual(v.items[0], item);
  const invalid = [
    { head: { ...head, revision: 5 } },
    { id: "伪造" },
    { mode: "sample" },
    { compared: false },
    { against: { version: 1, read: "" } },
    { items: [] },
    ...[
      { field: 2 },
      { kind: "config" },
      { original: "偷偷改码" },
      { code: "znpq" },
      { text: "SQL" },
      { source: "别的来源" },
      { selected: true },
      { relations: [{ ...conflict, reason: "none" }] },
      { relations: [{ ...conflict, candidate: true }] },
    ].map((x) => ({ items: [{ ...item, ...x }] })),
  ];
  for (const bad of invalid)
    assert.throws(() => candidates({ ...result, ...bad }, q, opts, status));
  assert.throws(() =>
    candidates(result, q, opts, { head, grants: status.grants.slice(0, 1) }),
  );
  const unknown = { version: 1, read: "" };
  assert.throws(() =>
    candidates(
      { ...result, against: unknown, compared: false },
      { ...q, against: unknown },
      opts,
      status,
    ),
  );
});

test("同文不同字段号或不同选区的旧响应不能当成本次结果", () => {
  const other = { ...opts[0], id: "d".repeat(64) };
  const here = { ...selection, fields: [{ id: other.id, grant: use }] };
  assert.throws(() =>
    candidates(result, { ...q, selection: here }, [other], status),
  );
  assert.throws(() =>
    candidates(
      { ...result, selection: { ...selection, note: "d".repeat(64) } },
      q,
      opts,
      status,
    ),
  );
  assert.throws(() =>
    candidates({ ...result, pick: { ...q.pick, start: 2 } }, q, opts, status),
  );
});

test("尚无保存版时拒绝历史行，拼音提示只能引用词里的单字", () => {
  const empty = { version: 0, read: "" };
  assert.throws(() =>
    candidates(
      { ...result, against: empty },
      { ...q, against: empty },
      opts,
      status,
    ),
  );
  assert.throws(() =>
    candidates(
      { ...result, items: [{ ...item, polyphonic: "P" }] },
      q,
      opts,
      status,
    ),
  );
  const word = {
    ...item,
    source: "重庆银行",
    text: "重庆银行",
    kind: "word",
    code: "chong qing yin hang",
    relations: [],
  };
  const pick = { start: 1, end: 4, kind: "word" };
  const query = { ...q, pick, codes: [word.code] };
  const fields = [{ ...opts[0], kind: "title", text: word.text }];
  for (const polyphonic of ["未知", "乐", "行、行", "重、"]) {
    assert.throws(() =>
      candidates(
        { ...result, pick, items: [{ ...word, polyphonic }] },
        query,
        fields,
        status,
      ),
    );
  }
  assert.equal(
    candidates(
      { ...result, pick, items: [{ ...word, polyphonic: "重、行" }] },
      query,
      fields,
      status,
    ).items.length,
    1,
  );
});
