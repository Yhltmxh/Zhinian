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
  await button(page, "普通问答").click();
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
  step("按拼音查找已采用的行并区分同一原建议");
  await ask("按拼音查 chong qing yin hang");
  await result.getByText("有多条记录，追问前请先选定一条。").waitFor();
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
