/** 临时导出仅在获准后发给当前本机，清单项不含原话。 */
import test from "node:test";
import assert from "node:assert/strict";
import { Rejected, request } from "../src/api.ts";

const id = "G" + "c".repeat(64);
const ticket = { grant: id, collection: 2 };
const file = new File(["synthetic"], "forbidden-name.data", {
  type: "text/html",
});

test("文件按二进制原样交给已配对的本机，禁止带入文件名、路径或自动重传", async (t) => {
  const calls = [];
  t.mock.method(globalThis, "fetch", async (path, init) => {
    calls.push({ path, ...init });
    return Response.json({ ok: true });
  });
  const send = (body) =>
    request("/api/imports/inspect", "paired", body, AbortSignal.timeout(1000));
  await send({ ...ticket, file });
  assert.equal(calls.length, 1);
  const call = calls[0];
  assert.equal(call.body, file);
  assert.equal(call.headers["Content-Type"], "application/octet-stream");
  assert.equal(call.headers["X-Zhinian-Upload"], id);
  assert.equal(call.headers["X-Zhinian-Collection"], "2");
  assert.equal(call.headers["X-Zhinian-Session"], "paired");
  assert.ok(!JSON.stringify(call.headers).includes(file.name));
  assert.equal(call.mode, "same-origin");
  assert.equal(call.cache, "no-store");
  assert.equal(call.redirect, "error");
  for (const changes of [
    { grant: "bad" },
    { collection: 0 },
    { collection: "2" },
    { file: "/path" },
    { file: new Blob() },
    { path: "private" },
  ]) {
    await assert.rejects(send({ ...ticket, file, ...changes }));
  }
  assert.equal(calls.length, 1);
});

test("接收时资源占用说明未接单，查回时占用则保留原查询", async (t) => {
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "upload_busy" }, { status: 409 }),
  );
  await assert.rejects(
    request(
      "/api/imports/inspect",
      "paired",
      { ...ticket, file },
      AbortSignal.timeout(1000),
    ),
    (e) => e instanceof Rejected && /临时清单/.test(e.message),
  );
  await assert.rejects(
    request(
      "/api/imports/preview",
      "paired",
      ticket,
      AbortSignal.timeout(1000),
    ),
    (e) => !(e instanceof Rejected) && /稍后/.test(e.message),
  );
});
