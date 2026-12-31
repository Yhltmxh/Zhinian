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
  const lines = createInterface({ input: child.stdout })[
    Symbol.asyncIterator
  ]();
  let stage = "启动",
    bad = false;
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
        /^\/api\/ime\/(notes|fields|allow-field|materials|candidates)$/u.test(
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
    async function pair(second = false) {
      const page = await context.newPage();
      page.setDefaultTimeout(7000);
      page.on("pageerror", () => {
        bad = true;
      });
      await page.goto(base);
      if (second) {
        await button(page, "获取新配对码").click();
        await page.getByText(/新配对码已显示/u).waitFor();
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
    await run({ page: await pair(), pair, step, file, target, calls });
    stage = "隐私与隔离";
    for (const page of context.pages()) {
      assert.ok(
        await page.evaluate(
          () =>
            !window.badBroadcast &&
            !localStorage.length &&
            !sessionStorage.length,
        ),
      );
    }
    assert.ok(!bad);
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

/** 普通实例只提供本地挑词，模拟回答限独立启动的试用副本。 */
export async function checkNotes(browser, executable) {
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
