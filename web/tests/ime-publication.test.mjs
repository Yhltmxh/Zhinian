/** 预览的版本、选用行、目标、部署口径与回执必须始终属于原请求。 */
import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { expectedID } from "../src/permissions.ts";
import { request } from "../src/api.ts";
import { previewExport, submitExport } from "../src/ime/publication.ts";

const requestKey = "a".repeat(32);
const head = { identity: "5".repeat(64), revision: 14 };
const output = { version: 3, read: "G" + "3".repeat(64) };
const last = { version: 2, read: "G" + "2".repeat(64) };
const query = {
  requestKey,
  expectedIdentity: head.identity,
  expectedRevision: head.revision,
  revision: 3,
  output,
  target: "7".repeat(64),
  last: "E" + "2".repeat(64),
  mode: "checked",
  baseline: "E" + "1".repeat(64),
};
const id =
  "E" +
  createHash("sha256")
    .update("local\0ime-export\0" + requestKey)
    .digest("hex");

test("按原命令键查回词表签收，不能串到试跑或备份", async () => {
  assert.equal(await expectedID(query, "E"), id);
  for (const kind of ["J", "B", "G"])
    assert.notEqual((await expectedID(query, kind)).slice(1), id.slice(1));
});

test("目标拒绝与重建换目录分别提示，不展示后台原始信息", async (t) => {
  let reason = "";
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: reason, message: "私有" }, { status: 409 }),
  );
  for (const [code, pattern] of [
    ["ime_fresh", /重建.*独立空目录/],
    ["ime_target", /导出目录.*核对|核对.*导出目录/],
  ]) {
    reason = code;
    await assert.rejects(
      request("/api/ime/exports/preview", "test", query),
      (err) => pattern.test(err.message) && !err.message.includes("私有"),
    );
  }
});

const baseline = { version: 1, read: "G" + "1".repeat(64) };
const status = {
  head,
  grants: [output, last, baseline].map((v) => ({
    id: v.read,
    source: "ime",
    action: "read",
    imeVersion: v.version,
  })),
};
const before = {
  id: "6".repeat(32),
  kind: "word",
  text: "知年",
  code: "zhi nian",
  selected: true,
};
const after = {
  id: "4".repeat(32),
  kind: "phrase",
  text: "短句",
  code: "zn",
  selected: true,
};
const excluded = { ...before, selected: false };
const changes = {
  added: [after],
  removed: [before],
  unchanged: [],
  changed: [],
};
const dictionary =
  '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "3"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n';
const table =
  "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n";
// 导出预览只在 query.output 上给版本号，整表没有第二个版本字段。
const tables = {
  errors: [],
  notices: [],
  words: 0,
  phrases: 1,
  dictionary,
  table: table + "短句\tzn\t1\n",
};
const outputView = {
  ...tables,
  head,
  revision: 3,
  rows: [excluded, after],
  ...output,
};
const baseView = {
  ...tables,
  head,
  revision: 3,
  rows: [before],
  ...baseline,
  dictionary: dictionary.replace('"3"', '"1"') + "知年\tzhi nian\t100\n",
  words: 1,
  phrases: 0,
  table,
};
const preview = {
  ...tables,
  query,
  changes,
  id,
  lastVersion: 2,
  baselineVersion: 1,
  ticket: "9".repeat(64),
};
const selection = {
  target: query.target,
  revision: 3,
  output: { ...output, saved: "不随请求发送" },
  last: { ...last, id: query.last },
  mode: "checked",
  baseline: { ...baseline, id: query.baseline },
};

test("跳过中间部署时原始差异只对照所选回执，既要核对行也要核对两表", async (t) => {
  let calls = [];
  let patch = {};
  let current = true;
  t.mock.method(globalThis, "fetch", async (path, init) => {
    const body = JSON.parse(init.body);
    calls.push([path, body]);
    if (path === "/api/ime/open")
      return Response.json(body.version === 1 ? baseView : outputView);
    assert.equal(path, "/api/ime/exports/preview");
    assert.deepEqual({ ...body, requestKey }, query);
    const actual = await expectedID(body, "E");
    return Response.json({ ...preview, query: body, id: actual, ...patch });
  });
  const ask = () =>
    previewExport(
      "test",
      status,
      selection,
      () => current,
      new AbortController().signal,
    );
  const result = await ask();
  assert.deepEqual(result.changes, changes);
  assert.deepEqual(result.output, outputView);
  assert.equal(result.keep, false);
  assert.equal(result.ticket, preview.ticket);
  assert.equal(result.id, await expectedID(result.query, "E"));
  assert.deepEqual(
    calls.filter(([path]) => path.endsWith("/open")).map(([, v]) => v),
    [output, baseline],
  );
  for (patch of [
    { query },
    { id },
    { lastVersion: 1 },
    { baselineVersion: 2 },
    { ticket: "" },
    { dictionary: dictionary + "知年\tzhi nian\t100\n" },
    { changes: null },
    { changes: { ...changes, removed: [{ ...before, text: "过时" }] } },
    { changes: { ...changes, added: [{ ...after, id: before.id }] } },
    { changes: { ...changes, added: [{ ...after, text: "不同" }] } },
    { changes: { ...changes, added: [] } },
  ])
    await assert.rejects(ask(), /格式/);
  calls = [];
  current = false;
  await assert.rejects(ask(), /权限/);
  current = true;
  for (const item of [last, output, baseline]) {
    await assert.rejects(
      previewExport(
        "test",
        { ...status, grants: status.grants.filter((g) => g.id !== item.read) },
        selection,
        () => true,
        new AbortController().signal,
      ),
      /权限/,
    );
  }
  assert.equal(calls.length, 0);
});

test("首次和未知只交付完整内容，不能借用先前的差异或自动授予读权", async (t) => {
  for (const mode of ["first", "unknown"]) {
    let changed = false;
    const selected = { ...selection, mode, baseline: null };
    const mock = t.mock.method(globalThis, "fetch", async (path, init) => {
      const body = JSON.parse(init.body);
      if (path === "/api/ime/open") {
        assert.deepEqual(body, output);
        return Response.json(outputView);
      }
      assert.equal(path, "/api/ime/exports/preview");
      assert.deepEqual(
        { ...body, requestKey },
        { ...query, mode, baseline: "" },
      );
      const actual = await expectedID(body, "E");
      return Response.json({
        ...preview,
        id: actual,
        query: body,
        changes: changed ? changes : undefined,
        baselineVersion: 0,
      });
    });
    const ask = () =>
      previewExport(
        "test",
        status,
        selected,
        () => true,
        new AbortController().signal,
      );
    const result = await ask();
    assert.equal(result.changes, null);
    assert.equal(result.output.table, tables.table);
    changed = true;
    await assert.rejects(ask(), /格式/);
    mock.mock.restore();
  }
});

test("提交仅带用户刚核对的选择和许可。错误回执、冲突未确认和丢失响应均不重交", async (t) => {
  const value = {
    id,
    query,
    output: outputView,
    changes,
    keep: false,
    ticket: preview.ticket,
  };
  const now = "2026-12-30T04:01:01Z";
  const job = {
    id,
    version: 3,
    target: query.target,
    revision: 1,
    state: "queued",
    grant: "G" + "c".repeat(64),
    created: now,
    updated: now,
  };
  const calls = [];
  let answer = job;
  t.mock.method(globalThis, "fetch", async (path, init) => {
    calls.push([path, JSON.parse(init.body)]);
    if (!answer) throw new Error("网络断开");
    return Response.json(answer);
  });
  const send = (pending, keep) =>
    submitExport("test", pending, keep, new AbortController().signal);
  await assert.rejects(send({ ...value, keep: true }, false));
  await assert.rejects(send(value, true));
  assert.equal(calls.length, 0);
  assert.deepEqual(await send(value, false), job);
  assert.deepEqual(calls, [
    ["/api/ime/exports", { ...query, ticket: preview.ticket, keep: false }],
  ]);
  for (const patch of [
    { id: query.last },
    { version: 2 },
    { target: head.identity },
  ]) {
    answer = { ...job, ...patch };
    await assert.rejects(send(value, false), /格式/);
  }
  answer = null;
  await assert.rejects(send(value, false));
  assert.equal(calls.length, 5);
});
