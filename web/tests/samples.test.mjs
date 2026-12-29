import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import {
  initialQuery,
  sampleView,
  withLevel,
  excludeConversation,
  categoryName,
} from "../src/archive/samples.ts";

const sha = (input) => createHash("sha256").update(input).digest("hex");
const head = { identity: "e".repeat(64), revision: 7 };
const make = (title, key, version) => {
  const ref = {
    source: "chatgpt",
    collection: "set-3",
    id: "C" + key.repeat(64),
    version: version.repeat(64),
  };
  return {
    id: sha("catalog\0" + head.identity + sha(ref.id + ref.version)),
    ref,
    title,
    created: "2025-03-01T12:00:00+08:00",
    category: { project: "手动项目", domain: "工程" },
    sourceProject: "来源项目",
    sourceId: "1".repeat(64),
    project: "c".repeat(64),
    state: "ready",
    characters: 24,
    hit: false,
    level: 1,
  };
};
function fixture() {
  const rows = [
    make("甲", "1", "a"),
    make("甲（追加）", "1", "b"),
    make("乙", "2", "c"),
  ];
  const x = rows[0];
  x.level = 2;
  const items = [
    { id: x.id, level: 2, ref: x.ref, path: "d".repeat(64), step: "summary" },
  ];
  const digest = sha("local-sample-v1\0" + JSON.stringify([head, items]));
  const value = {
    head: { ...head },
    rows,
    items,
    rules: [],
    digest,
    checked: false,
    locked: 1,
    unavailable: 0,
    isolated: 0,
  };
  const query = { ...initialQuery(head), mode: "recommend" };
  return { value, query };
}

test("可核实本地范围，手选切版本会换出旧版，临时排除按整个会话", async () => {
  const { value, query } = fixture();
  const s = await sampleView(value, query);
  assert.equal(s.items.length, 1);
  const q = withLevel(query, s, s.rows[1], 3);
  assert.equal(q.mode, "manual");
  assert.deepEqual(q.selected, [{ id: s.rows[1].id, level: 3 }]);
  assert.equal(q.check, "");
  const empty = excludeConversation(query, s, s.rows[1].ref.id);
  assert.deepEqual(empty.selected, []);
  assert.deepEqual(empty.excluded, [s.rows[0].ref.id]);
  assert.equal(empty.mode, "manual");
  assert.deepEqual(withLevel(query, s, s.rows[0], 1).selected, []);
  assert.equal(initialQuery(head).mode, "manual");
  const check = { ...withLevel(query, s, s.rows[0], 2), check: s.digest };
  await assert.rejects(sampleView(value, check));
  value.checked = true;
  assert.equal((await sampleView(value, check)).digest, check.check);
  await assert.rejects(sampleView(value, { ...check, selected: [] }));
  await assert.rejects(sampleView(value, { ...check, check: "c".repeat(64) }));
});

test("拒绝错修订、错版本、夹带步骤、伪造编号、失真摘要和只归档项入选", async () => {
  for (const mutate of [
    (x) => x.head.revision++,
    (x) => (x.head.identity = "a".repeat(64)),
    (x) => (x.rows[0].state = "only"),
    (x) => (x.rows[0].id = "d".repeat(64)),
    (x) => (x.items[0].ref = { ...x.items[0].ref, version: "9".repeat(64) }),
    (x) => (x.items[0].path = "8".repeat(64)),
    (x) => (x.items[0].step = "topic"),
    (x) => (x.items[0].level = 3),
    (x) => x.items.push(x.items[0]),
    (x) => (x.items[0].text = "不应外发"),
    (x) => (x.rows[0].title = null),
    (x) => (x.digest = "0".repeat(64)),
    (x) => (x.rows[0].created = "2025-02-30T00:00:00Z"),
    (x) => (x.rows[1].state = "unknown"),
    (x) => (x.rows[0].category.domain = "手动\u200b"),
    (x) => (x.rows[1].level = 3),
    (x) => x.rows.push(x.rows[0]),
    (x) => (x.rows[0].sourceId = ""),
    (x) =>
      x.rules.push({
        id: "G" + "0".repeat(64),
        by: "project",
        example: "",
        matches: 2,
        source: "chatgpt",
        collection: "set-3",
      }),
    (x) => (x.unavailable = -1),
    (x) => (x.checked = true),
  ]) {
    const { value, query } = fixture();
    mutate(value);
    await assert.rejects(sampleView(value, query), undefined, String(mutate));
  }
});

test("未选的版本不进入核对摘要，无读权的规则既不含名称也不指向错误示例", async () => {
  const { value, query } = fixture();
  value.items = [];
  value.digest = "";
  value.rows[0].level = 1;
  const r = {
    id: "G" + "0".repeat(64),
    by: "domain",
    source: "",
    collection: "",
    example: "",
    matches: 0,
  };
  value.rules = [r];
  const parsed = await sampleView(value, { ...query, mode: "manual" });
  assert.equal(parsed.rules[0].example, "");
  assert.equal(parsed.digest, "");
  r.example = value.rows[0].id;
  r.matches = 1;
  await assert.rejects(sampleView(value, query));
  r.matches = 0;
  r.example = "";
  r.domain = "未读领域";
  await assert.rejects(sampleView(value, query));
});

test("分类只接受显式清空或可辨认名称", () => {
  for (const bad of [
    " 领域",
    "领域 ",
    "私\u2800",
    "域\u200b",
    "\ufeff",
    "\u0301",
    "混\n淆",
    "\u202e方向",
    "变\ufe0f",
    "长".repeat(129),
  ])
    assert.equal(categoryName(bad), false);
  for (const text of ["", "工程讨论", "项目 A", "🎲".repeat(128)])
    assert.equal(categoryName(text), true);
});
