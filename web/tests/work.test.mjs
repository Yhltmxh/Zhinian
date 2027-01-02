/** 仅在修订、差异和权限都一致时展示本机词典修改。 */
import test from "node:test";
import assert from "node:assert/strict";
import { editID, workList, editDetail, prepared } from "../src/chat/work.ts";
const session = "a".repeat(64),
  id = "b".repeat(64),
  check = "c".repeat(64),
  grant = "G" + check;
const head = { identity: id, revision: 5 };
const ticket = { session, id, revision: 2 };
const row = {
  id: "e".repeat(32),
  kind: "phrase",
  text: "合成短语",
  code: "hh",
  selected: true,
};
const status = { ...ticket, state: "pending", base: 1 };
const base = {
  ...status,
  head,
  check,
  action: "code",
  after: row,
  before: { ...row, code: "hx" },
  changes: {
    added: [],
    removed: [],
    changed: [{ before: { ...row, code: "hx" }, after: row }],
    unchanged: [],
  },
  blocked: false,
  keep: false,
  relations: [],
  conflicts: [],
  errors: [],
};
test("列表与本次差异都绑定会话、版本和待办身份", () => {
  assert.equal(
    workList({ head, session, items: [status] }, session).items.length,
    1,
  );
  assert.throws(() =>
    workList({ head, session, items: [status, status] }, session),
  );
  assert.equal(editDetail(base, ticket).change.after.code, "hh");
  for (const bad of [
    { id: check },
    { session: check },
    { revision: 1 },
    { check: "" },
    { state: "saved" },
    { state: "cancelled" },
    { state: "restricted" },
    { keep: true },
    { before: { ...row, id: "c".repeat(32) } },
    { changes: { added: [row], removed: [], changed: [], unchanged: [] } },
  ]) {
    assert.throws(() => editDetail({ ...base, ...bad }, ticket));
  }
  const saved = {
    ...status,
    head,
    state: "saved",
    receipt: { version: 2, grant },
    errors: [],
    conflicts: [],
    relations: [],
    blocked: false,
    keep: false,
  };
  assert.equal(editDetail(saved, ticket).change, null);
  assert.throws(() => editDetail({ ...saved, after: row }, ticket));
});
test("旧差异、过期或错误预览号均不能确认", () => {
  const v = editDetail(base, ticket);
  const offer = {
    check,
    grant,
    head,
    expires: new Date(Date.now() + 20000).toISOString(),
  };
  assert.equal(prepared(offer, v, grant).grant, grant);
  for (const wrong of [
    { check: id },
    { grant: "G" + id },
    { expires: "2001-01-01T00:00:00Z" },
  ])
    assert.throws(() => prepared({ ...offer, ...wrong }, v, grant));
});

test("待办号在首次签收前按原命令确定，丢失回执可以只查同一项", async () => {
  const { createHash } = await import("node:crypto");
  const key = "ab".repeat(16);
  const expected = createHash("sha256")
    .update(["dictionary-work-v1", session, key].join("\0"))
    .digest("hex");
  assert.equal(await editID(session, key), expected);
  assert.notEqual(await editID(id, key), expected);
  assert.notEqual(await editID(session, key + "a"), expected);
});
