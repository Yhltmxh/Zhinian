/** 用两版失败回执和受控响应验证人工确认。后台强停与真实文件保留由 Go 用例另验。 */
import assert from "node:assert/strict";

/** 只在确认原记录后发送一次。改权、换回执和丢响应均不得重放。 */
export async function checkBackupReview(page, watch) {
  const id = "B" + "a".repeat(64);
  let report = "1".repeat(64);
  const updated = "2026-12-30T01:02:03Z";
  const entry = { id, updated, kind: "backup" };
  const failed = {
    id,
    state: "failed",
    reason: "verification",
    created: updated,
    updated,
    revision: 2,
    review: true,
    target: "b".repeat(64),
    vault: true,
    sources: false,
    attachments: false,
    history: false,
  };
  let head;
  let newerPermission = false;
  const permissions = async (route) => {
    const data = await (await route.fetch()).json();
    if (newerPermission) data.head.revision++;
    await route.fulfill({ json: data });
  };
  let checked = false;
  let sent = 0;
  const messages = async (route) => {
    const data = await (await route.fetch()).json();
    if (checked) data.updates.unshift({ ...entry, event: "failed" });
    else data.todos.unshift({ ...entry, event: "review" });
    await route.fulfill({ json: data });
  };
  const backups = async (route) => {
    assert.equal(route.request().method(), "GET");
    const data = await (await route.fetch()).json();
    if (newerPermission) data.head.revision++;
    head = data.head;
    data.jobs.unshift({
      ...failed,
      report,
      ...(checked && { reviewed: true }),
    });
    data.jobs.unshift({
      ...failed,
      id: "B" + "d".repeat(64),
      report: "d".repeat(64),
    });
    await route.fulfill({ json: data });
  };
  const decide = async (route) => {
    const req = route.request();
    assert.equal(req.method(), "POST");
    const cmd = req.postDataJSON();
    assert.equal(cmd.confirm, true);
    assert.equal(cmd.id, id);
    assert.equal(cmd.report, report);
    assert.ok(
      cmd.expectedIdentity === head.identity &&
        cmd.expectedRevision === head.revision,
    );
    assert.match(cmd.requestKey, /^[0-9a-f]{32}$/u);
    if (++sent === 1)
      return route.fulfill({ status: 409, json: { error: "conflict" } });
    checked = true;
    if (sent === 3) return route.fulfill({ json: { reviewed: true } });
    return route.abort();
  };
  await page.route("**/api/messages", messages);
  await watch.route("**/api/messages", messages);
  await page.route("**/api/permissions", permissions);
  await page.route("**/api/backups", backups);
  await page.route("**/api/backups/review", decide);
  const nav = page.getByRole("link", { name: "消息中心", exact: true });
  const row = page.getByRole("article").filter({ hasText: id });
  const button = (name) => row.getByRole("button", { name, exact: true });
  const start = button("我已核对现场");
  const confirm = button("确认已核对");
  const reload = page.getByRole("button", { name: "刷新备份" });
  const open = (group) =>
    page
      .getByRole("region", { name: group, exact: true })
      .getByRole("button", { name: /#aaaaaaaa/ });
  try {
    await nav.click();
    await open("待办").click();
    await start.click();
    await button("暂不确认").and(page.locator(":focus")).waitFor();
    await page.keyboard.press("Escape");
    await start.and(page.locator(":focus")).waitFor();
    // 手动刷新会主动卸载确认，单独用自然轮询检验指纹变化与改权。
    for (const change of ["report", "permission"]) {
      await start.focus();
      await page.keyboard.press("Enter");
      await button("暂不确认").and(page.locator(":focus")).waitFor();
      if (change === "report") report = "4".repeat(64);
      else newerPermission = true;
      await confirm.waitFor({ state: "detached", timeout: 10000 });
      await start.waitFor();
      assert.equal(
        await row.and(page.locator(":focus")).count(),
        1,
        "确认失效后焦点应回到对应备份",
      );
      await page.keyboard.press("Tab");
      await start.and(page.locator(":focus")).waitFor();
    }
    await start.click();
    await confirm.waitFor();
    report = undefined;
    await reload.click();
    await row.getByText(/无法核实人工核对记录/).waitFor();
    assert.equal(await start.count(), 0);
    assert.equal(await confirm.count(), 0);
    report = "2".repeat(64);
    await reload.click();
    await start.click();
    assert.equal(sent, 0);
    await confirm.click();
    await row
      .getByRole("alert")
      .filter({ hasText: /记录已变化/ })
      .waitFor();
    await start.waitFor();
    assert.equal(sent, 1);
    // 操作页尚未开启提醒，另一页已打开消息中心，不能等下次轮询才移除待办。
    await watch.getByRole("link", { name: "消息中心", exact: true }).click();
    const watched = (group) =>
      watch
        .getByRole("region", { name: group, exact: true })
        .getByRole("button", { name: /#aaaaaaaa/ });
    await watched("待办").waitFor();
    await start.click();
    await confirm.evaluate((el) => {
      el.click();
      el.click();
    });
    await row.getByText(/已人工核对/).waitFor();
    await row.getByText("未完成", { exact: true }).waitFor();
    await watched("普通消息").waitFor({ timeout: 2500 });
    assert.equal(await watched("待办").count(), 0);
    assert.equal(await page.getByText(/未能确认人工核对结果/).count(), 0);
    assert.equal(await start.count(), 0);
    assert.equal(await row.getByText("已校验", { exact: true }).count(), 0);
    await nav.click();
    await open("普通消息").waitFor();
    assert.equal(await open("待办").count(), 0);
    await open("普通消息").click();
    await row.getByText(/已人工核对/).waitFor();
    assert.equal(sent, 2);
    // 收到成功响应之后，人工记录又损坏。重查不得同时展示旧成功和新警告。
    checked = false;
    report = "3".repeat(64);
    await reload.click();
    await start.click();
    await confirm.click();
    await row.getByText(/已人工核对/).waitFor();
    assert.equal(sent, 3);
    checked = false;
    report = undefined;
    await reload.click();
    await row.getByText(/无法核实人工核对记录/).waitFor();
    assert.equal(await page.getByText(/已记录人工核对|已人工核对/).count(), 0);
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
  } finally {
    await watch.unroute("**/api/messages", messages);
    await page.unroute("**/api/messages", messages);
    await page.unroute("**/api/permissions", permissions);
    await page.unroute("**/api/backups", backups);
    await page.unroute("**/api/backups/review", decide);
  }
}
