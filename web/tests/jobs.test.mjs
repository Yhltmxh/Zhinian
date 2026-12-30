/** 任务回执不能凭旧修订、错配 ID 或伪造状态展示成功。 */
import test from "node:test";
import assert from "node:assert/strict";
import { job, listing, newer, taskGroup } from "../src/tasks/jobs.ts";

const id = "J" + "a".repeat(64);
const other = "J" + "b".repeat(64);
const pending = { outcome: "pending", reason: "" };
const done = { outcome: "done", reason: "" };
const duplicate = { outcome: "reused", reason: "duplicate" };
const failed = { outcome: "failed", reason: "invalid" };
const skipped = { outcome: "skipped", reason: "cancelled" };
const base = {
  id,
  kind: "demo",
  revision: 1,
  state: "queued",
  created: "2026-12-29T12:15:00Z",
  updated: "2026-12-29T12:15:00.123456789Z",
  items: [pending, pending, pending],
};
const finished = {
  ...base,
  revision: 5,
  state: "completed",
  items: [done, duplicate, failed],
};

test("按需处理程度区分运行、暂停、待核对和已结束，保留后台给出的实际状态", () => {
  const group = (value) => taskGroup(job(value));
  assert.equal(group(base), "active");
  assert.equal(group({ ...base, revision: 2, state: "running" }), "active");
  assert.equal(group(finished), "ended");
  assert.equal(
    group({
      ...base,
      state: "cancelled",
      revision: 2,
      items: [skipped, skipped, skipped],
    }),
    "ended",
  );
  for (const reason of ["storage", "file_conflict"]) {
    const issue = { outcome: "failed", reason };
    const entry = {
      ...base,
      kind: "import",
      state: "completed",
      revision: 3,
      items: [issue],
    };
    assert.equal(group(entry), "review");
    assert.equal(
      group({
        ...entry,
        state: "cancelled",
        revision: 4,
        items: [issue, skipped],
      }),
      "review",
    );
    assert.equal(
      group({ ...entry, state: "running", items: [issue, pending] }),
      "active",
    );
    assert.equal(
      group({
        ...entry,
        state: "paused",
        revision: 4,
        waitReason: "policy",
        items: [issue, pending],
      }),
      "paused",
    );
    assert.equal(entry.state, "completed");
  }
  assert.equal(
    group({
      ...base,
      kind: "import",
      state: "completed",
      revision: 3,
      items: [{ outcome: "failed", reason: "permission" }],
    }),
    "ended",
  );
});

test("已签收、停止、部分成功和隔离计数可分别查看", () => {
  for (const j of [
    base,
    finished,
    {
      ...base,
      revision: 3,
      state: "running",
      items: [skipped, pending, pending],
    },
    {
      ...base,
      revision: 4,
      state: "cancelled",
      items: [done, skipped, skipped],
    },
  ]) {
    assert.deepEqual(job(j, id), j);
    assert.deepEqual(listing({ jobs: [j], isolated: 1 }), {
      jobs: [j],
      isolated: 1,
    });
  }
});
test("拒绝错配 ID、未支持的状态、非法日期和矛盾进度", () => {
  assert.throws(() => job(base, other), /格式/);
  for (const revision of [1, 4, 6])
    assert.throws(() => job({ ...finished, revision }), /格式/);
  assert.throws(() => job({ ...base, revision: 2 }), /格式/);
  assert.throws(() => job({ ...base, state: "running", revision: 1 }), /格式/);
  for (const changes of [
    { id: "../private" },
    { kind: "other" },
    { state: "cancelled" },
    { state: "completed" },
    { state: "unknown" },
    { revision: 0 },
    { revision: 1.1 },
    { revision: 2 ** 54 },
    { created: "2025-02-30T12:10:00Z" },
    { updated: "2026" },
    { items: [] },
    { items: [pending, pending, null] },
    { items: [pending, pending, { outcome: "pending", reason: "raw" }] },
    { state: "running", items: [pending, done, pending] },
    { items: [done, duplicate, pending] },
    {
      state: "completed",
      items: [done, { outcome: "failed", reason: "duplicate" }, failed],
    },
  ])
    assert.throws(() => job({ ...base, ...changes }), /格式/);
  for (const data of [
    { jobs: [base, finished], isolated: 0 },
    { jobs: null, isolated: 0 },
    { jobs: [], isolated: -1 },
  ]) {
    assert.throws(() => listing(data), /格式/);
  }
});
test("同一任务的旧轮询不能盖过新回执或保留已不可见记录", () => {
  const old = { jobs: [base], isolated: 0 };
  const current = { jobs: [finished], isolated: 0 };
  assert.deepEqual(newer(current, old), current);
  assert.deepEqual(newer(old, current), current);
  const different = { jobs: [{ ...base, id: other }], isolated: 1 };
  assert.deepEqual(newer(current, different), different);
  assert.deepEqual(newer(null, old), old);
});

import { cancellation } from "../src/tasks/jobs.ts";
test("取消回执必须前进一代，命中所选目标且保留已确认结果", () => {
  const running = { ...base, revision: 2, state: "running" };
  const third = { ...running, revision: 3, items: [pending, pending, skipped] };
  const all = {
    ...running,
    state: "cancelled",
    revision: 3,
    items: [skipped, skipped, skipped],
  };
  const partial = { ...running, revision: 3, items: [done, pending, pending] };
  const rest = {
    ...partial,
    state: "cancelled",
    revision: 4,
    items: [done, skipped, skipped],
  };
  assert.deepEqual(cancellation(third, running, 3), third);
  assert.deepEqual(cancellation(all, running), all);
  assert.deepEqual(cancellation(rest, partial), rest);
  for (const [result, before, target] of [
    [running, running],
    [third, running, 2],
    [third, running],
    [all, running, 3],
    [{ ...all, revision: 4 }, partial],
    [{ ...third, revision: 4 }, running, 3],
    [{ ...third, created: "2026-01-01T01:02:03Z" }, running, 3],
    [rest, partial, 1],
    [rest, partial, 3],
  ])
    assert.throws(() => cancellation(result, before, target));
});

const storing = { ...base, kind: "import", items: [pending, pending] };
const blocked = {
  ...storing,
  revision: 4,
  state: "paused",
  waitReason: "policy",
  items: [done, pending],
};
const resumed = {
  ...storing,
  revision: 5,
  state: "running",
  items: [done, pending],
};

test("归档任务按选中数量显示，暂停原因与续办修订必须相符", () => {
  for (const value of [
    storing,
    blocked,
    resumed,
    { ...blocked, revision: 6 },
    { ...resumed, revision: 6, state: "completed", items: [done, duplicate] },
    { ...storing, revision: 5, state: "completed", items: [done, done] },
    { ...storing, revision: 7, state: "cancelled", items: [done, skipped] },
    ...["permission", "storage", "file_conflict", "invalid"].map((reason) => ({
      ...storing,
      state: "completed",
      revision: 4,
      items: [{ outcome: "failed", reason }, duplicate],
    })),
  ])
    assert.deepEqual(job(value), value);
  for (const value of [
    { ...storing, items: [] },
    { ...storing, items: Array(1001).fill(pending) },
    { ...base, state: "paused", waitReason: "policy", revision: 3 },
    { ...blocked, waitReason: undefined },
    { ...blocked, waitReason: "untrusted" },
    { ...blocked, revision: 3 },
    { ...blocked, revision: 5 },
    { ...resumed, revision: 4 },
    { ...resumed, waitReason: "policy" },
    {
      ...finished,
      items: [done, duplicate, { outcome: "failed", reason: "permission" }],
    },
    {
      ...storing,
      revision: 4,
      state: "completed",
      items: [done, { outcome: "failed", reason: "x" }],
    },
  ])
    assert.throws(() => job(value), /格式/);
});

test("停办和续办回执不可增加项、改变此前结果或命中其他任务", async () => {
  const { resumption } = await import("../src/tasks/jobs.ts");
  assert.deepEqual(resumption(resumed, blocked), resumed);
  for (const value of [
    { ...resumed, id: other },
    { ...resumed, revision: 7 },
    { ...resumed, items: [duplicate, pending] },
    { ...resumed, items: [done, pending, pending] },
    blocked,
  ])
    assert.throws(() => resumption(value, blocked), /格式/);
  assert.throws(
    () =>
      cancellation(
        {
          ...storing,
          state: "cancelled",
          revision: 2,
          items: [skipped, skipped, skipped],
        },
        storing,
      ),
    /格式/,
  );
});
