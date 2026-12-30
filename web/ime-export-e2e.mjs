/** 词表导出交互只连接本轮回环站点。用固定响应保留短暂的排队窗口，发布另走真实文件。 */
import assert from "node:assert/strict";

/** 检查消息定位、核对提示与取消。只把不透明编号放进本次导航。 */
export async function checkExportJobs(page, base) {
  const path = base + "/api/ime/exports";
  const id = "E" + "4".repeat(64),
    old = "E" + "1".repeat(64);
  const target = "5".repeat(64),
    grant = "G" + "2".repeat(64),
    time = "2026-12-30T01:00:00Z";
  const review = {
    id: old,
    target: "b".repeat(64),
    version: 1,
    state: "review",
    revision: 4,
    reason: "uncertain",
    created: time,
    updated: time,
  };
  const inbox = base + "/api/messages";
  let count = 0,
    invalid = false;
  let delay;
  const demo = base + "/api/jobs/demo";
  const demoReply = Promise.withResolvers();
  const allowDemo = Promise.withResolvers();
  let submissions = 0;
  for (const url of [path, path + "/preview"])
    await page.route(url, (r) => {
      submissions++;
      return r.abort();
    });
  const view = page.viewportSize();
  await page.setViewportSize({ width: 360, height: 780 });
  await page.route(inbox, (r) =>
    r.fulfill({
      json: {
        todos: [{ id: old, kind: "ime", event: "review", updated: time }],
        updates: [],
        isolatedJobs: 0,
        isolatedBackups: 0,
        jobsUnavailable: false,
        backupsUnavailable: false,
      },
    }),
  );
  await page.route(path + "/list", async (r) => {
    if (delay) await delay.promise;
    if (r.request().method() !== "POST" || r.request().postData() !== "{}")
      invalid = true;
    const job = {
      id,
      target,
      version: 2,
      created: time,
      updated: time,
      ...(count
        ? { state: "cancelled", revision: 2 }
        : { state: "queued", revision: 1, grant }),
    };
    return r.fulfill({
      json: {
        head: { identity: "1".repeat(64), revision: 10 },
        revision: 2,
        target: { id: target, name: "合成目标" },
        latest: "",
        blocked: count ? "" : "pending",
        jobs: [job, review],
      },
    });
  });
  await page.route(path + "/cancel", (r) => {
    const body = r.request().postDataJSON();
    if (
      Object.keys(body).length !== 2 ||
      body.id !== id ||
      body.grant !== grant
    )
      invalid = true;
    count++;
    return r.fulfill({
      json: {
        id,
        target,
        version: 2,
        state: "cancelled",
        revision: 2,
        created: time,
        updated: time,
      },
    });
  });
  try {
    await page.getByRole("link", { name: "消息中心", exact: true }).click();
    await page.getByRole("button", { name: /词表导出.*待核对/ }).click();
    const box = page.getByRole("region", { name: "词表导出" });
    await box.getByText(/本次导出结果待核对/).waitFor();
    await page.waitForFunction(
      () => document.activeElement?.id === "ime-task-heading",
    );
    assert.equal(
      await box.getByRole("button", { name: "取消本次导出" }).count(),
      0,
    );
    assert.deepEqual(await page.evaluate(() => history.state), { ime: old });
    await box.getByLabel("导出记录", { exact: true }).selectOption(id);
    const stop = box.getByRole("button", { name: "取消本次导出" });
    await stop.focus();
    await stop.press("Enter");
    await box.getByText("已取消", { exact: true }).first().waitFor();
    assert.deepEqual(await page.evaluate(() => history.state), { ime: id });
    assert.equal(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
      true,
    );
    // 反向检查。试跑已经签收，响应尚未交给页面时改选词表，迟到的进度只能更新列表。
    await page.route(
      demo,
      async (r) => {
        const response = await r.fetch();
        demoReply.resolve();
        await allowDemo.promise;
        await r.fulfill({ response });
      },
      { times: 1 },
    );
    await page.getByRole("button", { name: "开始试跑", exact: true }).click();
    await Promise.race([
      demoReply.promise,
      page.waitForTimeout(5000).then(() => assert.fail("未签收试跑")),
    ]);
    const choice = box.getByLabel("导出记录", { exact: true });
    await choice.focus();
    await choice.selectOption(old);
    allowDemo.resolve();
    await page
      .getByText("后台已签收。现在可以关闭网页。", { exact: true })
      .waitFor();
    assert.deepEqual(await page.evaluate(() => history.state), { ime: old });
    assert.equal(
      await choice.evaluate((e) => e === document.activeElement),
      true,
    );
    const row = page
      .getByRole("region", { name: "任务列表" })
      .getByRole("button")
      .first();
    const detail = page.getByRole("region", { name: "任务详情" });
    await row.waitFor();
    // 等词表清单期间选择另一项任务。迟到的默认首项和从消息定位的旧记录都不能改写最新选择。
    for (const source of ["toggle", "message"]) {
      await page.getByRole("link", { name: "消息中心", exact: true }).click();
      delay = Promise.withResolvers();
      const requested = page.waitForRequest(path + "/list");
      if (source === "message") {
        await page.getByRole("button", { name: /词表导出.*待核对/ }).click();
      } else {
        await page.getByRole("link", { name: "任务", exact: true }).click();
        await page
          .getByRole("button", { name: "词表导出", exact: true })
          .click();
      }
      await requested;
      await row.click();
      await detail.locator("h2:focus").waitFor();
      const task = await detail.locator("code").textContent();
      delay.resolve();
      await box.getByLabel("导出记录", { exact: true }).waitFor();
      assert.deepEqual(await page.evaluate(() => history.state), { task });
      assert.equal(await detail.locator("h2:focus").count(), 1);
    }
    await box.getByRole("button", { name: "刷新导出" }).click();
    await box.getByLabel("导出记录", { exact: true }).waitFor();
    assert.equal(submissions, 0);
    assert.equal(count, 1);
    assert.equal(invalid, false);
  } finally {
    delay?.resolve();
    allowDemo.resolve();
    await page.unroute(demo);
    await page.unroute(path);
    await page.unroute(path + "/preview");
    await page.unroute(inbox);
    await page.unroute(path + "/list");
    await page.unroute(path + "/cancel");
    await page.setViewportSize(view);
  }
}
