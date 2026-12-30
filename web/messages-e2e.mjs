/** 用真实的工作台会话核对消息跳转。只有故障与难以稳定停留的进度使用响应替身。 */
import assert from "node:assert/strict";

const nav = (page) => page.getByRole("link", { name: "消息中心", exact: true });
const todos = (page) => page.getByRole("region", { name: "待办", exact: true });
const updates = (page) =>
  page.getByRole("region", { name: "普通消息", exact: true });
const refresh = (page) => page.getByRole("button", { name: "刷新消息" });
const open = (p, id) =>
  p.getByRole("button", { name: new RegExp(id.slice(-8)) });

/** 重启后仍可按普通消息定位原成品。只读跳转不重新许可或提交备份。 */
export async function checkBackupMessage(page, id) {
  let sent = 0;
  const track = (r) => {
    if (r.method() !== "GET") sent++;
  };
  page.on("request", track);
  try {
    await nav(page).click();
    const entry = open(updates(page), id);
    await entry.waitFor();
    assert.equal(await entry.count(), 1);
    assert.equal(await page.locator("code").count(), 0);
    await entry.click();
    const selected = page
      .getByRole("region", { name: "备份记录" })
      .getByRole("article")
      .filter({ hasText: id });
    await selected.and(page.locator(":focus")).waitFor();
    await selected.getByText("已校验", { exact: true }).waitFor();
    assert.equal(await selected.getAttribute("aria-current"), "true");
    assert.equal(sent, 0);
  } finally {
    page.off("request", track);
  }
}

/** 不能在会话失效后继续显示旧消息。 */
export async function expireMessages(page, id) {
  await nav(page).click();
  await open(updates(page), id).waitFor();
  await page.route("**/api/messages", (route) =>
    route.fulfill({ status: 401, json: { error: "session_expired" } }),
  );
  await refresh(page).click();
  await page.getByLabel("配对码", { exact: true }).waitFor();
  assert.equal(await updates(page).count(), 0);
  assert.equal(await page.getByText(id.slice(-8), { exact: false }).count(), 0);
}

/** 空实例能独立打开。无法读取一方时只报告已核实内容，断线撤下旧展示。 */
export async function checkEmptyMessages(page) {
  await nav(page).click();
  await todos(page).getByText("暂无待办。").waitFor();
  await updates(page).getByText("暂无普通消息。").waitFor();
  await page.route(
    "**/api/messages",
    (route) =>
      route.fulfill({
        json: {
          todos: [],
          updates: [],
          isolatedJobs: 1,
          isolatedBackups: 0,
          jobsUnavailable: false,
          backupsUnavailable: true,
        },
      }),
    { times: 1 },
  );
  await refresh(page).click();
  await page.getByText(/暂时无法核对备份/).waitFor();
  await page.getByText(/1 条任务记录已隔离/).waitFor();
  assert.equal(await page.getByText("暂无待办。").count(), 0);
  await page.route("**/api/messages", (route) => route.abort(), { times: 1 });
  await refresh(page).click();
  await page.getByRole("alert").filter({ hasText: /后台/ }).waitFor();
  assert.equal(await todos(page).count(), 0);
  assert.equal(await updates(page).count(), 0);
  await refresh(page).click();
  await todos(page).getByText("暂无待办。").waitFor();
}

/** 暂停和核对状态用合成响应。普通消息与选中的原任务号来自真实后台。 */
export async function checkMessageTargets(page) {
  const detail = page.getByRole("region", { name: "任务详情" });
  const id = await detail.locator("code").textContent();
  const updated = "2026-12-30T01:02:03Z";
  const paused = {
    id: "J" + "d".repeat(64),
    kind: "import",
    event: "paused",
    updated,
  };
  const review = {
    id: "B" + "b".repeat(64),
    kind: "backup",
    event: "review",
    updated,
  };
  let pending = [paused, review];
  const refs = async (route) => {
    const real = await route.fetch();
    await route.fulfill({ json: { ...(await real.json()), todos: pending } });
  };
  const jobs = (route) =>
    route.fulfill({
      json: {
        isolated: 0,
        jobs: [
          {
            id: paused.id,
            kind: "import",
            state: "paused",
            revision: 3,
            waitReason: "policy",
            created: updated,
            updated,
            items: [{ outcome: "pending", reason: "" }],
          },
        ],
      },
    });
  const backups = async (route) => {
    const panel = await (await route.fetch()).json();
    const failed = {
      id: review.id,
      target: "a".repeat(64),
      vault: true,
      sources: false,
      attachments: false,
      history: false,
      created: updated,
      updated,
      review: true,
      revision: 2,
      state: "failed",
      reason: "interrupted",
    };
    await route.fulfill({
      json: {
        ...panel,
        jobs: [{ ...failed, id: "B" + "c".repeat(64), review: false }, failed],
      },
    });
  };
  let sent = 0;
  const track = (r) => {
    if (r.method() !== "GET") sent++;
  };
  page.on("request", track);
  await page.route("**/api/messages", refs);
  try {
    await nav(page).click();
    const waiting = open(todos(page), paused.id);
    await waiting.waitFor();
    assert.equal(await todos(page).getByRole("listitem").count(), 2);
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    await refresh(page).click();
    await waiting.waitFor();
    assert.equal(await todos(page).getByRole("listitem").count(), 2);

    await page.route("**/api/jobs", jobs);
    await waiting.focus();
    await page.keyboard.press("Enter");
    await detail.getByRole("button", { name: "继续归档" }).waitFor();
    assert.equal(await detail.locator("code").textContent(), paused.id);
    assert.ok(!page.url().includes(paused.id));
    await page.goBack();
    await page.unroute("**/api/jobs", jobs);
    await waiting.waitFor();
    await page.route("**/api/backups", backups);
    await open(todos(page), review.id).click();
    const backup = page.getByRole("region", { name: "备份记录" });
    const selected = backup.getByRole("article").filter({ hasText: review.id });
    await selected.and(page.locator(":focus")).waitFor();
    assert.equal(await selected.getAttribute("aria-current"), "true");
    assert.ok(!page.url().includes(review.id));
    await page.unroute("**/api/backups", backups);
    await page.getByRole("button", { name: "刷新备份" }).click();
    await backup
      .getByRole("alert")
      .filter({ hasText: /找不到原备份/ })
      .waitFor();
    assert.equal(await backup.locator('[aria-current="true"]').count(), 0);

    pending = [];
    await nav(page).click();
    await todos(page).getByText("暂无待办。").waitFor();
    await open(updates(page), id).click();
    await detail.waitFor();
    assert.equal(await detail.locator("code").textContent(), id);
    assert.equal(sent, 0);
  } finally {
    page.off("request", track);
    await page.unroute("**/api/messages", refs);
    await page.unroute("**/api/jobs", jobs);
    await page.unroute("**/api/backups", backups);
  }
}
