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
  SystemRoot: process.env.SystemRoot,
};
const server = spawn(executable, args, {
  cwd: root,
  stdio: ["ignore", "pipe", "pipe"],
  env,
});
const exited = once(server, "exit");
const output = createInterface({ input: server.stdout })[
  Symbol.asyncIterator
]();
let stage = "读取启动窗口";
let browser;
let diagnostic = false;
server.stderr.on("data", () => {
  diagnostic = true;
});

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
  const base = await next(/^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/);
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
  await context.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== base) {
      external++;
      return route.abort();
    }
    if (url.pathname === "/api/demo") samples++;
    await route.continue();
  });
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  page.on("pageerror", () => {
    failures++;
  });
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
