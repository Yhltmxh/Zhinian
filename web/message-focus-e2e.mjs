/** 用户选择始终优先于后台查回。用合成签收控制交付顺序，不额外写入备份目录。 */
import assert from "node:assert/strict";
import { createHash } from "node:crypto";

/** 首份备份和任务使用已核实的记录。其余签收只在当前浏览器内生成。 */
export async function checkMessageFocus(page, id) {
  const nav = () =>
    page.getByRole("link", { name: "消息中心", exact: true }).click();
  const button = (name) => page.getByRole("button", { name, exact: true });
  const detail = page.getByRole("region", { name: "任务详情" });
  const heading = detail.locator("h2:focus");
  const pane = page.getByRole("region", { name: "手动备份" });
  const article = (backup) =>
    pane.getByRole("article").filter({ hasText: backup });
  const current = () => pane.locator('[aria-current="true"]');
  const openInitial = async () => {
    await nav();
    await page.getByRole("button", { name: new RegExp(id.slice(-8)) }).click();
    await article(id).and(page.locator(":focus")).waitFor();
  };
  let reply,
    delayed,
    show = false,
    count = 0;
  const routeBackup = async (route) => {
    const r = route.request();
    if (r.method() === "POST") {
      count++;
      const command = r.postDataJSON();
      const time = "2026-12-30T00:10:00Z";
      reply = {
        id:
          "B" +
          createHash("sha256")
            .update("local\0backup\0" + command.requestKey)
            .digest("hex"),
        state: "failed",
        reason: "interrupted",
        review: false,
        created: time,
        updated: time,
        revision: 2,
        vault: true,
        sources: false,
        attachments: false,
        history: false,
        target: command.target,
      };
      if (!show) return route.abort();
      return route.fulfill({ status: 202, json: reply });
    }
    const result = await route.fetch();
    const data = await result.json();
    if (show && reply) {
      data.jobs.unshift(reply);
      if (delayed) await delayed.promise;
    }
    return route.fulfill({ json: data });
  };
  async function submit() {
    await pane.getByRole("checkbox", { name: /主库/ }).check();
    await button("允许并备份一次").click();
    if (!show) await pane.getByText(/尚未查到原签收/).waitFor();
  }
  await page.route("**/api/backups", routeBackup);
  try {
    await openInitial();
    await submit();
    await nav();
    delayed = Promise.withResolvers();
    show = true;
    await page
      .getByRole("region", { name: "普通消息" })
      .getByRole("button", { name: /查看任务/ })
      .first()
      .click();
    await heading.waitFor();
    const task = await detail.locator("code").textContent();
    delayed.resolve();
    await pane.getByText(/已查回本次签收/).waitFor();
    await article(reply.id).waitFor();
    assert.equal(
      await heading.count(),
      1,
      "迟到的备份抢走了消息中选择的任务焦点",
    );
    assert.equal(await current().count(), 0);
    assert.deepEqual(await page.evaluate(() => history.state), { task });

    // 另一条待核对签收不能替换显式选中的备份。
    show = false;
    await submit();
    show = true;
    await openInitial();
    await pane.getByText(/已查回本次签收/).waitFor();
    assert.ok((await current().textContent()).includes(id));
    await page
      .getByRole("region", { name: "任务列表" })
      .getByRole("button")
      .first()
      .click();
    await heading.waitFor();
    const refreshed = page.waitForResponse("**/api/backups");
    await page.evaluate(() => {
      const bus = new BroadcastChannel("zhinian-permissions");
      bus.postMessage("refresh");
      bus.close();
    });
    await refreshed;
    await article(reply.id).waitFor();
    assert.equal(await heading.count(), 1, "重查备份后抢走了已选择的任务焦点");
    assert.equal(await current().count(), 0);

    // 新签收应取代旧定位，重新展开备份仍显示同一个新回执。
    await openInitial();
    await submit();
    await pane.getByText(/后台已签收/).waitFor();
    await article(reply.id).and(page.locator(":focus")).waitFor();
    assert.deepEqual(await page.evaluate(() => history.state), {
      backup: reply.id,
    });
    const toggle = button("本地备份");
    await toggle.click();
    await toggle.click();
    await article(reply.id).waitFor();
    assert.ok((await current().textContent()).includes(reply.id));
    assert.equal(
      await toggle.evaluate((el) => el === document.activeElement),
      true,
    );
    assert.equal(count, 3);
  } finally {
    delayed?.resolve();
    await page.unroute("**/api/backups", routeBackup);
  }
}
