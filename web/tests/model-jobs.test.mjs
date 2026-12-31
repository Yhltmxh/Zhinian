/** 只接受模拟的逐次用量与任务记录，保留零、未知和冲突的区别。 */
import assert from "node:assert/strict";
import test from "node:test";
import {
  modelJobs,
  tokenCount,
  modelJob,
  selectionFor,
} from "../src/models/jobs.ts";
import { permissions } from "../src/permissions.ts";

const head = { identity: "a".repeat(64), revision: 7 };
const when = "2026-12-31T10:30:12Z";
const approval = "G" + "a".repeat(64);
const job = {
  id: "1".repeat(64),
  approval,
  model: "demo",
  state: "waiting_review",
  revision: 3,
  created: when,
  cancelled: false,
};
const total = (known = "", missing = 0) => ({
  known,
  missing,
  conflicts: 0,
  overflow: false,
});
const totals = {
  count: 1,
  uncertain: 0,
  input: total("120"),
  output: total("30"),
  total: total("150"),
};
const byModel = { model: job.model, totals };
const attempt = {
  job: job.id,
  attempt: "b".repeat(64),
  state: "received",
  started: when,
  ...byModel,
};
const panel = {
  head,
  simulation: true,
  gap: false,
  jobs: [job],
  usage: { simulation: true, all: totals, tasks: [attempt], models: [byModel] },
};

test("离线报告只认本任务，显示已知用量并单列未知", () => {
  const v = modelJobs(panel);
  assert.deepEqual(v.jobs[0], job);
  assert.equal(tokenCount(v.usage.all.total), "150 Token");
  assert.equal(tokenCount(total("150", 1)), "已知 150 Token，另 1 次用量未知");
  assert.equal(tokenCount(total("", 2)), "用量未知（2 次）");
  assert.equal(tokenCount(total("0")), "0 Token");
  assert.match(tokenCount({ ...total("", 1), conflicts: 1 }), /冲突/u);
  assert.match(tokenCount({ ...total(), overflow: true }), /超出/u);
  for (const change of [
    (v) => {
      v.jobs.push(job);
    },
    (v) => {
      v.jobs[0].created = "昨天";
    },
    (v) => {
      v.usage.tasks[0].job = "7".repeat(64);
    },
    (v) => {
      v.usage.tasks.push(attempt);
    },
    (v) => {
      v.usage.models[0].model = "wrong";
    },
    (v) => {
      v.usage.simulation = false;
    },
    (v) => {
      v.usage.all.total.known = "10.1";
    },
    (v) => {
      v.usage.all.total.known = "9223372036854775808";
    },
    (v) => {
      v.usage.all = { ...v.usage.all, total: total("149") };
    },
    (v) => {
      v.usage.all.total.overflow = true;
    },
    (v) => {
      v.usage.all.total.conflicts = 1;
    },
    (v) => {
      v.usage.all.total.cost = 1;
    },
    (v) => {
      v.jobs[0].answer = "无权限";
    },
  ]) {
    const invalid = structuredClone(panel);
    change(invalid);
    assert.throws(() => modelJobs(invalid));
  }
  assert.throws(() => modelJob({ ...job, approval: job.id }));
  assert.throws(() => modelJob({ ...job, state: "fake" }));
});
test("仅离线批准与离线结果允许相应来源，用途过期不替代演示", () => {
  const dispatch = {
    id: approval,
    source: "ime-model",
    action: "offline",
    collection: "dictionary",
    count: 2,
    time: when,
    expires: Math.floor(Date.parse(when) / 1000) + 900,
  };
  const result = {
    id: "G" + "b".repeat(64),
    source: "ime-result",
    action: "read",
    collection: "offline",
    count: 1,
    time: when,
  };
  const grants = [dispatch, result];
  assert.deepEqual(permissions({ head, grants }).grants, grants);
  for (const v of [
    { ...dispatch, source: "ime" },
    { ...dispatch, expires: 0 },
    { ...result, action: "offline" },
  ])
    assert.throws(() => permissions({ head, grants: [v] }));
});
test("接手只复用已核实的任务、选择和字段许可", () => {
  const selection = {
    note: "a".repeat(64),
    read: "G" + "c".repeat(64),
    fields: [
      { id: "b".repeat(64), grant: "G" + "d".repeat(64) },
      { id: "e".repeat(64), grant: "G" + "f".repeat(64) },
    ],
  };
  const status = {
    head,
    grants: [
      { id: selection.read, source: "markdown", collection: "vault" },
      ...selection.fields.map((f) => ({ id: f.grant, source: "ime-note" })),
    ],
  };
  const raw = { selection, task: job.id, mode: "offline", head };
  assert.deepEqual(selectionFor(raw, job.id, status), selection);
  for (const bad of [
    { ...raw, task: "9".repeat(64) },
    { ...raw, mode: "sample" },
    { ...raw, head: { ...head, revision: 8 } },
    {
      ...raw,
      selection: {
        ...selection,
        fields: [...selection.fields, selection.fields[0]],
      },
    },
  ])
    assert.throws(() => selectionFor(bad, job.id, status));
  assert.throws(() =>
    selectionFor(raw, job.id, { ...status, grants: status.grants.slice(0, 2) }),
  );
});
