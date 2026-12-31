/** 只在临时实例和回环端口试用笔记词条。异常只报步骤，不输出页面、请求或配对码。 */
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import {
  mkdir,
  mkdtemp,
  readFile,
  readdir,
  rm,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { chromium } from "playwright";

const noteText =
  "---\ntitle: 重庆银行接口联调\ntags:\n  - PostgreSQL\n  - 内部样本\n---\n# 正文标题\n\n这段正文和 #正文标记 不参与挑词。\n";
const button = (p, name) => p.getByRole("button", { name, exact: true });
const link = (p, name) => p.getByRole("link", { name, exact: true });
const check = (p, name) => p.getByRole("checkbox", { name, exact: true });

// 每次单独起空白实例，三个根互不嵌套，不继承个人环境。
async function instance(browser, executable, run, simulation = false) {
  const dir = await mkdtemp(join(tmpdir(), "知年选材-"));
  const data = join(dir, "data"),
    vault = join(dir, "合成主库"),
    target = join(dir, "合成导出"),
    profile = join(dir, "用户区");
  for (const d of [vault, target, profile]) await mkdir(d);
  const file = join(vault, "合成编号.md");
  await writeFile(file, noteText);
  await writeFile(
    join(vault, "另一篇.md"),
    "---\ntitle: '[[链接]]'\ntags: [别的标签]\n---\n",
  );
  const context = await browser.newContext({
    serviceWorkers: "block",
    locale: "zh-CN",
  });
  const child = spawn(
    executable,
    [
      "-data",
      data,
      "-vault",
      vault,
      "-ime-export",
      target,
      "-no-browser",
      ...(simulation ? ["-ime-demo"] : []),
    ],
    {
      cwd: dir,
      stdio: ["ignore", "pipe", "pipe"],
      env: {
        HOME: profile,
        LOCALAPPDATA: profile,
        USERPROFILE: profile,
        TMP: profile,
        TEMP: profile,
        SystemRoot: process.env.SystemRoot,
      },
    },
  );
  const done = once(child, "exit");
  const stdout = createInterface({ input: child.stdout });
  const lines = stdout[Symbol.asyncIterator]();
  let stage = "启动",
    bad = false;
  const markers =
    /重庆|PostgreSQL|内部样本|正文标记|知年评估|chong qing|znpg|zncs|ZHINIAN-OFFLINE-|demo-account|demo-words/u;
  stdout.on("line", (line) => {
    if (markers.test(line)) bad = true;
  });
  child.stderr.on("data", () => {
    bad = true;
  });
  try {
    const base = /^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/.exec(
      (await lines.next()).value,
    )?.[1];
    assert.ok(base);
    const calls = [];
    await context.route("**/*", (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== base) {
        bad = true;
        return route.abort();
      }
      calls.push(u.pathname);
      if (
        /^\/api\/ime\/(notes|fields|allow-field|materials|model-preview|model-approve|candidates|save-result|read-result|review|check-sources)$/u.test(
          u.pathname,
        ) &&
        /重庆|合成编号|PostgreSQL|内部样本/u.test(
          route.request().postData() ?? "",
        )
      )
        bad = true;
      return route.continue();
    });
    await context.addInitScript(() => {
      const send = BroadcastChannel.prototype.postMessage;
      BroadcastChannel.prototype.postMessage = function (message) {
        if (message !== "refresh") window.badBroadcast = true;
        return send.call(this, message);
      };
    });
    let nextTicket = 0;
    async function pair(second = false) {
      const page = await context.newPage();
      page.setDefaultTimeout(7000);
      page.on("console", (m) => {
        if (markers.test(m.text())) bad = true;
      });
      page.on("pageerror", () => {
        bad = true;
      });
      await page.goto(base);
      if (second) {
        // 与正常客户端一样遵守同一后台的五秒配对间隔。
        if (Date.now() < nextTicket)
          await page.waitForTimeout(nextTicket - Date.now());
        await button(page, "获取新配对码").click();
        await page.getByText(/新配对码已显示/u).waitFor();
        nextTicket = Date.now() + 5000;
      }
      const pin = /^配对码 ([A-Z2-7]{8})$/.exec(
        (await lines.next()).value,
      )?.[1];
      assert.ok(pin);
      await page.getByLabel("配对码", { exact: true }).fill(pin);
      await button(page, "进入工作台").click();
      await link(page, "词表").click();
      await page.getByRole("heading", { name: "输入法词表" }).waitFor();
      return page;
    }
    const step = (name) => {
      stage = name;
    };
    const result = await run({
      page: await pair(),
      pair,
      step,
      file,
      target,
      calls,
    });
    stage = "隐私与隔离";
    for (const page of context.pages()) {
      assert.ok(
        await page.evaluate(
          async () =>
            !window.badBroadcast &&
            !localStorage.length &&
            !sessionStorage.length &&
            !(await indexedDB.databases()).length &&
            !(await caches.keys()).length,
        ),
      );
    }
    assert.ok(!bad);
    return result;
  } catch (e) {
    const line = /ime-note-e2e\.mjs:(\d+):/u.exec(e.stack ?? "")?.[1];
    console.error("笔记词条浏览器检查失败", stage, e.name, line ?? "");
    throw new Error("笔记词条交互未通过");
  } finally {
    await context.close();
    if (child.exitCode === null) child.kill("SIGINT");
    const timer = setTimeout(() => child.kill("SIGKILL"), 8000);
    try {
      await done;
    } finally {
      clearTimeout(timer);
      await rm(dir, { recursive: true, force: true });
    }
  }
}

async function begin(page) {
  await button(page, "从笔记整理").press("Enter");
  await button(page, "允许读取主库并列出笔记").click();
  await page.getByLabel("选择主库笔记").selectOption({ label: "合成编号.md" });
  await check(page, "标题 重庆银行接口联调").press("Space");
  await check(page, "标签 PostgreSQL").check();
  await button(page, "允许所选用途并预览").click();
  const preview = page.getByRole("region", { name: "本次选材" });
  await preview.getByText("PostgreSQL", { exact: true }).waitFor();
  assert.ok(
    !/内部样本|正文|合成编号|别的标签/u.test(await preview.innerText()),
  );
  return preview;
}

async function selection({ page, pair, step, file, target, calls }) {
  step("未主动选择时不查主库");
  assert.ok(!calls.includes("/api/ime/notes"));
  await page.setViewportSize({ width: 360, height: 780 });
  step("按键打开选材和预览");
  const preview = await begin(page);
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
  assert.equal(calls.filter((p) => p === "/api/ime/allow-field").length, 2);
  step("取消一项并再次核对");
  await check(page, "标签 PostgreSQL").uncheck();
  await button(page, "预览所选文字").click();
  await preview.getByText("重庆银行接口联调", { exact: true }).waitFor();
  assert.ok(!/PostgreSQL/u.test(await preview.innerText()));
  assert.equal(calls.filter((p) => p === "/api/ime/allow-field").length, 2);
  assert.ok(
    !calls.includes("/api/ime/prepare") &&
      !calls.includes("/api/ime/save") &&
      !calls.includes("/api/ime/exports"),
  );
  assert.ok((await readFile(file, "utf8")) === noteText);
  assert.deepEqual(await readdir(target), []);
  step("只改正文，字段复核失联但权限仍正常轮询");
  const held = Promise.withResolvers();
  const stall = async (route) => {
    await held.promise;
    // 浏览器的复核超时已经主动断开，只有尚未结束的请求需要由测试释放。
    if (!route.request().failure()) await route.abort();
  };
  await page.route("**/api/ime/fields", stall);
  try {
    await writeFile(file, noteText + "正文变化\n");
    await page.getByText(/请点「重新列出笔记」/u).waitFor();
  } finally {
    held.resolve();
    await page.unroute("**/api/ime/fields", stall);
  }
  assert.equal(
    await page.getByText("重庆银行接口联调", { exact: true }).count(),
    0,
  );
  step("接口可用时只改正文");
  await button(page, "重新列出笔记").click();
  await page.getByLabel("选择主库笔记").selectOption({ label: "合成编号.md" });
  await check(page, "标题 重庆银行接口联调").check();
  await button(page, "允许所选用途并预览").click();
  await preview.getByText("重庆银行接口联调", { exact: true }).waitFor();
  await writeFile(file, noteText + "再次只改正文\n");
  await page.getByText(/请点「重新列出笔记」/u).waitFor();
  assert.equal(
    await page.getByText("重庆银行接口联调", { exact: true }).count(),
    0,
  );
  step("重新选择并显示排除原因");
  await button(page, "重新列出笔记").click();
  await page.getByLabel("选择主库笔记").selectOption({ label: "另一篇.md" });
  await page.getByText(/链接或路径/u).waitFor();
  await page.getByLabel("选择主库笔记").selectOption({ label: "合成编号.md" });
  await check(page, "标题 重庆银行接口联调").check();
  await button(page, "允许所选用途并预览").click();
  await preview.getByText("重庆银行接口联调", { exact: true }).waitFor();
  step("另一页撤权后丢弃迟到预览");
  const other = await pair(true);
  step("另一页定位待撤销的标题用途");
  await link(other, "设置").click();
  const grant = other
    .getByRole("listitem")
    .filter({ hasText: "词条用途 · 标题" })
    .first();
  await grant.getByRole("button", { name: /撤销/u }).waitFor();
  step("拦住已交付的旧预览");
  const ready = Promise.withResolvers(),
    release = Promise.withResolvers();
  await page.route(
    "**/api/ime/materials",
    async (route) => {
      const response = await route.fetch();
      ready.resolve(response.ok());
      await release.promise;
      await route.fulfill({ response });
    },
    { times: 1 },
  );
  await button(page, "预览所选文字").click();
  const timer = setTimeout(() => ready.reject(new Error()), 7500);
  try {
    assert.ok(await ready.promise);
    await grant.getByRole("button", { name: /撤销/u }).click();
    await button(other, "确认撤销").click();
    step("旧预览仍在回程时立即撤下选材");
    await page.getByText(/请点「重新列出笔记」/u).waitFor();
  } finally {
    clearTimeout(timer);
    release.resolve();
  }
  step("释放旧预览不再显示");
  await page.waitForFunction(
    () => !document.querySelector(".ime-note button:disabled"),
  );
  assert.ok(
    !/重庆银行|PostgreSQL|内部样本/u.test(
      await page.locator("body").innerText(),
    ),
  );
}

// 后台已落下目录阅读决定，页面丢失响应时只重新查询，不再向用户索要同一许可。
async function lostDirectory({ page, step }) {
  step("丢失主库授权回执");
  let attempts = 0;
  await page.route("**/api/permissions/directory", async (route) => {
    attempts++;
    const response = await route.fetch();
    if (!response.ok()) return route.fulfill({ response });
    await route.abort();
  });
  await button(page, "从笔记整理").click();
  await button(page, "允许读取主库并列出笔记").click();
  await page.getByText(/部分许可可能已经生效/u).waitFor();
  await button(page, "重新列出笔记").click();
  await page.getByLabel("选择主库笔记").selectOption({ label: "合成编号.md" });
  await check(page, "标题 重庆银行接口联调").waitFor();
  assert.equal(attempts, 1);
}

const labeled = (p, label) => p.getByLabel(label, { exact: true });
const reviewList = (page) =>
  page.getByRole("region", { name: "待审词条", exact: true });
const phonetics = "chong qing yin hang";

async function firstVersion(page, open = true) {
  await button(page, "快捷短语").click();
  await labeled(page, "短语").fill("知年评估");
  await labeled(page, "短码").fill("znpg");
  await labeled(page, "短码").press("Enter");
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 1 版").click();
  await page.getByText(/已保存第 1 版/u).waitFor();
  if (open) {
    await button(page, "允许读取并打开第 1 版").click();
    await button(page, "打开第 1 版").waitFor();
  }
}

async function localPick(page) {
  assert.equal(
    await page.getByRole("button", { name: /模拟建议/u }).count(),
    0,
  );
  const input = labeled(page, "从标题中选择原文");
  await input.focus();
  await input.press("Control+Home");
  for (let i = 0; i < 4; i++) await input.press("Shift+ArrowRight");
  await button(page, "本地挑词").press("Enter");
  const list = reviewList(page);
  await list.getByText("重庆银行", { exact: true }).waitFor();
  await list
    .getByText(/待补全/u)
    .first()
    .waitFor();
  return list;
}

async function localCandidates({ page, step, calls, target }) {
  step("普通实例手填第一版");
  await firstVersion(page, false);
  await begin(page);
  step("按键圈选标题中的四个字");
  const list = await localPick(page);
  await list.getByText(/无法核对冲突/u).waitFor();
  const code = labeled(list, "候选 1 拼音");
  await code.fill("chong qing");
  await button(list, "重新核对").click();
  await list.getByText(/核对拼音或短码/u).waitFor();
  await code.fill(phonetics);
  await button(list, "重新核对").click();
  await list.getByText(/重、行/u).waitFor();
  await list.locator("input:enabled").first().waitFor();
  assert.ok(await button(list, "重新核对").isDisabled());
  assert.ok(!/改码后|待补全/u.test(await list.innerText()));
  assert.equal(await list.getByRole("alert").count(), 0);
  assert.equal(await code.inputValue(), phonetics);
  step("切页复核时隐藏候选，回来仍能继续手工补码");
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", {
      configurable: true,
      value: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await list.waitFor({ state: "hidden" });
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "hidden");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await labeled(page, "挑词来源").waitFor();
  assert.ok(await code.isVisible());
  assert.equal(await code.inputValue(), phonetics);
  step("字段轮询碰到检查占用时保留补码，隐藏后重核");
  const block = page.waitForResponse(
    (r) => r.url().endsWith("/api/ime/fields") && r.status() === 409,
  );
  await page.route(
    "**/api/ime/fields",
    async (route) => {
      await route.fulfill({ status: 409, json: { error: "scanning" } });
    },
    { times: 1 },
  );
  await block;
  await list.waitFor({ state: "hidden" });
  await code.waitFor({ timeout: 4500 });
  assert.equal(await code.inputValue(), phonetics);
  step("允许读取对照版后沿用补码并重新核对");
  await button(page, "允许读取并打开第 1 版").click();
  await button(page, "打开第 1 版").waitFor();
  await list
    .getByText(/重新核对/u)
    .first()
    .waitFor();
  assert.equal(await code.inputValue(), phonetics);
  await button(list, "重新核对").click();
  await list.getByText("未发现冲突").waitFor();
  step("只能选择完整标签");
  await labeled(page, "挑词来源").selectOption({ label: "标签 · PostgreSQL" });
  await button(page, "本地挑词").click();
  await labeled(list, "候选 1 短码").waitFor();
  assert.ok((await list.innerText()).includes("PostgreSQL"));
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
  assert.deepEqual(await readdir(target), []);
}

async function simulatedCandidates({ page, step, calls, target, file }) {
  step("隔离实例手填首版并独立授权读取");
  await firstVersion(page);
  await begin(page);
  step("固定建议与已有短语并排核对");
  await button(page, "查看模拟建议").click();
  const list = reviewList(page);
  await list.getByText(/模拟建议.*固定回答/u).waitFor();
  await list.getByText(/重、行/u).waitFor();
  await list.getByText(/知年评估.*znpg/u).waitFor();
  await list.getByText(/短码重复/u).waitFor();
  assert.equal(await list.locator("input:checked").count(), 0);
  assert.equal(await labeled(list, "候选 1 拼音").inputValue(), phonetics);
  assert.equal(await labeled(list, "候选 2 短码").inputValue(), "znpg");
  assert.ok(!/内部样本|正文|合成编号/u.test(await list.innerText()));
  await page.setViewportSize({ width: 360, height: 760 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
  assert.ok(!calls.includes("/api/ime/exports"));
  assert.deepEqual(await readdir(target), []);
  assert.ok((await readFile(file, "utf8")) === noteText);
  step("外改先由候选核对发现，不能等到下一次轮询才隐藏原文");
  const release = Promise.withResolvers();
  await page.route("**/api/ime/fields", async (route) => {
    await release.promise;
    if (!route.request().failure()) await route.abort();
  });
  try {
    await labeled(list, "候选 2 短码").fill("zncs");
    await writeFile(file, noteText + "改变正文\n");
    const denied = page.waitForResponse("**/api/ime/candidates");
    await button(list, "重新核对").click();
    assert.ok([403, 409].includes((await denied).status()));
    await list.waitFor({ state: "hidden", timeout: 1500 });
    assert.ok(
      !/重庆银行|PostgreSQL/u.test(await page.locator(".ime-note").innerText()),
    );
  } finally {
    release.resolve();
  }
}

async function saveAndRead(page) {
  const list = reviewList(page);
  await button(list, "允许保存本批结果").press("Enter");
  await button(list, "允许读取本批结果").waitFor();
  assert.ok(!/重庆|PostgreSQL/u.test(await list.innerText()));
  await button(list, "允许读取本批结果").press("Enter");
  await button(list, "加入候选 1 到草稿").waitFor();
  return list;
}

async function trialFiles(root, job) {
  const path = join(root, job);
  assert.deepEqual((await readdir(path)).sort(), [
    "zhinian.dict.yaml",
    "zhinian_phrase.txt",
  ]);
  return Promise.all(
    ["zhinian.dict.yaml", "zhinian_phrase.txt"].map((name) =>
      readFile(join(path, name)),
    ),
  );
}

async function signAndRead(page, target, n, last = "") {
  await labeled(page, "历史版本").selectOption(String(n));
  await button(page, (last ? "回退导出第 " : "导出第 ") + n + " 版").click();
  await labeled(page, "部署基准").selectOption(last || "first");
  await button(page, "预览本次导出").click();
  const confirm = button(page, "确认导出第 " + n + " 版");
  await confirm.waitFor();
  if (last)
    await page
      .locator(".ime-export .ime-diff")
      .getByText(/移除 1/u)
      .waitFor();
  assert.equal((await readdir(target)).length, last ? 1 : 0);
  await confirm.click();
  await page
    .getByText("已导出，待手动部署", { exact: true })
    .first()
    .waitFor({ timeout: 12000 });
  const jobs = await readdir(target);
  assert.equal(jobs.length, last ? 2 : 1);
  const job = jobs.find((id) => id !== last);
  assert.ok(/^E[0-9a-f]{64}$/u.test(job));
  const files = await trialFiles(target, job);
  await button(page, "返回词表").click();
  return { job, files };
}

// 三个路径均从空白根和相同第一版开始，只比较两份正式输出字节。
async function edition({ page, step, target, calls, file }, mode) {
  step(mode + " 路径建立首版");
  await firstVersion(page);
  if (mode === "手填") {
    await labeled(page, "词语").fill("重庆银行");
    await labeled(page, "拼音").fill(phonetics);
    await labeled(page, "拼音").press("Enter");
  } else {
    await begin(page);
    if (mode === "本地") {
      const list = await localPick(page);
      await labeled(list, "候选 1 拼音").fill(phonetics);
      await button(list, "重新核对").click();
      await list.getByText("未发现冲突").waitFor();
    } else {
      await button(page, "查看模拟建议").click();
      await reviewList(page)
        .getByText(/短码重复/u)
        .waitFor();
    }
    step(mode + " 分开确认结果保存与阅读");
    const list = await saveAndRead(page);
    assert.equal(await labeled(list, "候选 1 拼音").inputValue(), phonetics);
    assert.equal(await labeled(page, "第 2 行词语").count(), 0);
    if (mode === "模拟") {
      assert.ok(await button(list, "加入候选 2 到草稿").isDisabled());
      await button(list, "暂缓候选 2").press("Enter");
      await button(list, "恢复候选 2").waitFor();
    }
    step(mode + " 先加入再撤回，不落新版");
    await button(list, "加入候选 1 到草稿").press("Enter");
    await labeled(page, "第 2 行词语").waitFor();
    await button(list, "撤回候选 1").click();
    await labeled(page, "第 2 行词语").waitFor({ state: "detached" });
    await button(list, "加入候选 1 到草稿").press("Enter");
    await labeled(page, "第 2 行词语").waitFor();
    await page
      .locator(".ime-editor")
      .getByText(/重庆银行接口联调/u)
      .waitFor();
  }
  step(mode + " 核对保存前差异");
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
  await button(page, "允许临时接收并预览").click();
  await page
    .locator(".ime-output .ime-diff")
    .getByText(/新增 1.*修改 0.*移除 0.*未变 1/u)
    .waitFor();
  await button(page, "允许保存为第 2 版").click();
  await page.getByText(/已保存第 2 版/u).waitFor();
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 2);
  assert.deepEqual(await readdir(target), []);
  await button(page, "允许读取并打开第 2 版").click();
  await labeled(page, "第 2 行词语").waitFor();
  if (mode !== "手填") {
    await page
      .locator(".ime-editor")
      .getByText(/重庆银行接口联调/u)
      .waitFor();
    if (mode === "模拟") {
      await button(page, "查看模拟建议").click();
      await reviewList(page)
        .getByText(/已采用.*第 2 版/u)
        .waitFor();
      await button(reviewList(page), "恢复候选 2").waitFor();
    }
  }
  step(mode + " 比较后先导出第二版，再独立回退");
  await page.getByText("比较保存版", { exact: true }).click();
  await button(page, "比较到第 2 版").click();
  await page
    .locator(".ime-compare .ime-diff")
    .getByText(/新增 1.*未变 1/u)
    .waitFor();
  const two = await signAndRead(page, target, 2);
  const one = await signAndRead(page, target, 1, two.job);
  assert.ok(
    two.files[0]
      .toString()
      .endsWith("...\n重庆银行\tchong qing yin hang\t100\n"),
  );
  assert.ok(two.files[1].toString().endsWith("\n知年评估\tznpg\t1\n"));
  assert.ok(one.files[0].toString().endsWith("...\n"));
  assert.ok(two.files[1].equals(one.files[1]));
  const kept = await trialFiles(target, two.job);
  assert.ok(kept.every((file, i) => file.equals(two.files[i])));
  assert.ok((await readFile(file, "utf8")) === noteText);
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 2);
  return [...two.files, ...one.files];
}

async function trial(browser, executable) {
  const results = [];
  for (const mode of ["模拟", "本地", "手填"]) {
    results.push(
      await instance(
        browser,
        executable,
        (s) => edition(s, mode),
        mode === "模拟",
      ),
    );
  }
  for (const result of results)
    assert.ok(result.every((file, i) => file.equals(results[2][i])));
  console.log(
    "三路词表及回退字节一致",
    results[2].map((f) => f.length).join("/"),
  );
}

async function sampleReady(page) {
  await firstVersion(page);
  await begin(page);
  await button(page, "查看模拟建议").click();
  return saveAndRead(page);
}

async function closedDraft({ page, file, step, target, calls }) {
  step("带手填和模拟建议的草稿");
  const list = await sampleReady(page);
  await labeled(page, "词语").fill("知年");
  await labeled(page, "拼音").fill("zhi nian");
  await labeled(page, "拼音").press("Enter");
  await button(list, "加入候选 1 到草稿").click();
  await labeled(page, "第 3 行词语").waitFor();
  await button(page, "收起选材").click();
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").waitFor();
  step("收起选材后只改正文，隐藏相关整份预览并允许撤回尚未保存的选择");
  await writeFile(file, noteText + "只改正文\n");
  await button(page, "撤回待保存的建议").waitFor({ timeout: 6000 });
  assert.equal(await page.locator(".ime-editor, .ime-output").count(), 0);
  await button(page, "撤回待保存的建议").click();
  await labeled(page, "第 2 行词语").waitFor();
  assert.equal(await labeled(page, "第 2 行词语").inputValue(), "知年");
  assert.equal(await labeled(page, "第 3 行词语").count(), 0);
  assert.equal(await button(page, "允许保存为第 2 版").count(), 0);
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").waitFor();
  assert.ok(!/重庆|PostgreSQL/u.test(await page.locator("body").innerText()));
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
  assert.deepEqual(await readdir(target), []);
}

async function copied(page, step) {
  step("复制第一条模拟建议，改音后排除原行");
  const list = await sampleReady(page);
  await button(list, "加入候选 1 到草稿").click();
  await button(page, "收起选材").click();
  await button(page, "复制第 2 行").press("Enter");
  await labeled(page, "第 3 行拼音").fill("zhong qing yin hang");
  await check(page, "选用第 2 行").uncheck();
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").click();
  await button(page, "允许读取并打开第 2 版").click();
  await labeled(page, "第 3 行拼音").waitFor();
  assert.equal(
    await labeled(page, "第 3 行拼音").inputValue(),
    "zhong qing yin hang",
  );
  assert.equal(await page.locator(".ime-editor .ime-trace").count(), 2);
  assert.ok(!(await check(page, "选用第 2 行").isChecked()));
  assert.equal(await button(page, "移除第 2 行").count(), 0);
  await page.getByText("比较保存版", { exact: true }).click();
  await button(page, "比较到第 2 版").click();
  await page
    .locator(".ime-compare .ime-diff")
    .getByText(/新增 1.*未变 1/u)
    .waitFor();
}

async function exportPreview(page) {
  await button(page, "导出第 2 版").click();
  await labeled(page, "部署基准").selectOption("first");
  await button(page, "预览本次导出").click();
  await button(page, "确认导出第 2 版").waitFor();
}

// 被排除的原建议及其副本均约束整版。查看比较和独立导出时也要核对原件。
async function sourceLoss({ page, pair, step, file, target, calls }, withdraw) {
  await copied(page, step);
  step("另一页独立预览该版");
  const other = await pair(true);
  await exportPreview(other);
  if (withdraw) {
    step("另页仅撤销第二个标签的词条用途");
    const settings = await pair(true);
    await link(settings, "设置").click();
    const grant = settings
      .getByRole("listitem")
      .filter({ hasText: "词条用途 · 标签" })
      .first();
    await grant.getByRole("button", { name: /撤销/u }).click();
    await button(settings, "确认撤销").click();
  } else {
    step("笔记只改正文，编辑、比较与导出都要撤下");
    await writeFile(file, noteText + "变动\n");
  }
  await page
    .getByText(/无法核实.*整版/u)
    .first()
    .waitFor({ timeout: 6000 });
  await other
    .getByText(/无法核实.*来源/u)
    .first()
    .waitFor({ timeout: 6000 });
  for (const p of [page, other]) {
    // 每个视图独立复核，分别等待编辑、比较和导出撤下。
    await p
      .locator(".ime-editor, .ime-output, .ime-diff")
      .first()
      .waitFor({ state: "detached", timeout: 3500 });
    assert.equal(
      await p.locator(".ime-editor, .ime-output, .ime-diff").count(),
      0,
    );
    assert.ok(
      !/重庆|PostgreSQL|zhong qing/u.test(await p.locator("body").innerText()),
    );
  }
  assert.equal(await button(other, "确认导出第 2 版").count(), 0);
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 0);
  assert.deepEqual(await readdir(target), []);
  step("失权后仍可从第一版重建");
  await labeled(page, "历史版本").selectOption("1");
  await page.getByText("重建词表", { exact: true }).click();
  page.once("dialog", (d) => d.accept());
  await button(page, "从第 1 版重建").click();
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许重建并保存为第 3 版").click();
  await page.getByText(/已保存第 3 版/u).waitFor();
  assert.deepEqual(await readdir(target), []);
}

async function selectAgain(page) {
  await button(page, "从笔记整理").click();
  await page.getByLabel("选择主库笔记").selectOption({ label: "合成编号.md" });
  await check(page, "标题 重庆银行接口联调").check();
  await check(page, "标签 PostgreSQL").check();
  await button(page, "预览所选文字").click();
}

async function reopen(page) {
  await selectAgain(page);
  await button(page, "查看模拟建议").click();
  return reviewList(page);
}

async function twoReviews({ page, pair, step, calls, target }) {
  step("在两页查看尚未批准保存的同一模拟批次");
  await firstVersion(page);
  await begin(page);
  await button(page, "查看模拟建议").click();
  const list = reviewList(page);
  await labeled(list, "候选 1 拼音").waitFor();
  const other = await pair(true);
  const second = await reopen(other);
  step("第二页保存而未授阅读，第一页也必须隐藏候选");
  const refresh = page.waitForResponse(
    (r) => r.url().endsWith("/api/ime/history") && r.ok(),
  );
  await button(second, "允许保存本批结果").click();
  await button(second, "允许读取本批结果").waitFor();
  await refresh;
  await list.waitFor();
  await list.getByText(/旧建议已隐藏|本批已保存/u).waitFor();
  assert.ok(!/重庆|PostgreSQL/u.test(await list.innerText()));
  step("第二页读取后拒绝，第一页查回同一决定");
  await button(second, "允许读取本批结果").click();
  await button(second, "拒绝候选 2").click();
  await second.getByText(/候选 2 · 已拒绝/u).waitFor();
  await button(list, "重新核对").click();
  await list.getByText(/候选 2 · 已拒绝/u).waitFor();
  assert.ok(!/PostgreSQL/u.test(await list.innerText()));
  await button(page, "查看模拟建议").click();
  await list.getByText(/候选 2 · 已拒绝/u).waitFor();
  assert.equal(await labeled(list, "候选 2 短码").count(), 0);
  await list.getByText(/候选 2 · 已拒绝/u).click();
  await button(list, "恢复候选 2").click();
  await labeled(list, "候选 2 短码").waitFor();
  assert.equal(calls.filter((p) => p === "/api/ime/review").length, 2);
  assert.deepEqual(await readdir(target), []);
}

async function invalidEdit({ page, step }) {
  step("已读的模拟建议手工纠音尚未输完时切页");
  const list = await sampleReady(page);
  const code = labeled(list, "候选 1 拼音");
  await code.fill("chong qing");
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  step("重核时先恢复仍可阅读的本批，不能因未输完就一直锁死");
  await list.getByText(/旧建议已隐藏/u).waitFor();
  await button(list, "重新核对").click();
  await code.waitFor();
  assert.equal(await code.inputValue(), "chong qing");
  assert.ok(await button(list, "加入候选 1 到草稿").isDisabled());
  await code.fill("zhong qing yin hang");
  await button(list, "重新核对").click();
  await list
    .getByText(/未发现冲突/u)
    .first()
    .waitFor();
  await button(list, "加入候选 1 到草稿").click();
  assert.equal(
    await labeled(page, "第 2 行拼音").inputValue(),
    "zhong qing yin hang",
  );
}

async function pendingDraft({ page, step }) {
  step("草稿复核未完成时不允许反向决定");
  const list = await sampleReady(page);
  const hold = Promise.withResolvers();
  await page.route(
    "**/api/ime/check-sources",
    async (route) => {
      await hold.promise;
      if (!route.request().failure()) await route.continue();
    },
    { times: 1 },
  );
  try {
    const started = page.waitForRequest("**/api/ime/check-sources");
    await button(list, "加入候选 1 到草稿").click();
    await started;
    for (const action of ["拒绝", "暂缓"]) {
      const b = button(list, action + "候选 1");
      assert.ok(!(await b.count()) || (await b.isDisabled()));
    }
    assert.ok(await labeled(list, "候选 1 拼音").isDisabled());
  } finally {
    hold.resolve();
  }
  await button(list, "撤回候选 1").click();
  await button(list, "拒绝候选 1").waitFor();
}

async function lostSave({ page, step, calls, target }, strip = false) {
  step("另取副本，改第二条短码并预览");
  const list = await sampleReady(page);
  await labeled(list, "候选 2 短码").fill("zncs");
  await button(list, "重新核对").click();
  await button(list, "加入候选 2 到草稿").click();
  await labeled(page, "第 2 行短码").waitFor();
  await button(page, "收起选材").click();
  await button(page, "允许临时接收并预览").click();
  if (!strip) {
    step("允许保存，实际提交后丢失回执，需要从工作台查版本");
    await page.route(
      "**/api/ime/save",
      async (route) => {
        const reply = await route.fetch();
        if (!reply.ok()) return route.fulfill({ response: reply });
        await route.abort();
      },
      { times: 1 },
    );
  }
  await button(page, "允许保存为第 2 版").click();
  // 回执不明时保留原选择，需要在版本清单显式选择最新提交。
  if (!strip) await labeled(page, "历史版本").selectOption("2");
  await button(page, "允许读取并打开第 2 版").waitFor();
  if (!strip) {
    await page.locator(".ime-unavailable").waitFor();
    await page.getByText(/请先核对版本清单.*未自动重试/u).waitFor();
    page.once("dialog", (d) => d.accept());
  } else {
    step("初次读版回执缺失出处但授权清单标明有来源，不能按手填显示");
    await page.route(
      "**/api/ime/open",
      async (route) => {
        const response = await route.fetch();
        const value = await response.json();
        delete value.traces;
        await route.fulfill({ response, json: value });
      },
      { times: 1 },
    );
  }
  await button(page, "允许读取并打开第 2 版").click();
  if (strip) {
    await page
      .getByText(/无法核实.*整版/u)
      .first()
      .waitFor();
    assert.equal(await page.locator(".ime-editor").count(), 0);
    await button(page, "打开第 2 版").click();
  }
  await button(page, "快捷短语").click();
  assert.equal(await labeled(page, "第 2 行短码").inputValue(), "zncs");
  await page
    .locator(".ime-trace")
    .getByText(/模拟建议.*PostgreSQL.*znpg/u)
    .waitFor();
  assert.equal(await labeled(page, "历史版本").locator("option").count(), 2);
  assert.deepEqual(await readdir(target), []);
  assert.equal(calls.filter((p) => p === "/api/ime/exports").length, 0);
}

async function stalePreview({ page, pair, step }, silent = false) {
  step("两页打开同批，第一条加入草稿并预览");
  const list = await sampleReady(page);
  const other = await pair(true);
  const another = await reopen(other);
  await button(list, "加入候选 1 到草稿").click();
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").waitFor();
  await button(another, "重新核对").click();
  if (silent) {
    await button(page, "收起选材").click();
    await other.evaluate(() => {
      BroadcastChannel.prototype.postMessage = () => {};
    });
  }
  step("另一页暂缓第二条，旧保存确认需要重做，仍保留第一条草稿");
  await button(another, "暂缓候选 2").click();
  await button(another, "恢复候选 2").waitFor();
  if (silent)
    await button(page, "允许保存为第 2 版").waitFor({
      state: "detached",
      timeout: 6000,
    });
  await labeled(page, "第 2 行词语").waitFor();
  assert.equal(await button(page, "允许保存为第 2 版").count(), 0);
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").waitFor();
}

async function missedBroadcast({ page, pair, step }) {
  step("第二个会话不广播，第一会话仍须核对后台审阅修订");
  const list = await sampleReady(page);
  const other = await pair(true);
  await other.evaluate(() => {
    BroadcastChannel.prototype.postMessage = () => {};
  });
  const another = await reopen(other);
  await button(another, "拒绝候选 2").click();
  await another.getByText(/候选 2 · 已拒绝/u).waitFor();
  await list.getByText(/旧建议已隐藏/u).waitFor({ timeout: 6000 });
  await button(list, "重新核对").click();
  await list.getByText(/候选 2 · 已拒绝/u).waitFor();
}

// 命令到达后台后丢掉回执。页面只能重新查询，不重交原决定。
async function lostDecision({ page, step, calls, target }) {
  step("丢失结果保存回执后只查询");
  await firstVersion(page);
  await begin(page);
  await button(page, "查看模拟建议").click();
  const list = reviewList(page);
  async function lose(endpoint, action) {
    let count = 0;
    await page.route("**/api/ime/" + endpoint, async (route) => {
      count++;
      const response = await route.fetch();
      if (!response.ok()) return route.fulfill({ response });
      await route.abort();
    });
    await button(list, action).click();
    await list.getByText(/未自动重发/u).waitFor();
    assert.ok(!/重庆|PostgreSQL/u.test(await list.innerText()));
    await button(list, "重新核对").click();
    await list.getByText(/未自动重发/u).waitFor({ state: "hidden" });
    assert.equal(count, 1);
  }
  await lose("save-result", "允许保存本批结果");
  await button(list, "允许读取本批结果").click();
  step("丢失拒绝回执后查回原决定");
  await lose("review", "拒绝候选 2");
  await list.getByText(/候选 2 · 已拒绝/u).waitFor();
  assert.ok(!/PostgreSQL/u.test(await list.innerText()));
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
  assert.deepEqual(await readdir(target), []);
}

async function conflictInEditor({ page, step, calls }) {
  step("改短码后加入短语表，再改回重码时不能沿用手填保留选项");
  const list = await sampleReady(page);
  await labeled(list, "候选 2 短码").fill("zncs");
  await button(list, "重新核对").click();
  await button(list, "加入候选 2 到草稿").click();
  await labeled(page, "第 2 行短码").fill("znpg");
  await check(page, "选用第 2 行").uncheck();
  assert.ok(await button(page, "允许临时接收并预览").isDisabled());
  await check(page, "选用第 2 行").check();
  await button(page, "允许临时接收并预览").click();
  await page.getByText(/建议行与现有编码冲突/u).waitFor();
  assert.ok(await button(page, "允许保存为第 2 版").isDisabled());
  assert.equal(await check(page, "保留已核对的短码冲突").count(), 0);
  await labeled(page, "第 2 行短码").fill("zncs");
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").waitFor();
  assert.ok(await button(page, "允许保存为第 2 版").isEnabled());
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
}

async function closeAfterReceipt({ page, pair, step, target }) {
  step("核对已保存的带来源版本");
  const list = await sampleReady(page);
  await button(list, "加入候选 1 到草稿").click();
  await button(page, "允许临时接收并预览").click();
  await button(page, "允许保存为第 2 版").click();
  await button(page, "允许读取并打开第 2 版").click();
  await labeled(page, "第 2 行词语").waitFor();
  await exportPreview(page);
  const other = await pair(true);
  let sends = 0;
  const observe = (r) => {
    if (r.url().endsWith("/api/ime/exports")) sends++;
  };
  page.on("request", observe);
  other.on("request", observe);
  step("后台已经签收，回执到达页面前关页");
  const arrived = Promise.withResolvers(),
    close = Promise.withResolvers();
  await page.route("**/api/ime/exports", async (route) => {
    const response = await route.fetch();
    if (response.status() !== 202) arrived.reject(new Error("未签收"));
    else arrived.resolve((await response.json()).id);
    await close.promise;
    if (!page.isClosed()) await route.abort();
  });
  const timer = setTimeout(() => arrived.reject(new Error("核实超时")), 10000);
  let id;
  try {
    await button(page, "确认导出第 2 版").click();
    id = await arrived.promise;
    assert.ok(/^E[0-9a-f]{64}$/u.test(id));
    await page.close();
  } finally {
    close.resolve();
    clearTimeout(timer);
  }
  step("在任务按原编号查回导出，不追加签收");
  await link(other, "任务").click();
  await button(other, "词表导出").click();
  const jobs = other.getByRole("region", { name: "词表导出", exact: true });
  await jobs
    .getByText("已导出，待手动部署", { exact: true })
    .waitFor({ timeout: 12000 });
  assert.ok(
    (await jobs.locator(".ime-receipt code").first().textContent()) === id,
  );
  assert.equal(sends, 1);
  assert.equal((await readdir(target)).length, 1);
  const files = await trialFiles(target, id);
  assert.ok(
    files[0].toString().endsWith("重庆银行\tchong qing yin hang\t100\n"),
  );
  assert.ok(files[1].toString().endsWith("知年评估\tznpg\t1\n"));
}

async function keyboardDraft({ page, step }) {
  step("小窗放大后，在两表间按候选编号跳回对应草稿");
  const list = await sampleReady(page);
  await page.setViewportSize({ width: 360, height: 760 });
  await page.evaluate(() => {
    document.documentElement.style.fontSize = "125%";
  });
  await button(list, "加入候选 1 到草稿").press("Enter");
  await labeled(page, "第 2 行词语").waitFor();
  await button(page, "快捷短语").click();
  await button(list, "查看候选 1 草稿").press("Enter");
  await page.waitForFunction(() => document.activeElement?.id === "ime-2-text");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  assert.equal(await labeled(page, "第 2 行词语").inputValue(), "重庆银行");
  await check(page, "选用第 2 行").uncheck();
  assert.ok(await button(page, "允许临时接收并预览").isDisabled());
  const dirty = page.getByText(/未保存 · 仅本页/u);
  await dirty.waitFor();
  await button(list, "撤回候选 1").press("Enter");
  await labeled(page, "第 2 行词语").waitFor({ state: "detached" });
  // 编辑器通知外壳撤销离页提示在行移除后的下一次渲染。
  await dirty.waitFor({ state: "detached", timeout: 1000 });
  assert.equal(await dirty.count(), 0);
}

// 授权已生效、回执仍在途中，字段轮询先看见新修订。不能把它当作原件失联。
async function slowGrant({ page, step }) {
  step("普通本地挑词，先补音再保存结果");
  await firstVersion(page);
  await begin(page);
  const list = await localPick(page);
  await labeled(list, "候选 1 拼音").fill(phonetics);
  await button(list, "重新核对").click();
  await list.getByText(/未发现冲突/u).waitFor();
  step("结果保存回执迟于字段权限变动");
  const saved = Promise.withResolvers(),
    release = Promise.withResolvers();
  await page.route(
    "**/api/ime/save-result",
    async (route) => {
      const response = await route.fetch();
      saved.resolve(response.ok());
      await release.promise;
      await route.fulfill({ response });
    },
    { times: 1 },
  );
  // 紧接一次正常权限轮询发出，保证字段先于下一次权限查询返回。
  await page.waitForResponse(
    (r) => r.url().endsWith("/api/permissions") && r.ok(),
  );
  const timer = setTimeout(() => saved.reject(new Error()), 6000);
  try {
    await button(list, "允许保存本批结果").click();
    assert.ok(await saved.promise);
    await page.waitForResponse(
      (r) => r.url().endsWith("/api/ime/fields") && r.ok(),
    );
  } finally {
    clearTimeout(timer);
    release.resolve();
  }
  const read = button(list, "允许读取本批结果");
  await read
    .or(list.getByText(/旧建议已隐藏/u))
    .first()
    .waitFor();
  if (!(await read.isVisible())) await button(list, "重新核对").click();
  await read.click();
  const code = labeled(list, "候选 1 拼音");
  await code.waitFor();
  assert.equal(await code.inputValue(), phonetics);
}

async function heldEdit({ page, step }, lost = false) {
  step("本页已核实的改码在暂缓后切页，恢复审阅仍保留");
  const list = await sampleReady(page);
  const code = labeled(list, "候选 2 短码");
  await code.fill("zncs");
  await button(list, "重新核对").click();
  if (lost) {
    step("已改码并暂缓，丢失决定回执后仍须保留最后核实的本页短码");
    await page.route(
      "**/api/ime/review",
      async (route) => {
        const response = await route.fetch();
        if (!response.ok()) return route.fulfill({ response });
        await route.abort();
      },
      { times: 1 },
    );
  }
  await button(list, "暂缓候选 2").click();
  if (lost) await list.getByText(/未自动重发/u).waitFor();
  else {
    await button(list, "恢复候选 2").waitFor();
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
  }
  await list.getByText(/旧建议已隐藏/u).waitFor();
  await button(list, "重新核对").click();
  await code.waitFor();
  assert.equal(await code.inputValue(), "zncs");
  if (await button(list, "恢复候选 2").isDisabled())
    await button(list, "重新核对").click();
  await button(list, "恢复候选 2").click();
  await button(list, "加入候选 2 到草稿").waitFor();
  assert.equal(await code.inputValue(), "zncs");
  await list.getByText(/原建议.*znpg/u).waitFor();
}

// 在浏览器接管前挂起一类请求。收到取消信号立即失败，避免和页面同时结束同一条路由。
async function stallLookup(page, path) {
  await page.evaluate((target) => {
    const send = window.fetch;
    const hold = Promise.withResolvers();
    let attempts = 0;
    window.fetch = async (input, init) => {
      if (input !== target) return send(input, init);
      attempts++;
      const signal = init.signal;
      signal.throwIfAborted();
      await Promise.race([
        hold.promise,
        new Promise((resolve) =>
          signal.addEventListener("abort", () => resolve(), { once: true }),
        ),
      ]);
      signal.throwIfAborted();
      throw new TypeError("本机试用暂停查询");
    };
    window.releaseLookup = () => {
      window.fetch = send;
      hold.resolve();
      delete window.releaseLookup;
      return attempts;
    };
  }, path);
  return () => page.evaluate(() => window.releaseLookup());
}

async function modelFlow({ page, pair, step, calls, target, file }) {
  step("模型选项与本机示例");
  await page.setViewportSize({ width: 360, height: 780 });
  await link(page, "设置").click();
  const settings = page.getByRole("region", { name: "模型 API 设置" });
  await button(settings, "编辑模型设置").press("Enter");
  await button(settings, "填入离线示例").click();
  assert.equal(await settings.locator('input[type="password"]').count(), 0);
  const group = settings.getByRole("group", { name: "全局默认" });
  await group.getByLabel("账号标识").fill("demo-account");
  await group.getByLabel("服务商").fill("离线  示例");
  await group.getByLabel("单次输出上限").fill("9000");
  await button(settings, "保存模型设置").click();
  await settings.getByRole("alert").waitFor();
  assert.ok(!calls.includes("/api/ime/model-preview"));
  await group.getByLabel("单次输出上限").fill("512");
  await button(settings, "保存模型设置").press("Enter");
  await settings.getByText(/已保存模型设置/u).waitFor();
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
  step("只按主动点击组合本批和接收方");
  await link(page, "词表").click();
  await begin(page);
  assert.ok(!calls.includes("/api/ime/model-preview"));
  await button(page, "预览模型请求").press("Enter");
  const preview = page.getByRole("region", { name: "模型请求预览" });
  await preview.getByText("demo-account", { exact: true }).waitFor();
  const text = await preview.innerText();
  for (const value of [
    "离线  示例",
    "全局默认",
    "仅本机模拟",
    "chat-completions",
    "重庆银行接口联调",
    "PostgreSQL",
    "8192",
    "512",
    "s1",
    "s2",
    "为选中笔记建议词条",
  ])
    assert.ok(text.includes(value));
  assert.ok(!/内部样本|合成编号|正文标记|ZHINIAN-OFFLINE-/u.test(text));
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
  step("设置轮询期间不抢走预览按钮的键盘焦点");
  const close = button(preview, "关闭预览");
  await close.focus();
  await page.waitForResponse(
    (r) =>
      r.url().endsWith("/api/settings/models") &&
      r.request().method() === "GET",
  );
  await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
  assert.ok(await close.evaluate((node) => node === document.activeElement));
  step("另一页改为词典专用设置，旧页撤下预览");
  const other = await pair(true);
  await link(other, "设置").click();
  await button(other, "编辑模型设置").click();
  await check(other, "词典使用专用设置").press("Space");
  const dictionary = other.getByRole("group", { name: "词典专用" });
  await dictionary.getByLabel("模型标识").fill("demo-words");
  await dictionary.getByLabel("单次输出上限").fill("256");
  await button(other, "保存模型设置").click();
  await other.getByText(/已保存模型设置/u).waitFor();
  await preview.waitFor({ state: "detached" });
  await button(page, "预览模型请求").click();
  await preview.getByText("demo-words", { exact: true }).waitFor();
  const changed = await preview.innerText();
  assert.ok(changed.includes("词典专用") && changed.includes("256"));
  await button(preview, "关闭预览").click();
  await preview.waitFor({ state: "detached" });
  assert.equal(calls.filter((p) => p === "/api/ime/model-preview").length, 2);
  assert.ok(
    !calls.some((p) =>
      /ime\/(?:prepare|exports|save|candidates)|attempts|usage/u.test(p),
    ),
  );
  assert.equal(await readFile(file, "utf8"), noteText);
  assert.deepEqual(await readdir(target), []);
  step("短暂占用后重新核实选材，重试成功撤下错误");
  await page.route(
    "**/api/ime/model-preview",
    (route) => route.fulfill({ status: 409, json: { error: "scanning" } }),
    { times: 1 },
  );
  await button(page, "预览模型请求").click();
  const noteError = page
    .getByRole("alert")
    .filter({ hasText: "检查目录或备份" });
  await noteError.waitFor();
  await button(page, "预览模型请求").click();
  await preview.waitFor();
  assert.equal(await noteError.count(), 0);
  await button(preview, "关闭预览").click();
  step("明确拒绝后立即撤下整批，不等待下次原件轮询");
  const release = await stallLookup(page, "/api/ime/fields");
  try {
    await writeFile(file, noteText + "外改");
    await button(page, "预览模型请求").click();
    await page.getByRole("alert").filter({ hasText: "重新预览" }).waitFor();
    assert.equal(
      await page.getByRole("region", { name: "本次选材" }).count(),
      0,
    );
    assert.equal(
      await page.getByText("重庆银行接口联调", { exact: true }).count(),
      0,
    );
  } finally {
    await release();
  }
}

async function modelSettingsConflict({ page, pair, step, calls }) {
  step("旧设置页退出前禁止覆盖，保留待核对输入");
  const other = await pair(true);
  for (const p of [page, other]) {
    await link(p, "设置").click();
    await button(p, "编辑模型设置").click();
    await button(p, "填入离线示例").click();
  }
  await other.getByLabel("账号标识").fill("older-user");
  const updated = other.waitForResponse((r) =>
    r.url().endsWith("/api/permissions"),
  );
  await other.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await updated;
  await other.getByLabel("账号标识").waitFor();
  assert.equal(await other.getByLabel("账号标识").inputValue(), "older-user");
  await button(page, "保存模型设置").click();
  await page.getByText(/已保存模型设置/u).waitFor();
  await other.getByText(/模型设置已变化/u).waitFor();
  assert.ok(await button(other, "保存模型设置").isDisabled());
  assert.equal(await other.getByLabel("账号标识").inputValue(), "older-user");
  await button(other, "退出编辑").click();
  await button(other, "编辑模型设置").click();
  assert.equal(await other.getByLabel("账号标识").inputValue(), "demo-account");
  step("保存已落盘后关闭响应，重查不重发");
  let writes = 0;
  await other.route("**/api/settings/models", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    writes++;
    const result = await route.fetch();
    assert.equal(result.status(), 200);
    await route.abort();
  });
  await other.getByLabel("模型标识").fill("demo-updated");
  await button(other, "保存模型设置").click();
  await other.getByText(/未收到有效回执/u).waitFor();
  await other.getByText(/demo-updated.*修订 2/u).waitFor();
  await page.getByText(/demo-updated.*修订 2/u).waitFor();
  assert.equal(writes, 1);
  assert.ok(!calls.includes("/api/ime/model-preview"));
}

async function modelInFlight({ page, pair, step }) {
  step("两个编辑器同时提交，晚到的保存收到拒绝后保留原草稿");
  const other = await pair(true);
  for (const p of [page, other]) {
    await link(p, "设置").click();
    await button(p, "编辑模型设置").click();
    await button(p, "填入离线示例").click();
  }
  const entered = Promise.withResolvers(),
    resume = Promise.withResolvers();
  await other.route("**/api/settings/models", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    entered.resolve();
    await resume.promise;
    await route.continue();
  });
  await other.getByLabel("账号标识").fill("older-user");
  const rejected = other.waitForResponse(
    (r) => r.url().endsWith("/api/settings/models") && r.status() === 409,
  );
  await button(other, "保存模型设置").click();
  try {
    await entered.promise;
    await button(page, "保存模型设置").click();
    await page.getByText(/已保存模型设置/u).waitFor();
  } finally {
    resume.resolve();
  }
  await rejected;
  await other
    .getByText(/模型设置已变化/u)
    .first()
    .waitFor();
  await button(other, "退出编辑").waitFor({ timeout: 2000 });
  assert.equal(await other.getByLabel("账号标识").inputValue(), "older-user");
}

const consent = "我已核对本批文字、用途、接收方、模型和输出上限";
const approvePath = "/api/ime/model-approve";

async function setupModel(page) {
  await link(page, "设置").click();
  await button(page, "编辑模型设置").click();
  await button(page, "填入离线示例").click();
  await button(page, "保存模型设置").click();
  await page.getByText(/已保存模型设置/u).waitFor();
  await link(page, "词表").click();
  await firstVersion(page);
  await begin(page);
}

async function openModel(page) {
  await button(page, "预览模型请求").press("Enter");
  const region = page.getByRole("region", { name: "模型请求预览" });
  await region.waitFor();
  return region;
}

async function modelApprovalFlow({ page, pair, step, calls, file, target }) {
  step("固定第一版，核对后关闭，不批准");
  await setupModel(page);
  await page.setViewportSize({ width: 360, height: 780 });
  const region = await openModel(page);
  const approve = button(region, "模拟批准本批"),
    agree = check(region, consent);
  await agree.waitFor();
  assert.ok((await approve.isDisabled()) && !(await agree.isChecked()));
  assert.match(await region.innerText(), /15 分钟/u);
  await agree.press("Space");
  await button(region, "关闭预览").press("Enter");
  await region.waitFor({ state: "detached" });
  assert.ok(!calls.includes(approvePath));
  step("双页核对，同步重复操作只提交一次");
  const other = await pair(true);
  await selectAgain(other);
  const second = await openModel(other);
  await check(second, consent).check();
  const material = page.waitForResponse((r) =>
    r.url().endsWith("/api/ime/model-preview"),
  );
  await openModel(page);
  const response = await material;
  const original = await response.json();
  assert.ok(!(await agree.isChecked()) && (await approve.isDisabled()));
  await agree.press("Space");
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
  const saved = page.waitForResponse((r) => r.url().endsWith(approvePath));
  await approve.evaluate((b) => {
    b.click();
    b.click();
  });
  const returned = await saved;
  assert.equal(returned.status(), 200);
  const command = returned.request().postDataJSON();
  assert.deepEqual(command, {
    requestKey: command.requestKey,
    expectedIdentity: original.head.identity,
    expectedRevision: original.head.revision,
    selection: response.request().postDataJSON(),
    scope: original.scope,
    ticket: original.ticket,
    simulation: true,
  });
  const id = (await returned.json()).id.slice(-8);
  await page.getByText(/已记录本次模拟批准/u).waitFor();
  await second.waitFor({ state: "detached" });
  assert.equal(calls.filter((p) => p === approvePath).length, 1);
  step("重新预览同一批时显示原决定，另一页按编号撤销");
  await openModel(page);
  await region.getByText(/本批已有模拟批准/u).waitFor();
  assert.ok((await region.innerText()).includes(id));
  assert.equal(await approve.count(), 0);
  await link(other, "设置").click();
  const record = other.getByRole("listitem").filter({ hasText: "模拟批准" });
  const revoke = button(record, "撤销模拟批准 #" + id);
  await revoke.waitFor();
  const label = await record.innerText();
  assert.ok(
    label.includes("2 项") &&
      label.includes("不能派发") &&
      !/重庆|PostgreSQL|demo-account/u.test(label),
  );
  await revoke.click();
  await button(record, "保留许可").click();
  await other.waitForFunction(() =>
    document.activeElement
      ?.getAttribute("aria-label")
      ?.startsWith("撤销模拟批准 #"),
  );
  assert.ok(!calls.includes("/api/permissions/revoke"));
  await revoke.press("Enter");
  step("确认撤销并核对回执");
  const revoked = other.waitForResponse((r) =>
    r.url().endsWith("/api/permissions/revoke"),
  );
  await other.waitForFunction(() =>
    document.activeElement?.textContent?.startsWith("将撤销本次模拟批准。"),
  );
  await button(record, "确认撤销").press("Enter");
  const rev = await revoked;
  assert.equal(rev.status(), 200);
  assert.equal(rev.request().postDataJSON().grant.slice(-8), id);
  step("撤销后重新查询本机清单");
  await revoke.waitFor({ state: "detached" });
  await other.getByText("已撤销模拟批准。", { exact: true }).waitFor();
  assert.equal(await record.count(), 0);
  await region.waitFor({ state: "detached" });
  await openModel(page);
  await agree.waitFor();
  assert.ok((await approve.isDisabled()) && !(await agree.isChecked()));
  assert.ok(!(await region.innerText()).includes(id));
  assert.equal(calls.filter((p) => p === approvePath).length, 1);
  assert.equal(calls.filter((p) => p === "/api/permissions/revoke").length, 1);
  assert.equal(calls.filter((p) => p === "/api/ime/save").length, 1);
  assert.ok(
    !calls.some((p) => /ime\/(?:exports|candidates)|attempts|usage/u.test(p)),
  );
  assert.equal(await readFile(file, "utf8"), noteText);
  assert.deepEqual(await readdir(target), []);
}

// 许可轮询可先于命令回执读到新修订。重建清单不能丢失本页等待中的决定。
async function aheadOfReceipt(page) {
  const refreshed = page.waitForResponse((r) =>
    r.url().endsWith("/api/permissions"),
  );
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  assert.equal((await refreshed).status(), 200);
  await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
}

async function modelLostReceipt({ page, pair, step, calls }) {
  step("批准已落盘但回执中断，人工查回不重发");
  await setupModel(page);
  let writes = 0,
    saved = "";
  await page.route("**" + approvePath, async (route) => {
    writes++;
    const res = await route.fetch();
    if (res.ok()) saved = (await res.json()).id.slice(-8);
    await aheadOfReceipt(page);
    await route.abort();
  });
  const region = await openModel(page);
  await check(region, consent).check();
  await button(region, "模拟批准本批").press("Enter");
  await page.getByText(/未收到有效批准回执/u).waitFor();
  await openModel(page);
  await region.getByText(/本批已有模拟批准/u).waitFor();
  assert.ok(saved && (await region.innerText()).includes(saved));
  step("关闭原页后由新配对页读回同一批记录");
  await page.close();
  const next = await pair(true);
  await selectAgain(next);
  const reviewed = await openModel(next);
  await reviewed.getByText(/本批已有模拟批准/u).waitFor();
  assert.ok((await reviewed.innerText()).includes(saved));
  assert.equal(writes, 1);
  assert.ok(!calls.includes(approvePath));
  await link(next, "设置").click();
  const revoke = button(next, "撤销模拟批准 #" + saved);
  step("撤销挂起超时只重查清单，允许用户再次明确确认");
  const release = await stallLookup(next, "/api/permissions/revoke");
  try {
    await revoke.click();
    await button(next, "确认撤销").click();
    await next.getByText(/请核对最新许可清单/u).waitFor({ timeout: 11000 });
    await revoke.waitFor();
    assert.ok(await revoke.isEnabled());
  } finally {
    assert.equal(await release(), 1);
  }
  step("权限先刷新时保留迟到的撤销结果");
  await next.route(
    "**/api/permissions/revoke",
    async (route) => {
      const response = await route.fetch();
      await aheadOfReceipt(next);
      await route.fulfill({ response });
    },
    { times: 1 },
  );
  await revoke.click();
  await button(next, "确认撤销").click();
  await next.getByText("已撤销模拟批准。", { exact: true }).waitFor();
  await next.getByRole("region", { name: "本机权限" }).waitFor();
  assert.equal(await revoke.count(), 0);
}

// 只缩短显示期限，不提交更改过的凭据。真实签发和跨期限重交由策略测试核对。
async function modelExpired({ page, step, calls, file, target }) {
  step("历史编号只能提示，预览到期后必须重新核对");
  await setupModel(page);
  await page.route(
    "**/api/ime/model-preview",
    async (route) => {
      const response = await route.fetch();
      const value = await response.json();
      value.ticket.expires = Math.floor(Date.now() / 1000) + 2;
      value.recorded = "G" + "c".repeat(64);
      await route.fulfill({ response, json: value });
    },
    { times: 1 },
  );
  const preview = await openModel(page);
  await preview.getByText(/历史回执 #cccccccc/u).waitFor();
  await check(preview, consent).check();
  await page.getByText(/本次核对已结束/u).waitFor();
  assert.equal(await preview.count(), 0);
  await openModel(page);
  assert.ok(!(await check(preview, consent).isChecked()));
  assert.ok(!calls.includes(approvePath));
  step("批准前外改主库，拒绝后同一页立即撤下原件");
  const release = await stallLookup(page, "/api/ime/fields");
  try {
    await check(preview, consent).check();
    await writeFile(file, noteText + "测试外改");
    const rejected = page.waitForResponse((r) => r.url().endsWith(approvePath));
    await button(preview, "模拟批准本批").click();
    assert.equal((await rejected).status(), 409);
    await page.getByRole("alert").filter({ hasText: "重新预览" }).waitFor();
    assert.equal(await preview.count(), 0);
    assert.equal(
      await page.getByText("重庆银行接口联调", { exact: true }).count(),
      0,
    );
    assert.equal(calls.filter((p) => p === approvePath).length, 1);
  } finally {
    await release();
  }
  await link(page, "设置").click();
  const grants = page.getByRole("region", { name: "本机权限" });
  await grants.waitFor();
  assert.ok(!(await grants.innerText()).includes("模拟批准"));
  assert.deepEqual(await readdir(target), []);
  assert.equal(await readFile(file, "utf8"), noteText + "测试外改");
}

// 原件保持不变，只改变接收方。旧批准须失败，但不能永久丢失独立的本地手改。
async function modelDraftConflict({ page, step, pair }) {
  step("本地挑词编辑途中另页改变模型设置");
  await setupModel(page);
  const list = await localPick(page);
  const code = labeled(list, "候选 1 拼音");
  await code.fill(phonetics);
  const other = await pair(true);
  await link(other, "设置").click();
  await button(other, "编辑模型设置").click();
  await other.getByLabel("单次输出上限").fill("256");
  const preview = await openModel(page);
  await check(preview, consent).check();
  const hold = Promise.withResolvers();
  await page.route(
    "**" + approvePath,
    async (route) => {
      await hold.promise;
      await route.continue();
    },
    { times: 1 },
  );
  const started = page.waitForRequest((r) => r.url().endsWith(approvePath));
  const refused = page.waitForResponse((r) => r.url().endsWith(approvePath));
  try {
    await button(preview, "模拟批准本批").click();
    await started;
    await button(other, "保存模型设置").click();
    await other.getByText(/已保存模型设置/u).waitFor();
  } finally {
    hold.resolve();
  }
  assert.equal((await refused).status(), 409);
  step("重核原件和许可后恢复本地手改，按新设置重新核对");
  await page.getByRole("alert").filter({ hasText: "重新预览" }).waitFor();
  await code.waitFor();
  assert.equal(await code.inputValue(), phonetics);
  await openModel(page);
  await preview.getByText("256 Token", { exact: true }).waitFor();
  assert.ok(!(await check(preview, consent).isChecked()));
  assert.match(await preview.innerText(), /尚未发布的词表导出/u);
  assert.match(await preview.innerText(), /备份.*结束后重新预览/u);
  assert.doesNotMatch(await preview.innerText(), /中止.*备份/u);
}

async function lostApprovalDuringRevocation({ page, pair, step }) {
  step("批准已落盘，回执到达前另一页撤销标题用途");
  await setupModel(page);
  const other = await pair(true);
  await link(other, "设置").click();
  const hold = Promise.withResolvers(),
    committed = Promise.withResolvers();
  await page.route(
    "**" + approvePath,
    async (route) => {
      const reply = await route.fetch();
      committed.resolve(reply.status());
      await hold.promise;
      await route.abort();
    },
    { times: 1 },
  );
  const view = await openModel(page);
  await check(view, consent).check();
  try {
    await button(view, "模拟批准本批").click();
    assert.equal(await committed.promise, 200);
    await aheadOfReceipt(other);
    const grants = other.getByRole("region", { name: "本机权限" });
    await grants.getByText(/模拟批准 · 词典建议/u).waitFor();
    const title = grants
      .getByRole("listitem")
      .filter({ hasText: "词条用途 · 标题" });
    await title.getByRole("button", { name: /撤销/u }).click();
    await button(title, "确认撤销").click();
    await page.getByText(/请点「重新列出笔记」/u).waitFor();
  } finally {
    hold.resolve();
  }
  step("失权后保留独立的回执提示，设置仍可撤销模拟批准");
  await page.getByText(/未收到有效批准回执.*设置/u).waitFor();
  await page.getByText(/请点「重新列出笔记」/u).waitFor();
  assert.equal(await view.count(), 0);
  assert.equal(
    await page.getByText("重庆银行接口联调", { exact: true }).count(),
    0,
  );
  await other.getByRole("button", { name: /撤销模拟批准/u }).waitFor();
}

/** 只在新建的临时数据根运行模型设置与本机请求试用。 */
export async function checkModelFlow(browser, executable) {
  await instance(browser, executable, lostApprovalDuringRevocation);
  await instance(browser, executable, modelDraftConflict);
  await instance(browser, executable, modelApprovalFlow);
  await instance(browser, executable, modelLostReceipt);
  await instance(browser, executable, modelExpired);
  await instance(browser, executable, modelInFlight);
  await instance(browser, executable, modelFlow);
  await instance(browser, executable, modelSettingsConflict);
  console.log("模型设置、词典覆盖、请求预览、模拟批准、撤销和回执恢复通过");
}

/** 普通实例只提供本地挑词，模拟回答限独立启动的试用副本。 */
export async function checkNotes(browser, executable) {
  await checkModelFlow(browser, executable);
  for (const test of [
    heldEdit,
    (s) => heldEdit(s, true),
    keyboardDraft,
    lostDecision,
    conflictInEditor,
    closeAfterReceipt,
    pendingDraft,
    stalePreview,
    (s) => stalePreview(s, true),
    missedBroadcast,
    lostSave,
    (s) => lostSave(s, true),
  ])
    await instance(browser, executable, test, true);
  await instance(browser, executable, twoReviews, true);
  await instance(browser, executable, invalidEdit, true);
  await instance(browser, executable, closedDraft, true);
  for (const revoke of [false, true])
    await instance(browser, executable, (s) => sourceLoss(s, revoke), true);
  await trial(browser, executable);
  await instance(browser, executable, slowGrant);
  await instance(browser, executable, localCandidates);
  await instance(browser, executable, simulatedCandidates, true);
  await instance(browser, executable, lostDirectory);
  await instance(browser, executable, selection);
  console.log("笔记选材、本地补码、模拟建议、键盘窄窗、原件外改与双页撤权通过");
}

if (import.meta.main) {
  const browser = await chromium.launch();
  try {
    await checkNotes(browser, resolve(process.argv[2]));
  } finally {
    await browser.close();
  }
}
