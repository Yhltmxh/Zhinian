/** 本机待办提醒只信任明确布尔值和匹配的偏好修订。 */
import assert from "node:assert/strict";
import test from "node:test";
import { request, Rejected } from "../src/api.ts";
import {
  reminderSettings,
  reminderResult,
} from "../src/settings/reminderState.ts";
import { reminderBadge } from "../src/messages/references.ts";

test("提醒开关与修订必须同时可核实，拒绝零修订已开启和额外权限", () => {
  for (const v of [
    { enabled: false, revision: 0 },
    { enabled: true, revision: 1 },
    { enabled: false, revision: 2 },
  ])
    assert.deepEqual(reminderSettings(v), v);
  for (const v of [
    [],
    null,
    {},
    { enabled: 0, revision: 0 },
    { enabled: true, revision: 0 },
    { enabled: false, revision: 1 },
    { enabled: true, revision: 2 },
    { enabled: true, revision: 0.5 },
    { enabled: false, revision: -1 },
    { enabled: true, revision: 2 ** 54 },
    { enabled: true, revision: 1, grant: "X" },
    { enabled: false, revision: 4, requestKey: "Z" },
    { enabled: false },
  ])
    assert.throws(() => reminderSettings(v));
});
test("提醒回执只能确认本次提交的开关值和下一修订", () => {
  const initial = { enabled: false, revision: 4 };
  const sent = { enabled: true, expectedRevision: 4 };
  const target = { enabled: true, revision: 5 };
  assert.deepEqual(reminderResult(target, sent), target);
  for (const v of [
    initial,
    { ...target, revision: 3 },
    { ...target, revision: 4 },
    { ...target, enabled: false },
    { ...target, revision: 6 },
    { ...target, revision: 7 },
  ])
    assert.throws(() => reminderResult(v, sent));
});
test("工作台只显示待办数，部分不可用时不冒充总数", () => {
  const panel = {
    todos: [],
    updates: [{}],
    jobsUnavailable: false,
    backupsUnavailable: false,
    isolatedJobs: 0,
    isolatedBackups: 0,
  };
  assert.equal(reminderBadge(null), null);
  assert.equal(reminderBadge(panel), null);
  const one = { ...panel, todos: [{}] };
  assert.deepEqual(reminderBadge(one), { label: "1 条待办", text: "1" });
  for (const extra of [
    { isolatedJobs: 1 },
    { backupsUnavailable: true },
    { isolatedBackups: 1 },
    { jobsUnavailable: true },
  ]) {
    assert.match(reminderBadge({ ...one, ...extra }).label, /部分记录/);
    assert.equal(reminderBadge({ ...one, ...extra }).text, "1+");
  }
  const large = reminderBadge({ ...one, todos: Array(115) });
  assert.equal(large.text, "99+");
  assert.equal(large.label, "115 条待办");
});
test("设置冲突与存储故障分开提示，不向用户显示内部响应", async (t) => {
  let status = 409;
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "private-marker" }, { status }),
  );
  const change = () =>
    request("/api/settings/reminders", "paired", {}, AbortSignal.timeout(1000));
  await assert.rejects(
    change(),
    (err) => err instanceof Rejected && err.message.includes("提醒设置已变化"),
  );
  status = 503;
  await assert.rejects(change(), { message: "暂时无法核实提醒设置。" });
});
