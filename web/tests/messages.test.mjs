/** 只接收当前工作台支持的记录引用，不展示任意标题、链接或伪造的待办。 */
import test from "node:test";
import assert from "node:assert/strict";
import { messages } from "../src/messages/references.ts";
import { request } from "../src/api.ts";

test("消息读取失败只提示重新核对消息，不带出后台原始错误", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "private-marker" }, { status: 503 }),
  );
  await assert.rejects(
    request("/api/messages", "paired", undefined, AbortSignal.timeout(1000)),
    { message: "暂时无法核实消息。" },
  );
});

const updated = "2026-12-30T01:00:00.00002Z";
const waiting = {
  kind: "import",
  event: "paused",
  id: "J" + "b".repeat(64),
  updated,
};
const review = {
  kind: "backup",
  event: "review",
  id: "B" + "1".repeat(64),
  updated,
};
const stopped = {
  kind: "demo",
  event: "cancelled",
  id: "J" + "c".repeat(64),
  updated,
};
const panel = {
  todos: [waiting, review],
  updates: [stopped],
  isolatedJobs: 1,
  isolatedBackups: 0,
  jobsUnavailable: false,
  backupsUnavailable: false,
};

test("待办和普通消息只引用对应类型的任务，来源不可用时可查另一来源", () => {
  assert.deepEqual(messages(panel), panel);
  const partial = { ...panel, todos: [waiting], backupsUnavailable: true };
  assert.deepEqual(messages(partial), partial);
  for (const event of ["failed", "verified"]) {
    const data = {
      ...panel,
      todos: [],
      updates: [
        { ...review, event },
        { ...waiting, event: "completed" },
      ],
    };
    assert.deepEqual(messages(data), data);
  }
});

test("不同分组不能重复同一编号，结果、种类、编号和来源可用性必须匹配", () => {
  for (const patch of [
    { todos: null },
    { updates: [review] },
    { todos: [stopped] },
    { todos: [waiting, waiting] },
    { updates: [{ ...waiting, event: "completed" }] },
    { updates: [{ ...stopped, event: "verified" }] },
    { todos: [{ ...review, event: "paused" }] },
    { todos: [{ ...waiting, id: review.id }] },
    { todos: [{ ...waiting, kind: "demo" }] },
    { todos: [{ ...review, id: "../file" }] },
    { todos: [{ ...review, updated: "2026-02-30T12:00:00Z" }] },
    { updates: [{ ...stopped, title: "额外标题" }] },
    { todoCount: 7 },
    { isolatedJobs: -1 },
    { isolatedBackups: 0.1 },
    { backupsUnavailable: true },
    { jobsUnavailable: true },
    { jobsUnavailable: 0 },
    { todos: [], updates: [], jobsUnavailable: true, isolatedJobs: 1 },
  ])
    assert.throws(() => messages({ ...panel, ...patch }), /格式/);
});

test("词表消息只引用原签收。待核对与已导出都不能借用其他任务类型", () => {
  const item = { ...review, id: "E" + "5".repeat(64), kind: "ime" };
  for (const event of ["exported", "expired", "cancelled"]) {
    const data = { ...panel, updates: [{ ...item, event }] };
    assert.deepEqual(messages(data), data);
  }
  for (const data of [
    { ...panel, todos: [item] },
    { ...panel, imeUnavailable: true },
  ]) {
    assert.deepEqual(messages(data), data);
  }
  for (const patch of [
    { todos: [item], imeUnavailable: true },
    { imeUnavailable: false },
    { updates: [item] },
    { updates: [{ ...item, event: "deployed" }] },
    { todos: [{ ...item, event: "exported" }] },
    { todos: [{ ...item, target: "私有" }] },
    { todos: [{ ...item, id: review.id }] },
  ])
    assert.throws(() => messages({ ...panel, ...patch }), /格式/);
});
