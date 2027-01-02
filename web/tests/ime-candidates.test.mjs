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
  state: "pending",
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
  saved: false,
  interrupted: false,
  revision: 0,
  read: "",
  store: "",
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

const store = "G" + "6".repeat(64),
  resultRead = "G" + "7".repeat(64);
const savedStatus = {
  head: { ...head, revision: 6 },
  grants: [
    ...status.grants,
    ...[store, resultRead].map((id, i) => ({
      id,
      source: "ime-result",
      collection: "local",
      action: i ? "read" : "store",
    })),
  ],
};
const held = { ...item, state: "held" };
const paused = {
  ...result,
  head: savedStatus.head,
  read: resultRead,
  store,
  saved: true,
  revision: 1,
  items: [held],
};
const ticket = "a".repeat(64) + ".ZHJhd3M";
test("保存和读取结果分别核对，未获阅读许可或保存中断时不得带回原建议", () => {
  for (const incomplete of [
    { ...result, saved: true, store },
    { ...result, interrupted: true },
  ]) {
    const value = { ...incomplete, items: [], head: savedStatus.head };
    const shown = candidates(value, q, opts, savedStatus);
    assert.equal(shown.saved, value.saved);
    assert.equal(shown.interrupted, value.interrupted);
    assert.throws(() =>
      candidates({ ...value, items: [item] }, q, opts, savedStatus),
    );
  }
});
test("候选决定与临时票必须同时符合批次许可、状态和冲突", () => {
  const review = candidates(paused, q, opts, savedStatus);
  assert.equal(review.revision, 1);
  assert.equal(review.read, resultRead);
  assert.equal(review.items[0].state, "held");
  const pending = { ...item, ticket, relations: [] };
  const offer = { ...paused, items: [pending] };
  assert.equal(candidates(offer, q, opts, savedStatus).items[0].ticket, ticket);
  for (const bad of [
    { read: store },
    { store: resultRead },
    { store: "" },
    { saved: false },
    { interrupted: true },
    { revision: -1 },
    ...[
      { ticket: "伪造" },
      { state: "rejected" },
      { state: "held" },
      { state: "accepted" },
      { state: "adopted", version: 1 },
      { version: 1 },
      { relations: [conflict] },
    ].map((x) => ({ items: [{ ...pending, ...x }] })),
  ])
    assert.throws(() => candidates({ ...offer, ...bad }, q, opts, savedStatus));
  for (const state of ["rejected", "adopted"]) {
    const decided = {
      ...item,
      state,
      ...(state === "adopted" ? { version: 1 } : {}),
    };
    const data = { ...paused, items: [decided] };
    assert.equal(candidates(data, q, opts, savedStatus).items[0].state, state);
    assert.throws(() =>
      candidates({ ...data, revision: 0 }, q, opts, savedStatus),
    );
  }
  assert.throws(() =>
    candidates(
      { ...paused, items: [{ ...item, state: "adopted", version: 2 }] },
      q,
      opts,
      savedStatus,
    ),
  );
  assert.throws(() =>
    candidates({ ...result, items: [pending] }, q, opts, status),
  );
});

test("恢复审阅只提交引用和原修订，丢回执时不重发也不伪造成功", async (t) => {
  const { decideReview } = await import("../src/ime/review.ts");
  const shown = candidates(paused, q, opts, savedStatus);
  const calls = [];
  t.mock.method(globalThis, "fetch", async (path, init) => {
    calls.push({ path, cmd: JSON.parse(init.body) });
    return Response.json({ requestKey: "f".repeat(32), revision: 2 });
  });
  await assert.rejects(
    decideReview(
      "test",
      savedStatus,
      q,
      opts,
      shown,
      { item: 1, choice: "resume" },
      () => true,
      AbortSignal.timeout(2000),
    ),
  );
  assert.equal(calls.length, 1);
  assert.equal(calls[0].path, "/api/ime/review");
  assert.deepEqual(Object.keys(calls[0].cmd).sort(), [
    "choice",
    "id",
    "item",
    "mode",
    "pick",
    "read",
    "requestKey",
    "revision",
    "selection",
    "store",
  ]);
  assert.equal(calls[0].cmd.revision, 1);
  assert.ok(!/PostgreSQL|znpg/u.test(JSON.stringify(calls)));
});

test("离线回答和修改保留原签收号，不能切换为直接样本", async () => {
  const { reviewInput } = await import("../src/ime/review.ts");
  const task = "7".repeat(64);
  const query = { mode: "offline", task, selection, against, codes: ["znpg"] };
  const input = { mode: "offline", task, selection };
  const raw = { ...result, ...input };
  delete raw.pick;
  assert.deepEqual(reviewInput(query), input);
  assert.equal(candidates(raw, query, opts, status).mode, "offline");
  assert.throws(() =>
    candidates({ ...raw, task: "b".repeat(64) }, query, opts, status),
  );
  assert.throws(() =>
    candidates(
      { ...raw, mode: "sample" },
      { mode: "sample", selection, against },
      opts,
      status,
    ),
  );
});

test("词条暂存须有对应用途和期限，保存前不能显示条数或原建议", () => {
  const task = "7".repeat(64);
  const query = { mode: "offline", task, selection, against };
  const stagedUntil = Math.floor(Date.now() / 1000) + 600;
  const permit = {
    action: "store",
    source: "model-response",
    id: "G" + "8".repeat(64),
    collection: "dictionary.suggest",
    count: 1,
    expires: stagedUntil,
  };
  const checked = { ...status, grants: [...status.grants, permit] };
  const pending = { ...result, ...query, stagedUntil, items: [] };
  delete pending.pick;
  assert.equal(
    candidates(pending, query, opts, checked).stagedUntil,
    stagedUntil,
  );
  for (const change of [
    { stagedUntil: 0 },
    { stagedUntil: stagedUntil + 1 },
    { stagedUntil: "soon" },
    { saved: true },
    { items: [item] },
  ])
    assert.throws(() =>
      candidates({ ...pending, ...change }, query, opts, checked),
    );
  assert.throws(() => candidates(pending, query, opts, status));
  assert.throws(() => candidates({ ...result, stagedUntil }, q, opts, checked));
});
