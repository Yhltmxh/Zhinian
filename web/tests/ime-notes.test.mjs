/** 来自笔记的内容只能按本次选择和实得许可呈现。 */
import assert from "node:assert/strict";
import test from "node:test";
import { permissions, sourceLabel } from "../src/permissions.ts";
import { noteList, noteFields } from "../src/ime/notes.ts";

const head = { identity: "1".repeat(64), revision: 3 };
const note = "2".repeat(64),
  read = "G" + "3".repeat(64),
  id = "4".repeat(64),
  grant = "G" + "5".repeat(64);
const permit = {
  id: grant,
  source: "ime-note",
  collection: "title",
  action: "read",
  count: 1,
  time: "2026-12-31T01:00:00Z",
};
const status = {
  head,
  grants: [
    permit,
    { ...permit, id: read, source: "markdown", collection: "vault" },
  ],
};
const source = { note, read },
  ref = { id, grant },
  title = { ...ref, kind: "title", text: "重庆银行接口联调" };

test("选材用途有独立许可，只覆盖单个属性", () => {
  const checked = permissions(status);
  assert.match(sourceLabel(checked.grants[0]), /词条用途.*标题/u);
  for (const change of [
    { collection: "body" },
    { action: "store" },
    { count: 2 },
    { imeVersion: 1 },
  ]) {
    assert.throws(() =>
      permissions({ head, grants: [{ ...permit, ...change }] }),
    );
  }
});

test("清单不接受任意路径或不同修订，字段要求原字节、明确边界和同类许可", () => {
  const item = { id: note, path: "主题/笔记.md" };
  assert.deepEqual(noteList({ head, items: [item] }, head), [item]);
  for (const path of ["../笔记.md", "/主题.md", "a.txt", "C:/文档.md"]) {
    assert.throws(() => noteList({ head, items: [{ id: note, path }] }, head));
  }
  const tag = { id: "9".repeat(64), kind: "tag", text: "未选" };
  const skipped = { kind: "tag", reason: "link" };
  const payload = { head, note, fields: [title, tag, skipped] };
  assert.deepEqual(noteFields(payload, source, status), payload.fields);
  for (const bad of [
    { ...payload, note: "0".repeat(64) },
    { ...payload, head: { ...head, revision: 4 } },
    { fields: [title, title] },
    { fields: [tag, title] },
    { fields: [{ ...title, text: "" }] },
    { fields: [{ ...title, text: "前\n后" }] },
    { fields: [{ ...title, grant: read }] },
    { fields: [{ ...title, kind: "body" }] },
    { fields: [{ ...skipped, text: "隐藏" }] },
    { fields: [{ ...skipped, reason: "unknown" }] },
  ])
    assert.throws(() => noteFields({ ...payload, ...bad }, source, status));
  const selected = { ...source, fields: [ref] };
  assert.deepEqual(
    noteFields({ head, note, fields: [title] }, selected, status),
    [title],
  );
  assert.throws(() => noteFields(payload, selected, status));
  assert.throws(() =>
    noteFields({ head, note, fields: [title] }, selected, {
      head,
      grants: [permit],
    }),
  );
});

test("选材失败指向笔记和授权，不把正文变更说成词表历史变化", async (t) => {
  const { request } = await import("../src/api.ts");
  for (const status of [403, 409, 503]) {
    const mock = t.mock.method(globalThis, "fetch", async () =>
      Response.json(
        { error: status === 409 ? "conflict" : "denied" },
        { status },
      ),
    );
    await assert.rejects(
      request(
        "/api/ime/materials",
        "token",
        source,
        new AbortController().signal,
      ),
      /笔记.*重新列出/u,
    );
    mock.mock.restore();
  }
});

test("一个词条用途许可不能标记两个同类字段", () => {
  const tags = {
    ...status,
    grants: [{ ...permit, collection: "tag" }, status.grants[1]],
  };
  const fields = [
    { kind: "title", reason: "missing" },
    { kind: "tag", id, grant, text: "甲" },
    { kind: "tag", id: "9".repeat(64), grant, text: "乙" },
  ];
  assert.throws(() => noteFields({ head, note, fields }, source, tags));
});

test("授权容量已满时不提示反复重选笔记", async (t) => {
  const { request } = await import("../src/api.ts");
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "capacity" }, { status: 409 }),
  );
  await assert.rejects(
    request(
      "/api/ime/allow-field",
      "token",
      source,
      new AbortController().signal,
    ),
    /授权记录已达容量/u,
  );
});

test("选材确认前不显示模拟入口，未知模拟标识停用", () => {
  const fields = [title];
  for (const flag of ["yes", true, null])
    assert.throws(() =>
      noteFields({ head, note, fields, simulation: flag }, source, status),
    );
});
