/** 逐次核对正式和模拟用量与任务记录，保留零、未知和冲突的区别。 */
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

test("正式服务只认回执摘要，禁止混入试用和冒充已停用面板", () => {
  const model = "deepseek-flash";
  const row = {
    ...attempt,
    model,
    responseDigest: "3".repeat(64),
    requestDigest: "a".repeat(64),
  };
  const live = {
    ...panel,
    simulation: false,
    live: true,
    jobs: [{ ...job, model }],
    usage: {
      ...panel.usage,
      simulation: false,
      tasks: [row],
      models: [{ ...byModel, model }],
    },
  };
  for (const name of ["demo", "sk-SYNTHETIC", "ZHINIAN-OFFLINE-SYNTHETIC"]) {
    const wrong = structuredClone(live);
    wrong.jobs[0].model =
      wrong.usage.tasks[0].model =
      wrong.usage.models[0].model =
        name;
    assert.throws(() => modelJobs(wrong));
  }
  const custom = structuredClone(live);
  custom.jobs[0].model =
    custom.usage.tasks[0].model =
    custom.usage.models[0].model =
      "sample/chat:1";
  custom.jobs[0].custom = custom.usage.models[0].custom = true;
  assert.equal(modelJobs(custom).jobs[0].model, "sample/chat:1");
  delete custom.usage.models[0].custom;
  assert.throws(() => modelJobs(custom));
  const verified = modelJobs(live);
  assert.equal(verified.live, true);
  assert.equal(verified.usage.tasks[0].requestDigest, row.requestDigest);
  for (const change of [
    { requestNumber: "trial-request-1" },
    { responseDigest: "" },
    { requestDigest: "service-id" },
    { raw: "payload" },
  ])
    assert.throws(() =>
      modelJobs({
        ...live,
        usage: { ...live.usage, tasks: [{ ...row, ...change }] },
      }),
    );
  for (const change of [
    { live: false },
    { simulation: true },
    { usage: panel.usage },
  ])
    assert.throws(() => modelJobs({ ...live, ...change }));
  assert.throws(() =>
    modelJobs({ ...panel, usage: { ...panel.usage, tasks: [row] } }),
  );
});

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
  const single = { ...selection, fields: selection.fields.slice(1) };
  assert.deepEqual(
    selectionFor({ ...raw, selection: single }, job.id, status),
    single,
  );
  for (const fields of [
    [],
    [selection.fields[0], selection.fields[0]],
    [
      selection.fields[0],
      { ...selection.fields[1], grant: selection.fields[0].grant },
    ],
  ]) {
    assert.throws(() =>
      selectionFor(
        { ...raw, selection: { ...selection, fields } },
        job.id,
        status,
      ),
    );
  }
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

test("离线进度、尝试、取消修订与提交时核对的模型一致", () => {
  const empty = {
    count: 0,
    uncertain: 0,
    input: total(),
    output: total(),
    total: total(),
  };
  const blank = {
    ...panel,
    usage: { simulation: true, all: empty, tasks: [], models: [] },
  };
  for (const state of [
    "not_sent",
    "unknown",
    "rejected",
    "invalid",
    "paused",
    "limited",
    "unverified",
  ]) {
    assert.throws(() => modelJobs({ ...panel, jobs: [{ ...job, state }] }));
  }
  assert.throws(() => modelJobs(blank));
  assert.throws(() =>
    modelJobs({ ...panel, jobs: [{ ...job, cancelled: true }] }),
  );
  assert.ok(
    modelJobs({ ...panel, jobs: [{ ...job, cancelled: true, revision: 4 }] }),
  );
  assert.ok(modelJobs({ ...blank, gap: true }));
  assert.ok(modelJobs({ ...blank, jobs: [{ ...job, state: "not_sent" }] }));
  assert.ok(
    modelJobs({ ...blank, jobs: [{ ...job, state: "running", revision: 2 }] }),
  );
  assert.ok(modelJobs({ ...panel, jobs: [{ ...job, state: "restricted" }] }));
});
test("签收与复用的模型必须来自当前预览，指定原任务时要核对任务号", () => {
  assert.throws(() => modelJob(job, { model: "elsewhere" }));
  assert.throws(() =>
    modelJob(job, { model: "demo", existing: "2".repeat(64) }),
  );
  assert.deepEqual(modelJob(job, { model: "demo", existing: job.id }), job);
});

test("只按已核对的状态展示拒绝原因和本机接收编号", () => {
  for (const [state, reason] of [
    ["rejected", "auth"],
    ["rejected", "balance"],
    ["limited", "rate"],
    ["invalid", "declined"],
    ["invalid", "stage"],
    ["invalid", "source"],
  ]) {
    const read = (extra) =>
      modelJobs({
        ...panel,
        jobs: [{ ...job, state }],
        usage: {
          ...panel.usage,
          tasks: [
            {
              ...attempt,
              state,
              reason,
              requestNumber: "trial-request-42",
              ...extra,
            },
          ],
        },
      });
    const info = read({}).usage.tasks[0];
    assert.equal(info.reason, reason);
    assert.equal(info.requestNumber, "trial-request-42");
    for (const v of [
      { reason: "free text" },
      { reason: state === "invalid" ? "auth" : "declined" },
      { reason: state === "limited" ? "auth" : "rate" },
      { requestNumber: "ZHINIAN-OFFLINE-secret" },
      { requestNumber: "" },
      { reason: null },
    ])
      assert.throws(() => read(v));
  }
});
