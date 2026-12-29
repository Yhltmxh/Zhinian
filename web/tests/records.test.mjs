/** 归档页在显示前核对阅读编号、角色、原话和原始位置。 */
import test from "node:test";
import assert from "node:assert/strict";
import { catalog, original, leaves, pathTo } from "../src/archive/records.ts";

const id = "a".repeat(64);
const jobId = "J" + "c".repeat(64);
const locked = {
  id,
  jobId,
  number: 1,
  submitted: "2026-12-20T09:34:56Z",
  state: "locked",
};
const ref = {
  source: "example",
  collection: "sample",
  id: "C" + "b".repeat(64),
  version: "d".repeat(64),
};
const opened = {
  ref,
  relation: "initial",
  ...locked,
  state: "available",
  readGrant: "G" + "c".repeat(64),
  title: "合成资料",
  messages: 2,
};
const first = {
  key: "1",
  parent: "",
  position: 1,
  role: "unknown",
  text: "  保留空白\n",
  at: "",
};
const next = {
  key: "2",
  parent: "1",
  position: 2,
  role: "user",
  text: "文字 <img>",
  at: "2026-04-13T15:03:45+08:00",
};
const input = {
  source: "example",
  collection: "sample",
  title: "合成资料",
  location: "局部位置",
  key: "合成键",
  messages: [first, next],
};
const initial = (messages) =>
  messages.map((m) => ({
    version: m.position.toString().repeat(64),
    change: "original",
  }));
const data = {
  id,
  ref,
  input,
  relation: "initial",
  marks: initial(input.messages),
  path: "example/" + ref.id + "/对话.md",
};

test("未读清单不含敏感字段，异常记录与可读会话分开", () => {
  for (const row of [
    locked,
    opened,
    { ...locked, state: "unavailable", readGrant: opened.readGrant },
  ]) {
    const value = { rows: [row], isolated: 2 };
    assert.deepEqual(catalog(value), value);
  }
  for (const row of [
    { ...locked, id: "x" },
    { ...locked, number: 0 },
    { ...locked, state: "unset" },
    { ...locked, jobId: "bad" },
    { ...locked, title: "secret" },
    { ...locked, messages: 1 },
    { ...locked, body: "secret" },
    { ...opened, title: " " },
    { ...opened, messages: 0 },
    { ...opened, readGrant: "missing" },
    { ...locked, readGrant: opened.readGrant },
  ])
    assert.throws(() => catalog({ rows: [row], isolated: 0 }), /格式/);
  assert.throws(() => catalog({ rows: [opened, locked], isolated: 0 }), /格式/);
});

test("详情必须属于所选版本，原始话语、缩进、时区和未知角色均保留", () => {
  assert.deepEqual(original(data, opened), data);
  assert.throws(() => original(data, locked), /格式/);
  for (const value of [
    { ...data, id: "b".repeat(64) },
    { ...data, path: "example/../private/x" },
    { ...data, ref: { ...ref, source: "other" } },
    { ...data, input: { ...input, messages: [first] } },
    { ...data, input: { ...input, title: "其他记录" } },
    ...[
      { role: "自称用户" },
      { parent: "错误" },
      { position: 1 },
      { key: "1" },
      { text: " " },
      { at: "2026-02-30T12:34:56Z" },
      { at: "2026-01-31T12:00:00+25:01" },
    ].map((x) => ({
      ...data,
      input: { ...input, messages: [first, { ...next, ...x }] },
    })),
  ])
    assert.throws(() => original(value, opened), /格式/);
});

test("ChatGPT 的项目和会话开始时间属于已授权原文，集合与路径必须对应", () => {
  const origin = { source: "chatgpt", collection: "set-9999" };
  const chat = {
    ...data,
    ref: { ...ref, ...origin },
    input: {
      ...input,
      ...origin,
      created: next.at,
      projectKey: "p1",
      projectName: "演练",
    },
    path: "chatgpt/" + ref.id + "/对话.md",
  };
  const selected = { ...opened, ref: chat.ref };
  assert.deepEqual(original(chat, selected), chat);
  assert.throws(() => original(chat, opened), /格式/);
  for (const extra of [
    { projectKey: "" },
    { projectName: " " },
    { created: "2024-03-01T00:00:00" },
    { collection: "set-1" },
  ]) {
    assert.throws(
      () => original({ ...chat, input: { ...chat.input, ...extra } }, selected),
      /格式/,
    );
  }
  assert.throws(() => original({ ...chat, path: data.path }, selected), /格式/);
});

test("分叉只能沿父消息回溯，不能把互斥的选项合在一起", () => {
  const chat = { source: "chatgpt", collection: "set-1" };
  const alt = { ...next, position: 3, key: "alt", text: "我选 B" };
  const tree = {
    ...input,
    ...chat,
    messages: [first, next, alt],
    branch: { tip: "alt" },
  };
  const read = (source) =>
    original(
      {
        ...data,
        ref: { ...ref, ...chat },
        marks: initial(source.messages),
        input: source,
        path: "chatgpt/" + ref.id + "/对话.md",
      },
      { ...opened, ref: { ...ref, ...chat }, messages: source.messages.length },
    ).input;
  const saved = read(tree);
  assert.deepEqual(saved, tree);
  assert.deepEqual(leaves(saved.messages), [next, alt]);
  assert.deepEqual(pathTo(saved.messages, saved.branch.tip), [first, alt]);
  assert.deepEqual(pathTo(saved.messages, "2"), [first, next]);
  assert.deepEqual(pathTo(saved.messages, ""), []);
  const marker = { message: "1", relation: "parent", node: "missing" };
  const gap = {
    ...tree,
    messages: [first, next],
    branch: { tip: "", gaps: [marker] },
  };
  assert.deepEqual(read(gap), gap);
  for (const changes of [
    { branch: undefined },
    { branch: { tip: "1" } },
    { branch: { tip: "unknown" } },
    { branch: { tip: "alt", gaps: [marker] } },
    { branch: { tip: "", gaps: [{ ...marker, message: "alt" }] } },
    { branch: { tip: "", gaps: [{ ...marker, node: "" }] } },
    { branch: { tip: "", gaps: [{ ...marker, relation: "other" }] } },
    { messages: [first, { ...next, parent: "alt" }, alt] },
    { messages: [first, next, { ...alt, parent: "alt" }] },
    { messages: [first, next, { ...alt, parent: "missing" }] },
  ]) {
    assert.throws(() => read({ ...tree, ...changes }), /格式/);
  }
});

test("缺口处的已知末条只供核对，不能替换可核实的路径", () => {
  const chat = { source: "chatgpt", collection: "set-1" };
  const gaps = [{ message: "1", relation: "child", node: "lost" }];
  const read = (branch) =>
    original(
      {
        ...data,
        path: "chatgpt/" + ref.id + "/对话.md",
        ref: { ...ref, ...chat },
        input: { ...input, ...chat, branch },
      },
      { ...opened, ref: { ...ref, ...chat } },
    ).input.branch;
  const partial = { tip: "", declared: "2", gaps };
  assert.deepEqual(read(partial), partial);
  const lost = { message: "", relation: "current", node: "missing" };
  const missing = { tip: "", gaps: [...gaps, lost] };
  assert.deepEqual(read(missing), missing);
  assert.throws(() => read({ ...partial, gaps: [lost] }), /格式/);
  assert.throws(
    () => read({ tip: "", gaps: [lost, { ...lost, node: "other" }] }),
    /格式/,
  );
  for (const changes of [
    { declared: "absent" },
    { declared: "1" },
    { tip: "2" },
  ]) {
    assert.throws(() => read({ ...partial, ...changes }), /格式/);
  }
});

test("增量能直接定位原话，只有同会话的可读条目可用作比照", () => {
  const later = {
    ...opened,
    id: "5".repeat(64),
    ref: { ...ref, version: "6".repeat(64) },
    relation: "append",
    comparedTo: opened.id,
  };
  const catalogOf = (rows) => catalog({ rows, isolated: 0 }).rows;
  const basis = { ...opened, messages: 1 };
  assert.deepEqual(catalogOf([later, basis]), [later, basis]);
  assert.throws(() => catalogOf([later, opened]), /格式/);
  assert.throws(
    () => catalogOf([later, { ...basis, title: "改过的标题" }]),
    /格式/,
  );
  assert.throws(
    () =>
      catalogOf([
        { ...later, relation: "parallel" },
        { ...basis, relation: "parallel", comparedTo: later.id },
      ]),
    /格式/,
  );
  const { comparedTo, ...independent } = later;
  assert.deepEqual(catalogOf([independent, locked]), [independent, locked]);
  for (const rows of [
    [later, locked],
    [later],
    [later, { ...opened, ref: { ...ref, id: "C" + "f".repeat(64) } }],
    [later, { ...opened, ref: later.ref }],
    [{ ...independent, relation: "maybe" }],
    [{ ...locked, ref }],
    [{ ...opened, comparedTo: later.id }, independent],
  ])
    assert.throws(() => catalogOf(rows), /格式/);
  const same = { ...data.marks[0], change: "same" };
  const added = { ...data.marks[1], change: "added" };
  const detail = {
    ...data,
    id: later.id,
    ref: later.ref,
    relation: "append",
    marks: [same, added],
    path: "example/" + ref.id + "/V" + later.ref.version + ".md",
  };
  assert.deepEqual(original(detail, later, basis), detail);
  assert.throws(() => original(detail, later), /格式/);
  const expanded = {
    ...detail,
    input: {
      ...input,
      messages: [first, next, { ...next, key: "3", parent: "2", position: 3 }],
    },
    marks: [same, added, { ...added, version: "3".repeat(64) }],
  };
  assert.throws(
    () => original(expanded, { ...later, messages: 3 }, opened),
    /格式/,
  );
  assert.deepEqual(
    original(expanded, { ...independent, messages: 3 }),
    expanded,
  );
  for (const changes of [
    { ref },
    { path: data.path },
    { path: "example/" + ref.id + "/V" + ref.version + ".md" },
    { marks: [] },
    { marks: [same, { ...added, change: "revised" }] },
    { marks: [same, { ...added, version: "changed" }] },
    { marks: [same, { ...added, version: same.version }] },
    { marks: [added, same] },
    { marks: [same, { ...added, from: ref.version }] },
    { relation: "parallel" },
    { marks: initial(input.messages) },
  ])
    assert.throws(
      () => original({ ...detail, ...changes }, later, basis),
      /格式/,
    );
});

test("仅允许首份手动导出的精确快照缺少会话键", () => {
  const scope = { source: "chatgpt", collection: "set-5" };
  const noKey = {
    ...data,
    ref: { ...ref, ...scope },
    input: { ...input, ...scope, key: "" },
    path: "chatgpt/" + ref.id + "/对话.md",
  };
  const row = { ...opened, ref: noKey.ref };
  assert.deepEqual(original(noKey, row), noKey);
  assert.throws(
    () => original({ ...data, input: { ...input, key: "" } }, opened),
    /格式/,
  );
  assert.throws(
    () => original({ ...noKey, input: { ...noKey.input, key: " " } }, row),
    /格式/,
  );
  const later = {
    ...noKey,
    relation: "parallel",
    path: "chatgpt/" + ref.id + "/V" + ref.version + ".md",
    marks: noKey.marks.map((m) => ({ ...m, change: "same" })),
  };
  assert.throws(
    () => original(later, { ...row, relation: "parallel" }),
    /格式/,
  );
});

test("从笔记定位到这版某条消息，必须复核清单和消息版本", () => {
  const point = {
    conversation: ref.id,
    version: ref.version,
    position: 2,
    mark: data.marks[1].version,
  };
  assert.equal(
    original(data, opened, undefined, point).input.messages[1].key,
    "2",
  );
  for (const bad of [
    { conversation: "C" + id },
    { version: id },
    { position: 1 },
    { mark: id },
    { position: 0 },
    { position: 3 },
  ]) {
    assert.throws(() =>
      original(data, opened, undefined, { ...point, ...bad }),
    );
  }
});
