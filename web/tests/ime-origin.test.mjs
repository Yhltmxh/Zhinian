/** 词条来源只随页面内存传播。校验读回、临时接收和对照差异三个边界。 */
import assert from "node:assert/strict";
import test from "node:test";
import { history, opened } from "../src/ime/versions.ts";
import { previewBatch, parsePreview } from "../src/ime/preview.ts";
import { expectedID } from "../src/permissions.ts";

const head = { identity: "b".repeat(64), revision: 2 };
const read = "G" + "3".repeat(64);
const saved = "2026-12-30T08:00:00Z";
const status = {
  head,
  grants: [
    {
      id: read,
      action: "read",
      source: "ime",
      collection: "personal",
      imeVersion: 1,
      time: saved,
      count: 1,
    },
  ],
};
const row = {
  id: "c".repeat(32),
  kind: "word",
  text: "重庆银行",
  code: "zhong qing yin hang",
  selected: true,
};
const trace = {
  id: "d".repeat(64),
  mode: "sample",
  item: 1,
  text: row.text,
  code: "chong qing yin hang",
  source: "重庆银行接口联调",
};
const ref = { version: 1, read, saved, linked: true };
const table =
  "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n";
const dictionary = (n) =>
  '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "' +
  n +
  '"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n重庆银行\tzhong qing yin hang\t100\n';
const book = {
  head,
  read,
  revision: 1,
  version: 1,
  rows: [row],
  traces: [{ ...trace, row: row.id }],
  words: 1,
  phrases: 0,
  notices: [],
  errors: [],
  table,
  dictionary: dictionary(1),
};
const current = { ...row, origin: { ...trace, reference: row.id } };
const changes = { added: [], removed: [], unchanged: [row], changed: [] };
const draft = {
  version: 2,
  words: 1,
  phrases: 0,
  notices: [],
  errors: [],
  table,
  dictionary: dictionary(2),
  grant: "G" + "8".repeat(64),
  expires: saved,
  changes,
};

test("已读版沿用后台行号和原建议，人工纠音与出处分别保留", () => {
  const list = { head, revision: 1, versions: [ref] };
  assert.deepEqual(history(list, status), list);
  assert.throws(() =>
    history({ ...list, versions: [{ ...ref, linked: false }] }, status),
  );
  assert.throws(() =>
    history(
      { ...list, versions: [{ ...ref, read: "" }] },
      { head, grants: [] },
    ),
  );
  assert.deepEqual(opened(book, status, ref, 1).rows, [current]);
  for (const traces of [
    [],
    null,
    [...book.traces, ...book.traces],
    ...[
      { id: "无效" },
      { row: "e".repeat(32) },
      { mode: "ai" },
      { source: "别的原文" },
      { item: 0 },
      { code: "a\tb" },
    ].map((x) => [{ ...book.traces[0], ...x }]),
  ]) {
    assert.throws(() => opened({ ...book, traces }, status, ref, 1));
  }
});
test("保存前核对编辑起点、当前选用行和后台差异，临时新增的行号允许后台重编", () => {
  assert.deepEqual(
    parsePreview(draft, draft.grant, [current], [row]).changes,
    changes,
  );
  for (const bad of [
    { changes: undefined },
    { blocked: true },
    { changes: { ...changes, unchanged: [{ ...row, text: "其他" }] } },
    { changes: { ...changes, unchanged: [], added: [row] } },
  ])
    assert.throws(() =>
      parsePreview({ ...draft, ...bad }, draft.grant, [current], [row]),
    );
  const plus = { ...changes, added: [row], unchanged: [] };
  assert.deepEqual(
    parsePreview(
      { ...draft, changes: plus },
      draft.grant,
      [{ ...row, id: "s" + "7".repeat(64) }],
      [],
    ).changes,
    plus,
  );
});
test("预览请求只携带编辑行和来源号，不能转发出处、初始建议或本地界面字段", async (t) => {
  let id = "";
  let sent;
  t.mock.method(globalThis, "fetch", async (path, init) => {
    if (path === "/api/ime/prepare") {
      id = await expectedID(JSON.parse(init.body), "G");
      return Response.json({ id, revision: 3, current: 3, revoked: false });
    }
    if (path === "/api/permissions")
      return Response.json({
        head: { ...head, revision: 3 },
        grants: [
          ...status.grants,
          {
            id,
            action: "collect",
            source: "ime",
            collection: "personal",
            time: new Date().toISOString(),
            count: 0,
          },
        ],
      });
    assert.equal(path, "/api/ime/preview");
    sent = JSON.parse(init.body);
    return Response.json({
      ...draft,
      grant: id,
      expires: new Date(Date.now() + 500000).toISOString(),
    });
  });
  const p = await previewBatch(
    "test",
    status,
    [current],
    () => true,
    AbortSignal.timeout(2000),
    { base: 1, read },
    undefined,
    [current],
  );
  assert.deepEqual(sent, { rows: [{ ...row, origin: row.id }] });
  assert.deepEqual(p.view.changes, changes);
});
