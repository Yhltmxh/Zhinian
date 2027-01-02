/** 用已配对页面检查本机设置。响应替身只在指定的单次读取上生效。 */
import assert from "node:assert/strict";

const settings = (page) =>
  page.getByRole("link", { name: "设置", exact: true });
const permissions = (page) =>
  page.getByRole("region", { name: "本机权限", exact: true });

/** 新实例没有任何资料和许可，设置仍可独立打开。失联时不能把未知显示成空清单。 */
export async function checkSettings(page) {
  const nav = settings(page);
  await nav.focus();
  await page.keyboard.press("Enter");
  const title = page.getByRole("heading", { name: "设置与权限" });
  const empty = permissions(page).getByText("当前没有有效许可。");
  const refresh = page.getByRole("button", { name: "刷新设置" });
  const running = page.getByText("后台运行中", { exact: true });
  await empty.waitFor();
  await running.waitFor();
  assert.equal(await nav.getAttribute("aria-current"), "page");
  assert.ok(await title.evaluate((h) => h === document.activeElement));
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await page.route("**/api/permissions", (route) => route.abort(), {
    times: 1,
  });
  await refresh.click();
  await page.getByRole("alert").filter({ hasText: /后台/ }).waitFor();
  assert.equal(await empty.count(), 0);
  assert.equal(await running.count(), 0);
  await refresh.click();
  await empty.waitFor();
  await running.waitFor();

  // 刷新会中止网络请求。在浏览器已经收到成功响应后再延迟交付，
  // 避免向已取消的路由回包，确保旧成功确实晚于新失败抵达页面。
  await page.evaluate(() => {
    const send = window.fetch;
    const hold = Promise.withResolvers();
    window.fetch = async (path, init) => {
      if (path !== "/api/permissions") return send(path, init);
      window.fetch = send;
      const response = await send(path, init);
      const copy = new Response(await response.arrayBuffer(), response);
      window.heldPermissions = copy.ok;
      await hold.promise;
      return copy;
    };
    window.releasePermissions = () => {
      window.fetch = send;
      hold.resolve();
      delete window.heldPermissions;
      delete window.releasePermissions;
    };
  });
  try {
    await refresh.click();
    await page.waitForFunction(() => window.heldPermissions, null, {
      timeout: 4000,
    });
    await page.route(
      "**/api/permissions",
      (route) => route.fulfill({ status: 503 }),
      {
        times: 1,
      },
    );
    await refresh.click();
    await page
      .getByRole("alert")
      .filter({ hasText: /无法核实本机权限/ })
      .waitFor();
  } finally {
    await page.evaluate(() => window.releasePermissions());
  }
  await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)),
      ),
  );
  assert.equal(await running.count(), 0);
  assert.equal(await permissions(page).count(), 0);
  await refresh.click();
  await empty.waitFor();
}

/** 旧确认遇到另一个页面的授权即失效。撤销新许可不得连带撤销已有的保存或阅读许可。 */
export async function checkSettingsRevoke(admin, reader) {
  await settings(admin).click();
  const grants = permissions(admin);
  const remove = grants.getByRole("button", { name: /撤销永久保存/ }).first();
  const confirm = grants.getByRole("button", { name: "确认撤销" });
  const vault = grants
    .getByRole("listitem")
    .filter({ hasText: "主库全部 Markdown" });
  const revoke = vault.getByRole("button", { name: /撤销本机阅读/ });
  await remove.click();
  await confirm.waitFor();
  const initial = await grants.getByRole("listitem").count();
  await reader.getByRole("button", { name: "允许读取主库" }).click();
  await reader.getByRole("button", { name: "检查主库" }).click();
  await reader.getByRole("button", { name: /域名解析/ }).waitFor();

  await admin.bringToFront();
  await revoke.waitFor();
  assert.equal(await confirm.count(), 0);
  assert.match(await vault.innerText(), /附件名称.*以后新增/);
  await revoke.click();
  await confirm.waitFor();
  assert.match(await vault.innerText(), /备份.*停止/);
  await admin.keyboard.press("Escape");
  await revoke.and(admin.locator(":focus")).waitFor();
  assert.equal(await confirm.count(), 0);
  let attempts = 0;
  const count = (req) => {
    if (req.url().endsWith("/api/permissions/revoke")) attempts++;
  };
  admin.on("request", count);
  await revoke.click();
  await confirm.evaluate((b) => {
    b.click();
    b.click();
  });
  await admin.getByText(/已撤销本机阅读/).waitFor();
  await remove.waitFor();
  admin.off("request", count);
  assert.equal(attempts, 1);
  assert.equal(await vault.count(), 0);
  assert.equal(await grants.getByRole("listitem").count(), initial);
  await reader.bringToFront();
  await reader.getByRole("button", { name: "允许读取主库" }).waitFor();
  assert.equal(
    await reader.getByRole("button", { name: /域名解析/ }).count(),
    0,
  );
}

/** 已取得的许可清单不能带到下一次配对。 */
export async function expireSettings(page) {
  await settings(page).click();
  await permissions(page).getByRole("listitem").first().waitFor();
  await page.route("**/api/permissions", (route) =>
    route.fulfill({ status: 401, json: { error: "session_expired" } }),
  );
  await page.getByRole("button", { name: "刷新设置" }).click();
  await page.getByLabel("配对码", { exact: true }).waitFor();
  assert.equal(await permissions(page).count(), 0);
}

/** 停服须二次确认。验证键盘返回、重复点击和丢失回执，实际退出交给启动者核对。 */
export async function checkStop(page, lost = "") {
  await settings(page).click();
  const panel = page.getByRole("region", { name: "本机后台" });
  const stop = panel.getByRole("button", { name: "停止本机后台", exact: true });
  const confirm = panel.getByRole("button", {
    name: "确认停止后台",
    exact: true,
  });
  const sent = [];
  const record = (r) => {
    if (r.url().endsWith("/api/runtime/stop")) sent.push(r.method());
  };
  page.on("request", record);
  await stop.click();
  await confirm.waitFor();
  assert.match(await panel.innerText(), /所有页面.*重启.*备份/s);
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await page.keyboard.press("Escape");
  await stop.and(page.locator(":focus")).waitFor();
  assert.equal(await confirm.count(), 0);
  assert.deepEqual(sent, []);
  let accepted = false;
  if (lost) {
    await page.route("**/api/runtime/stop", async (route) => {
      if (lost === "after") {
        // 后台已经接单，只有页面收不到回执。
        const response = await route.fetch();
        accepted =
          response.status() === 202 &&
          (await response.json()).stopping === true;
      }
      await route.abort();
    });
  }
  await stop.click();
  await confirm.evaluate((b) => {
    b.click();
    b.click();
  });
  await page
    .getByRole("heading", {
      name: lost ? "未能确认停止结果" : "后台正在停止",
    })
    .waitFor();
  assert.equal(await page.getByRole("navigation").count(), 0);
  assert.equal(await permissions(page).count(), 0);
  assert.equal(await page.getByLabel("配对码", { exact: true }).count(), 0);
  assert.deepEqual(sent, ["POST"]);
  assert.equal(accepted, lost === "after");
  page.off("request", record);
}
