/** 本机离线问答只接受当前会话和用户实际勾选的有序上文。 */
import test from "node:test";
import assert from "node:assert/strict";
import { sessions, verifyPreview, conversation } from "../src/chat/records.ts";
const id = "a".repeat(64),
  grant = "G" + id;
const session = {
  id,
  created: "2026-10-20T11:10:09Z",
  store: grant,
  read: "G" + "b".repeat(64),
};
const head = { identity: "d".repeat(64), revision: 3 };
const profile = {
  provider: "离线",
  account: "测试",
  endpoint: "https://test.invalid/v1/chat/completions",
  name: "demo",
  protocol: "chat-completions",
  contextTokens: 4096,
  outputTokens: 256,
};
const recipient = { profile, revision: 1, override: false };
const selected = [{ question: "问题", answer: "回答", job: id }];
const messages = [
  { role: "system", content: "指令" },
  { role: "user", content: "问题" },
  { role: "assistant", content: "回答" },
  { role: "user", content: "追问" },
];

test("拒绝混入上文、改角色、换词典模型或把模拟结果标成真实", () => {
  const v = {
    head,
    scope: id,
    pending: false,
    ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 120 },
    messages,
    recipient,
  };
  const read = (x) => verifyPreview(x, head, "追问", selected);
  assert.equal(read(v).messages.length, 4);
  for (const bad of [
    { messages: messages.toReversed() },
    { messages: [...messages, messages[0]] },
    { recipient: { ...recipient, override: true } },
    { head: { ...head, revision: 4 } },
    {
      messages: messages.map((m, i) =>
        i === 2 ? { ...m, content: "夹带" } : m,
      ),
    },
  ])
    assert.throws(() => read({ ...v, ...bad }));
  const panel = { head, simulation: true, sessions: [session] };
  assert.equal(sessions(panel).sessions.length, 1);
  assert.throws(() => sessions({ ...panel, simulation: false }));
  assert.throws(() => sessions({ ...panel, sessions: [session, session] }));
});
test("会话修订、任务归属与模拟用量需一致", () => {
  const reading = { known: "", missing: 0, conflicts: 0, overflow: false };
  const usage = {
    simulation: true,
    tasks: [],
    models: [],
    all: {
      count: 0,
      uncertain: 0,
      input: reading,
      output: reading,
      total: reading,
    },
  };
  const view = { session, head, revision: 0, turns: [], usage };
  assert.equal(conversation(view, id).revision, 0);
  assert.throws(() => conversation(view, head.identity));
  assert.throws(() => conversation({ ...view, revision: 1 }, id));
  assert.throws(() =>
    conversation({ ...view, usage: { ...usage, simulation: false } }, id),
  );
});
