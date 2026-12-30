/** 合成两条暂停的签收进度。操作页与另一配对页都须重查，计数只能取自新的消息清单。 */
import assert from "node:assert/strict";

/** 依次处理两项，分别核对正常回复和已生效但未送达的回复。 */
export async function checkTodoChanges(page, watch) {
  const inbox = (p) => p.getByRole("link", { name: "消息中心", exact: true });
  const badge = (p) => inbox(p).getByRole("status");
  const updated = "2026-12-30T01:02:03Z";
  const jobs = ["a", "b"].map((letter) => ({
    id: "J" + letter.repeat(64),
    kind: "import",
    revision: 3,
    created: updated,
    updated,
    state: "paused",
    waitReason: "policy",
    items: [{ outcome: "pending", reason: "" }],
  }));
  let commands = 0;
  const messages = (route) =>
    route.fulfill({
      json: {
        todos: jobs
          .filter((j) => j.state === "paused")
          .map(({ id, kind }) => ({ id, kind, updated, event: "paused" })),
        updates: jobs
          .filter((j) => j.state === "cancelled")
          .map(({ id, kind }) => ({ id, kind, updated, event: "cancelled" })),
        isolatedJobs: 0,
        isolatedBackups: 0,
        jobsUnavailable: false,
        backupsUnavailable: false,
      },
    });
  const progress = (route) => route.fulfill({ json: { jobs, isolated: 0 } });
  const answer = (route) => {
    const request = route.request();
    assert.equal(request.method(), "POST");
    const command = request.postDataJSON();
    assert.equal(command.expectedRevision, 3);
    const j = jobs[commands++];
    assert.ok(j);
    delete j.waitReason;
    j.revision++;
    if (commands === 1) {
      assert.ok(request.url().endsWith(j.id + "/resume"));
      j.state = "running";
      return route.fulfill({ json: j });
    }
    assert.ok(request.url().endsWith(j.id + "/cancel"));
    assert.equal(command.all, true);
    j.state = "cancelled";
    j.items = [{ outcome: "skipped", reason: "cancelled" }];
    return route.abort();
  };
  await page.route("**/api/jobs", progress);
  await page.route("**/api/jobs/*/*", answer);
  for (const p of [page, watch]) await p.route("**/api/messages", messages);
  try {
    for (const p of [watch, page]) {
      await inbox(p).click();
      await badge(p).filter({ hasText: /^2$/ }).waitFor();
    }
    const open = (suffix) =>
      page
        .getByRole("region", { name: "待办", exact: true })
        .getByRole("button", { name: new RegExp(suffix) })
        .click();
    const detail = page.getByRole("region", { name: "任务详情" });
    await open("#aaaaaaaa");
    await badge(page).filter({ hasText: /^2$/ }).waitFor();
    await detail.getByRole("button", { name: "继续归档" }).click();
    await Promise.all(
      [page, watch].map((p) =>
        badge(p).filter({ hasText: /^1$/ }).waitFor({ timeout: 2500 }),
      ),
    );
    await inbox(page).click();
    await open("#bbbbbbbb");
    await badge(page).filter({ hasText: /^1$/ }).waitFor();
    await detail.getByRole("button", { name: "停止整批" }).click();
    // 丢回执时也只能查进度，不能重发或凭本页输入直接扣除数量。
    await watch
      .getByRole("region", { name: "普通消息", exact: true })
      .getByRole("button", { name: /#bbbbbbbb/ })
      .waitFor({ timeout: 2500 });
    await badge(page).waitFor({ state: "detached", timeout: 2500 });
    assert.equal(await badge(watch).count(), 0);
    assert.equal(commands, 2);
  } finally {
    for (const p of [page, watch]) await p.unroute("**/api/messages", messages);
    await page.unroute("**/api/jobs", progress);
    await page.unroute("**/api/jobs/*/*", answer);
  }
  await inbox(page).click();
  await page.getByRole("link", { name: "任务", exact: true }).click();
}
