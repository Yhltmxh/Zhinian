/** 备份不能靠成功状态或文件名推断已归档。逐项校验显示依据与请求归属。 */
import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import {
  backupJob,
  backupPanel,
  backupReceipt,
  newerBackups,
} from "../src/tasks/backups.ts";
import { request, Rejected } from "../src/api.ts";

const identity = "e".repeat(64);
const target = "1".repeat(64);
const head = { identity, revision: 5 };
const key = "c".repeat(32);
const hash = (x) => createHash("sha256").update(x).digest("hex");
const grant = "G" + "d".repeat(64);
const vault = { name: "主库", id: "b".repeat(64), grant };
const status = {
  head,
  grants: [
    {
      id: grant,
      source: "markdown",
      collection: "vault",
      count: 1,
      action: "read",
    },
  ],
};
const cmd = {
  expectedIdentity: identity,
  expectedRevision: 4,
  requestKey: key,
  target,
  vault: vault.id,
  attachments: false,
  history: true,
};
const now = "2026-10-01T12:34:56.12345678Z";
const base = {
  id: "B" + hash("local\0backup\0" + key),
  target,
  vault: true,
  sources: false,
  attachments: false,
  history: true,
  created: now,
  updated: now,
  review: false,
};
const queued = {
  ...base,
  revision: 1,
  state: "queued",
  grant: "G" + hash(identity + "\0local\0" + key),
};
const summary = {
  vault: 10,
  sources: 0,
  records: 3,
  bytes: 1304,
  skipped: 2,
  excluded: 3,
  oversize: 1,
  unselected: 4,
  restricted: 1,
  unverified: 5,
};
const verified = {
  ...base,
  state: "verified",
  revision: 5,
  cutoff: now,
  size: 5802,
  digest: "f".repeat(64),
  summary,
};
const failed = {
  ...base,
  state: "failed",
  revision: 2,
  reason: "interrupted",
  review: true,
};
const panel = {
  head,
  target: { name: "备份目录", id: target },
  vault,
  sources: {},
  jobs: [verified],
  isolated: 1,
};

test("本次目标、库选择和权限修订都要能核对", () => {
  const p = backupPanel(panel, status);
  assert.equal(p.target.id, target);
  assert.deepEqual(p.vault, vault);
  assert.equal(p.sources, null);
  assert.equal(p.isolated, 1);
  assert.equal(backupPanel({ ...panel, target: {} }, status).target, null);
  for (const patch of [
    { head: { ...head, revision: 6 } },
    { target: { id: target, name: "a/b" } },
    { target: vault },
    { target: { id: vault.id, name: "主库" } },
    { vault: { ...vault, grant: queued.grant } },
    { isolated: -1 },
    { jobs: [verified, failed] },
    { jobs: [{ ...queued, grant }] },
    { jobs: [queued, { ...queued, id: "B" + identity }] },
    { jobs: null },
  ]) {
    assert.throws(() => backupPanel({ ...panel, ...patch }, status));
  }
});
test("核对单次签收与完整选择，拒绝他人回执或自行扩大范围", async () => {
  for (const j of [queued, verified, failed, { ...failed, review: false }]) {
    assert.equal((await backupReceipt(j, cmd)).id, j.id);
    // 查回丢失的签收会先核对整份清单，再用已解析的单条回执核对原命令。
    assert.equal((await backupReceipt(backupJob(j), cmd)).id, j.id);
  }
  for (const patch of [
    { id: "B" + identity },
    { grant },
    { sources: true },
    { vault: false, sources: true },
    { history: false },
    { attachments: true },
    { target: identity },
  ])
    await assert.rejects(backupReceipt({ ...queued, ...patch }, cmd));
});
test("区分校验完成、执行中和需人工核对，防止缺项被默认为零", () => {
  for (const [i, state] of ["preparing", "copying", "sealed"].entries()) {
    const active = { ...queued, state, revision: i + 2, cutoff: now };
    assert.equal(backupJob(active).state, state);
    assert.equal(
      backupJob({ ...failed, revision: i + 3, cutoff: now }).review,
      true,
    );
  }
  assert.deepEqual(backupJob(verified).summary, summary);
  assert.equal(backupJob({ ...queued, stopping: true }).stopping, true);
  assert.throws(() => backupJob({ ...queued, stopping: 1 }));
  assert.throws(() => backupJob({ ...verified, stopping: true }));
  for (const patch of [
    { review: true },
    { state: "failed" },
    { grant },
    { size: summary.bytes },
    { size: 2 ** 30 },
    { revision: 4 },
    { cutoff: undefined },
    { summary: null },
    { digest: "?" },
    { reason: "limit" },
    { updated: "2026-02-30T00:00:00Z" },
    { history: false },
  ])
    assert.throws(() => backupJob({ ...verified, ...patch }));
  for (const patch of [
    { excluded: undefined },
    { sources: 1 },
    { unverified: 0.1 },
    { skipped: 2 ** 31 },
    { restricted: -1 },
    { vault: 50001 },
    { bytes: NaN },
  ])
    assert.throws(() =>
      backupJob({ ...verified, summary: { ...summary, ...patch } }),
    );
  for (const patch of [
    { revision: 0 },
    { reason: "未知" },
    { cutoff: now },
    { review: undefined },
    { digest: identity },
    { summary },
  ])
    assert.throws(() => backupJob({ ...failed, ...patch }));
  for (const patch of [
    { grant: undefined },
    { revision: 2 },
    { state: "copying" },
    { size: 1 },
    { review: true },
  ])
    assert.throws(() => backupJob({ ...queued, ...patch }));
});
test("人工核对只属于指定的失败回执，无法核实时不接受确认", () => {
  const report = hash("本次失败回执");
  const pending = { ...failed, report };
  const checked = { ...pending, reviewed: true };
  assert.equal(backupJob(failed).report, undefined);
  assert.equal(backupJob(pending).report, report);
  assert.equal(backupJob(pending).reviewed, false);
  assert.equal(backupJob(checked).reviewed, true);
  assert.equal(backupJob(checked).state, "failed");
  for (const value of [
    { ...verified, report },
    { ...queued, reviewed: true },
    { ...failed, reviewed: true },
    { ...failed, report: "file" },
    { ...pending, reviewed: 1 },
    { ...pending, review: false },
    { ...checked, review: false },
  ])
    assert.throws(() => backupJob(value));
  // 核对记录损坏时，即使备份进度修订不变也必须重新提示。
  const past = backupPanel({ ...panel, jobs: [checked] }, status);
  const broken = backupPanel({ ...panel, jobs: [failed] }, status);
  assert.equal(newerBackups(past, broken).jobs[0].reviewed, false);
});

test("备份与扫描或上传互斥时说明需要等待，存储故障不推断为拒绝", async (t) => {
  let error = "backup_busy",
    status = 409;
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error }, { status }),
  );
  const send = (path) =>
    request("/api/" + path, "test", {}, new AbortController().signal);
  for (const p of ["jobs/demo", "directories/scan", "imports", "backups"])
    await assert.rejects(
      send(p),
      (e) => e instanceof Rejected && e.message.includes("备份"),
    );
  for (error of ["upload_busy", "scanning"])
    await assert.rejects(
      send("backups"),
      (e) => e instanceof Rejected && e.message.includes("稍后"),
    );
  status = 503;
  await assert.rejects(
    send("backups"),
    (e) => !(e instanceof Rejected) && e.message.includes("重启"),
  );
});

test("同一签收不倒退，隔离项和其他身份的结果不从旧视图补回", () => {
  const past = backupPanel(panel, status);
  const early = backupPanel({ ...panel, jobs: [queued] }, status);
  const isolated = backupPanel({ ...panel, jobs: [] }, status);
  assert.equal(newerBackups(past, early).jobs[0].state, "verified");
  assert.equal(newerBackups(early, past).jobs[0].state, "verified");
  assert.deepEqual(newerBackups(past, isolated), isolated);
  assert.deepEqual(
    newerBackups({ ...past, head: { identity: target, revision: 5 } }, early),
    early,
  );
});
