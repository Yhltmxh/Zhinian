/** 问答只接受当前会话及本次范围内有序的完整上文。 */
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
    step: "chat.ask",
    template: "ask-v1",
    scope: id,
    pending: false,
    ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 120 },
    messages,
    recipient,
  };
  const read = (x) => verifyPreview(x, head, "追问", selected);
  assert.equal(read(v).messages.length, 4);
  for (const bad of [
    { template: "intent-v2" },
    { template: undefined },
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

test("理解本句不能追加上文、冒用问答或隐含执行", () => {
  const v = {
    step: "dictionary.intent",
    template: "intent-v1",
    head,
    scope: id,
    pending: false,
    ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 150 },
    messages: [messages[0], messages[3]],
    recipient: { ...recipient, override: true },
  };
  const read = (raw, history = []) =>
    verifyPreview(raw, head, "追问", history, "dictionary.intent");
  assert.equal(read(v).step, "dictionary.intent");
  assert.throws(() => read({ ...v, template: "intent-v2" }));
  assert.throws(() => read({ ...v, template: "intent-v3" }));
  assert.throws(() => read({ ...v, messages }, selected));
  assert.throws(() => read({ ...v, step: "chat.ask" }));
  assert.throws(() => read({ ...v, done: true }));
});
test("协议意图预览只接受新版指令和本句，不得沿用旧任务模板", async () => {
  const { deepSeek } = await import("../src/models/options.ts");
  for (const mode of ["live", "isolated", "local"]) {
    const v = {
      step: "dictionary.intent",
      template: "intent-v3",
      head,
      scope: id,
      pending: false,
      ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 150 },
      messages: [messages[0], messages[3]],
      recipient: {
        profile: { ...deepSeek, account: "测试" },
        revision: 1,
        override: true,
        mode,
        keyVersion: id,
        ...(mode === "isolated" ? { target: id } : {}),
      },
    };
    const read = (raw, history = []) =>
      verifyPreview(raw, head, "追问", history, "dictionary.intent", mode);
    assert.equal(read(v).template, "intent-v3");
    assert.throws(() => read({ ...v, template: "intent-v2" }));
    assert.throws(() => read({ ...v, messages }, selected));
  }
});
test("三种用途按同一时点核账，不能漏项、重复或混入任务正文", async () => {
  const { chatJobs } = await import("../src/chat/records.ts");
  const z = { known: "", missing: 0, conflicts: 0, overflow: false };
  const zero = { count: 0, uncertain: 0, input: z, output: z, total: z };
  const report = { simulation: true, tasks: [], models: [], all: zero };
  const panel = {
    head,
    simulation: true,
    jobs: [],
    questions: report,
    intent: report,
    gap: false,
    wordModels: [],
    words: zero,
    overall: zero,
    models: [],
  };
  assert.equal(chatJobs(panel).overall.count, 0);
  assert.equal(chatJobs(panel).cleanupPending, false);
  assert.equal(
    chatJobs({ ...panel, cleanupPending: true }).cleanupPending,
    true,
  );
  for (const cleanupPending of [false, ".writing-response-", 1, {}, null])
    assert.throws(() => chatJobs({ ...panel, cleanupPending }));
  const one = { known: "40", missing: 0, conflicts: 0, overflow: false };
  const missing = { ...z, missing: 1 };
  const total = {
    count: 1,
    uncertain: 0,
    input: missing,
    output: missing,
    total: one,
  };
  const group = { model: "demo", totals: total };
  const row = {
    step: "dictionary.intent",
    session: id,
    task: {
      id,
      approval: grant,
      created: session.created,
      revision: 3,
      state: "completed",
      cancelled: false,
      model: "demo",
    },
  };
  const intent = {
    simulation: true,
    tasks: [
      {
        job: id,
        attempt: head.identity,
        started: session.created,
        state: "received",
        ...group,
      },
    ],
    models: [group],
    all: total,
  };
  const valued = {
    ...panel,
    jobs: [row],
    intent,
    models: [group],
    overall: total,
  };
  assert.equal(chatJobs(valued).overall.total.known, "40");
  const book = { ...row, tools: true };
  assert.equal(chatJobs({ ...valued, jobs: [book] }).jobs[0].tools, true);
  for (const patch of [
    { tools: false },
    { tools: "true" },
    { kind: "dictionary" },
    { session: "" },
    { step: "chat.ask" },
  ])
    assert.throws(() => chatJobs({ ...valued, jobs: [{ ...book, ...patch }] }));
  const serviceGroup = (model) => ({
    ...panel,
    live: true,
    simulation: false,
    questions: { ...report, simulation: false },
    intent: { ...report, simulation: false },
    words: total,
    overall: total,
    wordModels: [{ ...group, model }],
    models: [{ ...group, model }],
  });
  assert.equal(chatJobs(serviceGroup("deepseek-v4-pro")).live, true);
  const custom = serviceGroup("sample/chat:1");
  custom.wordModels[0].custom = custom.models[0].custom = true;
  assert.equal(chatJobs(custom).live, true);
  delete custom.wordModels[0].custom;
  assert.throws(() => chatJobs(custom));
  for (const model of ["demo", "sk-SYNTHETIC", "ZHINIAN-OFFLINE-SYNTHETIC"])
    assert.throws(() => chatJobs(serviceGroup(model)));
  const unavailable = structuredClone(valued);
  unavailable.intent.tasks[0].reason = "unavailable";
  unavailable.jobs[0].task.state = "restricted";
  assert.equal(chatJobs(unavailable).intent.tasks[0].reason, "unavailable");
  assert.equal(chatJobs(unavailable).overall.total.known, "40");
  unavailable.intent.tasks[0].reason = "source";
  assert.throws(() => chatJobs(unavailable));
  unavailable.intent.tasks[0].reason = "unavailable";
  unavailable.intent.tasks[0].state = "invalid";
  unavailable.jobs[0].task.state = "invalid";
  assert.throws(() => chatJobs(unavailable));
  // 旧离线演示允许相同的服务商名称。缺省模式必须沿用原回答和原用量。
  const legacy = {
    ...recipient,
    profile: { ...profile, provider: "DeepSeek" },
  };
  const view = {
    session,
    head,
    revision: 1,
    usage: intent,
    turns: [
      {
        step: "chat.ask",
        job: id,
        task: row.task,
        recipient: legacy,
        question: "问题",
        answer: "原回答",
        history: [],
      },
    ],
  };
  assert.equal(conversation(view, id).turns[0].answer, "原回答");
  assert.throws(() => conversation(view, id, "isolated"));
  const older = structuredClone(view);
  older.turns[0].recipient.profile.account = "SK-测试组";
  older.turns[0].recipient.profile.provider = "Bearer 合成";
  const original = conversation(older, id);
  assert.equal(original.turns[0].answer, "原回答");
  assert.doesNotMatch(JSON.stringify(original), /SK-测试组|Bearer 合成/u);
  assert.throws(() => conversation(older, id, "local"));
  const other = "b".repeat(64);
  const doubled = {
    ...total,
    count: 2,
    input: { ...missing, missing: 2 },
    output: { ...missing, missing: 2 },
    total: { ...one, known: "80" },
  };
  const mixed = {
    ...valued,
    jobs: [row, { ...row, step: "chat.ask", task: { ...row.task, id: other } }],
    questions: { ...intent, tasks: [{ ...intent.tasks[0], job: other }] },
    models: [{ ...group, totals: doubled }],
    overall: doubled,
  };
  assert.throws(() => chatJobs(mixed));
  for (const patch of [
    { models: [{ ...group, model: "unknown" }] },
    { gap: true },
    { intent: report },
    { words: total },
    { models: [] },
    { jobs: [row, row] },
    { jobs: [{ ...row, question: "隐私" }] },
    { simulation: false },
  ])
    assert.throws(() => chatJobs({ ...valued, ...patch }));
});

test("普通和隔离会话必须明示模式，预览只认对应的官方选项及凭据版本", () => {
  const saved = {
    ...profile,
    provider: "DeepSeek",
    endpoint: "https://api.deepseek.com/chat/completions",
    name: "deepseek-flash",
  };
  for (const mode of ["local", "isolated", "live"]) {
    const v = { head, simulation: false, sessions: [session], mode };
    assert.equal(sessions(v).mode, mode);
    assert.throws(() => sessions({ ...v, simulation: true }));
    assert.throws(() => sessions({ ...v, mode: "network" }));
    const target = {
      ...recipient,
      profile: saved,
      mode,
      keyVersion: id,
      ...(mode === "isolated" ? { target: id } : {}),
    };
    const call = (r) =>
      verifyPreview(
        {
          head,
          step: "chat.ask",
          template: "ask-v1",
          scope: id,
          pending: false,
          ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 600 },
          messages,
          recipient: r,
        },
        head,
        "追问",
        selected,
        "chat.ask",
        mode,
      );
    assert.equal(call(target).recipient.mode, mode);
    for (const changed of [
      { keyVersion: "" },
      { mode: "demo" },
      { target: "" },
      { profile },
      { profile: { ...saved, name: "other" } },
      { profile: { ...saved, endpoint: "https://localhost/" } },
      { key: "sensitive" },
    ]) {
      assert.throws(() => call({ ...target, ...changed }));
    }
    assert.throws(() => call(recipient));
  }
});

test("隔离签收按原问题分开批准派发与暂存，只预览实例没有派发命令", async () => {
  const { chatDispatch } = await import("../src/chat/records.ts");
  const expires = Math.floor(Date.now() / 1000) + 180;
  const plan = {
    recipient: { mode: "isolated" },
    ticket: { expires },
    pending: false,
  };
  const choice = { send: true, stage: true, retry: false };
  assert.deepEqual(chatDispatch(plan, choice), { dispatch: true, stage: true });
  const live = { ...plan, recipient: { mode: "live" } };
  const approved = { ...choice, charge: true };
  assert.equal(chatDispatch(live, choice), null);
  assert.equal(chatDispatch(plan, approved), null);
  assert.deepEqual(chatDispatch(live, approved), {
    dispatch: true,
    stage: true,
    charge: true,
  });
  for (const change of [{ send: false }, { stage: false }, { charge: false }])
    assert.equal(chatDispatch(live, { ...approved, ...change }), null);
  for (const change of [
    { pending: true },
    { retry: id },
    { ticket: { expires: 0 } },
  ])
    assert.equal(chatDispatch({ ...live, ...change }, approved), null);
  for (const missing of [{ send: false }, { stage: false }])
    assert.equal(chatDispatch(plan, { ...choice, ...missing }), null);
  for (const change of [
    { pending: true },
    { retry: id },
    { ticket: { expires: 0 } },
    { recipient: { mode: "local" } },
  ])
    assert.equal(chatDispatch({ ...plan, ...change }, choice), null);
  assert.deepEqual(
    chatDispatch({ ...plan, retry: id }, { ...choice, retry: true }),
    { dispatch: true, stage: true },
  );
  assert.deepEqual(chatDispatch({ ...plan, recipient }, undefined), {
    dispatch: true,
  });
});

test("本句确认只能接回同会话、同一读权和本次任务刚选定的本机目标", async () => {
  const { hintFocus } = await import("../src/chat/dictionary.ts");
  const match = {
    job: id,
    session: session.id,
    read: session.read,
    generation: 2,
  };
  const ref = "f".repeat(64);
  const saved = {
    ...match,
    focus: ref,
    expires: Math.floor(Date.now() / 1000) + 60,
  };
  assert.equal(hintFocus(saved, match), ref);
  for (const changed of [
    { job: ref },
    { session: ref },
    { read: grant },
    { generation: 3 },
  ])
    assert.equal(hintFocus(saved, { ...match, ...changed }), "");
  assert.equal(hintFocus({ ...saved, expires: 0 }, match), "");
  assert.equal(hintFocus(null, match), "");
});

test("正式历史列表只允许有读权的会话显示本机标题", () => {
  const item = { ...session, title: "周末去骑车" };
  const view = { head, mode: "live", simulation: false, sessions: [item] };
  assert.throws(() => sessions(view));
  assert.equal(sessions(view, true).sessions[0].title, item.title);
  for (const bad of [
    { ...item, read: "" },
    { ...item, title: "问".repeat(33) },
    { ...item, title: null },
  ]) {
    assert.throws(() => sessions({ ...view, sessions: [bad] }, true));
  }
  assert.throws(() => sessions({ ...view, mode: "local" }, true));
});

test("自动上文只带本会话最近 32 轮完整问答，允许缩减至零", async () => {
  const records = await import("../src/chat/records.ts");
  const turns = Array.from({ length: 38 }, (_, i) => ({
    step: "chat.ask",
    job: String(i),
    question: "问题",
    answer: "回答",
    task: { state: "completed" },
  }));
  turns[30].step = "dictionary.intent";
  turns[31].answer = "";
  turns[36].task.state = "running";
  const selected = records.recentAnswers(turns, 32);
  assert.equal(selected.length, 32);
  assert.equal(selected[0].job, "3");
  assert.deepEqual(
    selected.slice(-2).map((t) => t.job),
    ["35", "37"],
  );
  assert.equal(records.recentAnswers(turns, 0).length, 0);
  assert.equal(records.recentAnswers(turns, 1)[0].job, "37");
  assert.equal(records.recentAnswers(turns, 99).length, 32);
  assert.throws(() => records.recentAnswers(turns, -1));
});

test("连续发送必须逐字核对同一全局设置、有效凭据和当条用途", async () => {
  const { directDispatch } = await import("../src/chat/send.ts");
  const { deepSeek } = await import("../src/models/options.ts");
  const p = { ...deepSeek, account: "测试" };
  const target = {
    profile: p,
    mode: "live",
    override: false,
    revision: 2,
    keyVersion: id,
  };
  const raw = {
    head,
    step: "chat.ask",
    template: "ask-v1",
    scope: id,
    pending: false,
    ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 120 },
    messages,
    recipient: target,
  };
  const stream = (value) =>
    verifyPreview(value, head, "追问", selected, "chat.ask", "live", true);
  const ready = stream({ ...raw, stream: true });
  assert.throws(() => stream(raw));
  assert.throws(() =>
    verifyPreview(
      { ...raw, stream: true },
      head,
      "追问",
      selected,
      "chat.ask",
      "live",
    ),
  );
  assert.throws(() => stream({ ...raw, stream: false }));
  const check = (changes = {}, destination = {}) =>
    directDispatch(
      {
        ...ready,
        ...changes,
        recipient: { ...ready.recipient, ...destination },
      },
      { ...p },
      2,
      id,
    );
  assert.deepEqual(check(), { dispatch: true, charge: true, stage: true });
  for (const change of [
    { stream: false },
    { pending: true },
    { retry: id },
    { template: "intent-v2" },
    { step: "dictionary.intent" },
    { ticket: { seal: id, expires: 0 } },
  ])
    assert.throws(() => check(change));
  for (const destination of [
    { mode: "isolated" },
    { override: true },
    { revision: 3 },
    { keyVersion: head.identity },
    { profile: { ...p, account: "其他配置" } },
    { profile: { ...p, outputTokens: p.outputTokens + 1 } },
  ])
    assert.throws(() => check({}, destination));
  assert.throws(() => directDispatch(ready, p, 2, ""));
});

test("临时正文只能交给当前任务，结束、换会话或夹带未知字段时不可沿用", async () => {
  const { chatProgress } = await import("../src/chat/records.ts");
  const v = {
    session: id,
    job: head.identity,
    text: "**正在回答**🌱",
    active: true,
  };
  const read = (change) => chatProgress({ ...v, ...change }, id, head.identity);
  assert.equal(read({}).text, v.text);
  assert.equal(read({ active: false, text: "" }).active, false);
  assert.equal(
    read({ active: false, text: "", answer: "已确认" }).text,
    "已确认",
  );
  for (const bad of [
    { active: false },
    { active: 1 },
    { session: head.identity },
    { job: id },
    { answer: "错误" },
    { active: false, text: "", answer: " " },
    { active: false, text: "", answer: "已确认", extra: true },
    { text: "中".repeat(22000) },
    { text: "\u0000" },
    { text: [] },
  ])
    assert.throws(() => read(bad));
});

test("用途由本轮决定，工具预览不能与问答或旧意图互换", async () => {
  const list = (s) =>
    sessions({ mode: "live", simulation: false, sessions: [s], head }, true)
      .sessions[0];
  assert.throws(() => list({ ...session, kind: "document" }));
  assert.throws(() => list({ ...session, kind: "dictionary" }));
  assert.equal("kind" in list(session), false);
  const { deepSeek } = await import("../src/models/options.ts");
  const { toolDispatch } = await import("../src/chat/send.ts");
  const target = {
    profile: { ...deepSeek, account: "测试" },
    mode: "live",
    override: false,
    revision: 2,
    keyVersion: id,
  };
  const v = {
    head,
    step: "dictionary.intent",
    template: "dictionary-tools-v2",
    scope: id,
    pending: false,
    ticket: { seal: id, expires: Math.floor(Date.now() / 1000) + 120 },
    messages: [messages[0], messages[3]],
    recipient: target,
  };
  const check = (x) =>
    verifyPreview(
      x,
      head,
      "追问",
      [],
      "dictionary.intent",
      "live",
      false,
      true,
    );
  const ok = check(v);
  assert.throws(() => check({ ...v, template: "dictionary-tools-v1" }));
  assert.throws(() =>
    verifyPreview(v, head, "追问", [], "dictionary.intent", "live"),
  );
  assert.throws(() => check({ ...v, template: "intent-v3" }));
  assert.throws(() => check({ ...v, messages }));
  const send = (changes) =>
    toolDispatch({ ...ok, ...changes }, target.profile, 2, id, false);
  assert.deepEqual(send({}), { dispatch: true, stage: true, charge: true });
  for (const bad of [
    { pending: true },
    { retry: id },
    { step: "chat.ask" },
    { template: "intent-v3" },
    { recipient: { ...target, override: true } },
    { recipient: { ...target, keyVersion: "" } },
  ])
    assert.throws(() => send(bad));
});

test("同一输入框只在相关消息上提供词典工具，补充、选择和决定不外发", async () => {
  const { messageScope } = await import("../src/chat/maintenance-actions.ts");
  for (const q of [
    "查短码 zncs",
    "顺便把 goroutine 加到我的词典里",
    "把知年加到词典，拼音 zhi nian",
    "我的词典里有多少个词？",
    "有没有「重庆银行」这个词？",
    "查一下“收到，稍后回复。”",
    "新增快捷短语 收到，稍后回复。 短码 sdhf",
    "帮忙查查个人词库里的重码",
    "比较第 1 版和第 3 版词表",
    "从词典里排除 zncs",
    "以前加过「知年」吗？",
    "帮忙看看有没有「知年」这条记录",
    "帮我查一下‘收到，稍后回复。’",
    "我平时打字经常用到「知年」，帮忙收进个人词库，读作 zhi nian",
    "能帮我把「知年」加进词库吗？",
    "把「代码」加进词典",
    "帮我在词典里添加一个新词「云原生」",
    "新增词条“别名”，拼音 bie ming",
    "给我的词库加一条「不用客气」，短码 byk",
    "查一下「函数」",
  ])
    assert.equal(messageScope(q, false, false, 0), "tools", q);
  for (const q of [
    "Go 的 goroutine 是什么？",
    "接着讲讲 Go 的 channel。",
    "介绍一下 Python 的字典",
    "什么是词典？",
    "帮我写个查询词典的函数",
    "查一下天气",
    "怎么用 Python 查词典？",
    "比较一下英语词典和汉语词典的区别",
    "代码里的「词条」什么意思？",
    "查一下 go 的语法",
    "比较一下两个语言",
    "把它改成 Python",
    "我不想把它加到词典",
    "不要把「代码」加进词典",
    "他说“把代码加进词典”，是什么意思？",
    "她说「查词典」",
    "示例是把「函数」添加到词典",
    "下面是示例\n查短码 abc",
    "有哪些票？",
    "好",
    "第2条",
  ])
    assert.equal(messageScope(q, false, false, 0), "answer", q);
  for (const q of [
    "太长了，以后敲 gr 就出这句吧",
    "把它改成 sh",
    "排除它",
    "恢复那条",
    "它的出处",
  ])
    assert.equal(messageScope(q, true, false, 1), "tools", q);
  for (const q of [
    "好",
    "确认保存",
    "取消",
    "还是用 grt 吧",
    "拼音 zhi nian",
    "短码 gr",
  ])
    assert.equal(messageScope(q, false, true, 0), "local", q);
  assert.equal(messageScope("第二条", false, false, 2), "local");
  assert.equal(messageScope("gor", false, true, 0, "phrase"), "local");
  assert.equal(messageScope("zhi nian", false, true, 0, "word"), "local");
  assert.equal(messageScope("gor", false, true, 0), "answer");
  assert.equal(messageScope("what is go?", false, true, 0, "word"), "answer");
  assert.equal(messageScope("go routine", false, true, 0, "phrase"), "answer");
  assert.equal(messageScope("刚才的代码呢？", true, false, 1), "answer");
  assert.equal(messageScope("把它改成 sh", false, false, 0), "answer");
});
