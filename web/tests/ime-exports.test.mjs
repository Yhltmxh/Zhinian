/** 查回签收只凭原号码。未知状态、目录或任务不进入确认。 */
import test from "node:test";
import assert from "node:assert/strict";
import { exportJob, exportPanel } from "../src/ime/exports.ts";

const id = "E" + "3".repeat(64);
const grant = "G" + "4".repeat(64);
const target = "b".repeat(64);
const now = "2026-12-30T11:02:03Z";
const exported = {
  id,
  target,
  version: 1,
  revision: 5,
  state: "exported",
  created: now,
  updated: now,
};
const panel = {
  head: { identity: "1".repeat(64), revision: 7 },
  revision: 2,
  target: { id: target, name: "合成" },
  jobs: [exported],
  latest: id,
  blocked: "",
};

test("词表导出清单按目标核对原签收号，历史事实不推定部署", () => {
  assert.deepEqual(exportPanel(panel), panel);
  const blocked = { ...panel, blocked: "denied", needed: 1 };
  assert.deepEqual(exportPanel(blocked), blocked);
  const other = {
    ...panel,
    target: { id: "c".repeat(64), name: "独立" },
    latest: "",
  };
  assert.deepEqual(exportPanel(other), other);
  const noTarget = { ...panel, target: {}, latest: "", blocked: "unavailable" };
  assert.equal(exportPanel(noTarget).target, null);
  const held = {
    ...panel,
    blocked: "changed",
    jobs: [{ ...exported, state: "review", reason: "changed", revision: 6 }],
  };
  assert.deepEqual(exportPanel(held), held);
  for (const patch of [
    { head: null },
    { target: {} },
    { blocked: "running" },
    { blocked: "denied" },
    { needed: 2 },
    { needed: 2, blocked: "denied" },
    { latest: "" },
    { latest: "E" + "a".repeat(64) },
    { target: { id: target, name: "../私有" } },
    { target: { id: target, name: "a\\b" } },
    { target: { id: target, name: "合成", grant } },
    { jobs: [exported, exported] },
    { jobs: [{ ...exported, target: "d".repeat(64) }] },
    {
      jobs: [{ ...exported, state: "queued", revision: 1, grant }],
      latest: "",
    },
    { revision: 0 },
    { jobs: [{ ...exported, version: 4 }] },
    { source: "私有" },
  ])
    assert.throws(() => exportPanel({ ...panel, ...patch }), /格式/);
});

test("导出任务的取消只能用于仍在执行的原签收，未知结果不给重试依据", () => {
  const queued = { ...exported, state: "queued", revision: 1, grant };
  const data = { ...panel, blocked: "pending", latest: "", jobs: [queued] };
  assert.deepEqual(exportPanel(data), data);
  for (const job of [
    { ...exported, state: "writing", revision: 2, grant },
    { ...exported, state: "staged", revision: 4, stopping: true },
    { ...exported, state: "publishing", revision: 4 },
    { ...exported, state: "expired", revision: 2, reason: "interrupted" },
    { ...exported, state: "cancelled", revision: 2 },
    { ...exported, state: "review", revision: 0, reason: "record" },
    { ...exported, state: "review", revision: 4, reason: "uncertain" },
  ])
    assert.deepEqual(exportJob(job), job);
  for (const patch of [
    { id: "B" + "a".repeat(64) },
    { version: 0 },
    { created: "昨天" },
    { grant },
    { revision: 2 },
    { state: "deployed" },
    { state: "review" },
    { state: "review", reason: "解释正文" },
    { state: "expired", reason: "record" },
    { state: "queued", revision: 1 },
    { state: "queued", revision: 1, grant, stopping: true },
    { state: "publishing", revision: 4, grant },
    { ticket: "回显" },
  ])
    assert.throws(() => exportJob({ ...exported, ...patch }), /格式/);
});

test("上次回执损坏或目标掉线时保留本次唯一的取消入口", () => {
  const active = {
    ...exported,
    id: "E" + "9".repeat(64),
    state: "queued",
    revision: 1,
    grant,
  };
  const record = {
    ...exported,
    state: "review",
    revision: 0,
    reason: "record",
  };
  const queued = {
    ...panel,
    jobs: [active, record],
    blocked: "review",
    latest: "",
  };
  assert.equal(exportPanel(queued).jobs[0].grant, grant);
  assert.equal(
    exportPanel({ ...queued, target: {}, blocked: "unavailable" }).jobs[0]
      .grant,
    grant,
  );
  assert.throws(() => exportPanel({ ...queued, blocked: "pending" }), /格式/);
  assert.throws(
    () => exportPanel({ ...queued, blocked: "review", jobs: [active] }),
    /格式/,
  );
  assert.throws(
    () =>
      exportPanel({
        ...queued,
        blocked: "pending",
        jobs: [active, { ...active, id }],
      }),
    /格式/,
  );
});
