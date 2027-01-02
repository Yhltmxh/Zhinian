/** 用错误响应验证 API 边界不会把未知数据交给页面。 */
import test from "node:test";
import assert from "node:assert/strict";
import { inspection } from "../src/api.ts";

test("保留四条原话和分开的统计", () => {
  const message = { role: "user", text: "  我选 B。" };
  const value = {
    ready: [{ title: "8.1", messages: [message, message, message, message] }],
    invalid: 1,
    duplicates: 1,
  };
  assert.deepEqual(inspection(value), value);
});
test("未知角色、缺项、矛盾或负数计数均停止展示", () => {
  for (const value of [
    null,
    {},
    { ready: [], duplicates: -1, invalid: 1 },
    { ready: [], duplicates: 0, invalid: 0 },
    { ready: [], duplicates: 1, invalid: 1 },
    ...[
      null,
      [],
      [{ role: "system", text: "X" }],
      [{ role: "user" }],
      [{ role: "user", text: "  " }],
    ].map((messages) => ({
      ready: [{ title: "X", messages }],
      duplicates: 0,
      invalid: 0,
    })),
  ])
    assert.throws(() => inspection(value), /格式/);
});

import { request } from "../src/api.ts";

test("发送到固定同源地址并在会话过期时停止", async (t) => {
  const observed = [];
  const signal = AbortSignal.timeout(1000);
  t.mock.method(globalThis, "fetch", async (path, init) => {
    observed.push({ path, init });
    return Response.json({ error: "session_expired" }, { status: 401 });
  });
  for (const url of [
    "//invalid.example/api/demo",
    "https://invalid.example",
    "/api/../admin",
    "/api/demo?token=x",
  ])
    await assert.rejects(request(url, "synthetic", {}, signal));
  assert.equal(observed.length, 0);
  await assert.rejects(request("/api/demo", "synthetic", {}, signal), /过期/);
  assert.equal(observed.length, 1);
  const { path, init } = observed[0];
  assert.equal(path, "/api/demo");
  assert.equal(init.method, "POST");
  assert.equal(init.redirect, "error");
  assert.equal(init.credentials, "omit");
  assert.equal(init.cache, "no-store");
  assert.equal(init.mode, "same-origin");
  assert.equal(init.headers["X-Zhinian-Session"], "synthetic");
  assert.equal(init.headers["X-Zhinian-Request"], "1");
  assert.equal(init.signal.aborted, false);
});

test("显示失败时提示检查启动窗口，原错误不回显", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "private_marker" }, { status: 503 }),
  );
  await assert.rejects(
    request("/api/ticket", "", {}, AbortSignal.timeout(1000)),
    /启动窗口/,
  );
});

test("旧修订、隔离和保存不明分别提示先核对，拒绝信息不转述", async (t) => {
  let status = 409;
  let code = "conflict";
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: code, detail: "private_marker" }, { status }),
  );
  const call = () =>
    request("/api/jobs/demo", "synthetic", {}, AbortSignal.timeout(1000));
  await assert.rejects(call(), /已变化/);
  code = "isolated";
  await assert.rejects(call(), /隔离/);
  status = 503;
  await assert.rejects(call(), /先.*任务/);
});

test("词条来源和处理结果区分撤权、检查占用与过期决定，不回显原因正文", async (t) => {
  let status = 403,
    error = "private_marker";
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error, detail: "private_marker" }, { status }),
  );
  for (const path of [
    "check-sources",
    "review",
    "read-result",
    "save-result",
  ]) {
    const call = () =>
      request("/api/ime/" + path, "synthetic", {}, AbortSignal.timeout(1500));
    status = 403;
    await assert.rejects(call(), /笔记.*结果.*许可/u);
    status = 409;
    for (error of ["scanning", "backup_busy"])
      await assert.rejects(call(), /检查目录或备份/u);
    error = "conflict";
    await assert.rejects(call(), /审阅.*变化.*核对/u);
    status = 503;
    await assert.rejects(call(), /无法核实.*来源/u);
  }
});

test("离线任务区分检查占用、授权已满和普通冲突", async (t) => {
  let error;
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error, detail: "private_marker" }, { status: 409 }),
  );
  for (const path of ["model-jobs", "model-cancel", "model-candidates"]) {
    const call = () =>
      request("/api/ime/" + path, "synthetic", {}, AbortSignal.timeout(1500));
    for (error of ["backup_busy", "scanning"])
      await assert.rejects(call(), /检查目录或备份/u);
    error = "capacity";
    await assert.rejects(call(), /已达容量上限/u);
    error = "conflict";
    await assert.rejects(call(), /任务进度.*变化/u);
  }
});

test("任务只读轮询的修订冲突提示正在核对，不引导重复确认", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "conflict" }, { status: 409 }),
  );
  await assert.rejects(
    request(
      "/api/ime/model-jobs",
      "synthetic",
      undefined,
      AbortSignal.timeout(1500),
    ),
    /进度已更新.*自动核对/u,
  );
});

test("本机会话重查碰到进度变化时只补查一次，沿用原会话与截止信号", async (t) => {
  const calls = [];
  const signal = AbortSignal.timeout(1000);
  const body = { session: "a".repeat(64) };
  t.mock.method(globalThis, "fetch", async (path, init) => {
    calls.push({ path, init });
    return calls.length === 1
      ? Response.json({ error: "conflict" }, { status: 409 })
      : Response.json({ revision: 2 });
  });
  for (const path of [
    "/api/chat/history",
    "/api/chat/turns",
    "/api/chat/progress",
  ]) {
    calls.length = 0;
    const query = path.endsWith("/progress")
      ? { ...body, job: "b".repeat(64) }
      : path.endsWith("/turns")
        ? body
        : undefined;
    const result = await request(path, "synthetic", query, signal);
    assert.deepEqual(result, { revision: 2 });
    assert.equal(calls.length, 2);
    assert.deepEqual(calls[0], calls[1]);
    assert.equal(calls[1].init.signal, signal);
  }
});

test("持续冲突停在第二次读取，拒绝、过期、取消和提交都不能触发补查或重发", async (t) => {
  const session = "a".repeat(64);
  // 通过发送前的请求头校验，确保断言覆盖已经交给传输的命令。
  const submission = {
    session,
    intake: "G" + "b".repeat(64),
    ticket: { seal: "c".repeat(64) },
  };
  for (const [action, status, error, expected] of [
    ["turns", 409, "conflict", 2],
    ["turns", 409, "backup_busy", 1],
    ["turns", 403, "denied", 1],
    ["progress", 409, "conflict", 2],
    ["progress", 403, "denied", 1],
    ["history", 401, "session_expired", 1],
    ["input", 409, "conflict", 1],
    ["preview", 409, "conflict", 1],
    ["send", 409, "conflict", 1],
    ["cancel", 409, "conflict", 1],
  ]) {
    const fetch = t.mock.method(globalThis, "fetch", async () =>
      Response.json({ error }, { status }),
    );
    await assert.rejects(
      request(
        "/api/chat/" + action,
        "synthetic",
        action === "history"
          ? undefined
          : action === "turns"
            ? { session }
            : submission,
        AbortSignal.timeout(1000),
      ),
    );
    assert.equal(fetch.mock.callCount(), expected, action);
    fetch.mock.restore();
  }
});

test("切出页面时中止的查询即使迟到冲突也不能继续", async (t) => {
  const control = new AbortController();
  const fetch = t.mock.method(globalThis, "fetch", async () => {
    control.abort();
    return Response.json({ error: "conflict" }, { status: 409 });
  });
  await assert.rejects(
    request("/api/chat/history", "synthetic", undefined, control.signal),
    { name: "AbortError" },
  );
  assert.equal(fetch.mock.callCount(), 1);
});

test("笔记预览超出上下文时提示减少选材或调整输出上限", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "chat_length" }, { status: 413 }),
  );
  await assert.rejects(
    request(
      "/api/ime/model-preview",
      "synthetic",
      {},
      AbortSignal.timeout(1000),
    ),
    /选材.+输出上限/u,
  );
});

test("问答区分问题上传大小与模型容量，不回显后台内容", async (t) => {
  const id = "1".repeat(64);
  let reason = "too_large";
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: reason }, { status: 413 }),
  );
  const send = () =>
    request(
      "/api/chat/preview",
      "synthetic",
      { session: id, intake: "G" + id },
      AbortSignal.timeout(1000),
    );
  await assert.rejects(send(), /请缩短本条消息/u);
  reason = "chat_length";
  await assert.rejects(send(), /缩小上文范围/u);
  reason = "NEVER_KEEP_TRACE";
  await assert.rejects(send(), (e) => !e.message.includes(reason));
});
