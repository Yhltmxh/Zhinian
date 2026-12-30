/** 用已配对的任务页检验任务清单丢失与恢复。命令始终由原页面显式发出。 */
import assert from "node:assert/strict";

/** 断线后不能把旧结果显示为当前进度。重查应恢复原选择，不能自动签收新任务。 */
export async function checkTaskDisconnect(page) {
  const detail = page.getByRole("region", { name: "任务详情" });
  const refresh = page.getByRole("button", { name: "刷新列表" });
  const start = page.getByRole("button", { name: "开始试跑", exact: true });
  const id = await detail.locator("code").textContent();
  await page.route("**/api/jobs", (route) => route.abort(), { times: 1 });
  await refresh.click();
  await page
    .getByRole("alert")
    .filter({ hasText: /暂停操作/ })
    .waitFor();
  assert.equal(await detail.count(), 0);
  assert.equal(await page.getByRole("region", { name: "任务列表" }).count(), 0);
  assert.ok(await start.isDisabled());
  await refresh.click();
  await detail.waitFor();
  assert.equal(await detail.locator("code").textContent(), id);
  assert.ok(await start.isEnabled());

  // 连接未断却迟迟没有结果也不能沿用旧状态。只延迟一份清单，下一次查询走真实后台。
  const release = Promise.withResolvers();
  const settled = Promise.withResolvers();
  await page.route(
    "**/api/jobs",
    async (route) => {
      try {
        const response = await route.fetch();
        await release.promise;
        await route.fulfill({ response });
      } finally {
        settled.resolve();
      }
    },
    { times: 1 },
  );
  try {
    await refresh.click();
    await page
      .getByRole("alert")
      .filter({ hasText: /核对任务超时/ })
      .waitFor({ timeout: 12000 });
    assert.equal(await detail.count(), 0);
    assert.ok(await start.isDisabled());
  } finally {
    release.resolve();
  }
  await settled.promise;
  await refresh.click();
  assert.equal(await detail.locator("code").textContent(), id);
}

/** 只用本页替身构造落后的列表。迟到的单项回执不能在切回时恢复整份清单。 */
export async function checkTaskRecheck(page) {
  const detail = page.getByRole("region", { name: "任务详情" });
  const original = await detail.locator("code").textContent();
  const list = page.getByRole("region", { name: "任务列表" });
  const refresh = page.getByRole("button", { name: "刷新列表" });
  const start = page.getByRole("button", { name: "开始试跑", exact: true });
  const pending = { outcome: "pending", reason: "" };
  const done = { outcome: "done", reason: "" };
  const skipped = { outcome: "skipped", reason: "cancelled" };
  const second = {
    id: "J" + "d".repeat(64),
    kind: "demo",
    state: "running",
    revision: 3,
    created: "2026-12-30T00:00:00Z",
    updated: "2026-12-30T00:00:00Z",
    items: [done, pending, pending],
  };
  const first = { ...second, id: "J" + "e".repeat(64) };
  const cancel = Promise.withResolvers();
  const lookup = Promise.withResolvers();
  let delay = false;
  const read = async (route) => {
    if (delay) await lookup.promise;
    // 验证修订 3 的清单仍不能覆盖已经得到的修订 4。
    await route.fulfill({ json: { jobs: [first, second], isolated: 2 } });
  };
  const cancelPath = "**/api/jobs/" + second.id + "/cancel";
  await page.route("**/api/jobs", read);
  await page.route(cancelPath, async (route) => {
    await cancel.promise;
    await route.fulfill({
      json: { ...second, revision: 4, items: [done, skipped, pending] },
    });
  });
  try {
    await refresh.click();
    await list.getByRole("button", { name: /dddddddd/ }).click();
    const sent = page.waitForRequest(cancelPath);
    await detail.getByRole("button", { name: "取消第 2 项" }).click();
    await sent;
    await page.evaluate(() => {
      Object.defineProperty(document, "hidden", {
        value: true,
        configurable: true,
      });
      document.dispatchEvent(new Event("visibilitychange"));
      delete document.hidden;
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await detail.waitFor({ state: "hidden" });
    delay = true;
    const recheck = page.waitForRequest("**/api/jobs");
    cancel.resolve();
    await recheck;
    assert.equal(await list.count(), 0);
    assert.equal(await detail.count(), 0);
    assert.ok(await start.isDisabled());
    lookup.resolve();
    await detail.getByText("已取消", { exact: true }).waitFor();
    assert.equal(await detail.locator("code").textContent(), second.id);
    assert.equal(await list.getByRole("listitem").count(), 2);
    await page
      .getByRole("alert")
      .filter({ hasText: /2 个任务.*隔离/ })
      .waitFor();
    // 再次切回，原回执仍应阻止修订倒退。
    const readAgain = page.waitForResponse("**/api/jobs");
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
    await readAgain;
    await detail.getByText("已取消", { exact: true }).waitFor();
    assert.equal(await detail.locator("code").textContent(), second.id);
  } finally {
    cancel.resolve();
    lookup.resolve();
    await page.unroute(cancelPath);
    await page.unroute("**/api/jobs", read);
  }
  await refresh.click();
  await list
    .getByRole("button", { name: new RegExp(original.slice(-8)) })
    .click();
}

/** 暂停、存储待核对和运行的列表响应采用合成替身。切换分组或查看详情不提交命令。 */
export async function checkTaskGroups(page) {
  const details = page.getByRole("region", { name: "任务详情" });
  const original = await details.locator("code").textContent();
  const refresh = page.getByRole("button", { name: "刷新列表" });
  const groups = page.getByRole("group", { name: "筛选试跑和归档任务" });
  const list = page.getByRole("region", { name: "任务列表" });
  const select = (name) =>
    groups.getByRole("button", { name: new RegExp(name + "\\s*1") });
  const id = (n) => "J" + String(n).repeat(64);
  const sample = {
    kind: "import",
    created: "2026-12-30T00:00:00Z",
    updated: "2026-12-30T00:00:00Z",
    items: [{ outcome: "pending", reason: "" }],
  };
  const checked = {
    ...sample,
    id: id(3),
    revision: 3,
    state: "completed",
    items: [{ outcome: "failed", reason: "storage" }],
  };
  let jobs = [
    { ...sample, id: id(1), revision: 2, state: "running" },
    {
      ...sample,
      id: id(2),
      revision: 3,
      state: "paused",
      waitReason: "policy",
    },
    checked,
    {
      ...sample,
      id: id(4),
      revision: 2,
      state: "cancelled",
      items: [{ outcome: "skipped", reason: "cancelled" }],
    },
  ];
  const routeJobs = (route) => route.fulfill({ json: { jobs, isolated: 1 } });
  let writes = 0;
  const track = (req) => {
    if (req.method() !== "GET") writes++;
  };
  page.on("request", track);
  await page.route("**/api/jobs", routeJobs);
  try {
    await refresh.click();
    await select("已暂停").click();
    await details.getByRole("button", { name: "继续归档" }).waitFor();
    assert.equal(await details.locator("code").textContent(), id(2));
    assert.equal(await list.getByRole("listitem").count(), 1);
    await select("已结束").click();
    await details.getByText("已停止", { exact: true }).waitFor();
    await select("待核对").click();
    await details.getByText(/存储待核对/).waitFor();
    await details.getByText(/重启后只补记已确认的进度/).waitFor();
    assert.equal(
      await details.getByRole("button", { name: "继续归档" }).count(),
      0,
    );
    // 只补记这一项，不重开任务。原详情仍定位该项，下一代不再提示存储异常。
    jobs[2] = {
      ...checked,
      revision: 4,
      items: [{ outcome: "done", reason: "" }],
    };
    await refresh.click();
    await details.getByText("已归档", { exact: true }).waitFor();
    assert.equal(await details.locator("code").textContent(), id(3));
    assert.equal(await details.getByText(/存储待核对/).count(), 0);
    await select("运行中").click();
    await details.getByText(/重启/).waitFor();
    assert.equal(await details.locator("code").textContent(), id(1));
    // 原任务完成后仍看同一个 ID，不能把详情换成刚进入这一组的另一个任务。
    jobs = [
      { ...sample, id: id(5), revision: 2, state: "running" },
      {
        ...sample,
        id: id(1),
        revision: 3,
        state: "completed",
        items: [{ outcome: "done", reason: "" }],
      },
    ];
    await refresh.click();
    await details.getByText("已归档", { exact: true }).waitFor();
    assert.equal(await details.locator("code").textContent(), id(1));
    assert.equal(
      await groups.getByRole("button", { pressed: true }).count(),
      1,
    );
    assert.equal(
      await groups.getByRole("button", { name: /全部/, pressed: true }).count(),
      1,
    );
    assert.equal(
      await list
        .getByRole("button", { name: /11111111/ })
        .getAttribute("aria-current"),
      "true",
    );
    assert.equal(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
      true,
    );
    assert.equal(writes, 0);
  } finally {
    await page.unroute("**/api/jobs", routeJobs);
    page.off("request", track);
  }
  await refresh.click();
  await list
    .getByRole("button", { name: new RegExp(original.slice(-8)) })
    .click();
  assert.equal(await details.locator("code").textContent(), original);
}
