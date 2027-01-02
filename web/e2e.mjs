/** 从独立可执行文件验证浏览器交互。只输出失败环节，不保存票据和正文。 */
import {
  syntheticZip,
  singleExport,
  extendedExport,
} from "./export-fixture.mjs";
import { checkIME } from "./ime-e2e.mjs";
import { checkDeepSeek } from "./deepseek-e2e.mjs";
import { chromium } from "playwright";
import { checkMessageFocus } from "./message-focus-e2e.mjs";
import { checkBackupReview } from "./backup-review-e2e.mjs";
import { checkTodoChanges } from "./todo-e2e.mjs";
import {
  checkReminderSettings,
  checkReminderRestart,
} from "./reminders-e2e.mjs";
import {
  checkEmptyMessages,
  checkMessageTargets,
  checkBackupMessage,
  expireMessages,
} from "./messages-e2e.mjs";
import {
  checkTaskDisconnect,
  checkTaskRecheck,
  checkTaskGroups,
} from "./task-e2e.mjs";
import {
  checkSettings,
  checkSettingsRevoke,
  checkStop,
  expireSettings,
} from "./foundation-e2e.mjs";
import { createHash } from "node:crypto";
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
import { createInterface } from "node:readline";
import { once } from "node:events";
import {
  mkdtemp,
  readdir,
  rm,
  readFile,
  appendFile,
  mkdir,
  writeFile,
  rename,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join } from "node:path";
import assert from "node:assert/strict";
import fork from "../internal/chatgpt/testdata/branches.json" with { type: "json" };
import example from "../internal/app/testdata/example.json" with { type: "json" };

const root = await mkdtemp(join(tmpdir(), "知年 e2e-"));
const executable = resolve(process.argv[2]);
// Windows 挂载时立即在本机用户区创建目录锁。单独隔离它，仍逐个核对数据根内容。
const profile = await mkdtemp(join(tmpdir(), "知年 用户区-"));
const backupRoot = await mkdtemp(join(tmpdir(), "知年 备份-"));
const args = ["-data", root, "-backup", backupRoot, "-no-browser"];
const env = {
  HOME: root,
  USERPROFILE: root,
  LOCALAPPDATA: profile,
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
  const pairing = page.waitForResponse((r) => r.url() === base + "/api/pair");
  await field.press("Enter");
  const status = (await pairing).status();
  stage = "首次配对返回 " + status;
  assert.equal(status, 200);
  stage = "配对后进入数据源";
  await page.getByRole("heading", { name: "数据源" }).waitFor();
  stage = "ChatGPT 导出入口";
  assert.equal(await page.getByLabel("ChatGPT 导出文件").count(), 1);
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
  assert.deepEqual(
    await readdir(profile),
    process.platform === "win32" ? ["ZhinianLibraryLocks"] : [],
  );
  console.log("双进程唤醒、Chromium 配对、预检、刷新、窄窗与纯文本隔离通过");

  stage = "空实例从设置核对本机状态、失联与重连";
  await checkSettings(page);
  stage = "消息中心空记录、部分来源不可用与断线重查";
  await checkEmptyMessages(page);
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
  assert.deepEqual(await reopened.evaluate(() => history.state), {
    task: stopped,
  });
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
  stage = "断线与超时隐藏任务，重连仍选原来的第二条";
  await checkTaskDisconnect(reopened);
  stage = "跨页返回的单项回执不恢复整个任务清单";
  await checkTaskRecheck(reopened);
  stage = "试跑与归档的状态筛选只调整视图，不自动换掉操作对象";
  await reopened.setViewportSize({ width: 320, height: 720 });
  await checkTaskGroups(reopened);
  stage = "消息只定位原任务和备份，旧记录消失不代选";
  await checkMessageTargets(reopened);
  await reopened.setViewportSize({ width: 1280, height: 900 });
  assert.equal(await idOf(reopened), first);
  stage = "刷新定位原任务";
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
  const destination = observer
    .getByRole("region", { name: "会话归档" })
    .getByText(/阅读版写入本次资料库/);
  assert.match(await destination.innerText(), /默认.*sources.*-sources.*指定/);
  assert.equal(
    await destination
      .getByText("-sources", { exact: true })
      .evaluate((el) => el.getClientRects().length),
    1,
  );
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
  const reconcile = button(observer, "核对本次签收");
  await reconcile.waitFor();
  await goTo(observer, "任务");
  await idOf(observer);
  await goTo(observer, "数据源");
  await observer.getByRole("heading", { name: "数据源" }).waitFor();
  assert.equal(await reconcile.count(), 1);
  await reconcile.click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已结束").waitFor();
  assert.equal(await idOf(observer), acceptedId);
  assert.equal(await stateOf(observer, "已归档").count(), 2);
  stage = "只允许阅读所选版本，展示原始角色与缺失时间";
  await goTo(observer, "归档");
  const allowRead = button(observer, "允许阅读此会话");
  await allowRead.waitFor();
  assert.equal(
    await observer.getByText(example.title, { exact: true }).count(),
    0,
  );
  stage = "阅读许可核对失败后按原决定重交";
  const failOnce = async (tab, path) => {
    const keys = [];
    await tab.route(
      "**/api/permissions/" + path,
      async (route) => {
        keys.push(route.request().postDataJSON().requestKey);
        if (keys.length === 1)
          return route.fulfill({ status: 503, json: { error: "unavailable" } });
        await route.continue();
      },
      { times: 2 },
    );
    return () => {
      assert.equal(keys.length, 2);
      assert.ok(keys[0] && keys[0] === keys[1]);
    };
  };
  const checkRead = await failOnce(observer, "read");
  await allowRead.click();
  await observer.getByText(/已重新查询本机权限/).waitFor();
  await allowRead.click();
  const original = observer.locator("article");
  await original.getByText(example.title, { exact: true }).waitFor();
  checkRead();
  stage = "本地选样只见获准版本，按键盘核对、改层级和临时排除";
  await observer.setViewportSize({ width: 1180, height: 880 });
  const sampleTab = button(observer, "本地选样");
  await sampleTab.focus();
  await observer.keyboard.press("Enter");
  const picking = observer.getByRole("region", { name: "本地选样" });
  const listSamples = picking.getByRole("region", { name: "候选版本" });
  const countSample = async (n) =>
    picking.getByText("已选 " + n + " 条", { exact: true }).waitFor();
  await listSamples.getByText(example.title, { exact: true }).waitFor();
  await countSample(0);
  await picking.getByText(/1 个版本未获读权/).waitFor();
  await button(observer, "推荐样本").click();
  await countSample(1);
  const batchDigest = picking.getByLabel("本批摘要", { exact: true });
  const firstDigest = await batchDigest.textContent();
  assert.match(firstDigest, /^[a-f0-9]{64}$/u);
  const targetLevel = listSamples.getByRole("combobox", {
    name: /^目标层级 · /,
  });
  await targetLevel.selectOption("3");
  await picking.getByText("主题建议 1", { exact: true }).waitFor();
  assert.notEqual(await batchDigest.textContent(), firstDigest);
  await button(observer, "核对本批").click();
  await picking.getByText(/本批范围已核对/).waitFor();
  stage = "选样拒绝非法关键词，查询失败后精确找回本批";
  const scopeToggle = picking.getByText("圈选与排序", { exact: true });
  await scopeToggle.click();
  const word = picking.getByLabel("优先关键词", { exact: true });
  await word.fill("预算\t未定");
  assert.equal(await picking.getByText(/本批范围已核对/).count(), 0);
  assert.ok(await button(observer, "推荐样本").isDisabled());
  await word.fill("");
  await scopeToggle.click();
  const lastChecked = await batchDigest.textContent();
  await observer.route(
    "**/api/archive/samples",
    (route) => route.fulfill({ status: 503, json: { error: "unavailable" } }),
    { times: 1 },
  );
  await targetLevel.selectOption("2");
  await button(observer, "重新核对上次清单").click();
  await picking.getByText(/本批范围已核对/).waitFor();
  assert.equal(await batchDigest.textContent(), lastChecked);
  assert.equal(await targetLevel.inputValue(), "3");
  const exclude = button(observer, "排除本会话");
  await exclude.click();
  await countSample(0);
  assert.equal(await batchDigest.count(), 0);
  assert.equal(await picking.getByText(/本批范围已核对/).count(), 0);
  await button(observer, "推荐样本").click();
  await button(observer, "恢复候选").click();
  await listSamples.locator("li").getByText("可选", { exact: true }).waitFor();
  await countSample(0);
  stage = "双击和长按回车不反向恢复刚排除的会话";
  let exclusionQueries = 0;
  await observer.route("**/api/archive/samples", async (route) => {
    exclusionQueries++;
    await route.continue();
  });
  await exclude.dblclick({ delay: 150 });
  const restoreCandidate = button(observer, "恢复候选");
  await restoreCandidate.waitFor();
  assert.equal(exclusionQueries, 1);
  await restoreCandidate.focus();
  await observer.keyboard.down("Enter");
  await exclude.waitFor();
  await exclude.focus();
  await observer.keyboard.down("Enter");
  await observer.keyboard.up("Enter");
  await observer.unroute("**/api/archive/samples");
  assert.equal(exclusionQueries, 2);
  await exclude.waitFor();
  stage = "归类不修改原文，拒绝不可见输入，重复确认只提交一次";
  const manualProject = picking.getByLabel("本地项目", { exact: true });
  const manualDomain = picking.getByLabel("领域", { exact: true });
  const saveCategory = button(observer, "保存归属");
  await manualProject.fill("合成项目");
  await manualDomain.fill("合成\u200B领域");
  assert.ok(await saveCategory.isDisabled());
  await manualDomain.fill("合成  领域");
  let confirms = 0;
  await observer.route("**/api/archive/category", async (route) => {
    confirms++;
    await route.continue();
  });
  await saveCategory.evaluate((b) => {
    b.click();
    b.click();
  });
  await observer.getByText(/已保存本地归属/).waitFor();
  await listSamples.getByText(example.title, { exact: true }).waitFor();
  assert.equal(await manualDomain.inputValue(), "合成  领域");
  assert.equal(confirms, 1);
  await observer.unroute("**/api/archive/category");
  stage = "设置跨来源领域只归档，优先领域不能绕过，移除不会自动选中";
  await picking
    .getByRole("combobox", { name: "限制范围", exact: true })
    .selectOption("domain");
  await button(observer, "设为只归档").click();
  await picking
    .getByText(/跨来源/)
    .first()
    .waitFor();
  await button(observer, "确认设限").click();
  await observer.getByText(/已设为始终只归档/).waitFor();
  await listSamples
    .locator("li")
    .getByText("只归档", { exact: true })
    .waitFor();
  assert.ok(await targetLevel.isDisabled());
  await picking.getByText("圈选与排序", { exact: true }).click();
  const priorityDomain = picking.getByRole("combobox", {
    name: "优先领域",
    exact: true,
  });
  assert.equal(
    await priorityDomain.locator("option").nth(1).textContent(),
    '"合成␣␣领域"',
  );
  await priorityDomain.selectOption({ value: "合成  领域" });
  assert.equal(await priorityDomain.inputValue(), "合成  领域");
  await button(observer, "推荐样本").click();
  await countSample(0);
  await listSamples
    .locator("li")
    .getByText("只归档", { exact: true })
    .waitFor();
  await observer.setViewportSize({ width: 350, height: 740 });
  await button(observer, "移除限制").click();
  await button(observer, "确认移除").waitFor();
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await button(observer, "确认移除").click();
  await observer.getByText(/已移除这条限制/).waitFor();
  await countSample(0);
  await listSamples.locator("li").getByText("可选", { exact: true }).waitFor();
  await manualProject.fill("");
  await manualDomain.fill("");
  await saveCategory.click();
  await observer.getByText(/已撤去手动归属/).waitFor();
  await listSamples.getByText(example.title, { exact: true }).waitFor();
  assert.equal(await manualProject.inputValue(), "");
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await button(observer, "会话版本").click();
  await original.getByText(example.title, { exact: true }).waitFor();
  console.log("本地选样核对、调整、排除、归类和只归档优先级通过");
  const texts = await original.locator(".message .plain").allTextContents();
  assert.deepEqual(
    texts,
    example.messages.map((m) => m.text),
  );
  assert.equal(
    await original.getByText("时间未提供", { exact: true }).count(),
    4,
  );
  assert.equal(
    await observer
      .getByText("排错 · 本地预览端口被占用", { exact: true })
      .count(),
    0,
  );
  const sourceFile = original
    .locator("details")
    .filter({ hasText: "来源与阅读版位置" })
    .locator("code")
    .first();
  const relative = await sourceFile.textContent();
  assert.match(relative, /^example\/C[0-9a-f]{64}\/对话\.md$/u);
  const file = join(root, "sources", relative);
  const before = await readFile(file, "utf8");
  assert.ok(example.messages.every((m) => before.includes(m.text)));
  const originals = async () =>
    (await readdir(join(root, "sources"), { recursive: true }))
      .filter((name) => name.endsWith(".md"))
      .sort();
  const files = await originals();
  assert.equal(files.length, 2);
  await observer.setViewportSize({ width: 350, height: 740 });
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await original.getByText("来源与阅读版位置", { exact: true }).click();
  await sourceFile.waitFor();
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  stage = "另一页面撤销阅读后清除旧原话";
  await restart.bringToFront();
  await goTo(restart, "归档");
  await restart
    .locator("article")
    .getByText(example.title, { exact: true })
    .waitFor();
  stage = "权限面板收起、重开和刷新后不残留旧许可";
  const grants = restart.getByRole("region", { name: "本机权限" });
  await button(restart, "管理本机权限").click();
  await grants.waitFor();
  await button(restart, "收起本机权限").click();
  assert.equal(await grants.count(), 0);
  await button(restart, "管理本机权限").click();
  await button(restart, "刷新归档").click();
  await grants.waitFor();
  await restart.locator("article").waitFor();
  assert.equal(await grants.count(), 1);
  stage = "另一页面撤销阅读后清除旧原话和旧许可";
  const label = await restart
    .getByRole("button", { name: /撤销本机阅读/ })
    .getAttribute("aria-label");
  assert.match(label, /#[0-9a-f]{8}$/u);
  await restart
    .getByText("阅读许可 " + label.slice(-9), { exact: false })
    .waitFor();
  const checkRevoke = await failOnce(restart, "revoke");
  await button(restart, label).click();
  await button(restart, "确认撤销").click();
  await restart.getByText(/请核对最新许可清单/).waitFor();
  await button(restart, "管理本机权限").click();
  await button(restart, label).click();
  await button(restart, "确认撤销").click();
  await button(restart, "允许阅读此会话").waitFor();
  checkRevoke();
  assert.equal(await restart.locator("article").count(), 0);
  assert.equal(await grants.count(), 0);
  await button(restart, "管理本机权限").click();
  await grants.waitFor();
  assert.equal(
    await grants.getByRole("button", { name: /撤销本机阅读/ }).count(),
    0,
  );
  await observer.bringToFront();
  await allowRead.waitFor();
  assert.equal(await original.count(), 0);
  stage = "阅读版增加人工批注后原样重导";
  const note = "\n\n人工补充的合成批注。\n";
  await appendFile(file, note);
  await goTo(observer, "数据源");
  await inspect.click();
  await observer
    .getByRole("checkbox", { name: new RegExp(example.title) })
    .check();
  await save.click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已复用原文").waitFor();
  assert.notEqual(await idOf(observer), acceptedId);
  assert.deepEqual(await originals(), files);
  assert.equal(await readFile(file, "utf8"), before + note);
  await goTo(observer, "归档");
  await allowRead.click();
  await original.getByText(example.title, { exact: true }).waitFor();
  assert.equal(await original.getByText(/人工补充的合成批注/).count(), 0);
  stage = "查看磁盘批注并跳到单独获准的原始版本";
  // 先选另一条，只有确实用阅读版的归档编号跳转才能再次看到第一条原话。
  await observer
    .getByRole("region", { name: "归档列表" })
    .getByRole("button", { name: /所选会话 2/ })
    .click();
  await allowRead.waitFor();
  assert.equal(await original.count(), 0);
  await observer.setViewportSize({ width: 1180, height: 880 });
  await button(observer, "资料库文件").click();
  await button(observer, "允许读取资料库").click();
  await button(observer, "检查资料库").click();
  const diskList = observer.getByRole("region", { name: "文件列表" });
  const diskPage = observer.getByRole("region", { name: "磁盘原文" });
  await diskList
    .getByRole("button", { name: new RegExp(example.title) })
    .click();
  await diskPage.getByText("检测到外改，整份保护").waitFor();
  assert.equal(await diskPage.locator("pre").textContent(), before + note);
  await button(observer, "查看归档原话").click();
  await original.getByText(example.title, { exact: true }).waitFor();
  assert.equal(await original.getByText(/人工补充的合成批注/).count(), 0);
  stage = "从原话完整选取供主库使用的定位行";
  const secondMessage = original.getByRole("region", { name: "第 2 条消息" });
  await secondMessage.getByText("消息定位", { exact: true }).click();
  const proofLine = secondMessage.getByRole("textbox", {
    name: "主库引用",
    exact: true,
  });
  await proofLine.focus();
  const citedLine = await proofLine.inputValue();
  assert.match(
    citedLine,
    /^依据 C[a-f0-9]{64}@V[a-f0-9]{64}\/M2@[a-f0-9]{64}$/u,
  );
  assert.ok(
    await proofLine.evaluate(
      (n) =>
        n.selectionStart === 0 &&
        n.selectionEnd === n.value.length &&
        n.scrollLeft === 0,
    ),
  );
  stage = "主库缺失不创建，挂载后手动允许并检查";
  await button(observer, "主库笔记").click();
  await observer.getByText("未连接主库", { exact: true }).waitFor();
  assert.ok(!(await readdir(root)).includes("vault"));
  const libraryDir = join(root, "vault");
  await mkdir(join(libraryDir, "计算机网络"), { recursive: true });
  await mkdir(join(libraryDir, ".obsidian"));
  await writeFile(join(libraryDir, ".obsidian", "内部.md"), "# 不应列出的配置");
  const pathBefore = join(libraryDir, "计算机网络", "连接.md");
  const manual =
    '# TCP 连接管理\n\n连接关闭和超时。 #网络 #TCP\n\n<img src="https://example.invalid/pixel"><script>window.alert(1)</script>';
  await writeFile(pathBefore, manual);
  await writeFile(
    join(libraryDir, "索引.md"),
    "---\nzn_id: N4\naliases: [连接过程]\n---\n# TCP 笔记\n\n[连接说明](计算机网络/连接.md) ![图](图.png) [[同名]] [[还没有]] ![空白](%C2%A0) [外站](https://example.invalid)",
  );
  const dnsPath = join(libraryDir, "解析.md");
  const dnsText =
    "---\ndomain: 计算机网络\ntags: [DNS, 网络]\n---\n# 域名解析\n";
  await writeFile(dnsPath, dnsText);
  await writeFile(join(libraryDir, "图.png"), "合成附件");
  await button(observer, "刷新归档").click();
  await button(observer, "允许读取主库").click();
  await button(observer, "检查主库").click();
  const network = diskList.getByRole("button", { name: /TCP 连接管理/ });
  await network.waitFor();
  assert.equal(await diskList.getByRole("button").count(), 3);
  assert.equal(await observer.getByText(/不应列出的配置/).count(), 0);
  stage = "按领域与标签交叉定位主题，不生成索引或改写原件";
  const domain = observer.getByRole("combobox", { name: "领域", exact: true });
  const tag = observer.getByRole("combobox", { name: "标签", exact: true });
  await domain.selectOption({ label: "计算机网络（2）" });
  await diskList.getByText("域名解析", { exact: true }).waitFor();
  assert.equal(await diskList.getByRole("button").count(), 2);
  await tag.selectOption({ label: "#网络（2）" });
  await tag.focus();
  await tag.selectOption({ label: "#TCP（1）" });
  assert.equal(await diskList.getByRole("button").count(), 1);
  assert.equal(await readFile(dnsPath, "utf8"), dnsText);
  assert.deepEqual(
    (await readdir(libraryDir)).sort(),
    [".obsidian", "图.png", "索引.md", "解析.md", "计算机网络"].sort(),
  );
  assert.equal(await diskPage.count(), 0);
  await network.focus();
  await observer.keyboard.press("Enter");
  await diskPage.getByText("人工笔记，整份保护").waitFor();
  assert.equal(await diskPage.locator("pre").textContent(), manual);
  assert.equal(await diskPage.locator("img,script").count(), 0);
  assert.ok(await diskPage.evaluate((el) => el === document.activeElement));
  await observer.keyboard.press("Escape");
  assert.ok(await network.evaluate((el) => el === document.activeElement));
  stage = "移动和标签外改使旧位置失效";
  const pathAfter = join(libraryDir, "新标题.md");
  await rename(pathBefore, pathAfter);
  const edited = manual.replace("#网络", "#协议");
  await writeFile(pathAfter, edited);
  await network.click();
  await observer.getByText(/文件、位置或权限已变化/).waitFor();
  assert.equal(await diskPage.count(), 0);
  await button(observer, "检查主库").click();
  await network.click();
  await diskPage.getByText("检测到外改，整份保护").waitFor();
  await diskPage.getByText("计算机网络/连接.md", { exact: true }).waitFor();
  assert.equal(
    await tag.getByRole("option", { name: "#协议（1）" }).count(),
    1,
  );
  assert.equal(
    await domain.getByRole("option", { name: "计算机网络（1）" }).count(),
    1,
  );
  assert.equal(await diskPage.locator("pre").textContent(), edited);
  await observer.setViewportSize({ width: 350, height: 740 });
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  stage = "相似文件位置和空白属性独立展示";
  await writeFile(join(libraryDir, "\u00a0"), "附件");
  await writeFile(join(libraryDir, " .md"), "---\ntags: ['#  ']\n---\n无标题");
  for (const name of ["A B.md", "A  B.md"]) {
    await writeFile(
      join(libraryDir, name),
      `---\naliases: [同名]\ndomain: '${name}'\ntags: ['${name}']\n---\n# 同题`,
    );
  }
  await writeFile(
    join(libraryDir, "同名领域.md"),
    "---\ndomain: '未分类 · 无领域'\n---\n# 同名领域",
  );
  await button(observer, "重新检查").click();
  const double = diskList.locator('small[title="A  B.md"]');
  await double.waitFor();
  for (const menu of [domain, tag]) {
    const labels = await menu
      .locator("option")
      .evaluateAll((items) =>
        items.map((o) => o.label.replace(/（\d+）$/u, "")),
      );
    assert.equal(labels.length, new Set(labels).size);
  }
  assert.equal(await double.innerText(), "A  B.md");
  assert.equal(
    await diskList.locator('small[title="A B.md"]').innerText(),
    "A B.md",
  );
  await double.click();
  assert.ok((await diskPage.innerText()).includes("A  B.md"));
  await network.click();
  await diskPage.getByText("检测到外改，整份保护").waitFor();
  stage = "同库链接跳到新位置，歧义与附件只显示线索";
  await diskList.getByRole("button", { name: /TCP 笔记/ }).click();
  const links = diskPage.getByRole("region", { name: "同库链接" });
  await links.getByText("同名或归属待核对").waitFor();
  assert.equal(await links.getByText("未找到可读目标").count(), 2);
  await links.getByText("图.png", { exact: true }).waitFor();
  assert.equal(await links.getByRole("button").count(), 1);
  assert.equal(await links.locator("img,a").count(), 0);
  assert.equal(await links.getByText(/外站/).count(), 0);
  await links.getByRole("button", { name: /已移动.*新标题.md/ }).click();
  await diskPage.getByText("检测到外改，整份保护").waitFor();
  assert.equal(await diskPage.locator("pre").textContent(), edited);
  await button(observer, "返回上一份").click();
  await links.waitFor();
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  stage = "外改来源后不从历史恢复旧正文";
  await links.getByRole("button", { name: /已移动.*新标题.md/ }).click();
  await button(observer, "返回上一份").waitFor();
  await appendFile(join(libraryDir, "索引.md"), "\n外部追加");
  await button(observer, "返回上一份").click();
  await observer.getByText(/文件、位置或权限已变化/).waitFor();
  assert.equal(await diskPage.count(), 0);
  await button(observer, "检查主库").click();
  await diskList.getByRole("button", { name: /TCP 笔记/ }).click();
  stage = "旧位置被占用后不继续跳转";
  const moved = links.getByRole("button", { name: /已移动.*新标题.md/ });
  await moved.waitFor();
  await writeFile(pathBefore, "# 新文件占用旧位置");
  await moved.click();
  await observer.getByText(/文件、位置或权限已变化/).waitFor();
  assert.equal(await diskPage.count(), 0);
  await button(observer, "检查主库").click();
  await diskList.getByRole("button", { name: /TCP 笔记/ }).click();
  await links.waitFor();
  assert.equal(await links.getByRole("button").count(), 0);
  assert.equal(await links.getByText("同名或归属待核对").count(), 2);
  stage = "备份范围默认不选，窄窗和键盘可用";
  await goTo(observer, "任务");
  const openBackups = button(observer, "本地备份");
  await openBackups.focus();
  await observer.keyboard.press("Enter");
  const backupPane = observer.getByRole("region", { name: "手动备份" });
  const submitBackup = button(observer, "允许并备份一次");
  await submitBackup.waitFor();
  assert.ok(await submitBackup.isDisabled());
  assert.equal(
    await backupPane.getByRole("checkbox", { checked: true }).count(),
    0,
  );
  assert.equal((await readdir(backupRoot)).length, 0);
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  const backupCheck = (name) => backupPane.getByRole("checkbox", { name });
  await backupCheck(/主库/).check();
  await backupCheck(/资料库/).check();
  await backupCheck(/附件/).check();
  await backupCheck(/私有历史/).check();
  const excludedLine = "API_KEY = synthetic";
  await writeFile(
    join(libraryDir, "配置.md"),
    excludedLine + "\n合成排除内容\n",
  );
  stage = "单次备份签收后丢响应，不得自动重交";
  let backupRequests = 0,
    backupId;
  await observer.route("**/api/backups", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    backupRequests++;
    const response = await route.fetch();
    assert.equal(response.status(), 202);
    backupId = (await response.json()).id;
    return route.fulfill({ status: 503, json: { error: "unavailable" } });
  });
  await submitBackup.click();
  await backupPane.getByText(/已查回本次签收/).waitFor({ timeout: 9000 });
  const doneBackup = backupPane.getByText("已校验", { exact: true });
  await doneBackup.waitFor({ timeout: 9000 });
  assert.ok(
    await doneBackup.evaluate(
      (node) => node.closest("article") === document.activeElement,
    ),
  );
  assert.equal(backupRequests, 1);
  await observer.unroute("**/api/backups");
  assert.match(backupId, /^B[a-f0-9]{64}$/u);
  const outputDir = join(backupRoot, "ZhinianBackups");
  assert.deepEqual(await readdir(outputDir), [backupId + ".zip"]);
  const rawBackup = await readFile(join(outputDir, backupId + ".zip"));
  for (const included of [
    edited,
    note,
    "合成附件",
    "records/policy.json",
    "manifest.json",
    '"recovery":"unverified"',
  ])
    assert.ok(rawBackup.includes(included));
  for (const absent of [
    "不应列出的配置",
    "vault/\u00a0",
    "合成排除内容",
    excludedLine,
  ])
    assert.ok(!rawBackup.includes(absent));
  const digest = createHash("sha256").update(rawBackup).digest("hex");
  const backupText = await backupPane.innerText();
  assert.ok(
    backupText.includes(digest) && backupText.includes(backupId + ".zip"),
  );
  // 前一组目录用例保留了一个没有扩展名的附件，本次另有一份含凭据标记的正文。
  assert.match(backupText, /跳过 1 · 排除 2 · 超限 0/);
  assert.match(backupText, /受限 [1-9]/);
  assert.match(backupText, /未验证完整恢复/);
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  stage = "交错查回签收、重查授权和收起备份均保留最近的选择";
  await checkMessageFocus(observer, backupId);
  stage = "人工核对只处理明确确认的失败回执，丢响应不重交";
  await checkBackupReview(observer, restart);
  stage = "重新打开备份记录不重发";
  await goTo(observer, "归档");
  await goTo(observer, "任务");
  stage = "备份列表慢于一轮权限刷新仍能完成";
  let backupReads = 0;
  await observer.route("**/api/backups", async (route) => {
    assert.equal(route.request().method(), "GET");
    const response = await route.fetch();
    if (++backupReads === 1)
      await new Promise((resolve) => setTimeout(resolve, 4800));
    await route.fulfill({ response });
  });
  await openBackups.click();
  await doneBackup.waitFor({ timeout: 9000 });
  assert.equal(backupReads, 1);
  await observer.unroute("**/api/backups");
  assert.ok(await submitBackup.isDisabled());
  assert.deepEqual(await readdir(outputDir), [backupId + ".zip"]);
  stage = "未到达的签收需要用户用原选择重交";
  await observer.setViewportSize({ width: 1080, height: 900 });
  await backupCheck(/主库/).check();
  let lost;
  let postCount = 0;
  const reached = Promise.withResolvers();
  const releaseBackup = Promise.withResolvers();
  await observer.route("**/api/backups", async (route) => {
    const req = route.request();
    if (req.method() !== "POST") return route.continue();
    if (++postCount === 1) {
      lost = req.postData();
      return route.abort();
    }
    // 只比是否一致，不在测试异常中输出整个决定。
    assert.ok(req.postData() === lost);
    const response = await route.fetch();
    assert.equal(response.status(), 202);
    reached.resolve();
    await releaseBackup.promise;
    return route.fulfill({ response });
  });
  await submitBackup.click();
  const resend = button(observer, "重交原选择并备份");
  await resend.waitFor();
  await goTo(observer, "归档");
  await goTo(observer, "任务");
  await resend.waitFor();
  assert.equal(postCount, 1);
  assert.ok(
    await observer.getByRole("checkbox", { name: /慢速演示/ }).isChecked(),
  );
  await button(observer, "开始试跑").click();
  await stateOf(observer, "进行中").waitFor();
  stage = "在上一任务项落稳前撤销备份，不动已有副本";
  await resend.click();
  const limit = setTimeout(
    () => reached.reject(new Error("未收到备份回执")),
    8000,
  );
  try {
    await reached.promise;
  } finally {
    clearTimeout(limit);
  }
  try {
    await button(observer, "停止等待并查询签收").click();
    await backupPane.getByText(/已查回本次签收/).waitFor();
  } finally {
    releaseBackup.resolve();
  }
  const cancelBackup = button(observer, "撤销本次备份");
  await cancelBackup.waitFor();
  assert.equal(postCount, 2);
  await cancelBackup.click();
  await backupPane.getByText(/已撤销本次备份许可/).waitFor();
  await backupPane.getByText(/许可已失效[，。]/).waitFor();
  assert.equal(await cancelBackup.count(), 0);
  await backupPane
    .getByText("本次许可已失效。", { exact: true })
    .waitFor({ timeout: 8500 });
  await observer.unroute("**/api/backups");
  assert.deepEqual(await readdir(outputDir), [backupId + ".zip"]);
  assert.equal(
    createHash("sha256")
      .update(await readFile(join(outputDir, backupId + ".zip")))
      .digest("hex"),
    digest,
  );
  await button(observer, "停止整批").click();
  await stateOf(observer, "已停止").waitFor();
  await observer.setViewportSize({ width: 350, height: 740 });
  console.log(
    "手动备份明确范围、丢响应核对、成品摘要、缺项、窄窗、原键重交与排队撤销通过",
  );
  await goTo(observer, "归档");
  await button(observer, "主库笔记").click();
  await button(observer, "检查主库").click();
  await diskList.getByRole("button", { name: /TCP 笔记/ }).click();
  stage = "先看笔记，再核对一条原话，过期证据不显示";
  const citedName = join(libraryDir, "项目.md");
  const citedNote =
    "# 项目约定\n\n" +
    citedLine +
    "\n" +
    citedLine.replace(/@V[a-f0-9]{64}/u, "@V" + "0".repeat(64)) +
    "\n";
  await writeFile(citedName, citedNote);
  await button(observer, "重新检查").click();
  const citedFile = diskList.getByRole("button", { name: /项目约定/ });
  await citedFile.click();
  const refs = diskPage.getByRole("region", { name: "原话依据", exact: true });
  await refs.getByText(/来源暂不可用/).waitFor();
  const showQuote = refs.getByRole("button", { name: /核对第 2 条/ });
  assert.equal(await refs.getByRole("button").count(), 1);
  assert.equal(await diskPage.getByText(/预算还没定/).count(), 0);
  await showQuote.focus();
  await observer.keyboard.press("Enter");
  const snippet = refs.getByRole("region", { name: "归档原话", exact: true });
  await snippet.getByText(example.messages[1].text, { exact: true }).waitFor();
  assert.equal(await snippet.getByText(/100 元|人工补充的合成批注/).count(), 0);
  assert.ok(await snippet.evaluate((el) => document.activeElement === el));
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  assert.equal(await readFile(citedName, "utf8"), citedNote);
  await button(observer, "打开这版会话").click();
  await original.getByText(example.title, { exact: true }).waitFor();
  await button(observer, "主库笔记").click();
  await button(observer, "检查主库").click();
  await citedFile.click();
  // 先确保旧清单已经显示，才能检验点引用时的再次核对。
  await showQuote.waitFor();
  await appendFile(citedName, "\n外部已修改\n");
  await showQuote.click();
  await observer.getByText(/文件、位置或权限已变化/).waitFor();
  assert.equal(await diskPage.count(), 0);
  await button(observer, "检查主库").click();
  await citedFile.click();
  await showQuote.click();
  await snippet.waitFor();
  stage = "跨页面撤销主库，旧磁盘显示撤下";
  await restart.bringToFront();
  await goTo(restart, "归档");
  const manage = restart.getByRole("button", { name: /^(管理|收起)本机权限$/ });
  if ((await manage.getAttribute("aria-expanded")) === "false")
    await manage.click();
  const cancelVault = grants
    .getByRole("listitem")
    .filter({ hasText: "主库全部 Markdown" })
    .getByRole("button", { name: /撤销本机阅读/ });
  await cancelVault.click();
  await button(restart, "确认撤销").click();
  await restart.getByText(/已撤销本机阅读/).waitFor();
  await observer.bringToFront();
  await button(observer, "允许读取主库").waitFor();
  assert.equal((await diskList.count()) + (await diskPage.count()), 0);
  assert.equal(await readFile(pathAfter, "utf8"), edited);
  stage = "设置页旧确认作废、键盘返回和跨页撤销单个许可";
  await checkSettingsRevoke(restart, observer);
  assert.equal(await readFile(pathAfter, "utf8"), edited);
  await button(observer, "会话版本").click();
  await original.getByText(example.title, { exact: true }).waitFor();
  console.log(
    "两库独立授权、磁盘原文、领域索引、原话引用、外改保护、键盘和跨页撤销通过",
  );
  stage = "权限刷新挂起时旧原文限时清除，重新查询才恢复";
  const hold = Promise.withResolvers();
  await observer.route(
    "**/api/permissions",
    async (route) => {
      await hold.promise;
      await route.abort();
    },
    { times: 1 },
  );
  try {
    await observer.getByText(/核对权限超时/).waitFor({ timeout: 11000 });
    assert.equal(await original.count(), 0);
    assert.equal(
      await observer.getByText(example.title, { exact: true }).count(),
      0,
    );
  } finally {
    hold.resolve();
  }
  await button(observer, "刷新归档").click();
  await original.getByText(example.title, { exact: true }).waitFor();
  await restart.bringToFront();
  await goTo(restart, "任务");
  // 等待本次切换的首次查询完成，避免模拟的过期响应提前命中初次加载。
  await idOf(restart);
  console.log(
    "临时接收、逐项归档、签收核对、单条授权阅读、跨页撤销和人工修改后重导通过",
  );
  stage = "选择 ChatGPT 文件不上传，逐项授权后可以查回丢失的预检";
  await observer.bringToFront();
  await observer.setViewportSize({ width: 1100, height: 840 });
  await goTo(observer, "数据源");
  const input = observer.getByLabel("ChatGPT 导出文件");
  const collection = observer.getByLabel("本机集合号", { exact: true });
  const inspectFile = button(observer, "允许接收并预检文件");
  const uploadCount = [];
  const captureUpload = (req) => {
    if (req.url().endsWith("/api/imports/inspect")) uploadCount.push(req);
  };
  observer.on("request", captureUpload);
  const bundle = syntheticZip();
  await input.setInputFiles({
    name: "private-filename.data",
    mimeType: "text/plain",
    buffer: bundle,
  });
  assert.ok(await inspectFile.isDisabled());
  await collection.fill("008");
  assert.ok(await inspectFile.isDisabled());
  await collection.fill("8");
  assert.equal(uploadCount.length, 0);
  await observer.route(
    "**/api/imports/inspect",
    async (route) => {
      const res = await route.fetch();
      assert.equal(res.status(), 200);
      await route.abort();
    },
    { times: 1 },
  );
  await inspectFile.click();
  await button(observer, "查回本次预检").click();
  await observer.getByText("2 条可选", { exact: true }).waitFor();
  assert.equal(uploadCount.length, 1);
  assert.ok(
    !JSON.stringify(uploadCount[0].headers()).includes("private-filename"),
  );
  for (const name of [
    "1 条同批重复",
    "2 条异常",
    "1 条无法识别",
    "1 条暂不支持",
    "跳过 1 个其他文件",
  ]) {
    await observer.getByText(name, { exact: true }).waitFor();
  }
  const choice = observer.getByRole("checkbox", {
    name: /合成对话 · 复查计划/,
  });
  await choice.check();
  await observer.getByText("已选 1 条", { exact: true }).waitFor();
  assert.deepEqual(await originals(), files);
  await observer.setViewportSize({ width: 350, height: 740 });
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  stage = "签收 ChatGPT 选择后按许可浏览，未选内容不落盘";
  await save.click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已归档").waitFor();
  await goTo(observer, "归档");
  await allowRead.click();
  await original.getByText("合成对话 · 复查计划", { exact: true }).waitFor();
  assert.deepEqual(
    await original.locator(".message .plain").allTextContents(),
    ["  保留这些空格。\n\n", "    return 1\n"],
  );
  await original.getByText(/ChatGPT · 集合 8 · 演练/).waitFor();
  const afterUpload = await originals();
  assert.equal(afterUpload.length, files.length + 1);
  for (const folder of ["private", "sources"]) {
    for (const entry of await readdir(join(root, folder), {
      recursive: true,
      withFileTypes: true,
    })) {
      if (!entry.isFile()) continue;
      const bytes = await readFile(join(entry.parentPath, entry.name));
      assert.ok(
        !bytes.includes("未选的合成资料") &&
          !bytes.includes("未选的合成正文") &&
          !bytes.includes("unselected-key") &&
          !bytes.includes("unselected-project") &&
          !bytes.includes("未选项目") &&
          !bytes.includes("private-filename"),
      );
    }
  }
  stage = "重新选择 JSON 时识别 ZIP 内已经保存的相同版本";
  await goTo(observer, "数据源");
  await input.setInputFiles({
    name: "single.json",
    mimeType: "application/json",
    buffer: singleExport(),
  });
  await collection.fill("8");
  await inspectFile.click();
  await observer.getByText("1 条已归档", { exact: true }).waitFor();
  assert.equal(uploadCount.length, 2);
  await choice.check();
  await save.click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已复用原文").waitFor();
  assert.deepEqual(await originals(), afterUpload);
  stage = "分别查看两条分支，不从相邻会话补造缺失的上文";
  await goTo(observer, "数据源");
  const gap = {
    ...fork,
    id: "orphan   case",
    title: "合成片段",
    mapping: {
      pick: {
        ...fork.mapping.pick,
        message: { ...fork.mapping.pick.message, id: "m   key" },
        children: ["lost one", "lost  one"],
      },
    },
  };
  await input.setInputFiles({
    name: "forks.json",
    mimeType: "application/json",
    buffer: Buffer.from(JSON.stringify([fork, gap])),
  });
  await collection.fill("8");
  await inspectFile.click();
  await observer
    .getByRole("checkbox", { name: /有分支，导出已选定路径/ })
    .check();
  await observer.getByRole("checkbox", { name: /分支未知，仅归档/ }).check();
  await save.click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已归档").nth(1).waitFor();
  await goTo(observer, "归档");
  await allowRead.click();
  const branch = original.getByLabel("查看分支");
  await branch.waitFor();
  const branchTexts = original.locator(".message .plain");
  assert.deepEqual(await branchTexts.allTextContents(), [
    "A 重试，B 先检查。",
    "我选 B",
  ]);
  await branch.selectOption({ index: 1 });
  await original.getByText("我选 A", { exact: true }).waitFor();
  assert.deepEqual(await branchTexts.allTextContents(), [
    "A 重试，B 先检查。",
    "我选 A",
  ]);
  stage = "主库引用跳回非默认分支，共同上文不代选后续";
  async function branchRef(n) {
    const message = original.getByRole("region", {
      name: "第 " + n + " 条消息",
    });
    await message.getByText("消息定位", { exact: true }).click();
    return message
      .getByRole("textbox", { name: "主库引用", exact: true })
      .inputValue();
  }
  const branchDir = join(root, "vault");
  await mkdir(branchDir, { recursive: true });
  await writeFile(
    join(branchDir, "分歧.md"),
    "# 两次选择\n" + (await branchRef(3)) + "\n" + (await branchRef(1)) + "\n",
  );
  for (const n of [3, 1]) {
    await button(observer, "主库笔记").click();
    if (n === 3) await button(observer, "允许读取主库").click();
    await button(observer, "检查主库").click();
    await observer
      .getByRole("region", { name: "文件列表" })
      .getByRole("button", { name: /两次选择/ })
      .click();
    await observer
      .getByRole("button", { name: new RegExp("核对第 " + n + " 条") })
      .click();
    await observer
      .getByRole("region", { name: "归档原话", exact: true })
      .getByText(n === 3 ? "我选 A" : "A 重试，B 先检查。", { exact: true })
      .waitFor();
    await button(observer, "打开这版会话").click();
    await branch.waitFor();
    assert.deepEqual(
      await branchTexts.allTextContents(),
      n === 3 ? ["A 重试，B 先检查。", "我选 A"] : ["A 重试，B 先检查。"],
    );
    assert.equal(
      await observer.evaluate(() => document.activeElement.id),
      "evidence-" + n,
    );
  }
  await branch.selectOption({ value: "2" });
  await original.getByText("我选 B", { exact: true }).waitFor();
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await observer
    .getByRole("region", { name: "归档列表" })
    .getByRole("button")
    .nth(1)
    .click();
  await allowRead.click();
  await original.getByText(/分支未知，待核对/).waitFor();
  assert.deepEqual(await branchTexts.allTextContents(), ["我选 B"]);
  await original.getByText(/导出指向消息/).waitFor();
  await original.getByText("查看 3 处缺口").click();
  await original.getByText("choices", { exact: true }).waitFor();
  const rawGaps = await original.locator(".branch code").allInnerTexts();
  assert.deepEqual(rawGaps.sort(), ["choices", "lost  one", "lost one"]);
  assert.ok(
    (await original.locator(".branch").innerText()).includes("m   key"),
  );
  await original.getByText("来源与阅读版位置", { exact: true }).click();
  assert.ok((await original.innerText()).includes("orphan   case"));
  assert.equal(uploadCount.length, 3);
  stage = "增量与修订另存，逐版授权并定位改变的原话";
  const previousFiles = await originals();
  const primary = afterUpload.find((name) => !files.includes(name));
  await appendFile(join(root, "sources", primary), "\n我的合成批注\n");
  const saveExport = async (buffer, known) => {
    await goTo(observer, "数据源");
    await input.setInputFiles({
      name: "version.json",
      mimeType: "application/json",
      buffer,
    });
    await collection.fill("8");
    await inspectFile.click();
    await observer
      .getByText((known ? "1" : "0") + " 条已归档", { exact: true })
      .waitFor();
    await choice.check();
    await save.click();
    await button(observer, "查看归档任务").click();
    await stateOf(observer, known ? "已复用原文" : "已归档").waitFor();
    await goTo(observer, "归档");
    if (!known) {
      assert.equal(await original.count(), 0);
      await allowRead.click();
    }
    await original.getByText("合成对话 · 复查计划", { exact: true }).waitFor();
  };
  const longMessage = "合成追加决定\n" + "后续核对内容。\n".repeat(100);
  await saveExport(extendedExport(longMessage), false);
  const versions = observer.getByRole("combobox", { name: "切换原文版本" });
  await versions.waitFor();
  assert.equal(await versions.locator("option").count(), 2);
  const appendID = await versions.inputValue();
  await original.getByText("新增", { exact: true }).waitFor();
  const evidenceOfLast = async () => {
    const last = original.locator(".message").nth(2);
    await button(observer, "跳到第 3 条消息").click();
    assert.ok(await last.evaluate((el) => el === document.activeElement));
    assert.ok(
      await last.getByRole("heading").evaluate((el) => {
        const line = el.getBoundingClientRect();
        return line.top >= 0 && line.bottom <= innerHeight;
      }),
    );
    await last.getByText("消息定位", { exact: true }).click();
    const codes = await last.locator("code").allTextContents();
    assert.equal(codes[0], "m3");
    assert.match(codes.at(-1), /^[a-f0-9]{64}$/u);
    return codes.at(-1);
  };
  const appendStamp = await evidenceOfLast();
  assert.equal((await branchTexts.allTextContents()).at(-1), longMessage);
  const firstID = await versions
    .locator("option")
    .filter({ hasText: "首份" })
    .getAttribute("value");
  assert.ok(firstID && firstID !== appendID);
  await versions.focus();
  await versions.selectOption(firstID);
  await original.locator(".message").nth(1).waitFor();
  assert.deepEqual(await branchTexts.allTextContents(), [
    "  保留这些空格。\n\n",
    "    return 1\n",
  ]);
  assert.ok(await versions.evaluate((el) => el === document.activeElement));
  await saveExport(extendedExport("修订后的决定"), false);
  await original.getByText("修订", { exact: true }).waitFor();
  await original.getByText(/先后待核对/).waitFor();
  assert.equal(await versions.locator("option").count(), 3);
  const editID = await versions.inputValue();
  assert.notEqual(appendStamp, await evidenceOfLast());
  assert.ok(
    await observer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await observer.setViewportSize({ width: 1180, height: 880 });
  await button(observer, "查看比照版本").click();
  await original.getByText(/^合成追加决定/u).waitFor();
  assert.equal(await versions.inputValue(), appendID);
  await versions.selectOption(editID);
  await original.getByText("修订后的决定", { exact: true }).waitFor();
  assert.equal(await original.getByText(/^合成追加决定/u).count(), 0);
  stage = "旧包晚到不会把已存修订替换掉";
  await saveExport(singleExport(), true);
  await original.getByText("修订后的决定", { exact: true }).waitFor();
  assert.equal(await versions.inputValue(), editID);
  const withEdits = await originals();
  assert.equal(withEdits.length, previousFiles.length + 2);
  assert.ok(
    (await readFile(join(root, "sources", primary), "utf8")).endsWith(
      "我的合成批注\n",
    ),
  );
  for (const path of withEdits.filter(
    (name) => !previousFiles.includes(name),
  )) {
    const body = await readFile(join(root, "sources", path), "utf8");
    assert.match(body, /合成追加决定|修订后的决定/);
    assert.doesNotMatch(body, /保留这些空格|return 1|我的合成批注/);
  }
  assert.equal(uploadCount.length, 6);
  console.log("跨版本定位、消息修订、旧包回导和首版人工批注保护通过");
  stage = "临时排除使候选改序，保留原详情和手动归属草稿";
  await button(observer, "本地选样").click();
  const sortableRows = observer
    .getByRole("region", { name: "候选版本" })
    .locator("li");
  const sampleDraft = observer.getByLabel("本地项目", { exact: true });
  await sampleDraft.fill("未保存的合成草稿");
  const firstSample = sortableRows.first();
  const firstVersion = await firstSample.locator("small").first().innerText();
  await firstSample.getByRole("button", { name: "排除本会话" }).click();
  await sortableRows.getByText("本批排除", { exact: true }).first().waitFor();
  assert.notEqual(
    await firstSample.locator("small").first().innerText(),
    firstVersion,
  );
  assert.equal(await sampleDraft.inputValue(), "未保存的合成草稿");
  await button(observer, "查看原文").click();
  await original.getByRole("heading").first().waitFor();
  stage = "缺键的同批副本全部留待匹配，单份只按完全一致的快照复用";
  const unkeyed = JSON.parse(singleExport());
  delete unkeyed.id;
  delete unkeyed.conversation_id;
  const ambiguous = { ...unkeyed, title: "身份未知的同批原件" };
  await goTo(observer, "数据源");
  await input.setInputFiles({
    name: "without-id.json",
    mimeType: "application/json",
    buffer: Buffer.from(JSON.stringify([ambiguous, unkeyed, ambiguous])),
  });
  await collection.fill("8");
  await inspectFile.click();
  await observer.getByText(/2 条记录缺少会话键且内容相同/).waitFor();
  await observer.getByText("1 条可选", { exact: true }).waitFor();
  assert.equal(
    await observer.getByText(ambiguous.title, { exact: true }).count(),
    0,
  );
  await observer
    .getByRole("checkbox", { name: /无会话键，仅按完整快照判重/ })
    .check();
  await save.click();
  await button(observer, "查看归档任务").click();
  await stateOf(observer, "已归档").waitFor();
  await goTo(observer, "归档");
  await allowRead.click();
  await original.getByText("来源与阅读版位置", { exact: true }).click();
  await original.getByText(/未提供会话键/).waitFor();
  assert.equal(await versions.count(), 0);
  await saveExport(Buffer.from(JSON.stringify(unkeyed)), true);
  assert.equal((await originals()).length, withEdits.length + 1);
  assert.equal(uploadCount.length, 8);
  stage = "另一页已撤销接收时迟到的许可响应不能触发上传";
  await goTo(observer, "数据源");
  await input.setInputFiles({
    name: "revoked.json",
    mimeType: "application/json",
    buffer: singleExport(),
  });
  await collection.fill("77");
  const release = Promise.withResolvers();
  // 留住许可仍有效时的响应。撤销后要让新的查询先返回，再交付这份旧状态。
  let stale = false;
  const delay = async (route) => {
    const res = await route.fetch();
    if (
      !stale &&
      (await res.json()).grants.some((g) => g.collection === "set-77")
    ) {
      stale = true;
      await release.promise;
    }
    await route.fulfill({ response: res });
  };
  await observer.route("**/api/permissions", delay);
  try {
    await inspectFile.click();
    await observer.getByText("文件接收完成前，请保持当前页面打开。").waitFor();
    await goTo(restart, "归档");
    await button(restart, "管理本机权限").click();
    const temporary = grants
      .getByRole("listitem")
      .filter({ hasText: "ChatGPT · 集合 77" });
    await temporary.getByRole("button", { name: /撤销临时接收/ }).click();
    assert.ok(stale);
    const checked = observer.waitForResponse(
      async (r) =>
        r.url().endsWith("/api/permissions") &&
        r.ok() &&
        !(await r.json()).grants.some((g) => g.collection === "set-77"),
    );
    await button(restart, "确认撤销").click();
    await checked;
  } finally {
    release.resolve();
  }
  await observer.getByRole("alert").first().waitFor();
  assert.equal(uploadCount.length, 8);
  await observer.getByText(/许可已变化/).waitFor();
  await observer.unroute("**/api/permissions", delay);
  await goTo(restart, "任务");
  await idOf(restart);
  stage = "获准未接收不提供查回，保留两份清单后先处理再接收";
  const pickFile = async (number) => {
    await input.setInputFiles({
      name: "short.json",
      mimeType: "application/json",
      buffer: singleExport(),
    });
    await collection.fill(number);
  };
  const available = observer.getByRole("button", { name: /查回预检 · 集合/ });
  // 模拟另一份预检先占了接收名额。后台已有许可，但从未接收到正文。
  await observer.route(
    "**/api/imports/inspect",
    (route) => route.fulfill({ status: 409, json: { error: "upload_busy" } }),
    { times: 1 },
  );
  await pickFile("21");
  await inspectFile.click();
  await observer.getByText(/本次未接收/).waitFor();
  await button(observer, "允许临时接收并预检").waitFor();
  assert.equal(await available.count(), 0);
  assert.equal(await button(observer, "查回本次预检").count(), 0);
  for (const number of ["22", "23"]) {
    await pickFile(number);
    await inspectFile.click();
    await observer.getByText("0 条已归档", { exact: true }).waitFor();
    await goTo(observer, "任务");
    await goTo(observer, "数据源");
  }
  await observer.getByText(/已保留两份临时清单/).waitFor();
  await pickFile("24");
  assert.ok(await inspectFile.isDisabled());
  assert.equal(await available.count(), 2);
  assert.equal(
    await observer.getByRole("button", { name: /查回预检 · 集合 21/ }).count(),
    0,
  );
  await observer.getByRole("button", { name: /查回预检 · 集合 22/ }).click();
  await observer.getByText("0 条已归档", { exact: true }).waitFor();
  assert.equal(uploadCount.length, 11);
  observer.off("request", captureUpload);
  console.log("合成 ZIP 一次上传、查回预检、选择、阅读和 JSON 重导通过");
  stage = "配对失效时清空设置和许可";
  await expireSettings(observer);
  await observer.close();
  stage = "会话过期移除任务与凭据";
  await restart.route("**/api/jobs", (route) =>
    route.fulfill({ status: 401, json: { error: "session_expired" } }),
  );
  await restart.getByRole("button", { name: "刷新列表" }).click();
  stage = "过期响应后回到配对页面";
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

  const another = async () => {
    await promisify(execFile)(executable, args, {
      cwd: root,
      env,
      timeout: 8000,
    });
    return login();
  };
  stage = "配对失效后移除消息列表";
  const expired = await another();
  await expireMessages(expired, backupId);
  await expired.close();
  stage = "停服回执不明只提示核对，不重发";
  const uncertain = await another();
  await checkStop(uncertain, "before");
  await uncertain.close();
  stage = "两页提醒开关、丢回执和旧修订保护";
  const watching = await another();
  const control = await another();
  await control.setViewportSize({ width: 320, height: 720 });
  await checkReminderSettings(watching, control);
  stage = "暂停任务继续或停止后两页立即重查待办";
  await checkTodoChanges(control, watching);
  stage = "显式停服只中断后台，不取消任务";
  const submitsBefore = submitted;
  await start(control).click();
  await stateOf(control, "进行中").waitFor();
  const pausedByStop = await idOf(control);
  await control.getByRole("button", { name: "取消第 2 项" }).click();
  await stateOf(control, "已取消").waitFor();
  await checkStop(control);
  const confirmExit = async () => {
    const stopTimeout = setTimeout(() => server.kill("SIGKILL"), 8000);
    try {
      assert.deepEqual(await exited, [0, null]);
    } finally {
      clearTimeout(stopTimeout);
    }
  };
  await confirmExit();
  await watching.bringToFront();
  await watching.getByRole("heading", { name: "本次工作台已断开" }).waitFor();
  assert.equal(await watching.locator("code").count(), 0);
  await watching.close();
  await control.close();
  stage = "显式停服后重启核对原进度和取消结果";
  ({ server, exited, output } = launch());
  base = await next(/^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/);
  const resumed = await login();
  assert.equal(await idOf(resumed), pausedByStop);
  await stateOf(resumed, "已结束").waitFor({ timeout: 15000 });
  await stateOf(resumed, "已取消").waitFor();
  await stateOf(resumed, "可归档").waitFor();
  await stateOf(resumed, "格式异常").waitFor();
  await pick(resumed, stopped).click();
  await stateOf(resumed, "已停止").waitFor();
  assert.equal(submitted, submitsBefore + 1);
  stage = "重启后从普通消息定位原备份成品";
  await checkBackupMessage(resumed, backupId);
  stage = "重启后保留提醒，关闭提醒仍能查看待办";
  await checkReminderRestart(resumed);
  console.log("提醒开关、跨页旧决定拒绝、丢回执、重启沿用和关闭后查看通过");
  console.log("消息中心空清单、部分不可用、断线、定位、过期和重启核对通过");
  stage = "已接受停服但回执丢失，页面不重发也不宣称成功";
  await checkStop(resumed, "after");
  await confirmExit();
  console.log("设置页停服确认、回执不明、跨页断开与重启续办通过");

  await context.close();
  assert.equal(external, 0);
  assert.equal(diagnostic, false);
  assert.equal(failures, 0);
  console.log(
    "合成任务签收、逐项取消、关页重连、整批停止、刷新定位与强停恢复通过",
  );

  // 词表各用例独立启动实例。先用掉主实例的两分钟配对码并完成其检查，
  // 避免先等待整套词表流程导致首次登录时票据已到期。
  stage = "隔离词表工作台";
  await checkIME(browser, executable);
  stage = "本机 HTTPS 工作台与 Go 接手";
  await checkDeepSeek(browser);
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
    await rm(profile, { recursive: true, force: true });
    await rm(backupRoot, { recursive: true, force: true });
  }
}
