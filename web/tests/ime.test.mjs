/** 工作台只显示当前接收许可对应的词表，拒绝无法核实的回执。 */
import test from "node:test";
import assert from "node:assert/strict";
import { history, opened } from "../src/ime/versions.ts";
import { request } from "../src/api.ts";
import { expectedID, permissions, sourceLabel } from "../src/permissions.ts";
import { previewBatch, parsePreview } from "../src/ime/preview.ts";

const time = "2026-12-30T08:00:00Z";
const emptyTable =
  "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n";
const grant = "G" + "a".repeat(64);
const head = { identity: "b".repeat(64), revision: 1 };
const collect = {
  id: grant,
  source: "ime",
  collection: "personal",
  action: "collect",
  time,
  count: 0,
};
const rows = [
  {
    id: "1".repeat(32),
    kind: "word",
    text: "知年",
    code: "zhi nian",
    selected: true,
  },
];

test("临时词表许可与上传、阅读互斥", () => {
  const status = permissions({ head, grants: [collect] });
  assert.equal(sourceLabel(status.grants[0]), "输入法词表");
  for (const extra of [
    { action: "store" },
    { source: "example" },
    { collection: "vault" },
    { count: 1 },
  ]) {
    assert.throws(() =>
      permissions({ head, grants: [{ ...collect, ...extra }] }),
    );
  }
});

test("词表保存、阅读与导出许可按版本独立展示，拒绝其他来源借用版本号", () => {
  for (const action of ["read", "store", "export"]) {
    const exact = { ...collect, action, count: 1, imeVersion: 2 };
    if (action === "export") {
      assert.throws(() =>
        permissions({
          head,
          grants: [
            {
              ...collect,
              action,
              count: 1,
              source: "example",
              collection: "sample",
            },
          ],
        }),
      );
    }
    const status = permissions({ head, grants: [exact] });
    assert.equal(sourceLabel(status.grants[0]), "输入法词表 · 第 2 版");
    for (const change of [
      { imeVersion: 0 },
      { imeVersion: 0.5 },
      { imeVersion: null },
      { count: 2 },
      { source: "example", collection: "sample" },
      { action: "collect", count: 0 },
    ]) {
      assert.throws(() =>
        permissions({ head, grants: [{ ...exact, ...change }] }),
      );
    }
  }
});

test("传输前核对许可格式与字节数，许可只经专用头发送", async (t) => {
  const calls = [];
  t.mock.method(globalThis, "fetch", async (path, init) => {
    calls.push({ path, init });
    return Response.json({});
  });
  const preview = (grant, rows) =>
    request(
      "/api/ime/preview",
      "test",
      { grant, rows },
      AbortSignal.timeout(2000),
    );
  await assert.rejects(preview("wrong", rows));
  await assert.rejects(
    preview(grant, [{ ...rows[0], text: "字".repeat(350000) }]),
  );
  assert.equal(calls.length, 0);
  await preview(grant, rows);
  assert.equal(calls[0].init.headers["X-Zhinian-Upload"], grant);
  assert.deepEqual(JSON.parse(calls[0].init.body), { rows });
});

test("核对预览归属、行数及可定位的字段错误", () => {
  const good = {
    grant,
    version: 1,
    expires: time,
    errors: [],
    notices: [],
    phrases: 0,
    table: emptyTable,
    words: 1,
    dictionary:
      '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "1"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n知年\tzhi nian\t100\n',
  };
  assert.deepEqual(parsePreview(good, grant, rows), good);
  const entry = { version: 1, read: grant, saved: time };
  const status = permissions({
    head,
    grants: [{ ...collect, action: "read", imeVersion: 1, count: 1 }],
  });
  const list = { head, revision: 1, versions: [entry] };
  assert.deepEqual(history(list, status), list);
  for (const patch of [
    { head: { ...head, revision: 2 } },
    { revision: 0 },
    { versions: [entry, entry] },
    { versions: [{ ...entry, read: "" }] },
    { versions: [{ ...entry, saved: "bad" }] },
    { versions: [{ ...entry, version: 2 }] },
  ])
    assert.throws(() => history({ ...list, ...patch }, status));
  const { grant: ref, expires, ...result } = good;
  assert.ok(ref && expires);
  const book = { ...result, head, revision: 1, rows, read: grant };
  assert.deepEqual(opened(book, status, entry, 1), book);
  assert.throws(() => opened(book, status, entry, 2));
  for (const patch of [
    { version: 2 },
    { read: "" },
    { rows: [...rows, ...rows] },
    { rows: [{ ...rows[0], selected: null }] },
    { revision: 0 },
    { rows: [{ ...rows[0], id: "broken" }] },
  ])
    assert.throws(() => opened({ ...book, ...patch }, status, entry, 1));
  assert.throws(() => opened(book, { head, grants: [] }, entry, 1));
  const bad = {
    ...good,
    errors: [{ line: 1, field: "code", reason: "syllables" }],
    dictionary: "",
    table: "",
    words: 0,
  };
  assert.deepEqual(parsePreview(bad, grant, rows), bad);
  for (const change of [
    { grant: "G" + "f".repeat(64) },
    { expires: "bad" },
    { version: 0 },
    { version: 2 },
    { words: 0 },
    { dictionary: "" },
    { words: -1 },
    { errors: null },
    { errors: bad.errors },
  ]) {
    assert.throws(() => parsePreview({ ...good, ...change }, grant, rows));
  }
  for (const change of [
    { line: 2 },
    { line: 0 },
    { field: "path" },
    { reason: "other" },
    { line: 1.5 },
  ]) {
    assert.throws(() =>
      parsePreview(
        { ...bad, errors: [{ ...bad.errors[0], ...change }] },
        grant,
        rows,
      ),
    );
  }
});

test("两表独立计数，重码提示能够定位到选用行", () => {
  const phrase = { ...rows[0], kind: "phrase", text: "Hello", code: "zncs" };
  const mixed = [
    ...rows,
    { ...phrase, id: "2".repeat(32) },
    { ...phrase, id: "3".repeat(32), text: "你好" },
  ];
  const conflict = { line: 3, related: 2, reason: "shortcut" };
  const good = {
    grant,
    version: 1,
    expires: time,
    words: 1,
    phrases: 2,
    errors: [],
    notices: [conflict],
    dictionary:
      '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "1"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n知年\tzhi nian\t100\n',
    table: emptyTable + "Hello\tzncs\t1\n你好\tzncs\t1\n",
  };
  assert.deepEqual(parsePreview(good, grant, mixed), good);
  for (const change of [
    { table: "" },
    { table: good.dictionary },
    { table: emptyTable },
    { table: good.table.replace("tabledb", "bad") },
    { dictionary: good.dictionary.replace("...", "name: other\n...") },
    { table: good.table.replace("Hello", "Hi") },
    { notices: [] },
    { notices: [conflict, conflict] },
    { notices: [{ ...conflict, line: 2, related: 3 }] },
    { phrases: 3 },
    { words: 3 },
    { notices: null },
    { notices: [{ ...conflict, reason: "x" }] },
    { notices: [{ ...conflict, related: 3 }] },
    { notices: [{ ...conflict, line: 0 }] },
    { notices: [{ ...conflict, related: 1 }] },
  ]) {
    assert.throws(() => parsePreview({ ...good, ...change }, grant, mixed));
  }
  const bad = {
    ...good,
    words: 0,
    phrases: 0,
    notices: [],
    table: "",
    dictionary: "",
    errors: [
      { line: 2, field: "text", reason: "phrase" },
      { line: 3, field: "code", reason: "shortcut" },
    ],
  };
  assert.deepEqual(parsePreview(bad, grant, mixed), bad);
  for (const errors of [
    [{ line: 2, field: "text", reason: "han" }],
    [{ line: 3, field: "code", reason: "pinyin" }],
    [{ line: 1, field: "code", reason: "shortcut" }],
    [{ line: 1, field: "text", reason: "phrase" }],
    [bad.errors[0], bad.errors[0]],
    [...bad.errors].reverse(),
  ])
    assert.throws(() => parsePreview({ ...bad, errors }, grant, mixed));
  assert.throws(() =>
    parsePreview({ ...bad, notices: [conflict] }, grant, mixed),
  );
});

test("重复勾选须指回首选行，多音、同音和跨表提示保持原行号", () => {
  const word = (id, text, code, kind = "word") => ({
    ...rows[0],
    kind,
    id: String(id).repeat(32),
    text,
    code,
  });
  const mixed = [
    word(1, "重", "zhong"),
    word(2, "中", "zhong"),
    word(3, "重", "chong"),
    word(4, "中文短语", "zhong", "phrase"),
  ];
  const good = {
    grant,
    version: 1,
    expires: time,
    words: 3,
    phrases: 1,
    errors: [],
    notices: [
      { line: 2, related: 1, reason: "homophone" },
      { line: 3, related: 1, reason: "reading" },
      { line: 4, related: 1, reason: "cross" },
      { line: 4, related: 2, reason: "cross" },
    ],
    dictionary:
      '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "1"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n重\tzhong\t100\n中\tzhong\t100\n重\tchong\t100\n',
    table: emptyTable + "中文短语\tzhong\t1\n",
  };
  assert.deepEqual(parsePreview(good, grant, mixed), good);
  for (const [index, reason] of [
    [0, "reading"],
    [1, "cross"],
    [2, "homophone"],
  ]) {
    assert.throws(() =>
      parsePreview(
        {
          ...good,
          notices: good.notices.map((n, i) =>
            index === i ? { ...n, reason } : n,
          ),
        },
        grant,
        mixed,
      ),
    );
  }
  const dup = [mixed[0], word(2, "重", "zhong")];
  const issue = { line: 2, related: 1, field: "row", reason: "duplicate" };
  const bad = {
    ...good,
    dictionary: "",
    table: "",
    notices: [],
    words: 0,
    phrases: 0,
    errors: [issue],
  };
  assert.deepEqual(parsePreview(bad, grant, dup), bad);
  for (const change of [
    { related: 2 },
    { related: 0 },
    { related: undefined },
    { field: "code" },
  ])
    assert.throws(() =>
      parsePreview({ ...bad, errors: [{ ...issue, ...change }] }, grant, dup),
    );
  assert.throws(() => parsePreview(bad, grant, mixed));
  assert.throws(() =>
    parsePreview(bad, grant, [mixed[0], { ...dup[1], selected: false }]),
  );
  const trio = [...dup, word(3, "重", "zhong")];
  const correct = [issue, { ...issue, line: 3 }];
  assert.deepEqual(
    parsePreview({ ...bad, errors: correct }, grant, trio).errors,
    correct,
  );
  assert.throws(() =>
    parsePreview(
      { ...bad, errors: [issue, { ...issue, line: 3, related: 2 }] },
      grant,
      trio,
    ),
  );
  const duplicatePhrases = [
    word(1, "A", "aa", "phrase"),
    word(2, "B", "aa", "phrase"),
    word(3, "B", "aa", "phrase"),
  ];
  assert.throws(() =>
    parsePreview(
      {
        ...good,
        words: 0,
        phrases: 3,
        dictionary: good.dictionary.split("...\n")[0] + "...\n",
        table: emptyTable + "A\taa\t1\nB\taa\t1\nB\taa\t1\n",
        notices: [2, 3].map((line) => ({
          line,
          related: 1,
          reason: "shortcut",
        })),
      },
      grant,
      duplicatePhrases,
    ),
  );
  const sameKeys = [
    word(1, "先", "xian"),
    word(2, "西安", "xi an"),
    word(3, "地点", "xian", "phrase"),
  ];
  const cross = {
    ...good,
    words: 2,
    dictionary:
      good.dictionary.split("...\n")[0] +
      "...\n先\txian\t100\n西安\txi an\t100\n",
    table: emptyTable + "地点\txian\t1\n",
    notices: [1, 2].map((related) => ({ line: 3, related, reason: "cross" })),
  };
  assert.deepEqual(parsePreview(cross, grant, sameKeys), cross);
  assert.throws(() =>
    parsePreview(
      { ...cross, notices: cross.notices.slice(0, 1) },
      grant,
      sameKeys,
    ),
  );
  const spelling = {
    ...bad,
    errors: [{ line: 1, field: "code", reason: "spelling" }],
  };
  assert.deepEqual(parsePreview(spelling, grant, rows), spelling);
});

test("跨页变化在传输前阻止发出正文，移交后不交付迟到预览", async (t) => {
  let id = "",
    sent = 0,
    allowedAt = Date.now(),
    expiresAt = Date.now() + 899_000;
  t.mock.method(globalThis, "fetch", async (path, init) => {
    if (path === "/api/ime/prepare") {
      id = await expectedID(JSON.parse(init.body), "G");
      return Response.json({ id, revision: 2, current: 2, revoked: false });
    }
    if (path === "/api/permissions")
      return Response.json({
        head: { ...head, revision: 2 },
        grants: [{ ...collect, id, time: new Date(allowedAt).toISOString() }],
      });
    assert.equal(path, "/api/ime/preview");
    sent++;
    return Response.json({
      grant: id,
      version: 1,
      expires: new Date(expiresAt).toISOString(),
      errors: [],
      notices: [],
      phrases: 0,
      table: emptyTable,
      words: 1,
      dictionary:
        '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "1"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n知年\tzhi nian\t100\n',
    });
  });
  for (const calls of [0, 1]) {
    let checks = 0;
    await assert.rejects(
      previewBatch(
        "test",
        { head, grants: [] },
        rows,
        () => checks++ < calls,
        AbortSignal.timeout(2000),
      ),
      /许可已变化/,
    );
    assert.equal(sent, calls);
  }
  const submit = () =>
    previewBatch(
      "test",
      { head, grants: [] },
      rows,
      () => true,
      AbortSignal.timeout(2000),
    );
  allowedAt = Date.now() - 901_000;
  await assert.rejects(submit(), /许可已变化/);
  assert.equal(sent, 1);
  allowedAt = Date.now();
  expiresAt = Date.now() - 1;
  await assert.rejects(submit(), /许可已变化/);
  assert.equal(sent, 2);
  expiresAt = allowedAt + 899_000;
  await submit();
  assert.equal(sent, 3);
});

test("版本读取与保存的失败说明定位于词表，不要求放弃草稿", async (t) => {
  let status = 403;
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "conflict", detail: "secret" }, { status }),
  );
  for (const op of ["history", "read", "open", "save"]) {
    for (status of [403, 409, 503]) {
      await assert.rejects(
        request(
          "/api/ime/" + op,
          "test",
          op === "history" ? undefined : {},
          AbortSignal.timeout(2000),
        ),
        (err) =>
          /词表|版本/.test(err.message) &&
          !/刷新|任务|secret/.test(err.message),
      );
    }
  }
});

test("词表被拒绝或回执不明时保留草稿，不引导刷新或查任务", async (t) => {
  let status = 403;
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "upload_busy", detail: "secret" }, { status }),
  );
  for (const path of ["/api/ime/prepare", "/api/ime/preview"]) {
    for (status of [403, 409, 503]) {
      await assert.rejects(
        request(
          path,
          "test",
          path.endsWith("preview") ? { grant, rows } : {},
          AbortSignal.timeout(2000),
        ),
        (err) =>
          /草稿/.test(err.message) &&
          !/刷新|任务|查回|secret/.test(err.message),
      );
    }
  }
});

test("比较只在两端和当前修订均可核实时返回选用行", async () => {
  const { comparison } = await import("../src/ime/compare.ts");
  const from = { version: 1, read: grant },
    to = { version: 2, read: "G" + "c".repeat(64) };
  const status = permissions({
    head: { ...head, revision: 6 },
    grants: [from, to].map((r) => ({
      ...collect,
      action: "read",
      count: 1,
      imeVersion: r.version,
      id: r.read,
    })),
  });
  const before = rows[0],
    after = { ...before, text: "新年", code: "xin nian" };
  const changes = {
    added: [],
    changed: [{ before, after }],
    removed: [],
    unchanged: [],
  };
  const good = {
    from,
    to,
    revision: 2,
    head: status.head,
    changes,
    beforeCount: 1,
    afterCount: 1,
  };
  const read = (v) => comparison(v, status, 2, from, to);
  assert.deepEqual(read(good), changes);
  for (const change of [
    { from: to },
    { to: from },
    { revision: 1 },
    { head: { ...head, revision: 0 } },
    { beforeCount: 0 },
    { afterCount: 2 },
    { changes: null },
  ]) {
    assert.throws(() => read({ ...good, ...change }));
  }
  for (const change of [
    { added: [before] },
    { unchanged: [before] },
    { removed: null },
    { changed: [{ before, after: before }] },
    { changed: [{ before, after: { ...after, selected: false } }] },
    { changed: [{ before, after: { ...after, kind: "phrase" } }] },
    { changed: [{ before, after: { ...after, id: "f".repeat(32) } }] },
  ])
    assert.throws(() => read({ ...good, changes: { ...changes, ...change } }));
  assert.throws(() =>
    comparison(good, { ...status, grants: [status.grants[0]] }, 2, from, to),
  );
});

test("重建以清单修订防抢改，只核对实际读取的第一版", async (t) => {
  const ref = {
    ...collect,
    id: "G" + "e".repeat(64),
    action: "read",
    imeVersion: 1,
    count: 1,
  };
  let current = ref,
    id = "",
    sent = 0;
  t.mock.method(globalThis, "fetch", async (path, init) => {
    if (path === "/api/ime/prepare") {
      const cmd = JSON.parse(init.body);
      assert.equal(cmd.base, 2);
      assert.equal(cmd.rebuildFrom, 1);
      assert.equal(cmd.read, ref.id);
      id = await expectedID(cmd, "G");
      return Response.json({ id, revision: 3, current: 3, revoked: false });
    }
    if (path === "/api/permissions")
      return Response.json({
        head: { ...head, revision: 3 },
        grants: [current, { ...collect, id, time: new Date().toISOString() }],
      });
    assert.equal(path, "/api/ime/preview");
    sent++;
    return Response.json({
      grant: id,
      version: 3,
      expires: new Date(Date.now() + 890000).toISOString(),
      errors: [],
      notices: [],
      phrases: 0,
      words: 1,
      table: emptyTable,
      dictionary:
        '# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: "3"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n知年\tzhi nian\t100\n',
    });
  });
  const run = () =>
    previewBatch(
      "test",
      { head: { ...head, revision: 2 }, grants: [ref] },
      rows,
      () => true,
      AbortSignal.timeout(2000),
      { base: 2, rebuildFrom: 1, read: ref.id },
    );
  assert.equal((await run()).view.version, 3);
  current = { ...ref, imeVersion: 2 };
  await assert.rejects(run());
  current = { ...ref, id: "G" + "f".repeat(64) };
  await assert.rejects(run());
  assert.equal(sent, 1);
  const entry = { version: 1, saved: time, read: "" };
  const list = {
    revision: 2,
    head,
    versions: [{ ...entry, version: 2, rebuilt: true }, entry],
  };
  assert.deepEqual(history(list, { head, grants: [] }), list);
  for (const rebuilt of [null, "true", false])
    assert.throws(() =>
      history(
        { ...list, versions: [{ ...entry, version: 2, rebuilt }, entry] },
        { head, grants: [] },
      ),
    );
  assert.throws(() =>
    history(
      { ...list, versions: [list.versions[0], { ...entry, rebuilt: true }] },
      { head, grants: [] },
    ),
  );
});

test("取消重建只撤回本页发起的接收，查询失败不能当成已取消", async (t) => {
  const { abandonRebuild } = await import("../src/ime/versions.ts");
  const owned = new Set([grant]);
  let active = { ...collect, id: "G" + "d".repeat(64) },
    revoked = 0;
  const status = { head, grants: [collect] };
  const cancel = () =>
    abandonRebuild("test", status, owned, AbortSignal.timeout(2000));
  t.mock.method(globalThis, "fetch", async (path, init) => {
    if (path === "/api/permissions")
      return active
        ? Response.json({ head, grants: [active] })
        : Response.json({});
    assert.equal(path, "/api/permissions/revoke");
    const cmd = JSON.parse(init.body);
    assert.equal(cmd.grant, grant);
    revoked++;
    return Response.json({
      id: await expectedID(cmd, "G"),
      revision: 2,
      current: 2,
      revoked: false,
    });
  });
  await cancel();
  assert.equal(revoked, 0);
  active = null;
  await assert.rejects(cancel);
  assert.equal(revoked, 0);
  active = collect;
  await cancel();
  assert.equal(revoked, 1);
});

test("手填和待办争用整表预览时说明如何接手，不回显诊断", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "upload_busy", detail: "secret" }, { status: 409 }),
  );
  for (const path of ["/api/ime/prepare", "/api/chat/prepare"]) {
    await assert.rejects(
      request(path, "test", {}, AbortSignal.timeout(2000)),
      (err) =>
        /预览/.test(err.message) &&
        /待办/.test(err.message) &&
        /完成|取消|接手/.test(err.message) &&
        !/secret/.test(err.message),
    );
  }
});
