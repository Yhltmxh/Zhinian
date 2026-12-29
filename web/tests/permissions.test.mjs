/** 本机许可只按可识别用途提示用户，旧决定与新许可不能混用。 */
import test from "node:test";
import assert from "node:assert/strict";
import { permissions, receipt } from "../src/permissions.ts";
import { request } from "../src/api.ts";

const id = "G" + "a".repeat(64);
const head = { identity: "b".repeat(64), revision: 4 };
const grant = {
  id,
  source: "example",
  collection: "sample",
  count: 1,
  action: "store",
  time: "2026-04-15T08:00:00Z",
};

test("区分本机接收、存储、阅读和授权回执，拒绝矛盾的计数和修订", () => {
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
  const signed = { id, revision: 1, current: 2, revoked: true };
  assert.deepEqual(receipt(signed), signed);
  for (const change of [
    { id: "G" },
    { revision: 0 },
    { current: 0 },
    { revoked: "true" },
  ])
    assert.throws(() => receipt({ ...signed, ...change }), /格式/);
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
