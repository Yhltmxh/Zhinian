/** 提醒开关与修订经过真实后台。用合成待办验证工作台角标，其他来源不需建立测试许可。 */
import assert from "node:assert/strict";

const nav = (p, name) => p.getByRole("link", { name, exact: true });
const setting = (p, checked) =>
  p.getByRole("switch", { name: "工作台待办提醒", checked });
const badge = (p) => nav(p, "消息中心").getByRole("status");
const center = (p) => p.getByRole("region", { name: "待办", exact: true });
const refresh = (p) => p.getByRole("button", { name: "刷新设置" });
const url = "**/api/settings/reminders";
const pending = {
  id: "J" + "a".repeat(64),
  kind: "import",
  event: "paused",
  updated: "2026-12-30T01:02:03Z",
};
const inbox = {
  todos: [pending],
  updates: [],
  isolatedJobs: 0,
  isolatedBackups: 0,
  jobsUnavailable: false,
  backupsUnavailable: false,
};

/** 默认安静，开关不代发权限。回执丢失时只重查，两页同时修改由后台拒绝旧决定。 */
export async function checkReminderSettings(watch, page) {
  let messages = 0,
    queries = 0;
  let snapshot = inbox;
  const mock = (route) => {
    messages++;
    return route.fulfill({ json: snapshot });
  };
  let unavailable = false;
  let older = false;
  const started = Promise.withResolvers();
  const allow = Promise.withResolvers();
  let posted = 0,
    conflict = 0;
  const settings = async (route) => {
    const r = route.request();
    if (r.method() === "GET") {
      queries++;
      if (older) return route.fulfill({ json: { enabled: true, revision: 1 } });
      return unavailable
        ? route.fulfill({ status: 503, json: { error: "private-marker" } })
        : route.continue();
    }
    const c = r.postDataJSON();
    assert.deepEqual(Object.keys(c).sort(), [
      "enabled",
      "expectedRevision",
      "requestKey",
    ]);
    assert.match(c.requestKey, /^[0-9a-f]{32}$/u);
    assert.equal(c.expectedRevision, posted);
    assert.equal(c.enabled, posted !== 1);
    posted++;
    if (posted === 1) {
      const res = await route.fetch();
      assert.deepEqual(await res.json(), { enabled: true, revision: 1 });
      return route.abort();
    }
    if (posted === 2) {
      started.resolve();
      await allow.promise;
      const response = await route.fetch();
      if (response.status() === 409) conflict++;
      return route.fulfill({ response });
    }
    return route.continue();
  };
  await page.route("**/api/messages", mock);
  await page.route(url, settings);
  try {
    await nav(watch, "设置").click();
    await setting(watch, false).waitFor();
    await nav(page, "设置").click();
    await setting(page, false).waitFor();
    assert.equal(await badge(page).count(), 0);
    assert.equal(messages, 0);
    await setting(page, false).evaluate((el) => {
      el.click();
      el.click();
    });
    await setting(page, true).waitFor();
    await badge(page).filter({ hasText: /^1$/ }).waitFor();
    await setting(watch, true).waitFor();
    assert.equal(posted, 1);
    assert.ok(queries > 0);
    assert.equal(await badge(watch).count(), 0);
    // 提醒开启后，用户进入中心应立即核对最新消息，不能沿用角标的上一次快照。
    snapshot = { ...inbox, todos: [] };
    await nav(page, "消息中心").click();
    await center(page).getByText("暂无待办。").waitFor({ timeout: 3000 });
    assert.equal(await badge(page).count(), 0);
    snapshot = {
      ...inbox,
      todos: Array.from({ length: 100 }, (_, i) => ({
        ...pending,
        id: "J" + i.toString(16).padStart(64, "0"),
      })),
    };
    await nav(page, "设置").click();
    await badge(page)
      .filter({ hasText: /^99\+$/ })
      .waitFor({ timeout: 3000 });
    // 加上词表与最大角标后，临界宽度不能把导航拆成单字，窄窗也要看到最后的设置。
    for (const width of [701, 320]) {
      await page.setViewportSize({ width, height: 720 });
      assert.ok(
        await page.evaluate(() => {
          const nav = document.querySelector(".topbar nav");
          return (
            document.documentElement.scrollWidth <= innerWidth &&
            nav.scrollWidth <= nav.clientWidth &&
            Array.from(nav.querySelectorAll("a")).every((link) => {
              const label = document.createRange();
              label.selectNodeContents(link.firstChild);
              return label.getClientRects().length === 1;
            })
          );
        }),
      );
    }

    snapshot = inbox;
    unavailable = true;
    await refresh(page).click();
    await page
      .getByRole("alert")
      .filter({ hasText: /暂时无法核实提醒设置/ })
      .waitFor();
    assert.equal(await badge(page).count(), 0);
    assert.equal(await setting(page, false).count(), 0);
    assert.equal(await setting(page, true).count(), 0);
    await page.getByText("后台运行中", { exact: true }).waitFor();
    unavailable = false;
    await refresh(page).click();
    await setting(page, true).waitFor();
    await badge(page).waitFor();

    await setting(page, true).click();
    const timeout = setTimeout(
      () => started.reject(new Error("未发出关闭决定")),
      5000,
    );
    try {
      await started.promise;
    } finally {
      clearTimeout(timeout);
    }
    await setting(watch, true).click();
    await setting(watch, false).waitFor();
    allow.resolve();
    await page.getByText(/提醒设置已变化/).waitFor();
    await setting(page, false).waitFor();
    assert.equal(posted, 2);
    assert.equal(conflict, 1);
    assert.equal(await badge(page).count(), 0);
    // 另一页已关闭提醒，本页已核实第 2 代。即使旧代自身合法，也不能回到开启状态。
    older = true;
    await refresh(page).click();
    await page
      .getByRole("alert")
      .filter({ hasText: /提醒设置已回退/ })
      .waitFor();
    assert.equal(await setting(page, true).count(), 0);
    assert.equal(await badge(page).count(), 0);
    older = false;
    await refresh(page).click();
    await setting(page, false).waitFor();
    await nav(page, "消息中心").click();
    await center(page).getByText("已暂停", { exact: true }).waitFor();
    assert.equal(await badge(page).count(), 0);

    await nav(page, "设置").click();
    await setting(page, false).focus();
    await page.keyboard.press("Space");
    await setting(page, true).waitFor();
    await badge(page).waitFor();
    await setting(watch, true).waitFor();
    assert.equal(posted, 3);
    assert.deepEqual(
      await page.evaluate(() => [
        localStorage.length,
        sessionStorage.length,
        document.cookie,
      ]),
      [0, 0, ""],
    );
    await nav(page, "任务").click();
  } finally {
    allow.resolve();
    await page.unroute(url, settings);
    await page.unroute("**/api/messages", mock);
  }
}

/** 重启后沿用设置。关闭只隐藏提醒，消息中心仍可查原记录。 */
export async function checkReminderRestart(page) {
  await nav(page, "设置").click();
  await setting(page, true).waitFor();
  const mock = (route) => route.fulfill({ json: inbox });
  let writes = 0;
  const count = (request) => {
    if (
      request.method() === "POST" &&
      new URL(request.url()).pathname === "/api/settings/reminders"
    )
      writes++;
  };
  page.on("request", count);
  await page.route("**/api/messages", mock);
  try {
    await refresh(page).click();
    await badge(page).waitFor({ timeout: 9000 });
    // 第一次切换已确认、焦点已回到新开关时，按键自动重复也不能把它切回去。
    await setting(page, true).focus();
    await page.keyboard.down("Enter");
    await setting(page, false).waitFor();
    assert.ok(
      await setting(page, false).evaluate(
        (el) => el === document.activeElement,
      ),
    );
    await page.keyboard.down("Enter");
    await page.keyboard.up("Enter");
    assert.equal(await setting(page, false).count(), 1, "长按回车重复切换");
    assert.equal(writes, 1);
    await setting(page, false).click();
    await setting(page, true).waitFor();
    // 双击后半段到达时，按钮已因第一次提交被重新挂载。
    await setting(page, true).dispatchEvent("click", { detail: 2 });
    assert.equal(await setting(page, true).count(), 1, "双击重复切换");
    assert.equal(writes, 2);
    // 已经收到关闭回执，但紧接着的第一次查询仍给出旧代时，同样要隐藏开关和待办数。
    const stale = (route) =>
      route.request().method() === "GET"
        ? route.fulfill({ json: { enabled: true, revision: 5 } })
        : route.continue();
    await page.route(url, stale);
    await setting(page, true).click();
    await page
      .getByRole("alert")
      .filter({ hasText: /提醒设置已回退/ })
      .waitFor();
    assert.equal(await setting(page, true).count(), 0);
    assert.equal(await badge(page).count(), 0);
    await page.unroute(url, stale);
    await refresh(page).click();
    await setting(page, false).waitFor();
    assert.equal(writes, 3);
    assert.equal(await badge(page).count(), 0);
    await nav(page, "消息中心").click();
    await center(page).getByText("已暂停", { exact: true }).waitFor();
    assert.equal(await badge(page).count(), 0);
  } finally {
    await page.unroute("**/api/messages", mock);
    page.off("request", count);
  }
}
