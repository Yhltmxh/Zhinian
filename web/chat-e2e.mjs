/** 在独立数据根试用对话。只在本机看合成内容，不打印响应、口令和消息正文。 */
import assert from "node:assert/strict";

const button = (p, name) => p.getByRole("button", { name, exact: true });
const link = (p, name) => p.getByRole("link", { name, exact: true });

/** 从全新演示实例建立一段可重开的离线问答，不创建或读取词表。 */
export async function chatFlow({ page, step, posts, pair }) {
  step("启用模拟问答");
  await link(page, "设置").click();
  await button(page, "编辑模型设置").click();
  await button(page, "填入离线示例").click();
  await button(page, "保存模型设置").click();
  await page.getByText(/已保存模型设置/u).waitFor();
  await link(page, "对话").click();
  await button(page, "新建并允许本机保存").click();
  await button(page, "允许读取并打开").click();
  const q = page.getByLabel("本轮输入", { exact: true });
  const first = "本次活动 A 是步行，B 是骑车。请只回复收到";
  const next = "刚才的 B 是什么？";
  const preview = button(page, "允许接收并预览");
  const send = button(page, "模拟发送");
  const turns = page.getByRole("article");
  let sends = 0;
  page.on("request", (r) => {
    if (new URL(r.url()).pathname === "/api/chat/send") sends++;
  });
  const count = () => sends;
  step("预览不派发，编辑即失效");
  await q.fill(first + "\n第二行");
  await preview.click();
  await send.waitFor();
  await q.fill(first);
  assert.equal(await send.count(), 0);
  assert.equal(count(), 0);
  await preview.click();
  await send.press("Enter");
  await turns.getByText("收到", { exact: true }).waitFor();
  assert.equal(count(), 1);
  step("勾选后逐条核对");
  await q.fill(next);
  await preview.click();
  const review = page.getByRole("region", { name: "本轮发送预览" });
  await review.waitFor();
  assert.equal(await review.getByText(first, { exact: true }).count(), 0);
  await page.getByLabel("选第 1 轮作上文").check();
  assert.equal(await send.count(), 0);
  await preview.click();
  await review.getByText(first, { exact: true }).waitFor();
  await send.click();
  await turns.getByText("骑车", { exact: true }).waitFor();
  assert.equal(count(), 2);
  step("换会话和重开不重发");
  const open = page.getByRole("button", { name: /^打开会话 /u });
  const name = await open.first().innerText();
  await q.fill("本页草稿");
  page.once("dialog", (d) => d.dismiss());
  await button(page, "新建并允许本机保存").click();
  assert.equal(await q.inputValue(), "本页草稿");
  await q.fill("");
  const sent = Promise.withResolvers(),
    go = Promise.withResolvers();
  await page.route(
    "**/api/chat/new",
    async (route) => {
      sent.resolve();
      await go.promise;
      await route.continue();
    },
    { times: 1 },
  );
  await button(page, "新建并允许本机保存").click();
  await sent.promise;
  try {
    assert.ok(await q.isDisabled());
  } finally {
    go.resolve();
  }
  await button(page, "允许读取并打开").click();
  await q.waitFor();
  assert.equal(await turns.count(), 0);
  await button(page, name).click();
  await turns.getByText("骑车", { exact: true }).waitFor();
  assert.equal(count(), 2);
  step("丢失回执只重查原任务");
  await page.route(
    "**/api/chat/send",
    async (route) => {
      const r = await route.fetch();
      assert.equal(r.status(), 202);
      await route.abort();
    },
    { times: 1 },
  );
  await q.fill("<b>只回复收到</b>");
  await preview.click();
  await send.click();
  await page.getByText(/已查回本轮签收/u).waitFor();
  await turns.getByText("<b>只回复收到</b>", { exact: true }).waitFor();
  assert.equal(await q.inputValue(), "");
  assert.equal(count(), 3);
  step("意图理解只核对本句，结果不能当作问答上文");
  await page.getByLabel("选第 1 轮作上文").check();
  const phrase = "刚那条的简码我想换一个，就用 pgdb 吧";
  await q.fill(phrase);
  await button(page, "请模型理解本句").click();
  await preview.click();
  await review.getByText(phrase, { exact: true }).waitFor();
  assert.equal(await review.getByText(first, { exact: true }).count(), 0);
  await send.click();
  await turns.getByText(/理解为.*pgdb/u).waitFor();
  step("确认建议只在本机要求明确对象，下一句仍按本地方式识别");
  await button(turns, "确认理解并在本机核对").click();
  const lookup = page.getByRole("region", { name: "词典查询结果" });
  await lookup.getByText(/请明确对象|尚未保存词典/u).waitFor();
  await q.fill("把知年的词面改成知春");
  await button(page, "允许接收并在本机核对").waitFor();
  assert.equal(count(), 4);
  await q.fill("");
  await page.getByLabel("选第 1 轮作上文").waitFor();
  assert.equal(await page.getByLabel("选第 4 轮作上文").count(), 0);
  await link(page, "任务").click();
  const charges = page.getByRole("region", { name: "离线调用与对话任务" });
  await charges.getByText(/普通问答 · 3 次/u).waitFor();
  await charges.getByText(/词典意图理解 · 1 次/u).waitFor();
  assert.equal(await charges.getByText(phrase, { exact: true }).count(), 0);
  await button(charges, "打开原会话").first().click();
  await turns.getByText(/理解为.*pgdb/u).waitFor();
  step("另页撤销本机会话阅读，不能保留上文");
  const read = await page
    .locator('.chat-sessions button[aria-current="true"] + small')
    .innerText();
  const id = /阅读许可 #(\w{8})/u.exec(read)[1];
  const other = await pair(true);
  await link(other, "设置").click();
  await button(other, "撤销本机阅读 #" + id).click();
  await button(other, "确认撤销").click();
  await button(page, "允许读取并打开").waitFor();
  assert.equal(await button(page, name).count(), 0);
  assert.equal(await turns.count(), 0);
  assert.equal(await q.count(), 0);
  assert.equal(count(), 4);
  assert.ok(!posts.some((p) => p.startsWith("/api/ime/model-")));
}

/** 沿用实际选材、暂缓和两版导出，新增的本机步骤不需要模型设置。 */
export async function dictionaryFlow({ page, step, posts }) {
  step("不配置模型，从当前词典读概况");
  await link(page, "对话").click();
  await button(page, "新建并允许本机保存").click();
  await button(page, "允许读取并打开").click();
  const box = page.getByLabel("本轮输入", { exact: true });
  const result = page.getByRole("region", { name: "词典查询结果" });
  async function ask(text) {
    await box.fill(text);
    await button(page, "允许接收并在本机核对").click();
    await result.waitFor();
  }
  await ask("我的词典现在怎么样？");
  await result.getByText(/个人词 1 条.*快捷短语 1 条/u).waitFor();
  await result.getByText(/暂缓 1/u).waitFor();
  await result.getByText(/最近成功导出第 2 版.*实际部署未知/u).waitFor();
  step("本机比较已保存的版本");
  await ask("比较第 1 版和第 2 版");
  await result
    .getByText(/新增 1.*未变 1/u)
    .first()
    .waitFor();
  step("不配置模型也可按刚查到的唯一短语核对新码，未保存待办可直接换问题");
  await ask("查找 知年评估");
  await button(result, "已指向此条").waitFor();
  step("改码有两个新值时保留本机入口和草稿，重新核对上次查词结果");
  const unclear = "把它的短码改成 pgdb 或 abcd";
  await button(page, "改词典").click();
  await ask(unclear);
  await result.getByText(/请明确对象或操作/u).waitFor();
  assert.equal(await box.inputValue(), unclear);
  assert.equal(await button(result, "保存待办并核对差异").count(), 0);
  assert.equal(await result.getByRole("article").count(), 0);
  await box.fill("只换一个");
  assert.equal(
    await button(page, "改词典").getAttribute("aria-pressed"),
    "true",
  );
  assert.equal(await button(page, "允许接收并预览").count(), 0);
  await button(result, "重新核对上次查词结果").click();
  await button(result, "已指向此条").waitFor();
  assert.equal(await box.inputValue(), "只换一个");
  await ask("把刚查到的那条的短码换成 pgdb，加进词典。");
  await button(result, "保存待办并核对差异").waitFor();
  assert.match(await result.innerText(), /知年评估.*pgdb/u);
  assert.ok(!posts.includes("/api/chat/send"));
  assert.ok(!posts.includes("/api/chat/change"));
  await ask("麻烦把刚查到的那条短码换成 pgdb");
  await button(result, "保存待办并核对差异").waitFor();
  assert.match(await result.innerText(), /知年评估.*pgdb/u);
  assert.ok(!posts.includes("/api/chat/change"));
  step("按拼音查找已采用的行并区分同一原建议");
  await ask("按拼音查 chong qing yin hang");
  await result.getByText("有多条记录，追问前请先选定一条。").waitFor();
  step("缺少指代时保留输入和原列表");
  await box.fill("把它改成 pgdb");
  await button(page, "允许接收并在本机核对").click();
  await page
    .getByText(/请先选定对象/u)
    .first()
    .waitFor();
  assert.equal(await box.inputValue(), "把它改成 pgdb");
  await button(result, "选定此条").first().click();
  await ask("它的出处");
  await result.getByText(/已收录.*原建议/u).waitFor();
  step("核对原候选和当时的短码冲突");
  await ask("有没有 PostgreSQL？上次为什么没采用？");
  await result
    .getByText(/PostgreSQL.*znpg/u)
    .first()
    .waitFor();
  await result.getByText(/短码重复.*知年评估/u).waitFor();
  await result.getByText(/没有记录暂缓理由/u).waitFor();
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 0);
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 2);
  return { page, ask, box, result };
}

/** 在同一隔离实例中从两页继续待办，丢回执时只重读原清单。 */
export async function dictionaryEditFlow(context) {
  const { step, pair, posts, calls } = context;
  const { page, ask, result } = await dictionaryFlow(context);
  step("必须由人恢复暂缓项后再签收修改");
  await ask("把它改成 pgsql，加进词典。");
  step("恢复后的迟到核对不能替换第二次查询");
  const waiting = Promise.withResolvers();
  const released = Promise.withResolvers();
  await page.route(
    "**/api/chat/dictionary",
    async (route) => {
      const response = await route.fetch();
      waiting.resolve();
      await released.promise;
      await route.fulfill({ response });
    },
    { times: 1 },
  );
  await button(result, "恢复待审并核对").click();
  const limit = setTimeout(
    () => waiting.reject(new Error("未收到原核对")),
    10000,
  );
  try {
    await waiting.promise;

    await ask("我的词典现在怎么样？");
    await result.getByText(/个人词 1 条.*快捷短语 1 条/u).waitFor();
  } finally {
    clearTimeout(limit);
    released.resolve();
  }
  await button(page, "停止等待待办").waitFor({ state: "hidden" });
  assert.equal(
    await result.getByText(/个人词 1 条.*快捷短语 1 条/u).count(),
    1,
  );
  await ask("有没有 PostgreSQL？");
  await ask("把它改成 pgsql，加进词典。");
  await result
    .getByText(/待审.*PostgreSQL/u)
    .first()
    .waitFor();
  step("首次签收后丢掉回执，按原命令号找回唯一待办");
  await page.route(
    "**/api/chat/change",
    async (route) => {
      const r = await route.fetch();
      assert.equal(r.status(), 200);
      await route.abort();
    },
    { times: 1 },
  );
  await button(result, "保存待办并核对差异").click();
  await page.getByText(/已查回原待办/u).waitFor();
  assert.equal(await button(result, "保存待办并核对差异").count(), 0);
  const work = page.getByRole("region", { name: "词典修改待办" });
  await work
    .getByText(/新增 1.*未变 2/u)
    .first()
    .waitFor();
  await work
    .getByText(/PostgreSQL.*pgsql/u)
    .first()
    .waitFor();
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 2);
  step("对话确认第三版，另一页可见同一待办和回执");
  const other = await pair(true);
  await button(other, "接手会话待办").first().click();
  const desk = other.getByRole("region", { name: "词典修改待办" });
  await button(desk, "打开待办").first().click();
  await desk
    .getByText(/PostgreSQL.*pgsql/u)
    .first()
    .waitFor();
  await button(work, "核对整表并准备保存").click();
  await button(work, "确认保存新版").click();
  await work
    .getByText(/已保存第 3 版/u)
    .first()
    .waitFor();
  await desk
    .getByText(/已保存第 3 版/u)
    .first()
    .waitFor({ timeout: 8500 });
  assert.equal(await desk.getByText(/PostgreSQL/u).count(), 0);
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 1);
  step("获得第三版读权，确认收录和原有部署记录");
  await button(work, "允许读取第 3 版并复查").click();
  await result.getByText(/个人词 1 条.*快捷短语 2 条/u).waitFor();
  await result.getByText(/最近成功导出第 2 版/u).waitFor();
  await result
    .getByText(/PostgreSQL.*pgsql/u)
    .first()
    .waitFor();
  step("词表页另存一项未确认的排除，第四版不能夹带这项更改");
  await other.getByLabel("本机词典要求", { exact: true }).fill("排除 知年评估");
  await button(other, "在本机核对本句").click();
  await button(other, "保存待办并核对差异").click();
  await desk
    .getByText(/移除 1.*未变 2/u)
    .first()
    .waitFor();
  step("按刚保存的行改码，在词表页更正后由对话确认");
  await ask("把刚才的短码改成 pgdb。");
  await button(result, "保存待办并核对差异").click();
  await work
    .getByText(/修改 1.*未变 2/u)
    .first()
    .waitFor();
  await button(work, "核对整表并准备保存").click();
  await button(work, "确认保存新版").waitFor();
  await button(desk, "打开待办").nth(1).waitFor();
  await button(desk, "打开待办").first().click();
  await desk
    .getByText(/修改 1.*未变 2/u)
    .first()
    .waitFor();
  await button(desk, "更正本条").click();
  const editor = desk.getByLabel("新编码", { exact: true });
  await editor.fill("znpg");
  step("切到后台和更正传输失败后恢复同一修订的本页输入");
  await other.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await editor.waitFor();
  assert.equal(await editor.inputValue(), "znpg");
  await other.route("**/api/chat/change", (route) => route.abort(), {
    times: 1,
  });
  await button(desk, "签收更正").click();
  await other
    .getByText(/未自动重交/u)
    .first()
    .waitFor();
  await editor.waitFor();
  assert.equal(await editor.inputValue(), "znpg");
  step("纠正重码后等待两页看到同一修订");
  await button(desk, "签收更正").click();
  await desk
    .getByText(/短码重复/u)
    .first()
    .waitFor();
  assert.equal(await button(desk, "核对整表并准备保存").count(), 0);
  await button(desk, "更正本条").click();
  await desk.getByLabel("新编码", { exact: true }).fill("pgdb");
  step("更正已写入但回执丢失，须先核对新修订");
  await other.route(
    "**/api/chat/change",
    async (route) => {
      const res = await route.fetch();
      assert.equal(res.status(), 200);
      await route.abort();
    },
    { times: 1 },
  );
  await button(desk, "签收更正").click();
  await desk.getByText(/更正的签收状态待核实/u).waitFor();
  await button(desk, "放弃输入并核对新修订").click();
  // 修改计数在冲突版和更正后相同，须等两页都看到完整的第三次修订。
  await desk.getByText(/基于第 3 版.*修订 3/u).waitFor();
  await work.getByText(/修订 3.*待核对/u).waitFor();
  assert.equal(await button(work, "确认保存新版").count(), 0);
  await desk
    .getByText(/修改 1.*未变 2/u)
    .first()
    .waitFor();
  await button(work, "打开待办").first().click();
  await work
    .getByText(/修改 1.*未变 2/u)
    .first()
    .waitFor();
  await button(work, "核对整表并准备保存").click();
  step("模拟第四版已落盘而浏览器丢失回执");
  // 页面路由优先于隔离实例的路由。独立计数，含被拦截后主动丢弃回执的请求。
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 3);
  let fourthSaves = 0;
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/api/ime/save"))
      fourthSaves++;
  });
  await page.route(
    "**/api/ime/save",
    async (route) => {
      const res = await route.fetch();
      assert.equal(res.status(), 200);
      await route.abort();
    },
    { times: 1 },
  );
  await button(work, "确认保存新版").click();
  await work
    .getByText(/已保存第 4 版/u)
    .first()
    .waitFor({ timeout: 9000 });
  assert.equal(fourthSaves, 1);
  step("旧待办不能再确认，可直接取消");
  await button(work, "取消失效待办").click();
  await button(work, "取消失效待办").waitFor({ state: "hidden" });
  await work.getByText("待办已取消。", { exact: false }).first().waitFor();
  await button(work, "允许读取第 4 版并复查").click();
  await result
    .getByText(/PostgreSQL.*pgdb/u)
    .first()
    .waitFor();
  await ask("比较第 2 版和第 4 版");
  await result
    .getByText(/新增 1.*未变 2/u)
    .first()
    .waitFor();
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 0);
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 1);
  step("从词表页发起，在对话页取消同一个新待办");
  await other.getByLabel("本机词典要求", { exact: true }).fill("排除 知年评估");
  await other.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await other.getByLabel("本机词典要求", { exact: true }).waitFor();
  assert.equal(
    await other.getByLabel("本机词典要求", { exact: true }).inputValue(),
    "排除 知年评估",
  );
  await button(other, "在本机核对本句").click();
  await button(other, "保存待办并核对差异").click();
  await desk
    .getByText(/移除 1.*未变 2/u)
    .first()
    .waitFor();
  await button(work, "打开待办").first().click();
  await button(work, "取消这项待办").click();
  await desk
    .getByText(/待办已取消/u)
    .first()
    .waitFor();
  assert.equal(fourthSaves, 1);
  step("从明确导出请求转到独立导出预览");
  await ask("帮我导出最新版。");
  await button(result, "打开第 4 版独立导出预览").click();
  await page
    .getByLabel("部署基准", { exact: true })
    .selectOption(context.two.job);
  await button(page, "预览本次导出").click();
  await button(page, "确认导出第 4 版").waitFor();
  await page
    .locator(".ime-export .ime-diff")
    .getByText(/新增 1.*未变 2/u)
    .first()
    .waitFor();
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 1);
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 0);
  assert.equal(fourthSaves, 1);
  return { page, ask, result, other, desk };
}

/** 手填正在保存时不能从会话打开旧版导出，迟到回执也不能悄悄换版。 */
export async function manualSaveFlow({ page, step, calls }, firstVersion) {
  step("准备会话、第一版和第二版手填预览");
  const path = new URL("/api/ime/save", page.url()).href;
  let saves = 0;
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url() === path) saves++;
  });
  await link(page, "对话").click();
  await button(page, "新建并允许本机保存").click();
  await button(page, "允许读取并打开").click();
  await page.getByLabel("本轮输入", { exact: true }).waitFor();
  await link(page, "词表").click();
  await firstVersion(page);
  await button(page, "快捷短语").click();
  await page.getByLabel("短语", { exact: true }).fill("切换用合成样本");
  const code = page.getByLabel("短码", { exact: true });
  await code.fill("qhs");
  await code.press("Enter");
  await button(page, "允许临时接收并预览").click();
  const save = button(page, "允许保存为第 2 版");
  await save.waitFor();
  await button(page, "接手会话待办").click();
  await page
    .getByLabel("本机词典要求", { exact: true })
    .fill("帮我导出最新版。");
  await button(page, "在本机核对本句").click();
  const publish = button(page, "打开第 1 版独立导出预览");
  await publish.waitFor();
  step("手填保存期间撤下会话导出入口");
  const gate = Promise.withResolvers();
  await page.route(
    path,
    async (route) => {
      await gate.promise;
      await route.continue();
    },
    { times: 1 },
  );
  try {
    await Promise.all([page.waitForRequest(path), save.click()]);
    await publish.waitFor({ state: "hidden" });
  } finally {
    gate.resolve();
  }
  await page.getByText(/已保存第 2 版/u).waitFor();
  assert.equal(saves, 2);
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 0);
}
