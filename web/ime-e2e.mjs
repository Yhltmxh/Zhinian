/** 只在无头 Chromium 和临时数据根内填合成词条，不操作系统输入法。 */
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdir, mkdtemp, rm, readdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { chromium } from "playwright";
import { checkNotes } from "./ime-note-e2e.mjs";
import {
  checkExportJobs,
  checkPublication,
  checkExportRecovery,
} from "./ime-export-e2e.mjs";

const field = (page, name) => page.getByLabel(name, { exact: true });
const button = (page, name) => page.getByRole("button", { name, exact: true });

/** 复用 full 的浏览器，每轮单独建立临时资料与配置区，退出前先停止子进程。 */
export async function checkIME(browser, executable) {
  await checkNotes(browser, executable);
  const dir = await mkdtemp(join(tmpdir(), "知年词表-"));
  const root = join(dir, "data");
  const exportRoot = join(dir, "合成发布");
  await mkdir(exportRoot);
  const context = await browser.newContext({
    serviceWorkers: "block",
    locale: "zh-CN",
  });
  let stage = "配对",
    bad = false;
  const child = spawn(
    executable,
    ["-data", root, "-no-browser", "-ime-export", exportRoot],
    {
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
    },
  );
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
    stage = "词表消息和任务";
    await checkExportJobs(page, base);
    stage = "进入词表";
    await page.getByRole("link", { name: "词表", exact: true }).click();
    await page.getByRole("heading", { name: "输入法词表" }).waitFor();
    stage = "键盘录入和缺音节定位";
    await field(page, "词语").fill("知年");
    await field(page, "拼音").fill("zhi");
    await field(page, "拼音").press("Enter");
    const preview = button(page, "允许临时接收并预览");
    // 权限先到，历史核对晚到。撤下的节点重新挂载后焦点仍须回到错误行。
    await page.route(
      "**/api/ime/history",
      async (route) => {
        const response = await route.fetch();
        await new Promise((resolve) => setTimeout(resolve, 220));
        await route.fulfill({ response });
      },
      { times: 1 },
    );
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
    await field(page, "短语").fill("中文和 English!" + "合成短语".repeat(58));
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
    const text =
      "<img src='https://example.invalid/'> 仅作文本" + "排除".repeat(102);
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
    stage = "明确保存与独立读权";
    await field(page, "选用第 1 行").check();
    await phrases.click();
    await field(page, "选用第 3 行").check();
    await preview.click();
    const save = button(page, "允许保存为第 1 版");
    await save.waitFor();
    assert.equal(await save.isDisabled(), true);
    await field(page, "保留已核对的短码冲突").check();
    await save.click();
    await page.getByText(/已保存第 1 版/).waitFor();
    assert.equal(await page.locator("pre").count(), 0);
    assert.equal(await page.locator("textarea").count(), 0);
    await button(page, "允许读取并打开第 1 版").click();
    await field(page, "第 1 行词语").waitFor();
    assert.equal(await field(page, "第 1 行词语").inputValue(), "攻略");
    assert.equal(await field(page, "选用第 2 行").isChecked(), false);
    await phrases.click();
    assert.equal(await field(page, "第 3 行短码").inputValue(), "gonglve");
    assert.equal(await field(page, "选用第 4 行").isChecked(), false);
    await field(page, "第 3 行短码").fill("zncs");
    await preview.click();
    await button(page, "允许保存为第 2 版").click();
    await page.getByText(/已保存第 2 版/).waitFor();
    await button(page, "允许读取并打开第 2 版").click();
    await field(page, "第 1 行词语").fill("维护");
    await field(page, "第 1 行拼音").fill("wei hu");
    stage = "只对照保存版本，保留未保存编辑";
    await page.getByText("比较保存版", { exact: true }).click();
    assert.equal(await field(page, "比较起点").inputValue(), "1");
    await button(page, "比较到第 2 版").click();
    const differences = page.locator(".ime-diff");
    await differences.getByText(/新增 0.*修改 1.*移除 0.*未变 1/).waitFor();
    await differences.getByText(/修改前.*gonglve/).waitFor();
    await differences.getByText(/修改后.*zncs/).waitFor();
    assert.equal(
      await differences.getByText(/维护|example.invalid/).count(),
      0,
    );
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    stage = "查看旧版保留当前版编辑";
    await field(page, "历史版本").selectOption("1");
    assert.equal(await differences.count(), 0);
    await button(page, "打开第 1 版").click();
    await page.locator("pre").filter({ hasText: "gonglve" }).waitFor();
    const exclusions = page.locator(".ime-excluded");
    const hasOldExclusions = (await exclusions.count()) === 1;
    if (hasOldExclusions) {
      await exclusions.locator("summary").click();
      await exclusions
        .getByText(/第 2 行.*知年青湖.*zhi nian qing hu/)
        .waitFor();
      await exclusions.getByText(/第 4 行.*example.invalid.*zncs/).waitFor();
      assert.ok(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      );
    }
    await button(page, "返回编辑").click();
    assert.equal(await field(page, "第 1 行词语").inputValue(), "维护");
    assert.equal(await field(page, "第 1 行拼音").inputValue(), "wei hu");
    assert.deepEqual(
      await page.evaluate(() => [
        localStorage.length,
        sessionStorage.length,
        document.cookie,
      ]),
      [0, 0, ""],
    );
    stage = "实际导出、核对口径和回退";
    const receipts = await checkPublication(page, base, exportRoot);
    assert.equal(await field(page, "第 1 行词语").inputValue(), "维护");
    stage = "同版重开先确认，再还原保存的整版";
    await field(page, "历史版本").selectOption("2");
    page.once("dialog", (d) => d.dismiss());
    await button(page, "打开第 2 版").click();
    assert.equal(await field(page, "第 1 行词语").inputValue(), "维护");
    page.once("dialog", (d) => d.accept());
    await button(page, "打开第 2 版").click();
    await page.waitForFunction(
      () => document.getElementById("ime-1-text")?.value === "攻略",
    );
    assert.equal(await page.getByText(/未保存 · 仅本页/).count(), 0);
    stage = "配对另一页并发编辑";
    const other = await context.newPage();
    other.setDefaultTimeout(5500);
    await other.goto(base);
    await button(other, "获取新配对码").click();
    await other.getByText(/新配对码已显示/).waitFor();
    const second = /^配对码 ([A-Z2-7]{8})$/.exec(
      (await lines.next()).value,
    )?.[1];
    assert.ok(second);
    await field(other, "配对码").fill(second);
    await button(other, "进入工作台").click();
    await other.getByRole("link", { name: "词表", exact: true }).click();
    await button(other, "打开第 2 版").click();
    await field(other, "第 1 行词语").fill("周报");
    await field(other, "第 1 行拼音").fill("zhou bao");
    await field(page, "第 1 行词语").fill("维护");
    await field(page, "第 1 行拼音").fill("wei hu");
    await button(other, "允许临时接收并预览").click();
    await button(other, "允许保存为第 3 版").click();
    await other.getByText(/已保存第 3 版/).waitFor();
    await page.getByText(/当前修订已变化/).waitFor();
    assert.ok(await preview.isDisabled());
    assert.equal(await field(page, "第 1 行词语").inputValue(), "维护");
    stage = "比较授权保持选择，跨页撤权撤下结果";
    await field(page, "历史版本").selectOption("3");
    await page.getByText("比较保存版", { exact: true }).click();
    await field(page, "比较起点").selectOption("1");
    await button(page, "允许读取第 3 版").click();
    await button(page, "比较到第 3 版").waitFor();
    assert.equal(await field(page, "比较起点").inputValue(), "1");
    await button(page, "比较到第 3 版").click();
    await differences.getByText(/修改 2/).waitFor();
    stage = "收起比较后不把旧版差异错放在默认起点";
    const toggleCompare = page.getByText("比较保存版", { exact: true });
    await toggleCompare.click();
    await differences.waitFor({ state: "detached" });
    await toggleCompare.click();
    assert.equal(await field(page, "比较起点").inputValue(), "1");
    // 让后台先生成响应再收起面板，验证已在途的差异也不能回填。
    const arrived = Promise.withResolvers(),
      release = Promise.withResolvers();
    await page.route(
      "**/api/ime/compare",
      async (route) => {
        const response = await route.fetch();
        arrived.resolve();
        await release.promise;
        await route.fulfill({ response });
      },
      { times: 1 },
    );
    await button(page, "比较到第 3 版").click();
    const deadline = setTimeout(
      () => arrived.reject(new Error("等待比较响应超时")),
      4500,
    );
    try {
      await arrived.promise;
    } finally {
      clearTimeout(deadline);
    }
    const aborted = page.waitForEvent("requestfailed", {
      predicate: (r) => new URL(r.url()).pathname === "/api/ime/compare",
      timeout: 4500,
    });
    await toggleCompare.click();
    await page.locator(".ime-compare:not([open])").waitFor();
    release.resolve();
    await aborted;
    await toggleCompare.click();
    await page.waitForFunction(
      () => !document.querySelector(".ime-compare select")?.disabled,
    );
    assert.equal(await field(page, "比较起点").inputValue(), "1");
    assert.equal(await differences.count(), 0);
    await field(page, "比较起点").selectOption("2");
    assert.equal(await differences.count(), 0);
    await button(page, "比较到第 3 版").click();
    await differences.getByText(/修改 1/).waitFor();
    stage = "设置页逐版撤权与丢弃失权草稿";
    await other.getByRole("link", { name: "设置", exact: true }).click();
    const read = other
      .getByRole("listitem")
      .filter({ hasText: "本机阅读 · 输入法词表 · 第 2 版" });
    await read.getByRole("button", { name: /撤销本机阅读/ }).click();
    const warnsBackup =
      (await read.getByText(/未完成的备份可能因撤权而停止/).count()) === 1;
    await button(other, "确认撤销").click();
    await page.getByText(/原版阅读许可已失效/).waitFor();
    assert.equal(await page.locator("textarea,pre,.ime-diff").count(), 0);
    await field(page, "历史版本").selectOption("2");
    await button(page, "允许读取并打开第 2 版").waitFor();
    stage = "单独选空表，取消重建释放预览";
    await field(page, "历史版本").selectOption("1");
    const rebuild = page.getByText("重建词表", { exact: true });
    await rebuild.click();
    page.once("dialog", (dialog) => dialog.accept());
    await button(page, "从空表重建").click();
    await page.getByText(/正在从空表重建/).waitFor();
    assert.equal(await field(page, "第 1 行词语").count(), 0);
    await preview.click();
    await page.getByText(/两表都为空/).waitFor();
    let warnsImpact = false;
    page.once("dialog", (dialog) => {
      warnsImpact = /撤回.*接收.*备份/.test(dialog.message());
      return dialog.accept();
    });
    await button(page, "取消重建").click();
    await page.getByText(/已取消重建/).waitFor();
    await page.getByText(/当前版本 · 第 3 版/).waitFor();
    assert.equal(await page.locator("textarea,pre").count(), 0);
    for (const path of ["preview", "prepare", "switch", "edit", "open"]) {
      stage = "重建响应丢失仍撤销本批接收 · " + path;
      await rebuild.click();
      page.once("dialog", (dialog) => dialog.accept());
      await button(page, "从空表重建").click();
      let owned = "",
        revoked = "";
      const held = Promise.withResolvers();
      // 后台已经处理，页面收到的只有损坏回执，仍需由原命令认领本批。
      await page.route(
        "**/api/ime/" +
          (["switch", "open"].includes(path)
            ? "preview"
            : path === "edit"
              ? "prepare"
              : path),
        async (route) => {
          const response = await route.fetch();
          const value = await response.json();
          owned =
            path === "prepare" || path === "edit" ? value.id : value.grant;
          if (path === "edit") {
            await held.promise;
          }
          if (path === "switch" || path === "open")
            await route.fulfill({ response });
          else await route.fulfill({ response, json: {} });
        },
        { times: 1 },
      );
      await page.route(
        "**/api/permissions/revoke",
        async (route) => {
          const response = await route.fetch();
          if (response.ok()) revoked = route.request().postDataJSON().grant;
          await route.fulfill({ response });
        },
        { times: 1 },
      );
      await preview.click();
      if (path === "edit") {
        // 接收已经获准，用户编辑先打断回执，不能仅凭缓存里的权限判断已取消。
        const end = Date.now() + 4000;
        while (!owned && Date.now() < end)
          await new Promise((resolve) => setTimeout(resolve, 20));
        assert.ok(owned);
        await field(page, "词语").fill("手填");
        held.resolve();
      } else if (path === "open") {
        await page.getByText(/两表都为空/).waitFor();
        await field(page, "历史版本").selectOption("3");
        page.once("dialog", (dialog) => dialog.accept());
        await button(page, "打开第 3 版").click();
        await field(page, "第 1 行词语").waitFor();
        assert.ok(owned && revoked === owned);
        continue;
      } else if (path === "switch") {
        await page.getByText(/两表都为空/).waitFor();
        await rebuild.click();
        page.once("dialog", (dialog) => dialog.accept());
        await button(page, "从空表重建").click();
      } else await page.locator(".ime-editor [role=alert]").waitFor();
      page.once("dialog", (dialog) => dialog.accept());
      await button(page, "取消重建").click();
      await page.getByText(/已取消重建/).waitFor();
      await page.getByText(/当前版本 · 第 3 版/).waitFor();
      assert.ok(owned && revoked === owned);
    }
    stage = "重建先确认丢弃草稿，保留旧版行和独立读权";
    await field(page, "历史版本").selectOption("3");
    await button(page, "打开第 3 版").click();
    await field(page, "第 1 行词语").fill("未保存");
    await field(page, "历史版本").selectOption("1");
    await rebuild.click();
    page.once("dialog", (dialog) => dialog.dismiss());
    await button(page, "从第 1 版重建").click();
    assert.equal(await field(page, "第 1 行词语").inputValue(), "未保存");
    page.once("dialog", (dialog) => dialog.accept());
    await button(page, "从第 1 版重建").click();
    await page.getByText(/正在从第 1 版重建/).waitFor();
    assert.equal(await field(page, "第 1 行词语").inputValue(), "攻略");
    assert.equal(await field(page, "选用第 2 行").isChecked(), false);
    await preview.click();
    await field(page, "保留已核对的短码冲突").check();
    await button(page, "允许重建并保存为第 4 版").click();
    await page.getByText(/已保存第 4 版/).waitFor();
    assert.match(
      await field(page, "历史版本").locator("option:checked").textContent(),
      /重建/,
    );
    await field(page, "历史版本").selectOption("2");
    await button(page, "允许读取并打开第 2 版").waitFor();
    stage = "换稿等待时新来源失权，保留手填内容";
    await field(page, "历史版本").selectOption("3");
    await rebuild.click();
    page.once("dialog", (dialog) => dialog.accept());
    await button(page, "从空表重建").click();
    await field(page, "词语").fill("青湖");
    await field(page, "拼音").fill("qing hu");
    await button(page, "添加词条").click();
    await preview.click();
    await page.locator("pre").filter({ hasText: "青湖" }).waitFor();
    await rebuild.click();
    // 在第一页等撤回旧接收的回执时，第二页撤销即将打开的来源，强制重新核权。
    const accepted = Promise.withResolvers(),
      resume = Promise.withResolvers();
    await page.route(
      "**/api/permissions/revoke",
      async (route) => {
        const response = await route.fetch();
        accepted.resolve(response.ok());
        await resume.promise;
        await route.fulfill({ response });
      },
      { times: 1 },
    );
    page.once("dialog", (dialog) => dialog.accept());
    await button(page, "从第 3 版重建").click();
    const limit = setTimeout(
      () => accepted.reject(new Error("没有撤回重建接收")),
      4500,
    );
    try {
      assert.ok(await accepted.promise);
      // 第一页尚未广播新的权限修订，第二页要先重新进入设置以获取最新授权。
      await other.getByRole("link", { name: "词表", exact: true }).click();
      await other.getByRole("link", { name: "设置", exact: true }).click();
      const current = other
        .getByRole("listitem")
        .filter({ hasText: "本机阅读 · 输入法词表 · 第 3 版" });
      await current.getByRole("button", { name: /撤销本机阅读/ }).click();
      await button(other, "确认撤销").click();
      await button(page, "允许读取并打开第 3 版").waitFor();
    } finally {
      clearTimeout(limit);
      resume.resolve();
    }
    await page.waitForFunction(
      () => document.querySelector(".ime-versions select")?.disabled === false,
    );
    assert.equal(await field(page, "第 1 行词语").inputValue(), "青湖");
    await page.getByText(/正在从空表重建/).waitFor();
    page.once("dialog", (dialog) => dialog.accept());
    await button(page, "取消重建").click();
    await page.getByText(/已取消重建/).waitFor();
    stage = "历史排除行可核对，撤权提示含备份影响";
    assert.deepEqual(
      [hasOldExclusions, warnsBackup, warnsImpact],
      [true, true, true],
    );
    stage = "核对重建目标、撤权和跨页签收";
    await checkExportRecovery(page, other, base, exportRoot, receipts);
    assert.equal(bad, false);
    console.log(
      "词表临时接收、改音、短码、筛选、排除、重选、冲突定位、窄窗、离页保护、导出、回退与查回通过",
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
