/** 页面在展示目录或原话前必须核实许可、路径、正文归属和计数。 */
import test from "node:test";
import assert from "node:assert/strict";
import { location, checkedView, listPath } from "../src/archive/directories.ts";
import { request } from "../src/api.ts";

const id = "a".repeat(64);
const grant = "G" + "b".repeat(64);
const selected = "c".repeat(64);
const head = { identity: "e".repeat(64), revision: 4 };
const status = {
  head,
  grants: [
    {
      id: grant,
      action: "read",
      source: "markdown",
      collection: "vault",
      count: 1,
    },
  ],
};
const dir = { name: "笔记", id, grant };
const data = { head, vault: dir, sources: {} };
const cmd = { kind: "vault", id, grant, selected };
const properties = {
  title: "网络",
  domain: "基础",
  tags: ["TCP"],
  aliases: [],
  znId: "N4",
};
const row = {
  id: selected,
  path: "基础/连接.md",
  properties,
  protection: "edited",
  previous: "连接.md",
};
const page = { id: selected, text: "\ufeff# 网络\r\n" };
const raw = {
  id,
  grant,
  notes: [row],
  attachments: 1,
  skipped: 0,
  missing: 2,
  page,
};

test("目录只能使用当前策略修订和对应用途的读取许可", () => {
  assert.deepEqual(location(data, "vault", status), dir);
  assert.equal(location(data, "sources", status), null);
  assert.deepEqual(
    location({ ...data, vault: { name: "尚未授予", id } }, "vault", status),
    { id, name: "尚未授予" },
  );
  for (const change of [
    { head: { ...head, revision: 3 } },
    { head: { ...head, identity: id } },
    { vault: { name: "笔记", grant } },
    { vault: { ...dir, id: "../private" } },
    { vault: { ...dir, name: "D:\\秘密" } },
    { vault: { ...dir, grant: "G" + id } },
    { sources: dir },
    { sources: { id, name: "重号" } },
    { vault: null },
  ])
    assert.throws(
      () => location({ ...data, ...change }, "vault", status),
      /格式/,
    );
  assert.throws(() => location(data, "vault", { head, grants: [] }), /格式/);
});

test("检查结果只接受选中的版本，未选择时不展示正文", () => {
  assert.deepEqual(checkedView(raw, cmd), raw);
  assert.equal(
    checkedView({ ...raw, page: { id: selected, text: "" } }, cmd).page.text,
    "",
  );
  assert.deepEqual(
    checkedView(
      { ...raw, notes: [], page: undefined },
      { ...cmd, selected: undefined },
    ).notes,
    [],
  );
  assert.equal(
    checkedView({ ...raw, originalId: id }, { ...cmd, kind: "sources" })
      .originalId,
    id,
  );
  for (const value of [
    { grant: "G" + id },
    { id: selected },
    { notes: [] },
    { notes: [row, row] },
    { page: { ...page, id: grant } },
    { page: { ...page, id } },
    { page: undefined },
    { page: { ...page, text: 12 } },
    { originalId: id },
    { attachments: 20000 },
    { skipped: -1 },
    { missing: 1.25 },
    ...[
      "../test.md",
      "/任务.md",
      "a\\..\\b.md",
      ".obsidian/内部.md",
      "标题.txt",
      "X:/file.md",
      "a//b.md",
    ].map((path) => ({ notes: [{ ...row, path }] })),
    ...[
      { protection: "ok" },
      { issue: "hidden" },
      { issue: "duplicate", protection: undefined },
      { previous: "" },
      { id: grant },
      { properties: { ...properties, uncertain: true } },
      { properties: { ...properties, aliases: [0] } },
      { properties: { ...properties, tags: ["重复", "重复"] } },
    ].map((bad) => ({ notes: [{ ...row, ...bad }] })),
  ])
    assert.throws(() => checkedView({ ...raw, ...value }, cmd), /格式/);
  assert.throws(
    () => checkedView(raw, { ...cmd, selected: undefined }),
    /格式/,
  );
});

test("扫描失败提示实际可做的操作，不回显文件信息", async (t) => {
  for (const [code, error, expect] of [
    [409, "scanning", /正在检查/],
    [409, "conflict", /重新检查/],
    [413, "directory_limit", /上限/],
    [503, "directory_unavailable", /目录/],
  ]) {
    const mock = t.mock.method(globalThis, "fetch", () =>
      Promise.resolve(
        Response.json({ error, filename: "不要泄露" }, { status: code }),
      ),
    );
    await assert.rejects(
      request(
        "/api/directories/scan",
        "token",
        cmd,
        new AbortController().signal,
      ),
      (e) => expect.test(e.message) && !e.message.includes("不要泄露"),
    );
    mock.mock.restore();
  }
});

test("归档阅读版只在列表压缩位置，完整路径与人工同名文件仍可核对", () => {
  const folder = "example/C" + id;
  const suffix = "V" + selected + ".md";
  const raw = folder + "/对话.md";
  assert.equal(listPath("sources", raw), "内置样本 · #aaaaaaaa · 对话.md");
  assert.equal(
    listPath("sources", "chatgpt/C" + id + "/" + suffix),
    "ChatGPT · #aaaaaaaa · Vcccccccc.md",
  );
  assert.equal(listPath("vault", raw), raw);
  assert.equal(listPath("sources", "分类/原件.md"), "分类/原件.md");
  assert.equal(
    listPath("sources", folder + "/手工笔记.md"),
    folder + "/手工笔记.md",
  );
});

test("链接须出自选中文本且只定位到当前清单唯一目标", () => {
  const link = { text: "[[网络]]", state: "note", id: selected, moved: true };
  const attachment = {
    text: "![图](图.png)",
    state: "attachment",
    path: "笔记/图.png",
  };
  const links = [
    link,
    attachment,
    { text: "[[重名]]", state: "ambiguous" },
    { text: "[[缺失]]", state: "missing" },
  ];
  const info = { ...page, text: links.map((l) => l.text).join("\n"), links };
  const value = { ...raw, page: info };
  assert.deepEqual(checkedView(value, cmd).page, info);
  for (const bad of [
    { ...link, id },
    { ...link, id: undefined },
    { ...link, state: "guessed" },
    { ...link, text: "[[别的文件]]" },
    { ...link, path: "file.md" },
    { ...link, moved: 1 },
    { ...attachment, path: "../private/policy" },
    { ...attachment, path: "C:\\资料" },
    { ...attachment, path: ".obsidian/a" },
    { ...attachment, path: "a.md" },
    { ...attachment, id: selected },
    { ...link, state: "ambiguous" },
    { ...link, state: "missing" },
  ])
    assert.throws(
      () => checkedView({ ...value, page: { ...info, links: [bad] } }, cmd),
      /格式/,
    );
  for (const patch of [
    { page: { ...info, links: [attachment, link] } },
    { page: { ...info, links: null } },
    { page: { ...info, linksLimited: true } },
    {
      page: {
        ...info,
        links: Array(129).fill(link),
        text: link.text.repeat(129),
      },
    },
    { notes: [{ ...row, issue: "duplicate" }] },
    { notes: [{ ...row, previous: undefined }] },
    { attachments: 0 },
  ])
    assert.throws(() => checkedView({ ...value, ...patch }, cmd), /格式/);
  function sized(text) {
    return checkedView(
      { ...value, page: { ...info, text, links: [{ ...link, text }] } },
      cmd,
    );
  }
  assert.ok(sized("[[" + "星".repeat(1364) + "]]"));
  assert.throws(() => sized("[[" + "星".repeat(1365) + "]]"), /格式/);
  const limit = {
    ...info,
    links: Array(128).fill(link),
    text: link.text.repeat(128),
    linksLimited: true,
  };
  assert.deepEqual(checkedView({ ...value, page: limit }, cmd).page, limit);
});

test("用同库链接打开时必须仍能找到来源且目标没有歧义", () => {
  const origin = { ...row, path: "入口.md", id };
  const query = { ...cmd, via: { from: id, number: 2 } };
  const ready = { ...raw, notes: [origin, row] };
  assert.deepEqual(checkedView(ready, query).page, page);
  assert.throws(() => checkedView(raw, query), /格式/);
  const changed = { ...raw, notes: [origin, { ...row, issue: "duplicate" }] };
  assert.throws(() => checkedView(changed, query), /格式/);
  assert.deepEqual(checkedView(changed, cmd).page, page);
  assert.throws(
    () =>
      checkedView(
        { ...raw, page: undefined },
        { ...query, selected: undefined },
      ),
    /格式/,
  );
});

const point = {
  conversation: "C" + id,
  version: "f".repeat(64),
  position: 2,
  mark: "3".repeat(64),
};
const sourceGrant = "G" + "9".repeat(64);
const words = { title: "合成讨论", role: "user", text: "我选 B。\n", at: "" };
const link = { ...point, grant: sourceGrant };
const cited = { ...link, quote: words, originalId: "7".repeat(64) };
const line =
  "依据 " + point.conversation + "@V" + point.version + "/M2@" + point.mark;
const viewWithRef = {
  ...raw,
  page: { ...page, text: "# 讨论\n" + line + "\n" + line + "\n" },
};
const withQuote = { ...cmd, cite: { number: 2, grant: sourceGrant } };

test("引用只展示选中位置的原始消息，断开资料库仍显示笔记本身", () => {
  const data = { ...viewWithRef, citations: [link, cited] };
  assert.deepEqual(
    checkedView(data, withQuote, point).citations,
    data.citations,
  );
  const offline = { ...viewWithRef, citations: [point, point] };
  assert.deepEqual(checkedView(offline, cmd).citations, offline.citations);
  assert.deepEqual(
    checkedView(offline, withQuote, point).citations,
    offline.citations,
  );
  assert.deepEqual(
    checkedView({ ...viewWithRef, citations: [link] }, cmd).citations,
    [link],
  );
});

test("版本不在正文、未请求的原话、许可串用、响应串位和非法消息均拒绝", () => {
  const data = { ...viewWithRef, citations: [link, cited] };
  for (const c of [
    cmd,
    { ...cmd, kind: "sources", cite: withQuote.cite },
    { ...cmd, cite: { number: 3, grant: sourceGrant } },
    { ...cmd, cite: { number: 1, grant: sourceGrant } },
    { ...cmd, cite: { number: 2, grant } },
    { ...withQuote, via: { from: selected, number: 1 } },
  ])
    assert.throws(() => checkedView(data, c, point));
  for (const patch of [
    { citations: undefined },
    { citations: [link, link] },
    { citations: [cited, cited] },
    { citations: [link, cited, link] },
    { citationsLimited: true },
    { page },
    { citations: [link, { ...cited, position: 3 }] },
    { citations: [link, { ...cited, mark: "x" }] },
    { citations: [link, { ...cited, grant: undefined }] },
    { citations: [link, { ...cited, originalId: undefined }] },
    ...[
      { role: "system" },
      { at: "今天" },
      { title: undefined },
      { text: "" },
      { text: 5 },
    ].map((x) => ({
      citations: [link, { ...cited, quote: { ...words, ...x } }],
    })),
  ])
    assert.throws(() => checkedView({ ...data, ...patch }, withQuote, point));
  assert.throws(() =>
    checkedView(
      { ...raw, page: undefined, citations: [link] },
      { ...cmd, selected: undefined },
    ),
  );
  assert.throws(() =>
    checkedView(
      { ...viewWithRef, citations: [{ ...link, originalId: id }] },
      cmd,
    ),
  );
  assert.throws(() =>
    checkedView(
      { ...viewWithRef, citations: [link] },
      { ...cmd, kind: "sources" },
    ),
  );
});

test("引用菜单最多列 128 项，截断保留正文，第 4096 条消息仍可核对", () => {
  const item = { ...link, position: 4096 };
  const last = {
    ...raw,
    page: {
      ...page,
      text: (line.replace("/M2@", "/M4096@") + "\r\n").repeat(129),
    },
    citations: Array(128).fill(item),
    citationsLimited: true,
  };
  assert.deepEqual(checkedView(last, cmd), last);
  assert.throws(() =>
    checkedView({ ...last, citations: [...last.citations, item] }, cmd),
  );
  assert.throws(() => checkedView({ ...last, citationsLimited: false }, cmd));
  assert.throws(() =>
    checkedView(
      {
        ...last,
        citations: [{ ...item, position: 4097 }],
        citationsLimited: undefined,
        page: { ...page, text: line.replace("/M2@", "/M4097@") },
      },
      cmd,
    ),
  );
});

test("同版两处引用即使共享读权，也不能漏掉首项后把后项当成所选原话", () => {
  const data = {
    ...raw,
    page: { ...page, text: line.replace("/M2@", "/M1@") + "\n" + line },
    citations: [cited],
  };
  const query = { ...cmd, cite: { number: 1, grant: sourceGrant } };
  assert.throws(() => checkedView(data, query, { ...point, position: 1 }));
  assert.throws(() => checkedView(data, query));
});
