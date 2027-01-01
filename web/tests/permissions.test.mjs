/** 本机许可只按可识别用途提示用户，旧决定与新许可不能混用。 */
import test from "node:test";
import assert from "node:assert/strict";
import {
  permissions,
  receipt,
  sourceLabel,
  sourceScope,
} from "../src/permissions.ts";
import { request } from "../src/api.ts";

const id = "G" + "a".repeat(64);
const head = { identity: "b".repeat(64), revision: 4 };

test("权限状态无法核实时引导用户重查权限，不能误导去刷新任务列表", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "private-marker" }, { status: 503 }),
  );
  for (const path of ["/api/permissions", "/api/permissions/revoke"]) {
    await assert.rejects(
      request(
        path,
        "test",
        path.endsWith("/revoke") ? {} : undefined,
        AbortSignal.timeout(1000),
      ),
      { message: "暂时无法核实本机权限。" },
    );
  }
});

const grant = {
  id,
  source: "example",
  collection: "sample",
  count: 1,
  action: "store",
  time: "2026-04-15T08:00:00Z",
};

test("区分本机接收、存储、阅读和授权回执，拒绝矛盾的计数和修订", async () => {
  for (const g of [
    grant,
    { ...grant, action: "read" },
    { ...grant, action: "collect", count: 0 },
  ]) {
    const value = { head, grants: [g] };
    assert.deepEqual(permissions(value), value);
  }
  for (const value of [
    { head: { identity: "", revision: 0 }, grants: [] },
    { head: { ...head, revision: 0 }, grants: [grant] },
    { head, grants: [grant, grant] },
    ...[
      { source: "unknown" },
      { collection: "other" },
      { id: "../private" },
      { action: "send" },
      { action: "collect" },
      { count: 0 },
      { time: "2026-02-30T00:00:00Z" },
    ].map((changes) => ({ head, grants: [{ ...grant, ...changes }] })),
  ])
    assert.throws(() => permissions(value), /格式/);
  const cmd = {
    requestKey: "1".repeat(32),
    expectedIdentity: head.identity,
    expectedRevision: 0,
  };
  const signed = {
    id: "G2da73797232afd93c35df9395adf6c331b07f247ac4ce96bddb7cf75ab70acca",
    revision: 1,
    current: 2,
    revoked: true,
  };
  assert.deepEqual(await receipt(signed, cmd), signed);
  for (const change of [
    { id: "G" },
    { revision: 0 },
    { current: 0 },
    { revoked: "true" },
  ])
    await assert.rejects(receipt({ ...signed, ...change }, cmd), /格式/);
});

test("撤权、预检超时和容量不足显示下一步，不回显服务端详情", async (t) => {
  let code = 403,
    reason = "denied";
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: reason, detail: "secret" }, { status: code }),
  );
  const call = () =>
    request("/api/archive", "synthetic", undefined, AbortSignal.timeout(1000));
  await assert.rejects(call(), /许可|权限/);
  code = 410;
  reason = "expired";
  await assert.rejects(call(), /重新预检/);
  code = 409;
  reason = "capacity";
  await assert.rejects(call(), /容量/);
});

test("原修订相同的其他决定或被撤销目标本身不能冒充本次撤销回执", async () => {
  const cmd = {
    requestKey: "1".repeat(32),
    expectedIdentity: head.identity,
    expectedRevision: 1,
    grant: id,
  };
  const result = {
    id: "G2da73797232afd93c35df9395adf6c331b07f247ac4ce96bddb7cf75ab70acca",
    current: 2,
    revision: 2,
    revoked: false,
  };
  assert.deepEqual(await receipt(result, cmd), result);
  for (const change of [{ id }, { revoked: true }])
    await assert.rejects(
      async () => receipt({ ...result, ...change }, cmd),
      /格式/,
    );
});

test("ChatGPT 许可必须属于合法本机集合", () => {
  const chat = { ...grant, source: "chatgpt", collection: "set-1" };
  const value = { head, grants: [chat] };
  assert.deepEqual(permissions(value), value);
  for (const collection of [
    "set-0",
    "set-01",
    "set-10000",
    "set-1/",
    "sample",
  ]) {
    assert.throws(
      () => permissions({ head, grants: [{ ...chat, collection }] }),
      /格式/,
    );
  }
});

test("可查回的导出清单必须关联到接收许可，不得重复、跨来源或超量", () => {
  const accepted = {
    ...grant,
    count: 0,
    action: "collect",
    source: "chatgpt",
    collection: "set-1",
  };
  const status = { head, grants: [accepted], previews: [id] };
  assert.deepEqual(permissions(status), status);
  const ids = ["a", "b", "c"].map((letter) => "G" + letter.repeat(64));
  const three = ids.map((id) => ({ ...accepted, id }));
  const two = { head, grants: three, previews: ids.slice(0, 2) };
  assert.deepEqual(permissions(two), two);
  assert.throws(() => permissions({ ...two, previews: ids }), /格式/);
  for (const changes of [
    { grants: [grant] },
    { grants: [{ ...accepted, source: "example", collection: "sample" }] },
    { previews: [id, id] },
    { previews: [id + "a"] },
    { previews: ["G" + "f".repeat(64)] },
    { previews: "other" },
  ]) {
    assert.throws(() => permissions({ ...status, ...changes }), /格式/);
  }
});

test("整库阅读单独标明目录类型，不能代替原文权限或上传来源", () => {
  for (const collection of ["vault", "sources"]) {
    const value = { ...grant, action: "read", source: "markdown", collection };
    assert.deepEqual(permissions({ head, grants: [value] }).grants, [value]);
    assert.equal(
      sourceLabel(value),
      collection === "vault" ? "主库全部 Markdown" : "资料库全部 Markdown",
    );
    assert.throws(() => sourceScope(value.source, value.collection), /格式/);
    for (const change of [
      { action: "store" },
      { action: "collect", count: 0 },
      { collection: "private" },
      { count: 2 },
    ]) {
      assert.throws(
        () => permissions({ head, grants: [{ ...value, ...change }] }),
        /格式/,
      );
    }
  }
});

test("词条结果分开确认保存和阅读，只认本地挑词与隔离模拟两类", () => {
  for (const [collection, label] of [
    ["local", "本地挑词"],
    ["sample", "模拟建议"],
  ]) {
    for (const action of ["read", "store"]) {
      const g = { ...grant, source: "ime-result", collection, action };
      assert.deepEqual(permissions({ head, grants: [g] }).grants, [g]);
      assert.equal(sourceLabel(g), label + " · 处理结果");
      for (const bad of [
        { action: "collect", count: 0 },
        { action: "export" },
        { collection: "real" },
        { count: 2 },
        { imeVersion: 2 },
      ])
        assert.throws(() => permissions({ head, grants: [{ ...g, ...bad }] }));
    }
  }
});

test("仅展示有界的词典模拟批准，不允许其他许可套用其限期和范围", () => {
  const t = Math.floor(Date.parse(grant.time) / 1000);
  const g = {
    ...grant,
    action: "simulate",
    source: "ime-model",
    collection: "dictionary",
    count: 2,
    expires: t + 900,
  };
  const read = (x) => permissions({ head, grants: [x] }).grants[0];
  assert.deepEqual(read(g), g);
  assert.equal(sourceLabel(g), "词典建议 · 仅本机");
  for (const bad of [
    { action: "read" },
    { source: "ime-result" },
    { collection: "personal" },
    { imeVersion: 2 },
    { count: 0 },
    { count: 66 },
    { expires: undefined },
    { expires: t },
    { expires: t + 2.5 },
    { expires: t + 901 },
    { text: "原文" },
  ])
    assert.throws(() => read({ ...g, ...bad }));
  assert.throws(() => read({ ...grant, expires: g.expires }));
});

test("本机会话和问答派发的决定独立展示，不能借用笔记批准", () => {
  const session = { ...grant, source: "chat", collection: "offline" };
  const send = {
    ...grant,
    source: "chat-model",
    collection: "chat.ask",
    action: "offline",
    expires: Math.floor(Date.parse(grant.time) / 1000) + 600,
  };
  const intent = permissions({
    head,
    grants: [{ ...send, collection: "dictionary.intent" }],
  });
  assert.match(sourceLabel(intent.grants[0]), /意图/u);
  for (const g of [session, { ...session, action: "read" }, send]) {
    const v = permissions({ head, grants: [g] });
    assert.match(sourceLabel(v.grants[0]), /会话|问答/u);
  }
  for (const g of [
    { ...send, action: "simulate" },
    { ...send, collection: "dictionary" },
    { ...session, action: "offline" },
  ])
    assert.throws(() => permissions({ head, grants: [g] }));
});

test("三种离线用途的暂存许可只准同一条回应，不能充作派发、保存结果或阅读", () => {
  const at = Math.floor(Date.parse(grant.time) / 1000);
  const read = (x) => permissions({ head, grants: [x] }).grants[0];
  for (const collection of [
    "chat.ask",
    "dictionary.intent",
    "dictionary.suggest",
  ]) {
    const stage = {
      ...grant,
      source: "model-response",
      action: "store",
      collection,
      count: 1,
      expires: at + 900,
    };
    assert.deepEqual(read(stage), stage);
    assert.match(sourceLabel(stage), /暂存/u);
    for (const patch of [
      { expires: undefined },
      { expires: at },
      { expires: at + 901 },
      { action: "offline" },
      { action: "read" },
      { collection: "other" },
      { count: 2 },
      { reply: "原文" },
    ])
      assert.throws(() => read({ ...stage, ...patch }));
  }
});

test("一次签收的派发与暂存可同时展示，也可各自撤销和重开", () => {
  const reading = {
    ...grant,
    source: "markdown",
    action: "read",
    collection: "vault",
  };
  const field = {
    ...reading,
    id: "G" + "b".repeat(64),
    source: "ime-note",
    collection: "title",
  };
  const dispatch = {
    ...grant,
    id: "G" + "c".repeat(64),
    source: "ime-model",
    action: "offline",
    collection: "dictionary",
    expires: Math.floor(Date.parse(grant.time) / 1000) + 600,
  };
  const stage = {
    ...dispatch,
    id: "G" + "d".repeat(64),
    source: "model-response",
    action: "store",
    collection: "dictionary.suggest",
  };
  const read = (grants, revision = 3) =>
    permissions({ head: { ...head, revision }, grants }).grants;
  const outbound = { ...dispatch, action: "outbound" };
  assert.equal(read([stage, outbound, field, reading])[1].action, "outbound");
  assert.match(sourceLabel(outbound), /DeepSeek/u);
  assert.throws(() => read([{ ...outbound, source: "ime-result" }]));
  const all = [stage, dispatch, field, reading];
  assert.deepEqual(read(all), all);
  assert.deepEqual(read([stage, field, reading]), [stage, field, reading]);
  assert.deepEqual(read([dispatch, field, reading], 4), [
    dispatch,
    field,
    reading,
  ]);
  for (const malformed of [
    [stage, stage, field, reading],
    [stage, dispatch, field, reading, { ...stage, id: "G" + "e".repeat(64) }],
    [{ ...stage, collection: "chat.ask" }, dispatch, field, reading],
    [{ ...stage, expires: stage.expires - 1 }, dispatch, field, reading],
  ])
    assert.throws(() => read(malformed));
  assert.throws(() => read(all, 2));
});
