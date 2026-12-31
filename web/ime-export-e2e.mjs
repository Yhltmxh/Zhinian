/** 词表导出交互只连接本轮回环站点。用固定响应保留短暂的排队窗口，发布另走真实文件。 */
import assert from "node:assert/strict";
import { readFile, readdir, appendFile } from "node:fs/promises";
import { join } from "node:path";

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
    // 在途进度应主动跟进。轮询只能查清单，不能换掉用户当前使用的操作。
    const stop = box.getByRole("button", { name: "取消本次导出" });
    await stop.focus();
    await page.waitForResponse(path + "/list", { timeout: 3000 });
    await page.evaluate(
      () =>
        new Promise((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(resolve)),
        ),
    );
    assert.ok(await stop.evaluate((e) => e === document.activeElement));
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

/** 真实签收与磁盘字节必须与预览一致。只读进程启动时由本轮创建的独立目录。 */
export async function checkPublication(page, base, root) {
  const versions = page.getByLabel("历史版本", { exact: true });
  const pane = page.getByRole("region", { name: "独立导出" });
  const field = (name) => pane.getByLabel(name, { exact: true });
  const button = (name) => page.getByRole("button", { name, exact: true });
  const mode = field("部署基准");
  const preview = button("预览本次导出");
  const ids = [],
    outputs = [];
  const path = base + "/api/ime/exports";
  const requests = [];
  let drop = false,
    previewCount = 0;
  await page.route(path + "/preview", async (r) => {
    previewCount++;
    return r.continue();
  });
  await page.route(path, async (r) => {
    requests.push(r.request().postDataJSON());
    if (!drop) return r.continue();
    // 真实签收后丢弃成功响应，只允许页面按原编号查回。
    const result = await r.fetch();
    if (result.status() === 202) drop = false;
    return r.abort();
  });
  try {
    for (const [i, v] of [1, 2, 1].entries()) {
      await versions.selectOption(String(v));
      await button(v === 1 ? "回退导出第 1 版" : "导出第 2 版").click();
      await pane
        .getByText(/合成发布/)
        .first()
        .waitFor();
      await pane.getByText(/不含本页未保存/).waitFor();
      await mode.waitFor();
      assert.equal(await mode.inputValue(), "");
      assert.equal(await preview.isDisabled(), true);
      if (i === 0) {
        await pane.getByText(/上次导出.*暂无/).waitFor();
        assert.equal(previewCount, 0);
      } else {
        await pane
          .getByText(i === 1 ? /上次导出.*第 1 版/ : /上次导出.*第 2 版/)
          .waitFor();
      }
      await mode.selectOption(i === 0 ? "first" : i === 1 ? ids[0] : "unknown");
      await preview.click();
      const confirm = button("确认导出第 " + v + " 版");
      await confirm.waitFor();
      if (i === 1) {
        await pane.getByText(/新增 0.*修改 1.*移除 0.*未变 1/).waitFor();
        await pane.getByText(/修改前.*gonglve/).waitFor();
        await pane.getByText(/修改后.*zncs/).waitFor();
        // 临时改选未知立即丢弃原结果。切回同一版也要重新预览。
        await mode.selectOption("unknown");
        assert.equal(await confirm.count(), 0);
        assert.equal(await pane.locator(".ime-diff, pre").count(), 0);
        await mode.selectOption(ids[0]);
        assert.equal(await confirm.count(), 0);
        await preview.click();
        await confirm.waitFor();
      } else {
        assert.equal(await pane.locator(".ime-diff").count(), 0);
        if (i === 2) await pane.getByText(/部署基准未知.*整表替换/).waitFor();
      }
      if (v === 1) {
        assert.equal(await confirm.isDisabled(), true);
        await field("仅本次保留短码冲突").check();
      }
      if (!i) {
        // 在 320 像素窗口只靠键盘核对很长的排除项和表尾。正文滚动不能触发提交。
        const excluded = pane.locator(".ime-excluded");
        const summary = excluded.locator("summary");
        await summary.focus();
        await summary.press("Enter");
        await page.waitForFunction(
          () => document.querySelector(".ime-export .ime-excluded")?.open,
        );
        const scrollToEnd = async (what, key) => {
          assert.ok(
            await what.evaluate((e) => e.scrollHeight > e.clientHeight),
          );
          await key.press("End");
          await page.waitForFunction(
            (e) =>
              e.scrollTop > 0 &&
              e.scrollTop + e.clientHeight >= e.scrollHeight - 1,
            await what.elementHandle(),
          );
        };
        await scrollToEnd(excluded, summary);
        await summary.press("Enter");
        const table = pane.locator("pre").last();
        await summary.press("Tab");
        assert.ok(await table.evaluate((e) => e === document.activeElement));
        await scrollToEnd(table, table);
      }
      const shown = await pane.locator("pre").allTextContents();
      assert.equal(shown.length, 2);
      assert.ok(shown[0].includes("攻略") && !shown.join("").includes("维护"));
      assert.ok(shown[1].includes(v === 1 ? "gonglve" : "zncs"));
      assert.ok(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      );
      assert.equal(requests.length, i);
      drop = i === 2;
      if (!i) await confirm.dblclick();
      else await confirm.click();
      await pane
        .getByText("已导出，待手动部署", { exact: true })
        .waitFor({ timeout: 12000 });
      assert.equal(drop, false);
      const id = await pane.locator(".ime-receipt code").first().textContent();
      assert.match(id, /^E[a-f0-9]{64}$/);
      assert.equal(requests.length, i + 1);
      const cmd = requests[i];
      assert.equal(cmd.mode, ["first", "checked", "unknown"][i]);
      assert.equal(cmd.output.version, v);
      assert.equal(cmd.last, ids.at(-1) ?? "");
      assert.equal(cmd.baseline, i === 1 ? ids[0] : "");
      assert.equal(cmd.keep, v === 1);
      ids.push(id);
      assert.deepEqual((await readdir(root)).sort(), [...ids].sort());
      const files = ["zhinian.dict.yaml", "zhinian_phrase.txt"];
      assert.deepEqual((await readdir(join(root, id))).sort(), files);
      const bytes = await Promise.all(
        files.map((name) => readFile(join(root, id, name))),
      );
      assert.ok(bytes.every((b, j) => b.equals(Buffer.from(shown[j]))));
      outputs.push(bytes);
      assert.ok(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      );
      await button("返回词表").click();
    }
    assert.equal(previewCount, 4);
    assert.equal(new Set(ids).size, 3);
    assert.deepEqual(outputs[2], outputs[0]);
    assert.notDeepEqual(outputs[1], outputs[0]);
    return ids;
  } finally {
    await page.unroute(path);
    await page.unroute(path + "/preview");
  }
}

/** 同一临时数据根有两次原版回执和一次第二版回执。逐一撤销来源，最后验证关页后查回和外改暂停。 */
export async function checkExportRecovery(page, other, base, root, ids) {
  const path = base + "/api/ime/exports";
  const pane = page.getByRole("region", { name: "独立导出" });
  const button = (page, name) =>
    page.getByRole("button", { name, exact: true });
  const link = (page, name) => page.getByRole("link", { name, exact: true });
  const label = (name) => pane.getByLabel(name, { exact: true });
  const output = label("输出版本");
  const mode = label("部署基准");
  const preview = button(page, "预览本次导出");
  const confirm = button(page, "确认导出第 3 版");
  const revoke = async (version) => {
    await link(other, "词表").click();
    await link(other, "设置").click();
    const item = other
      .getByRole("listitem")
      .filter({ hasText: "本机阅读 · 输入法词表 · 第 " + version + " 版" });
    await item.getByRole("button", { name: /撤销本机阅读/ }).click();
    await button(other, "确认撤销").click();
    await button(page, "允许读取第 " + version + " 版").waitFor();
    assert.equal(await pane.locator("pre,.ime-diff").count(), 0);
    assert.equal(await confirm.count(), 0);
  };
  const requests = [];
  // 重新配对的一页只查原记录。即使同键重交不会多出目录，也要从实际请求上识别。
  let replays = 0;
  function countReplay(r) {
    if (r.url() === path || r.url() === path + "/preview") replays++;
  }
  other.on("request", countReplay);
  const arrived = Promise.withResolvers();
  const close = Promise.withResolvers();
  await page.route(path, async (r) => {
    requests.push(r.request().postDataJSON());
    const response = await r.fetch();
    if (response.status() !== 202) arrived.reject(new Error("签收失败"));
    else arrived.resolve((await response.json()).id);
    await close.promise;
    if (!page.isClosed()) await r.abort();
  });
  try {
    await page.getByLabel("历史版本", { exact: true }).selectOption("4");
    await button(page, "导出第 4 版").click();
    await button(page, "允许读取第 4 版").click();
    await mode.selectOption("unknown");
    await preview.click();
    await pane.getByText(/重建.*独立空目录/).waitFor();
    assert.equal(await pane.locator("pre").count(), 0);
    await output.selectOption("3");
    await button(page, "允许读取第 3 版").click();
    await mode.selectOption(ids[1]);
    await button(page, "允许读取第 2 版").click();
    await preview.click();
    await pane.getByText(/修改 1/).waitFor();
    await revoke(2);
    await mode.selectOption("unknown");
    // 让后台完成第三版预览，再切换输出。迟到结果不能填进第四版或切回后的确认。
    const pause = Promise.withResolvers(),
      ready = Promise.withResolvers();
    await page.route(
      path + "/preview",
      async (r) => {
        const response = await r.fetch();
        ready.resolve(response.status());
        await pause.promise;
        await r.fulfill({ response });
      },
      { times: 1 },
    );
    try {
      await preview.click();
      assert.equal(
        await Promise.race([
          ready.promise,
          page.waitForTimeout(4000).then(() => 0),
        ]),
        200,
      );
      const aborted = page.waitForEvent("requestfailed", {
        predicate: (r) => r.url() === path + "/preview",
      });
      await output.selectOption("4");
      pause.resolve();
      await aborted;
      assert.equal(await pane.locator("pre,.ime-diff").count(), 0);
      assert.equal(await mode.inputValue(), "");
      await output.selectOption("3");
    } finally {
      pause.resolve();
    }
    await mode.selectOption("unknown");
    assert.equal(await confirm.count(), 0);
    await preview.click();
    await confirm.waitFor();
    assert.equal(await pane.locator(".ime-diff").count(), 0);
    await revoke(1);
    assert.equal(await preview.count(), 0);
    await button(page, "允许读取第 1 版").click();
    await mode.selectOption(ids[0]);
    await preview.click();
    await pane.getByText(/修改 2/).waitFor();
    assert.equal(requests.length, 0);
    assert.deepEqual((await readdir(root)).sort(), [...ids].sort());
    await confirm.click();
    const id = await Promise.race([
      arrived.promise,
      page.waitForTimeout(6500).then(() => assert.fail("未签收")),
    ]);
    assert.match(id, /^E[0-9a-f]{64}$/);
    await page.close();
    close.resolve();
    await link(other, "任务").click();
    await button(other, "词表导出").click();
    const jobs = other.getByRole("region", { name: "词表导出", exact: true });
    await jobs
      .getByText("已导出，待手动部署", { exact: true })
      .waitFor({ timeout: 12000 });
    assert.equal(
      await jobs.locator(".ime-receipt code").first().textContent(),
      id,
    );
    assert.deepEqual((await readdir(root)).sort(), [...ids, id].sort());
    const file = join(root, id, "zhinian.dict.yaml");
    const prior = await readFile(file, "utf8");
    assert.ok(prior.includes("周报"));
    await appendFile(file, "合成外改");
    await button(other, "刷新导出").click();
    await jobs.getByText("待核对", { exact: true }).first().waitFor();
    await link(other, "词表").click();
    await button(other, "导出第 4 版").click();
    await other.getByText(/已停止向这里导出/).waitFor();
    assert.equal(await button(other, "预览本次导出").count(), 0);
    await link(other, "消息中心").click();
    await other.getByRole("button", { name: /词表导出.*待核对/ }).click();
    assert.deepEqual(await other.evaluate(() => history.state), { ime: id });
    await jobs.locator('.ime-receipt[data-state="review"]').waitFor();
    assert.equal(replays, 0);
    assert.equal(requests.length, 1);
    assert.equal(await readFile(file, "utf8"), prior + "合成外改");
    assert.deepEqual((await readdir(root)).sort(), [...ids, id].sort());
  } finally {
    other.off("request", countReplay);
    close.resolve();
  }
}
