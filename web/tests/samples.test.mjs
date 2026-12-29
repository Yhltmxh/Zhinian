import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import {
  initialQuery,
  sampleView,
  withLevel,
  excludeConversation,
  categoryName,
  editTarget,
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
  const query = { ...initialQuery(head), mode: "recommend", count: 1 };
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

test("推荐须按给出的可选顺序逐个会话入选，不得漏选、跳过或换到低排位的版本", async () => {
  const { value, query } = fixture();
  await assert.rejects(sampleView(value, { ...query, count: 2 }));
  const both = structuredClone(value);
  const second = both.rows[2];
  second.level = 2;
  both.items.push({ ...both.items[0], id: second.id, ref: second.ref });
  both.items.sort((a, b) => (a.id < b.id ? -1 : 1));
  both.digest = sha("local-sample-v1\0" + JSON.stringify([head, both.items]));
  assert.equal(
    (await sampleView(both, { ...query, count: 5 })).items.length,
    2,
  );
  for (const i of [1, 2]) {
    const swapped = structuredClone(value);
    const [first] = swapped.rows.splice(i, 1);
    swapped.rows.unshift(first);
    await assert.rejects(sampleView(swapped, query));
  }
  value.rows[0].level = 1;
  value.items = [];
  value.digest = "";
  await assert.rejects(sampleView(value, query));
  for (const r of value.rows) {
    r.state = "branch";
    r.characters = 0;
  }
  assert.equal((await sampleView(value, query)).items.length, 0);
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

test("六种持久范围都要核对实际匹配数和命中行，直接受限和同会话其他版均不能入批", async () => {
  for (const by of [
    "source",
    "collection",
    "conversation",
    "project",
    "manual",
    "domain",
  ]) {
    const { value, query } = fixture();
    const sample = value.rows[1];
    sample.state = "only";
    sample.characters = 0;
    const limit = {
      id: "G" + "3".repeat(64),
      by,
      source: by === "domain" ? "" : "chatgpt",
      collection: ["domain", "source"].includes(by) ? "" : "set-3",
      matches: by === "conversation" ? 2 : 3,
      example: sample.id,
    };
    value.rules = [limit];
    await assert.rejects(sampleView(value, query), undefined, by);
    value.items = [];
    value.digest = "";
    for (const row of value.rows.slice(0, limit.matches)) {
      row.level = 1;
      row.state = "only";
      row.characters = 0;
    }
    await sampleView(value, { ...query, mode: "manual" });
    limit.matches--;
    await assert.rejects(sampleView(value, query));
  }
  const { value, query } = fixture();
  value.rows[1].sourceId = "5".repeat(64);
  value.rows[1].state = "only";
  value.rows[1].characters = 0;
  value.rules = [
    {
      id: "G" + "3".repeat(64),
      by: "project",
      source: "chatgpt",
      collection: "set-3",
      matches: 1,
      example: value.rows[1].id,
    },
  ];
  await assert.rejects(sampleView(value, query));
});

test("设限、解除和不同归属使用独立重交键，不保留名称原文", async () => {
  const id = "b".repeat(64);
  const cmd = { kind: "category", id, project: "本地", domain: "工程" };
  const key = await editTarget(cmd);
  assert.match(key, /^[\da-f]{64}$/u);
  assert.equal(key, await editTarget({ ...cmd }));
  for (const x of [
    { ...cmd, domain: "设计" },
    { kind: "restrict", id, by: "source" },
    { kind: "remove", grant: "G" + id },
  ])
    assert.notEqual(await editTarget(x), key);
});
