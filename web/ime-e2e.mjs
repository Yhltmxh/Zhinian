/** 只在无头 Chromium 和临时数据根内填合成词条，不操作系统输入法。 */
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm, readdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { chromium } from "playwright";

const field = (page, name) => page.getByLabel(name, { exact: true });
const button = (page, name) => page.getByRole("button", { name, exact: true });

/** 复用 full 的浏览器，每轮单独建立临时资料与配置区，退出前先停止子进程。 */
export async function checkIME(browser, executable) {
  const dir = await mkdtemp(join(tmpdir(), "知年词表-"));
  const root = join(dir, "data");
  const context = await browser.newContext({
    serviceWorkers: "block",
    locale: "zh-CN",
  });
  let stage = "配对",
    bad = false;
  const child = spawn(executable, ["-data", root, "-no-browser"], {
    cwd: dir,
    stdio: ["ignore", "pipe", "pipe"],
    env: {
      HOME: dir,
      USERPROFILE: dir,
      LOCALAPPDATA: dir,
      TEMP: dir,
      TMP: dir,
      SystemRoot: process.env.SystemRoot,
    },
  });
  const done = once(child, "exit");
  const lines = createInterface({ input: child.stdout })[
    Symbol.asyncIterator
  ]();
  child.stderr.on("data", () => {
    bad = true;
  });
  try {
    const base = /^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/.exec(
      (await lines.next()).value,
    )?.[1];
    const pin = /^配对码 ([A-Z2-7]{8})$/.exec((await lines.next()).value)?.[1];
    assert.ok(base && pin);
    let previews = 0,
      approvals = 0;
    await context.route("**/*", (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== base) {
        bad = true;
        return route.abort();
      }
      if (u.pathname === "/api/ime/preview") previews++;
      if (u.pathname === "/api/ime/prepare") approvals++;
      return route.continue();
    });
    const page = await context.newPage();
    page.setDefaultTimeout(4000);
    page.on("pageerror", () => {
      bad = true;
    });
    await page.goto(base);
    await field(page, "配对码").fill(pin);
    await button(page, "进入工作台").click();
    stage = "进入词表";
    await page.getByRole("link", { name: "词表", exact: true }).click();
    await page.getByRole("heading", { name: "输入法词表" }).waitFor();
    stage = "键盘录入和缺音节定位";
    await field(page, "词语").fill("知年");
    await field(page, "拼音").fill("zhi");
    await field(page, "拼音").press("Enter");
    const preview = button(page, "允许临时接收并预览");
    await preview.click();
    await page
      .getByText(/每个汉字填写一个音节/)
      .first()
      .waitFor();
    // 错误行可能原本被筛掉，等 React 还原行后再核对焦点。
    await field(page, "第 1 行拼音").and(page.locator(":focus")).waitFor();
    assert.equal(
      await field(page, "第 1 行拼音").evaluate(
        (e) => e === document.activeElement,
      ),
      true,
    );
    await field(page, "第 1 行拼音").fill("zhi nian");
    await preview.click();
    await page.locator("pre").filter({ hasText: "知年" }).waitFor();
    assert.equal(previews, 2);
    stage = "连击与长按不重复接收";
    await preview.dispatchEvent("click", { detail: 2 });
    assert.equal(
      await preview.evaluate((btn) =>
        btn.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: "Enter",
            bubbles: true,
            cancelable: true,
            repeat: true,
          }),
        ),
      ),
      false,
    );
    assert.deepEqual([approvals, previews], [2, 2]);
    stage = "筛选、排除和重新启用";
    await field(page, "词语").fill("知年青湖");
    await field(page, "拼音").fill("zhi nian qing hu");
    await button(page, "添加词条").click();
    assert.equal(await page.locator("pre").count(), 0);
    await field(page, "搜索词条").fill("qing");
    await button(page, "排除筛选结果").click();
    await field(page, "搜索词条").fill("");
    assert.equal(await field(page, "选用第 1 行").isChecked(), true);
    assert.equal(await field(page, "选用第 2 行").isChecked(), false);
    await preview.click();
    await page.locator("pre").filter({ hasText: "知年" }).waitFor();
    assert.equal(
      await page.locator("pre").filter({ hasText: "青湖" }).count(),
      0,
    );
    await field(page, "选用第 2 行").check();
    await page.setViewportSize({ width: 320, height: 760 });
    await preview.click();
    await page.locator("pre").filter({ hasText: "青湖" }).waitFor();
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    assert.deepEqual(
      await page.evaluate(() => [
        localStorage.length,
        sessionStorage.length,
        document.cookie,
      ]),
      [0, 0, ""],
    );
    assert.ok(!(await readdir(join(root, "private"))).includes("ime"));
    stage = "临时接收到期";
    await page.route(
      "**/api/ime/preview",
      async (route) => {
        const response = await route.fetch();
        const data = await response.json();
        data.expires = new Date(Date.now() + 1000).toISOString();
        await route.fulfill({ response, json: data });
      },
      { times: 1 },
    );
    await preview.click();
    await page.getByText(/临时预览已到期/).waitFor({ timeout: 2500 });
    assert.equal(await page.locator("pre").count(), 0);
    assert.equal(await field(page, "第 1 行词语").inputValue(), "知年");
    stage = "切换短语并保留各表未完成的输入";
    const phrases = button(page, "快捷短语");
    const words = button(page, "个人词库");
    await field(page, "搜索词条").fill("qing");
    await field(page, "词语").fill("待填");
    await phrases.click();
    await field(page, "短语").fill("中文和 English!");
    await field(page, "短码").fill("zncs");
    await field(page, "短码").press("Enter");
    assert.ok(await preview.isDisabled());
    await field(page, "短语").fill("换行\n#@/db_type");
    await field(page, "短码").fill("z");
    await words.click();
    assert.equal(await field(page, "搜索词条").inputValue(), "qing");
    assert.equal(await field(page, "词语").inputValue(), "待填");
    await field(page, "搜索词条").fill("");
    await field(page, "词语").fill("");
    await phrases.click();
    assert.equal(await field(page, "短码").inputValue(), "z");
    await button(page, "添加短语").click();
    await words.click();
    await preview.click();
    await field(page, "第 4 行短语").and(page.locator(":focus")).waitFor();
    const text = "<img src='https://example.invalid/'> 仅作文本";
    await field(page, "第 4 行短语").fill(text);
    await preview.click();
    await field(page, "第 4 行短码").and(page.locator(":focus")).waitFor();
    await field(page, "第 4 行短码").fill("zncs");
    stage = "同码定位、纯文本和两表独立预览";
    await preview.click();
    await page.getByText(/第 4 行与第 3 行短码相同/).waitFor();
    await button(page, "定位第 3 行").click();
    await field(page, "第 3 行短码").and(page.locator(":focus")).waitFor();
    assert.equal(await page.locator("img").count(), 0);
    const outputs = await page.locator("pre").allTextContents();
    assert.equal(outputs.length, 2);
    assert.ok(outputs[0].includes("知年") && !outputs[0].includes("English"));
    assert.ok(
      outputs[1].includes(text + "\tzncs\t1\n") && !outputs[1].includes("知年"),
    );
    await field(page, "搜索短语").fill("img");
    await button(page, "排除筛选结果").click();
    await preview.click();
    await page.locator("pre").filter({ hasText: "English" }).waitFor();
    assert.equal(await page.getByText(/短码相同/).count(), 0);
    assert.equal(
      await page.locator("pre").filter({ hasText: "<img" }).count(),
      0,
    );
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    await words.click();
    assert.equal(await field(page, "选用第 2 行").isChecked(), true);
    await phrases.click();
    assert.equal(await field(page, "搜索短语").inputValue(), "img");
    await words.click();
    stage = "表外拼写、重复、跨表重码与空表";
    await field(page, "第 1 行词语").fill("攻略");
    await field(page, "第 1 行拼音").fill("gong lue");
    await preview.click();
    await page
      .getByText(/字表没有这个音节/)
      .first()
      .waitFor();
    await field(page, "第 1 行拼音").fill("gong lve");
    await field(page, "词语").fill("攻略");
    await field(page, "拼音").fill("gong lve");
    await button(page, "添加词条").click();
    await preview.click();
    await page
      .getByText(/与第 1 行完全重复/)
      .first()
      .waitFor();
    await field(page, "选用第 5 行").uncheck();
    await phrases.click();
    await field(page, "搜索短语").fill("");
    await field(page, "第 3 行短码").fill("gonglve");
    await preview.click();
    await page.getByText(/短码与连续拼音相同/).waitFor();
    await button(page, "排除筛选结果").click();
    await preview.click();
    await page.getByText(/快捷短语将为空表/).waitFor();
    await words.click();
    await button(page, "排除筛选结果").click();
    await preview.click();
    await page.getByText(/两表都为空/).waitFor();
    stage = "离开前保留草稿";
    page.once("dialog", (dialog) => dialog.dismiss());
    await page.getByRole("link", { name: "设置", exact: true }).click();
    await page.waitForURL("**/#ime");
    assert.equal(await field(page, "第 1 行词语").inputValue(), "攻略");
    assert.equal(bad, false);
    console.log(
      "词表临时接收、改音、短码、筛选、排除、重选、冲突定位、窄窗及离页保护通过",
    );
  } catch (e) {
    console.error("词表浏览器检查失败", stage, e.name);
    throw new Error("词表交互未通过");
  } finally {
    await context.close();
    if (child.exitCode === null) child.kill("SIGINT");
    const timeout = setTimeout(() => child.kill("SIGKILL"), 8000);
    try {
      await done;
    } finally {
      clearTimeout(timeout);
      await rm(dir, { recursive: true, force: true });
    }
  }
}

if (import.meta.main) {
  const browser = await chromium.launch();
  try {
    await checkIME(browser, resolve(process.argv[2]));
  } finally {
    await browser.close();
  }
}
