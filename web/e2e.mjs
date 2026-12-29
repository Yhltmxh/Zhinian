/** 从独立可执行文件验证浏览器交互。只输出失败环节，不保存票据和正文。 */
import { chromium } from "playwright";
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
import { createInterface } from "node:readline";
import { once } from "node:events";
import { mkdtemp, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join } from "node:path";
import assert from "node:assert/strict";
import example from "../internal/app/testdata/example.json" with { type: "json" };

const root = await mkdtemp(join(tmpdir(), "知年 e2e-"));
const executable = resolve(process.argv[2]);
const args = ["-data", root, "-no-browser"];
const env = {
  HOME: root,
  USERPROFILE: root,
  LOCALAPPDATA: root,
  TEMP: root,
  TMP: root,
  SystemRoot: process.env.SystemRoot,
};
let stage = "读取启动窗口";
let browser;
let diagnostic = false;

// 强停后重开相同数据根，保留独立进程的退出状态和输出迭代器。
function launch() {
  const server = spawn(executable, args, {
    cwd: root,
    stdio: ["ignore", "pipe", "pipe"],
    env,
  });
  const exited = once(server, "exit");
  const output = createInterface({ input: server.stdout })[
    Symbol.asyncIterator
  ]();
  server.stderr.on("data", () => {
    diagnostic = true;
  });
  return { server, exited, output };
}
let { server, exited, output } = launch();

async function next(pattern) {
  const timeout = setTimeout(() => server.kill(), 8000);
  try {
    const line = await output.next();
    const match = pattern.exec(line.value ?? "");
    assert.ok(match);
    return match[1];
  } finally {
    clearTimeout(timeout);
  }
}

try {
  let base = await next(/^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/);
  const pin = /^配对码 ([A-Z2-7]{8})$/;
  const previous = await next(pin);
  stage = "重复启动只唤醒原窗口";
  const second = await promisify(execFile)(executable, args, {
    cwd: root,
    env,
    timeout: 8000,
  });
  const code = await next(pin);
  assert.notEqual(code, previous);
  assert.ok(
    second.stdout.includes("原窗口") &&
      !second.stdout.includes(code) &&
      !second.stdout.includes(previous),
  );
  assert.equal(second.stderr, "");
  stage = "启动隔离浏览器";
  browser = await chromium.launch();
  const context = await browser.newContext({
    serviceWorkers: "block",
    locale: "zh-CN",
  });
  let external = 0;
  let failures = 0;
  let samples = 0;
  let submitted = 0;
  await context.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== base) {
      external++;
      return route.abort();
    }
    if (url.pathname === "/api/demo") samples++;
    if (url.pathname === "/api/jobs/demo") submitted++;
    await route.continue();
  });
  context.on("page", (p) =>
    p.on("pageerror", () => {
      failures++;
    }),
  );
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  await page.goto(base);
  stage = "输入一次性配对码";
  const field = page.getByLabel("配对码", { exact: true });
  await field.fill(code.toLowerCase());
  await field.press("Enter");
  await page.getByRole("heading", { name: "数据源" }).waitFor();
  stage = "预检入口";
  const preview = page.getByRole("button", { name: "预检演示样本" });
  await preview.waitFor();
  stage = "需求 8.1 合成会话与预检统计";
  await preview.focus();
  await page.keyboard.press("Enter");
  await page.getByText("1 条可归档", { exact: true }).waitFor();
  await page.getByText("1 条重复", { exact: true }).waitFor();
  await page.getByText("1 条异常", { exact: true }).waitFor();
  assert.deepEqual(await page.locator("article h2").allTextContents(), [
    example.title,
  ]);
  assert.deepEqual(
    await page
      .locator("article .message")
      .evaluateAll((items) =>
        items.map((item) => [
          item.querySelector("h3")?.textContent,
          item.querySelector("p")?.textContent,
        ]),
      ),
    example.messages.map((m) => [m.role === "user" ? "用户" : "助手", m.text]),
  );
  assert.equal(samples, 1);
  stage = "不能持久化会话，刷新后原码不能重用";
  assert.deepEqual(
    await page.evaluate(() => [
      localStorage.length,
      sessionStorage.length,
      document.cookie,
    ]),
    [0, 0, ""],
  );
  await page.reload();
  await field.fill(code);
  await field.press("Enter");
  await page.getByRole("alert").waitFor();
  assert.equal(await preview.count(), 0);
  await page.getByRole("button", { name: "获取新配对码" }).click();
  await page.getByText(/新配对码已显示/).waitFor();
  await field.fill(await next(pin));
  await field.press("Enter");
  await preview.waitFor();
  assert.equal(samples, 1);
  stage = "窄窗、长原文和活动内容隔离";
  await page.setViewportSize({ width: 350, height: 720 });
  // 改写浏览器发出的合成输入，经真实后端解析，再让页面按文本展示。
  const marker =
    "<img src='https://invalid.example/x' onerror='window.unsafe=true'>";
  await page.route("**/api/demo", (route) =>
    route.continue({
      postData: JSON.stringify([
        {
          title: "T".repeat(200),
          messages: [
            { role: "user", text: marker + " ![](https://invalid.example/p)" },
          ],
        },
      ]),
    }),
  );
  await preview.click();
  await page.getByText(marker, { exact: false }).waitFor();
  assert.equal(await page.locator("article img").count(), 0);
  assert.equal(await page.evaluate(() => window.unsafe), undefined);
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  assert.equal(external, 0);
  assert.equal(failures, 0);
  assert.equal(diagnostic, false);
  // 预检只读，重复启动只允许有单实例运行信息，不能写任务或原文。
  assert.deepEqual(
    (await readdir(root, { recursive: true })).sort(),
    [
      ".zhinian.lock",
      "private",
      join("private", "run"),
      join("private", "run", "contact.json"),
    ].sort(),
  );
  console.log("双进程唤醒、Chromium 配对、预检、刷新、窄窗与纯文本隔离通过");

  stage = "后台试跑和单项取消";
  await page.getByRole("link", { name: "任务", exact: true }).click();
  await page.getByText("还没有任务", { exact: true }).waitFor();
  const start = (p) => p.getByRole("button", { name: "开始试跑", exact: true });
  const details = (p) => p.getByRole("region", { name: "任务详情" });
  const idOf = async (p) => {
    const id = await details(p).locator("code").textContent();
    assert.match(id, /^J[0-9a-f]{64}$/);
    return id;
  };
  const stateOf = (p, state) => details(p).getByText(state, { exact: true });
  // 故意给第一张回执留出返回时间。两次原生点击仍只表达一次试跑决定。
  // 桌面布局下选择详情不会滚走提交按钮，能覆盖首个请求完成后再次点击。
  await page.setViewportSize({ width: 1280, height: 900 });
  await start(page).dblclick({ delay: 80 });
  await page.setViewportSize({ width: 350, height: 720 });
  await stateOf(page, "进行中").waitFor();
  const first = await idOf(page);
  assert.equal(submitted, 1);
  await page.getByRole("button", { name: "取消第 2 项" }).click();
  await stateOf(page, "已取消").waitFor();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await page.close();
  stage = "关闭页面后新配对只查询原任务";
  const login = async () => {
    const tab = await context.newPage();
    tab.setDefaultTimeout(6000);
    await tab.goto(base);
    const codeField = tab.getByLabel("配对码", { exact: true });
    await codeField.fill(await next(pin));
    await codeField.press("Enter");
    await tab.getByRole("link", { name: "任务", exact: true }).click();
    return tab;
  };
  await promisify(execFile)(executable, args, {
    cwd: root,
    env,
    timeout: 8000,
  });
  const reopened = await login();
  assert.equal(await idOf(reopened), first);
  await stateOf(reopened, "已结束").waitFor({ timeout: 15000 });
  await stateOf(reopened, "可归档").waitFor();
  await stateOf(reopened, "已取消").waitFor();
  await stateOf(reopened, "格式异常").waitFor();
  assert.equal(submitted, 1);
  stage = "整批停止和刷新定位";
  await start(reopened).evaluate((button) => {
    button.click();
    button.click();
  });
  await stateOf(reopened, "进行中").waitFor();
  const stopped = await idOf(reopened);
  assert.notEqual(first, stopped);
  stage = "取消失败只提示原任务";
  const pick = (p, id) =>
    p.getByRole("button", { name: new RegExp(id.slice(-8)) });
  await reopened.route(
    "**/api/jobs/*/cancel",
    (route) => route.fulfill({ status: 409, json: { error: "isolated" } }),
    { times: 1 },
  );
  await reopened.getByRole("button", { name: "停止整批", exact: true }).click();
  await reopened.getByRole("alert").filter({ hasText: /隔离/ }).waitFor();
  await pick(reopened, first).click();
  assert.equal(await reopened.getByRole("alert").count(), 0);
  await pick(reopened, stopped).click();
  stage = "整批停止和刷新定位";
  await reopened.getByRole("button", { name: "停止整批", exact: true }).click();
  await stateOf(reopened, "已停止").waitFor();
  await reopened
    .getByRole("button", { name: new RegExp(first.slice(-8)) })
    .click();
  assert.equal(await idOf(reopened), first);
  await reopened.reload();
  await promisify(execFile)(executable, args, {
    cwd: root,
    env,
    timeout: 8000,
  });
  const loginField = reopened.getByLabel("配对码", { exact: true });
  await loginField.fill(await next(pin));
  await loginField.press("Enter");
  assert.equal(await idOf(reopened), first);
  assert.equal(submitted, 2);
  stage = "强停后只续办剩余项";
  await start(reopened).click();
  await stateOf(reopened, "进行中").waitFor();
  const interrupted = await idOf(reopened);
  await stateOf(reopened, "可归档").waitFor({ timeout: 9000 });
  assert.equal(await stateOf(reopened, "已结束").count(), 0);
  server.kill("SIGKILL");
  const [exitStatus] = await exited;
  assert.notEqual(exitStatus, 0);
  await reopened.close();
  ({ server, exited, output } = launch());
  base = await next(/^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/);
  const restart = await login();
  assert.equal(await idOf(restart), interrupted);
  await stateOf(restart, "已结束").waitFor({ timeout: 16000 });
  await stateOf(restart, "精确重复").waitFor();
  await stateOf(restart, "格式异常").waitFor();
  await restart
    .getByRole("button", { name: new RegExp(stopped.slice(-8)) })
    .click();
  await stateOf(restart, "已停止").waitFor();
  assert.equal(submitted, 3);
  stage = "另一个页面查看默认任务";
  await promisify(execFile)(executable, args, {
    cwd: root,
    env,
    timeout: 8000,
  });
  const observer = await login();
  assert.equal(await idOf(observer), interrupted);
  await restart.bringToFront();
  stage = "丢失签收响应，原键核对";
  await restart.getByRole("checkbox", { name: /慢速演示/ }).uncheck();
  let lostID = "";
  await restart.route(
    "**/api/jobs/demo",
    async (route) => {
      const received = await route.fetch();
      assert.equal(received.status(), 202);
      lostID = (await received.json()).id;
      await route.abort();
    },
    { times: 1 },
  );
  await start(restart).click();
  await restart.getByRole("alert").waitFor();
  await restart.getByRole("button", { name: "按原请求核对" }).click();
  await stateOf(restart, "已结束").waitFor();
  assert.equal(await idOf(restart), lostID);
  assert.equal(
    await restart
      .getByRole("region", { name: "任务列表" })
      .getByRole("listitem")
      .count(),
    4,
  );
  assert.equal(await restart.getByRole("alert").count(), 0);
  stage = "拒绝后允许新决定，不重交必冲突的旧键";
  await restart.route(
    "**/api/jobs/demo",
    (route) => route.fulfill({ status: 409, json: { error: "conflict" } }),
    { times: 1 },
  );
  await start(restart).click();
  await restart.getByRole("alert").waitFor();
  assert.ok(
    await restart.getByRole("checkbox", { name: /慢速演示/ }).isEnabled(),
  );
  assert.equal(await start(restart).count(), 1);
  stage = "新签收不改变另一页面当前操作的对象";
  await observer.bringToFront();
  await observer.getByRole("button", { name: "刷新列表" }).click();
  await observer
    .getByRole("button", { name: new RegExp(lostID.slice(-8)) })
    .waitFor();
  assert.equal(await idOf(observer), interrupted);
  stage = "本地授权与临时接收";
  const goTo = async (p, name) =>
    p.getByRole("link", { name, exact: true }).click();
  const button = (p, name) => p.getByRole("button", { name, exact: true });
  await goTo(observer, "数据源");
  const inspect = button(observer, "允许临时接收并预检");
  await inspect.focus();
  await observer.keyboard.press("Enter");
  await observer.getByText("3 条可选", { exact: true }).waitFor();
  const save = button(observer, "确认保存所选");
  assert.ok(await save.isDisabled());
  await observer
    .getByRole("checkbox", { name: new RegExp(example.title) })
    .check();
  await observer
    .getByRole("checkbox", { name: /排错 · 本地预览端口被占用/ })
    .check();
  await observer.getByText("已选 2 条", { exact: true }).waitFor();
  assert.equal((await readdir(root)).includes("sources"), false);
  stage = "归档签收丢响应后按原选择核对";
  let acceptedId;
  await observer.route(
    "**/api/imports",
    async (route) => {
      const response = await route.fetch();
      assert.equal(response.status(), 202);
      acceptedId = (await response.json()).id;
      await route.abort();
    },
    { times: 1 },
  );
  await save.click();
  await button(observer, "核对本次签收").click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已结束").waitFor();
  assert.equal(await idOf(observer), acceptedId);
  assert.equal(await stateOf(observer, "已归档").count(), 2);
  console.log("临时接收、逐项归档和丢响应后核对原签收通过");
  await observer.close();
  stage = "会话过期移除任务与凭据";
  await restart.route("**/api/jobs", (route) =>
    route.fulfill({ status: 401, json: { error: "session_expired" } }),
  );
  await restart.getByRole("button", { name: "刷新列表" }).click();
  await restart.getByLabel("配对码", { exact: true }).waitFor();
  assert.equal(await restart.locator("code").count(), 0);
  assert.deepEqual(
    await restart.evaluate(() => [
      localStorage.length,
      sessionStorage.length,
      document.cookie,
    ]),
    [0, 0, ""],
  );

  assert.equal(external, 0);
  assert.equal(diagnostic, false);
  assert.equal(failures, 0);
  console.log(
    "合成任务签收、逐项取消、关页重连、整批停止、刷新定位与强停恢复通过",
  );
} catch (error) {
  console.error("浏览器验证失败", stage, error.name);
  process.exitCode = 1;
} finally {
  await browser?.close();
  if (server.exitCode === null && server.signalCode === null)
    server.kill("SIGINT");
  const timeout = setTimeout(() => server.kill("SIGKILL"), 8000);
  try {
    const [status] = await exited;
    if (status !== 0 && process.platform !== "win32")
      throw new Error("正常停服失败");
  } finally {
    clearTimeout(timeout);
    await rm(root, { recursive: true, force: true });
  }
}
