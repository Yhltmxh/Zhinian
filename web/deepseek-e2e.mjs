/** 以工作台实际点击签收。只在隔离目录观察合成内容，诊断限于阶段、行号和计数。 */
import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import { join } from "node:path";
import { chromium } from "playwright";
import { withSample, withTestProgram } from "./deepseek-trial.mjs";
import { firstVersion, begin, signAndRead } from "./ime-note-e2e.mjs";

const role = (page, type, name) => page.getByRole(type, { name, exact: true });
const button = (p, s) => role(p, "button", s);
const link = (p, s) => role(p, "link", s);
const label = (p, s) => p.getByLabel(s, { exact: true });
const region = (p, s) => role(p, "region", s);
const preview = (p) => button(p, "允许接收并预览");
const ask = (p) => label(p, "本轮输入");
const answer = (p, text) =>
  region(p, "当前会话").getByText(text, { exact: true });
const walk = "本次活动 A 是步行，B 是骑车。请只回复收到";
const askB = "刚才的 B 是什么？";
const ride = "B 是骑车，A 是步行。";
const goQuestion = "合成路线里，甲是轮船，乙是缆车。";
const goReply = "已记下这两种交通方式。";
const goNext = "乙是怎么走的？";
const goLast = "乙乘缆车。";
const testKey = "ZHINIAN-OFFLINE-3C.synthetic-form-only";
const rotatedKey = testKey + "-replacement";
const customKey = testKey + "x".repeat(200);
const prohibited =
  /ZHINIAN-OFFLINE-|Bearer |NEVER_KEEP_TRACE|reasoning_content|Authorization|合成正文标记/iu;
const sensitive =
  /知年评估|重庆|PostgreSQL|内部样本|znpg|pgdb|骑车|轮船|缆车|合成全局|合成词典/u;

// 同源以外全部拦截。短码只在当前配对使用，断言失败不打印响应和原文。
async function workbench(browser, launch, sample, run, n = 1) {
  const service = sample.startsWith("service-");
  return launch(sample, async (driver) => {
    let phase = "配对",
      bad = false;
    const step = (name) => {
      phase = name;
    };
    const context = await browser.newContext({
      locale: "zh-CN",
      serviceWorkers: "block",
    });
    const posts = [],
      errors = [],
      inspections = [],
      inspected = new WeakSet();
    function inspect(raw) {
      if (prohibited.test(raw) || sensitive.test(raw) || raw.includes(root))
        bad = true;
    }
    const { base, pin, counts, root } = driver;
    const count = async (expected) =>
      assert.deepEqual(await counts(), [expected, expected, expected]);
    try {
      await context.route("**/*", (route) => {
        const r = route.request();
        const u = new URL(r.url());
        if (u.origin !== base) {
          bad = true;
          return route.abort();
        }
        return route.continue();
      });
      // 页面为模拟回执丢失单独拦截请求时，仍应从浏览器实际发出的请求计数。
      context.on("request", (r) => {
        const u = new URL(r.url());
        if (prohibited.test(u.href)) bad = true;
        if (r.method() === "POST") {
          posts.push(u.pathname);
          const raw = r.postData() ?? "";
          if (u.pathname === "/api/settings/model-key") {
            const { key, ...rest } = r.postDataJSON();
            if (
              !service ||
              u.origin !== base ||
              (key !== testKey &&
                key !== rotatedKey &&
                !(sample.startsWith("service-custom-") && key === customKey)) ||
              !rest.live ||
              rest.action !== "protect" ||
              prohibited.test(JSON.stringify(rest))
            )
              bad = true;
          } else if (prohibited.test(raw)) bad = true;

          if (
            service &&
            (u.pathname === "/api/chat/send" ||
              u.pathname === "/api/ime/model-jobs")
          ) {
            const command = r.postDataJSON();
            if (
              command?.charge !== true ||
              command?.dispatch !== true ||
              command?.stage !== true ||
              "target" in command ||
              "credential" in command
            )
              bad = true;
          }
          if (
            service &&
            u.pathname === "/api/settings/credentials" &&
            r.postDataJSON()?.live !== true
          )
            bad = true;
          if (
            u.pathname === "/api/chat/send" &&
            /知年评估|znpg|focus|合成编号|内部样本|PostgreSQL/u.test(raw)
          )
            bad = true;
          if (u.pathname === "/api/ime/model-jobs" && sensitive.test(raw))
            bad = true;
        }
      });
      await context.addInitScript(() => {
        const send = BroadcastChannel.prototype.postMessage;
        BroadcastChannel.prototype.postMessage = function (message) {
          if (message !== "refresh") window.badSignal = true;
          return send.call(this, message);
        };
      });
      context.on("response", (response) => {
        const path = new URL(response.url()).pathname;
        if (!path.startsWith("/api/")) return;
        if (!response.ok()) errors.push(response.status());
        if (inspected.has(response.request())) return;
        if (response.ok() && path === "/api/settings/models") {
          inspections.push(
            response.text().then(
              (raw) => {
                if (prohibited.test(raw)) bad = true;
              },
              () => {
                if (
                  !response.request().failure() &&
                  !response.frame().page().isClosed()
                )
                  bad = true;
              },
            ),
          );
          return;
        }
        if (
          response.ok() &&
          !/^\/api\/(messages|settings\/(?:credentials|model-key)|chat\/(?:jobs|sessions)|ime\/model-jobs|jobs)$/u.test(
            path,
          )
        )
          return;
        inspections.push(
          response.text().then(inspect, () => {
            if (
              !response.request().failure() &&
              !response.frame().page().isClosed()
            )
              bad = true;
          }),
        );
      });
      let next = 0,
        renewed = "";
      async function pair(again = false) {
        const page = await context.newPage();
        page.setDefaultTimeout(10000);
        page.on("pageerror", () => {
          bad = true;
        });
        page.on("console", (m) => {
          if (
            prohibited.test(m.text()) ||
            sensitive.test(m.text()) ||
            m.text().includes(root)
          )
            bad = true;
        });
        await page.goto(base);
        if (again) {
          await page.waitForTimeout(Math.max(0, next - Date.now()));
          await button(page, "获取新配对码").click();
          await page.getByText(/新配对码已显示/u).waitFor();
          next = Date.now() + 5100;
        }
        const code = await pin((value) => {
          renewed = value;
        });
        if (again) assert.ok(renewed === code);
        await label(page, "配对码").fill(code);
        await button(page, "进入工作台").click();
        await link(page, "对话").waitFor();
        return page;
      }
      const result = await run({
        ...driver,
        service,
        custom: sample.startsWith("service-custom-"),
        step,
        count,
        pair,
        page: await pair(),
        posts,
        // 延迟旧提交时直接检查实际拒绝回包。再原样交付页面，避免第二次读取同一请求流。
        async deliver(route) {
          const res = await route.fetch({ maxRedirects: 0, timeout: 5000 });
          inspect(await res.text());
          inspected.add(route.request());
          await route.fulfill({ response: res });
          return res.status();
        },
      });
      step("Go 重查本机结果、用量与独立发布");
      await driver.verify();
      await count(n);
      step("日志、跨页广播、浏览器存储和两代暂存");
      for (const p of context.pages()) {
        assert.ok(
          await p.evaluate(
            async () =>
              !window.badSignal &&
              !localStorage.length &&
              !sessionStorage.length &&
              !(await indexedDB.databases()).length &&
              !(await caches.keys()).length,
          ),
        );
        assert.ok(!prohibited.test(await p.locator("body").innerText()));
      }
      step("核对接口响应");
      const finished = Promise.withResolvers();
      const limit = setTimeout(
        () => finished.reject(new Error("响应读取未结束")),
        5000,
      );
      try {
        await Promise.race([Promise.all(inspections), finished.promise]);
      } finally {
        clearTimeout(limit);
      }
      assert.ok(!bad);
      step("静态文件");
      await verifyFiles(root);
      return result;
    } catch (e) {
      const line = /deepseek-e2e\.mjs:(\d+):/u.exec(e.stack ?? "")?.[1];
      console.error(
        "本机联测失败",
        sample,
        phase,
        e.name,
        line ?? "",
        errors.slice(-3),
      );
      throw new Error("本机工作台检查未通过");
    } finally {
      await context.close();
    }
  });
}

async function verifyFiles(root) {
  const path = join(root, "data", "private");
  for (const file of await readdir(path, {
    recursive: true,
    withFileTypes: true,
  })) {
    if (!file.isFile()) continue;
    const bytes = await readFile(join(file.parentPath, file.name));
    const raw = bytes.toString("utf8");
    assert.ok(!prohibited.test(raw));
    if (
      /[/\\](attempts|backups|messages|model-jobs|chat-jobs)[/\\]?/u.test(
        file.parentPath,
      )
    ) {
      // 两类签收必须固定接收方。只在配置的别名字段承认本次合成账号，其他位置仍逐字检查。
      const check = /[/\\](model-jobs|chat-jobs)[/\\]/u.test(file.parentPath)
        ? raw.replaceAll(/"account":"合成(?:全局|词典)"/gu, "")
        : raw;
      assert.ok(!sensitive.test(check));
      assert.ok(!raw.includes('"response":'));
    }
  }
}

async function saveForm(
  { page, linuxFixture, step, count },
  where,
  replace = false,
  input = testKey,
) {
  step("在 React 遮蔽输入框录入合成值，不允许启用临时模式");
  const field = label(where, "API Key");
  assert.equal(await field.getAttribute("type"), "password");
  assert.equal(await field.inputValue(), "");
  assert.equal(await field.getAttribute("autocomplete"), "off");
  await field.fill(replace ? rotatedKey : input);
  const submitted = page.waitForResponse(
    (r) => new URL(r.url()).pathname === "/api/settings/model-key",
  );
  await button(where, replace ? "保存更换" : "保存到本机").click();
  assert.equal(
    (await submitted).status(),
    process.platform === "win32" ? 200 : 409,
  );
  if (process.platform === "linux") {
    await page
      .getByText(/当前用户保护失败/u)
      .first()
      .waitFor();
    assert.ok((await field.count()) === 0 || !(await field.inputValue()));
    await count(0);
    await linuxFixture();
  }
  await count(0);
}

async function settings(
  { page, step, count, service, linuxFixture, custom, posts },
  dictionary = false,
  existing = false,
) {
  step("配置普通和词典选项，零请求");
  await link(page, "设置").click();
  const s = region(page, "模型 API 设置");
  await s
    .getByText(service ? /模型服务 · 本机配置/u : /离线验证 · 本机 HTTPS/u)
    .waitFor();
  if (service) {
    assert.ok((await s.innerText()).includes("平台可能计费"));
    await link(s, "计费说明").waitFor();
    await link(s, "开放平台服务协议").waitFor();
  }
  if (!existing) {
    await button(s, "编辑模型设置").click();
    const global = role(s, "group", "全局默认");
    await global.getByLabel("账号标识").fill("合成全局");
    assert.equal(
      await global.getByLabel("模型标识").inputValue(),
      "deepseek-flash",
    );
    if (dictionary && (!service || custom)) {
      await label(s, "词典使用专用设置").check();
      const group = role(s, "group", "词典专用");
      if (custom) {
        await button(group, "自定义服务商").click();
        await label(group, "服务商").fill("合成平台");
        await role(group, "textbox", "HTTPS 端点").fill(
          "https://api.synth.test:8443/v1/chat/completions",
        );
        await label(group, "模型标识").fill("sample/chat:1");
      } else {
        await group.getByLabel("模型标识").selectOption("deepseek-v4-pro");
      }
      await group.getByLabel("账号标识").fill("合成词典");
    }
    await button(s, "保存模型设置").click();
    await s.getByText(/已保存模型设置/u).waitFor();
  }
  const keys = region(page, service ? "模型服务凭据" : "本机合成凭据");
  const slot = region(
    keys,
    dictionary && (!service || custom) ? "词典专用" : "全局默认",
  );
  if (service) {
    assert.equal(await button(slot, "仅本次运行").count(), 0);
    if (!existing || process.platform !== "win32") {
      await slot.getByText("未配置", { exact: true }).waitFor();
      if (custom) {
        await region(keys, "全局默认")
          .getByText("未配置", { exact: true })
          .waitFor();
        step("词典与全局切换时只能显示一个密码框，切走清空草稿");
        const general = region(keys, "全局默认");
        await label(general, "API Key").fill(testKey);
        await button(slot, "设置 API Key").click();
        assert.equal(await keys.locator("input[type=password]").count(), 1);
        assert.equal(await label(slot, "API Key").inputValue(), "");
        await button(general, "设置 API Key").click();
        assert.equal(await label(general, "API Key").inputValue(), "");
        await button(slot, "设置 API Key").click();
        assert.ok(!posts.includes("/api/settings/model-key"));
      }
      await label(slot, "API Key").waitFor({ timeout: 3500 });
      await saveForm({ page, step, count, linuxFixture }, slot);
    }
    await slot
      .locator(".tag")
      .filter({
        hasText: process.platform === "win32" ? "已在本机保存" : "仅本次运行",
      })
      .waitFor();
  } else {
    await slot.getByText("未配置", { exact: true }).waitFor();
    await button(slot, "仅本次运行").click();
    await slot.locator(".tag").filter({ hasText: "仅本次运行" }).waitFor();
  }
  assert.equal(await button(keys, "在本机保存").count(), 0);
  assert.equal(await keys.locator("input,textarea").count(), 0);
  await count(0);
}

async function session(page, reopen = false, service = false) {
  await link(page, "对话").click();
  if (service) await button(page, "逐条预览").click();
  if (reopen) await page.getByRole("button", { name: /^打开会话 /u }).click();
  else {
    for (const [action, name] of [
      ["new", "新建并允许本机保存"],
      ["read", "允许读取并打开"],
    ]) {
      // 返回后不能再有手动入口的迟到回执把新草稿移到另一段会话。
      let locked = false;
      if (service)
        await page.route(
          "**/api/chat/" + action,
          async (route) => {
            const result = await route.fetch({ maxRedirects: 0 });
            locked = await button(page, "返回连续对话").isDisabled();
            await route.fulfill({ response: result });
          },
          { times: 1 },
        );
      await button(page, name).click();
      if (service) {
        await (
          action === "new" ? button(page, "允许读取并打开") : ask(page)
        ).waitFor();
        assert.ok(locked);
      }
    }
  }
  await ask(page).waitFor();
  await page
    .getByText(
      service ? "模型服务 · 逐次批准外发" : "离线验证 · 本机 HTTPS 接收端",
      { exact: true },
    )
    .waitFor();
  if (service) {
    const notice = await page.locator(".chat-sessions").innerText();
    assert.ok(!notice.includes("离线回答") && notice.includes("外发"));
  }
}

async function decision(p, stage, service = false, custom = false) {
  const provider = custom ? "合成平台" : "DeepSeek";
  const send = label(
    p,
    service
      ? `允许将预览内容发送到 ${provider} 一次`
      : "允许将预览内容发送到本机接收端一次",
  );
  const keep = label(p, "允许在本机暂存" + stage);
  const submit = button(
    p,
    service
      ? `批准本次并发送到 ${provider}`
      : stage === "本批词条建议"
        ? "批准并提交离线任务"
        : "批准并发送到本机",
  );
  await submit.waitFor();
  await p.getByText(/派发和本机暂存均截止于/u).waitFor();
  assert.ok(
    !(await send.isChecked()) &&
      !(await keep.isChecked()) &&
      (await submit.isDisabled()),
  );
  await keep.check();
  assert.ok(await submit.isDisabled());
  await keep.uncheck();
  await send.check();
  assert.ok(await submit.isDisabled());
  await keep.check();
  const charge = label(p, "我接受本次请求可能产生的平台费用");
  if (service) {
    assert.ok(!(await charge.isChecked()) && (await submit.isDisabled()));
    await charge.check();
    for (const item of [send, keep, charge]) {
      await item.uncheck();
      assert.ok(await submit.isDisabled());
      await item.check();
    }
  } else assert.equal(await charge.count(), 0);
  assert.ok(await submit.isEnabled());
  return submit;
}

async function checkScope(page, description) {
  const form = page.locator(".trial-consent");
  assert.ok(await form.getByText(description, { exact: true }).isVisible());
  assert.ok(
    await form.getByRole("button", { description, exact: true }).isVisible(),
  );
}

async function chatSubmit(c, text, selected = [], intent = false) {
  const { page, count, step } = c;
  step("本轮完整预览及逐项批准");
  await ask(page).fill(text);
  if (intent) await button(page, "请模型理解本句").click();
  if (selected.length) await label(page, "选第 1 轮作上文").check();
  await preview(page).click();
  const review = region(page, "本轮发送预览");
  await review.waitFor();
  assert.ok(
    (await review.innerText()).includes(
      intent ? "模板 intent-v3" : "模板 ask-v1",
    ),
  );
  const items = await review.locator("li p").allTextContents();
  assert.equal(items.length, selected.length + 2);
  assert.ok(items.slice(1).every((m, i) => m === [...selected, text][i]));
  assert.ok(!/知年评估|znpg|重庆|PostgreSQL/u.test(await review.innerText()));
  assert.ok(
    (await review.innerText()).includes(
      c.custom
        ? "sample/chat:1"
        : intent && !c.service
          ? "deepseek-v4-pro"
          : "deepseek-flash",
    ),
  );
  await count(0);
  const submit = await decision(
    page,
    intent ? "本句意图建议" : "本轮回答",
    c.service,
    c.custom,
  );
  if (intent) {
    assert.equal(
      await page
        .locator(".trial-consent")
        .getByText(/^共 \d+ 条消息，/u)
        .count(),
      0,
    );
  } else {
    await checkScope(
      page,
      selected.length
        ? "共 4 条消息，含第 1 轮完整问答。"
        : "共 2 条消息，不含上文。",
    );
  }
  await count(0);
  return submit;
}

// 用真实已签收的本机回执复核故障降级。读取失败不能变成“未接入服务”或恢复旧决定。
async function unavailableMode({ page, base, step, count }) {
  for (const [path, tab, where] of [
    ["/api/ime/model-jobs", "任务", ".model-jobs"],
    ["/api/settings/credentials", "设置", ".model-settings"],
    ["/api/chat/history", "对话", ".daily"],
  ]) {
    step("模式查询失败时不猜测" + tab + "的接收方");
    const url = base + path;
    await page.route(url, (r) =>
      r.fulfill({ status: 503, json: { error: "unavailable" } }),
    );
    await link(page, tab).click();
    const panel = page.locator(where);
    await panel.getByRole("alert").first().waitFor();
    assert.ok(
      !/仅本机模拟|隔离试用|离线|未连接模型服务|仅用合成材料/u.test(
        await panel.innerText(),
      ),
    );
    await page.unroute(url);
  }
  await count(1);
}

async function recheckHistory(c) {
  const { page, step, count } = c;
  const first = label(page, "选第 1 轮作上文");
  const cleared = page.getByRole("alert").filter({ hasText: "上文选择已清空" });
  const submit = await chatSubmit(c, askB, [walk, "收到"]);
  assert.equal(await cleared.count(), 0);
  step("已勾选的预览在页面隐藏后失效，保留问题并提示重选上文");
  // 无头浏览器切页时不一定隐藏原页。等旧控件撤下后再恢复可见性，分开验证两次事件。
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", {
      value: true,
      configurable: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await first.waitFor({ state: "hidden" });
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "hidden");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await first.waitFor();
  assert.ok(
    !(await first.isChecked()) && (await ask(page).inputValue()) === askB,
  );
  assert.equal(await submit.count(), 0);
  assert.ok(await cleared.isVisible());
  await preview(page).click();
  await submit.waitFor();
  assert.ok((await cleared.isVisible()) && (await submit.isDisabled()));
  assert.equal(await region(page, "本轮发送预览").locator("li").count(), 2);
  await checkScope(page, "共 2 条消息，不含上文。");
  assert.equal(await page.locator(".trial-consent :checked").count(), 0);
  await button(page, "返回编辑").click();
  await first.check();
  assert.equal(await cleared.count(), 0);
  await button(page, "普通问答").click();
  assert.ok(!(await first.isChecked()) && (await cleared.isVisible()));
  await count(0);
}

async function checkRoundNumbers({ page, step, count }) {
  step("窄窗倒序勾选，上文按会话轮次显示，修改选择后旧批准失效");
  await page.setViewportSize({ width: 375, height: 820 });
  const second = label(page, "选第 2 轮作上文");
  const review = region(page, "本轮发送预览");
  await ask(page).fill("这两轮分别说了什么？");
  await second.check();
  await label(page, "选第 1 轮作上文").check();
  await preview(page).click();
  await review.waitFor();
  await checkScope(page, "共 6 条消息，含第 1、2 轮完整问答。");
  assert.equal(await review.locator("li").count(), 6);
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
  const submit = await decision(page, "本轮回答", true);
  await label(page, "选第 1 轮作上文").uncheck();
  assert.equal(await page.locator(".trial-consent").count(), 0);
  await preview(page).click();
  await review.waitFor();
  await checkScope(page, "共 4 条消息，含第 2 轮完整问答。");
  assert.ok(await submit.isDisabled());
  assert.equal(await page.locator(".trial-consent :checked").count(), 0);
  assert.equal(await review.getByText(walk, { exact: true }).count(), 0);
  await second.uncheck();
  assert.equal(await page.getByText(/上文选择已清空/u).count(), 0);
  await ask(page).fill("");
  await count(1);
}

async function talk(c, two = false) {
  const { page, step, count } = c;
  if (two) {
    step("重启后不依赖凭据读取原答");
    await session(page, true, c.service);
    await answer(page, "收到").waitFor();
    await count(0);
  }
  await settings(c, false, two);
  await session(page, two, c.service);
  if (two) await answer(page, "收到").waitFor();
  if (two && c.service) await recheckHistory(c);
  if (!two) {
    step("窄窗修改输入后撤下之前的勾选");
    await page.setViewportSize({ width: 375, height: 820 });
    await chatSubmit(c, walk + "。");
    assert.ok(
      await page.evaluate(() => document.body.scrollWidth <= innerWidth),
    );
    if (c.service) {
      step("凭据核对中断后旧预览不能复活");
      const url = c.base + "/api/settings/credentials";
      await page.route(
        url,
        (r) => r.fulfill({ status: 503, json: { error: "unavailable" } }),
        { times: 1 },
      );
      await preview(page).waitFor();
      await page.waitForResponse((r) => r.url() === url && r.ok());
      await preview(page).waitFor();
      await count(0);
    }
    await ask(page).fill(walk);
    assert.equal(
      await button(
        page,
        c.service ? "批准本次并发送到 DeepSeek" : "批准并发送到本机",
      ).count(),
      0,
    );
  }
  const submit = await chatSubmit(
    c,
    two ? askB : walk,
    two ? [walk, "收到"] : [],
  );
  step(two ? "第二问只带所选完整一轮" : "首问实收");
  assert.equal(await page.getByText(/上文选择已清空/u).count(), 0);
  await submit.click();
  await answer(page, two ? ride : "收到").waitFor();
  await count(1);
  const last = region(page, "当前会话").getByRole("article").last();
  await last.locator("summary").click();
  await last
    .getByText(
      two ? /输入 123 Token.*输出 19 Token/u : /输入 101 Token.*输出 11 Token/u,
    )
    .waitFor();
  assert.ok((await last.innerText()).includes(two ? "142 Token" : "112 Token"));
  if (c.service) {
    assert.match(await last.innerText(), /请求标识摘要 [0-9a-f]{64}/u);
    assert.match(await last.innerText(), /响应标识摘要 [0-9a-f]{64}/u);
    assert.doesNotMatch(
      await last.innerText(),
      /trial-request|模拟回答|离线派发/u,
    );
    if (two) await checkRoundNumbers(c);
    step("正式回执在任务页单独核算");
    await link(page, "任务").click();
    const tasks = region(page, "模型调用与对话任务");
    await tasks
      .getByText(new RegExp("三种用途共 " + (two ? "2" : "1") + " 次", "u"))
      .waitFor();
    assert.ok(
      (await tasks.innerText()).includes(two ? "254 Token" : "112 Token"),
    );
    await count(1);
    step("普通任务打开原会话仍能直接输入，不跳到手动勾选");
    await button(tasks, "打开原会话").first().click();
    await region(page, "连续对话")
      .getByText("收到", { exact: true })
      .waitFor({ timeout: 3500 });
    assert.equal(await preview(page).count(), 0);
    step("已发后查看撤销告知，不重复请求");
    await link(page, "设置").click();
    const grants = region(page, "本机权限");
    const approval = grants
      .getByRole("listitem")
      .filter({ hasText: "普通问答 · 模型外发" })
      .first();
    await approval.getByRole("button", { name: /撤销单次外发/u }).click();
    const warning = await approval.innerText();
    assert.ok(/无法收回.*计费.*暂存/u.test(warning));
    assert.ok(!(await grants.innerText()).includes("离线回答"));
    await button(approval, "保留许可").click();
    if (!two) await unavailableMode(c);
    await count(1);
  }
  assert.equal(c.posts.filter((p) => p === "/api/chat/send").length, 1);
}

async function intentFlow(c, sample = "intent") {
  const other = sample === "other";
  const clarify = sample === "clarify";
  const { page, step, count, posts, pair, target } = c;
  await settings(c, true);
  step("先在词表建立第一版");
  await link(page, "词表").click();
  await firstVersion(page);
  await session(page, false, c.service);
  step("本机唯一引用");
  const result = region(page, "词典查询结果");
  await ask(page).fill("查短码 znpg");
  await button(page, "允许接收并在本机核对").click();
  await result.getByText("知年评估", { exact: true }).waitFor();
  assert.equal(await result.getByRole("article").count(), 1);
  assert.equal(
    await button(result, "已指向此条").getAttribute("aria-pressed"),
    "true",
  );
  await count(0);
  let submit = await chatSubmit(
    c,
    other
      ? "刚那条的简码我想换一个，就用 pgdb 吧"
      : "麻烦把刚查到的那条短码换成 pgdb",
    [],
    true,
  );
  if (other || c.service) {
    step("返回编辑后重新预览，原指向仍有效而批准须重新勾选");
    await result.waitFor({ state: "detached" });
    await button(page, "返回编辑").click();
    await preview(page).click();
    submit = await decision(page, "本句意图建议", c.service, c.custom);
    await count(0);
  }
  step("只按本句理解，确认前无本机操作");
  await submit.click();
  const confirm = button(page, "确认理解并在本机核对");
  const local = button(page, "改用本机核对原句");
  if (clarify) {
    await local.waitFor();
    assert.equal(await confirm.count(), 0);
    assert.equal(await page.getByText(/理解为把短码改成/u).count(), 0);
    await ask(page).fill("保留这份草稿");
  } else {
    await page.getByText(/理解为把短码改成 pgdb/u).waitFor();
    assert.equal(await local.count(), 0);
  }
  assert.equal(await label(page, "选第 1 轮作上文").count(), 0);
  await count(1);
  assert.equal(posts.filter((p) => p === "/api/chat/dictionary").length, 1);
  assert.ok(!posts.includes("/api/chat/change"));
  step("不重选或补查，按原引用重新核对");
  // 只核对本机命令的形状。草稿和原句均不能代替后台保存的原轮次。
  const request = page.waitForRequest(
    (r) => new URL(r.url()).pathname === "/api/chat/dictionary",
  );
  await (clarify ? local : confirm).click();
  const command = (await request).postDataJSON();
  assert.ok(command.hint && command.focus && !("text" in command));
  assert.equal(command.mode, clarify ? "original" : undefined);
  await button(result, "保存待办并核对差异").waitFor();
  if (clarify) {
    assert.equal(await ask(page).inputValue(), "保留这份草稿");
    assert.ok(!posts.includes("/api/chat/change"));
    await ask(page).fill("");
  }
  assert.ok(/知年评估.*pgdb/u.test(await result.innerText()));
  assert.equal(posts.filter((p) => p === "/api/chat/dictionary").length, 2);
  await button(result, "保存待办并核对差异").click();
  const work = region(page, "词典修改待办");
  await work
    .getByText(/原行.*知年评估.*znpg/u)
    .first()
    .waitFor();
  await work
    .getByText(/拟改为.*知年评估.*pgdb/u)
    .first()
    .waitFor();
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 1);
  step("确认保存前核对唯一区别");
  await button(work, "核对整表并准备保存").click();
  await button(work, "确认保存新版").waitFor();
  const next = await pair(true);
  await link(next, "词表").click();
  await button(next, "打开第 1 版").waitFor();
  assert.equal(await button(next, "打开第 2 版").count(), 0);
  if (other) {
    await page.route(
      c.base + "/api/ime/save",
      async (route) => {
        const response = await route.fetch({ maxRedirects: 0 });
        assert.ok(response.ok());
        await route.abort();
      },
      { times: 1 },
    );
  }
  await button(work, "确认保存新版").click();
  await work
    .getByText(/已保存第 2 版/u)
    .first()
    .waitFor();
  step("另准读取，两页同版，没有导出");
  await button(work, "允许读取第 2 版并复查").click();
  await result
    .getByText(/知年评估.*pgdb/u)
    .first()
    .waitFor();
  await button(next, "打开第 2 版").click();
  await button(next, "快捷短语").click();
  assert.equal(await label(next, "第 1 行短码").inputValue(), "pgdb");
  assert.equal(await label(next, "第 1 行短语").inputValue(), "知年评估");
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 1);
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 2);
  if (clarify) {
    await local.waitFor();
    assert.equal(await confirm.count(), 0);
    await count(1);
  }
  assert.ok(!posts.includes("/api/ime/exports"));
  assert.equal((await readdir(target)).length, 0);
}

const corrected = "chong qing yin hang";
const submitWords = "/api/ime/model-jobs";

// 独立副本中重开已保存的建议。只在本机确认对象，不采纳、不补发、不创建版本。
async function candidateFlow(c) {
  const { page, step, count, posts, target } = c;
  await settings(c, true, true);
  await session(page, false, c.service);
  step("按唯一待审候选理解改码");
  const result = region(page, "词典查询结果");
  await ask(page).fill("查找 PostgreSQL");
  await button(page, "允许接收并在本机核对").click();
  await button(result, "已指向此条").waitFor();
  assert.equal(await result.getByRole("article").count(), 1);
  await button(result, "暂缓本条").waitFor();
  const submit = await chatSubmit(
    c,
    "麻烦把刚查到的那条短码换成 pgdb",
    [],
    true,
  );
  await submit.click();
  await page.getByText(/理解为把短码改成 pgdb/u).waitFor();
  await count(1);
  step("回到原候选核对，不自动入表或切换目标");
  await button(page, "确认理解并在本机核对").click();
  await button(result, "保存待办并核对差异").waitFor();
  assert.match(await result.innerText(), /PostgreSQL.*pgdb/u);
  assert.equal(posts.filter((p) => p === "/api/chat/dictionary").length, 2);
  assert.ok(!posts.includes("/api/chat/change"));
  assert.equal((await readdir(target)).length, 0);
  await count(1);
}

// 分开验证暂存、正式保存和读取。未批准阅读前，页面连候选数量也不应知道。
async function wordsFlow(c, name) {
  const { page, step, count, posts, target } = c;
  if (name !== "unversioned") await settings(c, true);
  step("授权合成主库的两个字段");
  await link(page, "词表").click();
  if (name !== "unversioned") await firstVersion(page);
  await begin(page);
  if (name === "unversioned") {
    step("未配置时只提示本模式可用的设置，另一页配置仍需重新核对");
    await link(page, "设置模型 API").waitFor();
    const notice = await page.getByText(/如需预览模型请求/u).innerText();
    assert.ok(notice.includes("DeepSeek") && !notice.includes("离线示例"));
    assert.equal(notice.includes("合成凭据"), !c.service);
    await count(0);
    const other = await c.pair(true);
    await settings({ ...c, page: other }, true);
    await other.close();
  }
  await button(page, "预览模型请求").click();
  const view = region(page, "模型请求预览");
  await view.waitFor();
  const fields = await view.locator("li bdi").allTextContents();
  assert.ok(
    fields.length === 2 &&
      fields[0] === "重庆银行接口联调" &&
      fields[1] === "PostgreSQL",
  );
  assert.ok(
    !/知年评估|znpg|内部样本|合成编号|合成正文标记/u.test(
      await view.innerText(),
    ),
  );
  assert.ok(
    (await view.innerText()).includes(
      c.custom
        ? "sample/chat:1"
        : c.service
          ? "deepseek-flash"
          : "deepseek-v4-pro",
    ),
  );
  assert.equal(await button(view, "模拟批准本批").count(), 0);
  const send = await decision(view, "本批词条建议", c.service, c.custom);
  await count(0);
  step("单次签收，另行接手不读取建议");
  const received = page.waitForResponse(
    (r) => r.url().endsWith(submitWords) && r.request().method() === "POST",
  );
  await send.press("Enter");
  assert.equal((await received).status(), 202);
  const jobs = region(page, c.service ? "模型词条任务" : "离线词条任务");
  await button(jobs, "接手审阅").waitFor();
  const summary = await jobs.innerText();
  assert.ok(summary.includes(name === "empty" ? "167 Token" : "220 Token"));
  assert.ok(!sensitive.test(summary));
  await count(1);
  const list = region(jobs, "待审词条");
  const decline = button(list, "不保存，清除本批暂存");
  if (name === "visibility") {
    step("模拟正式结果暂时失联，不允许再拒存");
    // 只在这次展示替换保存状态。Go 强停用例另验真正的目录移走和恢复。
    await page.route(
      "**/api/ime/model-candidates",
      async (route) => {
        const response = await route.fetch({ maxRedirects: 0, timeout: 5000 });
        const pending = await response.json();
        await route.fulfill({
          response,
          json: { ...pending, interrupted: true },
        });
      },
      { times: 1 },
    );
    await button(jobs, "接手审阅").click();
    await button(list, "允许恢复本批结果").waitFor();
    assert.equal(await decline.count(), 0);
    await button(jobs, "收起审阅").click();
  }
  await button(jobs, "接手审阅").click();
  const save = button(list, "允许保存本批结果");
  await save.waitFor();
  await decline.waitFor();
  const hidden = async () => {
    assert.ok(
      !/重庆|PostgreSQL|znpg|zhong|没有建议|\d+ 项/u.test(
        await list.innerText(),
      ),
    );
    assert.equal(await list.getByRole("article").count(), 0);
  };
  await hidden();
  assert.ok((await list.innerText()).includes("原回答只暂存至"));
  if (name === "decline") {
    step("拒存后清理两代，只保留用量");
    await decline.click();
    await jobs.getByText(/本批未保存，已清除暂存回答/u).waitFor();
    assert.equal(await list.count(), 0);
    assert.equal(await button(jobs, "接手审阅").count(), 0);
    assert.ok(!posts.includes("/api/ime/save-result"));
  } else {
    step("先保存，再另准阅读");
    // 权限刷新可能先于本次核对完成。只在原决定已签收且页面明确撤下建议时查回一次。
    async function confirmResult(action, decide, ready) {
      const path = "/api/ime/" + action;
      assert.ok(!posts.includes(path));
      const [receipt] = await Promise.all([
        page.waitForResponse(
          (r) =>
            new URL(r.url()).pathname === path &&
            r.request().method() === "POST",
        ),
        decide(),
      ]);
      assert.equal(receipt.status(), 200);
      const grant = await receipt.json();
      assert.ok(
        grant.revoked === false &&
          Number.isSafeInteger(grant.revision) &&
          grant.revision > 0 &&
          grant.revision === grant.current,
      );
      const changed = list.getByRole("alert").filter({
        hasText: /本批许可或审阅状态已变化.*未自动重发/u,
      });
      await ready.or(changed).waitFor();
      if (await changed.isVisible()) {
        await list.getByText(/旧建议已隐藏/u).waitFor();
        await hidden();
        await count(1);
        await button(list, "重新核对").click();
      }
      await ready.waitFor();
      assert.equal(await list.getByRole("alert").count(), 0);
      assert.equal(posts.filter((p) => p === path).length, 1);
    }
    const read = button(list, "允许读取本批结果");
    await confirmResult("save-result", () => save.press("Enter"), read);
    await hidden();
    assert.equal(await decline.count(), 0);
    assert.ok(!(await list.innerText()).includes("原回答只暂存至"));
    assert.ok(!posts.includes("/api/ime/read-result"));
    if (name === "unversioned") {
      await confirmResult(
        "read-result",
        () => read.click(),
        list.getByRole("article").nth(1),
      );
    } else await read.click();
    assert.equal(posts.filter((p) => p === "/api/ime/save-result").length, 1);
    if (name === "visibility") {
      step("另页撤销本批阅读后同时隐藏条数和内容");
      await list.getByText(/短码重复/u).waitFor();
      const heading = list.getByRole("heading", { level: 3 });
      assert.match(await heading.innerText(), /2 项/u);
      const other = await c.pair(true);
      await link(other, "设置").click();
      const grant = other
        .getByRole("listitem")
        .filter({ hasText: "离线派发建议 · 处理结果" })
        .filter({ hasText: "本机阅读" });
      await grant.getByRole("button", { name: /撤销/u }).click();
      await button(other, "确认撤销").click();
      await list.getByText(/旧建议已隐藏/u).waitFor();
      await hidden();
      step("重新核对后另准阅读，恢复同一批两项建议");
      await button(list, "重新核对").click();
      await button(list, "允许读取本批结果").waitFor();
      await hidden();
      await button(list, "允许读取本批结果").click();
      await list.getByText(/短码重复/u).waitFor();
      assert.match(await heading.innerText(), /2 项/u);
      assert.equal(await list.getByRole("article").count(), 2);
    } else if (name === "unversioned") {
      await list.getByText(/尚未保存第一版/u).waitFor();
      await list.getByRole("article").nth(1).waitFor();
      assert.equal(await list.getByRole("article").count(), 2);
      assert.ok((await list.innerText()).includes("PostgreSQL"));
    } else if (name === "empty") {
      await list.getByText("本次没有建议。", { exact: true }).waitFor();
      assert.equal(await list.getByRole("article").count(), 0);
    } else {
      step("核实各自出处和原建议，多音字纠音与解决重码");
      await list.getByText(/短码重复/u).waitFor();
      const origin = await list.innerText();
      assert.ok(
        /多音字/u.test(origin) &&
          origin.includes("重庆银行接口联调") &&
          origin.includes("PostgreSQL"),
      );
      const pinyin = label(list, "候选 1 拼音"),
        code = label(list, "候选 2 短码");
      assert.ok(
        (await pinyin.inputValue()) === "zhong qing yin xing" &&
          (await code.inputValue()) === "znpg",
      );
      const first = button(list, "加入候选 1 到草稿"),
        second = button(list, "加入候选 2 到草稿");
      assert.ok(await second.isDisabled());
      await pinyin.fill(corrected);
      await code.fill("pgsql");
      assert.ok((await first.isDisabled()) && (await second.isDisabled()));
      await button(list, "重新核对").click();
      await list.getByText("未发现冲突", { exact: true }).nth(1).waitFor();
      // 每次加入草稿都会立即复查出处。等复查重新启用按钮后，再用键盘加入下一项。
      await first.and(list.locator(":enabled")).press("Enter");
      await button(list, "撤回候选 1").waitFor();
      await second.and(list.locator(":enabled")).press("Enter");
      await button(list, "撤回候选 2").waitFor();
    }
  }
  assert.equal(posts.filter((p) => p === submitWords).length, 1);
  assert.equal(
    posts.filter((p) => p === "/api/ime/save").length,
    name === "unversioned" ? 0 : 1,
  );
  assert.equal((await readdir(target)).length, 0);
  await count(1);
  if (name === "words") return saveVersion(c);
}

async function manual(c) {
  const { page, step } = c;
  step("独立手填同一版本作对照");
  await link(page, "词表").click();
  await firstVersion(page);
  await label(page, "词语").fill("重庆银行");
  await label(page, "拼音").fill(corrected);
  await label(page, "拼音").press("Enter");
  await button(page, "快捷短语").click();
  await label(page, "短语").fill("PostgreSQL");
  await label(page, "短码").fill("pgsql");
  await label(page, "短码").press("Enter");
  return saveVersion(c);
}

async function saveVersion({ page, posts, step, target }) {
  step("只采用两行，核对后另准保存第二版");
  await button(page, "允许临时接收并预览").click();
  await page
    .locator(".ime-output .ime-diff")
    .getByText(/新增 2.*修改 0.*移除 0.*未变 1/u)
    .waitFor();
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 1);
  await button(page, "允许保存为第 2 版").click();
  await page.getByText(/已保存第 2 版/u).waitFor();
  assert.equal(posts.filter((p) => p === "/api/ime/save").length, 2);
  assert.equal((await readdir(target)).length, 0);
  await button(page, "允许读取并打开第 2 版").click();
  await button(page, "打开第 2 版").waitFor();
  step("单独确认发布，输出目录只有第二版的两张表");
  const result = await signAndRead(page, target, 2);
  assert.equal(posts.filter((p) => p === "/api/ime/exports").length, 1);
  assert.ok(
    result.files[0]
      .toString()
      .endsWith("...\n重庆银行\tchong qing yin hang\t100\n"),
  );
  assert.ok(result.files[1].toString().includes("\nPostgreSQL\tpgsql\t1\n"));
  assert.ok(result.files[1].toString().includes("\n知年评估\tznpg\t1\n"));
  return result.files;
}

async function compareWords(browser, exe) {
  const suggested = await withSample(exe, (launch) =>
    workbench(browser, launch, "words", (c) => wordsFlow(c, "words")),
  );
  const baseline = await withSample(exe, (launch) =>
    workbench(browser, launch, "manual", manual, 0),
  );
  assert.ok(
    suggested.length === 2 &&
      suggested.every((file, i) => file.equals(baseline[i])),
  );
  console.log(
    "笔记建议通过，接管与实收各 1 次，220 Token。各发布 1 批，两表与手填逐字节相同",
    ...suggested.map((f) => f.length),
  );
}

const sendPath = "/api/chat/send";
async function onWire(c) {
  const end = Date.now() + 9000;
  while (Date.now() < end) {
    const n = await c.counts();
    if (n[2] === 1) return c.count(1);
    assert.ok(n.every((v) => v <= 1));
    await new Promise((r) => setTimeout(r, 20));
  }
  throw new Error("未能核实服务实收");
}

// 接收端持有回答。等浏览器确实关页或查回停止后才放开，避免用响应速度猜测中断位置。
async function interrupt(c, how) {
  const { page, step, pair, count, posts } = c;
  await settings(c);
  const direct = how.startsWith("daily-");
  how = how.replace(/^daily-/u, "");
  if (direct) {
    await link(page, "对话").click();
    await label(page, "消息").fill(goQuestion);
  } else await session(page, false, c.service);
  const submit = direct
    ? button(page, "发送")
    : await chatSubmit(c, goQuestion);
  if (how === "lost") {
    step("丢失签收回执，只按原任务查回");
    await page.route(
      c.base + sendPath,
      async (route) => {
        const result = await route.fetch({ maxRedirects: 0 });
        assert.equal(result.status(), 202);
        await route.abort();
      },
      { times: 1 },
    );
    await submit.click();
    await page.getByText(/已查回本轮签收，未再次发送/u).waitFor();
    await (
      direct ? page.getByText(goReply, { exact: true }) : answer(page, goReply)
    ).waitFor();
  } else {
    step("工作台实收签收回执，服务暂不回包");
    const reply = page.waitForResponse(c.base + sendPath);
    await submit.click();
    assert.equal((await reply).status(), 202);
    if (how === "close") {
      await page.close();
      step("关页后后台独立完成，重配对再读原答");
      await onWire(c);
      c.release();
      const next = await pair(true);
      await session(next, true);
      await answer(next, goReply).waitFor();
    } else {
      await onWire(c);
      const turns = region(page, direct ? "连续对话" : "当前会话");
      if (direct) await dailyRecovery(c, turns);
      step("已送达后停止，只记录一次用量不明");
      await button(turns, "停止").click();
      await turns.getByText("送达不明，已阻止重发", { exact: true }).waitFor();
      c.release();
      assert.equal(await turns.getByText(goReply, { exact: true }).count(), 0);
      if (direct) assert.equal(await turns.locator(".answer-text").count(), 0);
      assert.equal(posts.filter((p) => p === "/api/chat/cancel").length, 1);
    }
  }
  assert.equal(posts.filter((p) => p === sendPath).length, 1);
  await count(1);
}

// 接收端仍持有回答。只改变本机查询结果，不碰模型接管和停止命令。
async function dailyRecovery({ page, step, base, posts, release }, room) {
  const turns = base + "/api/chat/turns";
  const current = room
    .locator(".chat-log")
    .getByText(goQuestion, { exact: true });
  const editor = label(room, "消息");
  await button(room, "停止").waitFor();
  step("结束前渲染 Markdown 和未闭合的 Go 代码，不能复制或选为上文");
  await room.locator(".answer-text pre .hljs-keyword").first().waitFor();
  assert.equal(await room.locator(".answer-text strong").innerText(), "已记下");
  assert.equal(await button(room, "复制回答").count(), 0);
  assert.ok(await button(room, "不含上文").isVisible());
  await editor.fill("正在写下一条");
  step("长回答默认跟随，向上阅读后不因追加内容滚回底部");
  const log = room.locator(".chat-log");
  assert.ok(
    await log.evaluate(
      (el) =>
        el.scrollTop > 0 &&
        el.scrollHeight - el.scrollTop - el.clientHeight < 3,
    ),
  );
  await log.evaluate(
    (el) =>
      new Promise((resolve) => {
        el.addEventListener(
          "scroll",
          () => requestAnimationFrame(() => resolve()),
          { once: true },
        );
        el.scrollTop = 0;
      }),
  );
  release();
  await log
    .getByText("// 继续追加", { exact: true })
    .waitFor({ timeout: 3500 });
  assert.equal(await log.evaluate((el) => el.scrollTop), 0);
  assert.equal(await editor.inputValue(), "正在写下一条");
  step("交付时进度改变，立即重查原会话，不要求重新发送");
  await page.route(
    turns,
    (r) => r.fulfill({ status: 409, json: { error: "conflict" } }),
    { times: 1 },
  );
  const conflict = await page.waitForResponse(
    (r) => r.url() === turns && r.status() === 409,
  );
  const next = await page.waitForResponse(turns, { timeout: 2000 });
  assert.equal(next.status(), 200);
  assert.ok(next.request().postData() === conflict.request().postData());
  assert.ok(await current.isVisible());
  step("本机查询暂不可用，隐藏旧正文，保留草稿并自动恢复停止按钮");
  await page.route(
    turns,
    (r) => r.fulfill({ status: 503, json: { error: "unavailable" } }),
    { times: 1 },
  );
  await page.waitForResponse((r) => r.url() === turns && r.status() === 503);
  await room.getByText(/正在自动重查/u).waitFor({ timeout: 1500 });
  assert.equal(await current.count(), 0);
  assert.equal(await room.locator(".answer-text").count(), 0);
  assert.equal(await button(room, "刷新").count(), 0);
  await button(room, "停止").waitFor({ timeout: 2000 });
  assert.equal(await editor.inputValue(), "正在写下一条");
  step("跨页通知后读权被拒，立即撤下正文和标题，重新核实后再开放操作");
  await page.route(
    base + "/api/chat/history",
    (r) => r.fulfill({ status: 403, json: { error: "denied" } }),
    { times: 1 },
  );
  await page.evaluate(() => {
    const bus = new BroadcastChannel("zhinian-permissions");
    bus.postMessage("refresh");
    bus.close();
  });
  await room
    .getByRole("alert")
    .filter({ hasText: /许可已失效/u })
    .waitFor({ timeout: 2000 });
  assert.equal(await room.getByText(goQuestion, { exact: true }).count(), 0);
  assert.ok(await button(room, "发送").isDisabled());
  await button(room, "刷新").click();
  await button(room, "停止").waitFor();
  await room.locator(".answer-text strong").waitFor();
  assert.ok(await current.isVisible());
  assert.equal(await editor.inputValue(), "正在写下一条");
  assert.equal(posts.filter((p) => p === sendPath).length, 1);
}

// 让第一页的旧提交真正到达后端。两页均独立确认，只有当前修订可以签收。
async function simultaneous(c) {
  const { page, step, pair, posts } = c;
  await settings(c);
  await session(page, false, c.service);
  const submit = await chatSubmit(c, goQuestion);
  const held = Promise.withResolvers();
  await page.route(c.base + sendPath, (r) => held.resolve(r), { times: 1 });
  step("第一页提交停在请求送出前");
  const timeout = setTimeout(
    () => held.reject(new Error("没有发出请求")),
    9000,
  );
  let route;
  try {
    await Promise.all([submit.click(), held.promise]);
    route = await held.promise;
  } finally {
    clearTimeout(timeout);
  }
  try {
    step("第二页重新配对");
    const other = await pair(true);
    step("第二页读取会话");
    await session(other, true);
    const fresh = await chatSubmit({ ...c, page: other }, goQuestion);
    step("另一页的当前修订先被签收");
    const [accepted] = await Promise.all([
      other.waitForResponse(c.base + sendPath),
      fresh.click(),
    ]);
    assert.equal(accepted.status(), 202);
    await answer(other, goReply).waitFor();
  } catch (e) {
    await route.abort();
    throw e;
  }
  step("旧修订迟到被拒，仍可读原答");
  assert.ok([403, 409].includes(await c.deliver(route)));
  await answer(page, goReply).waitFor();
  assert.equal(posts.filter((p) => p === sendPath).length, 2);
}

async function openGo(c, n) {
  c.step("按原会话从工作台核对 Go 入口的回答");
  await session(c.page, true);
  await answer(c.page, goReply).waitFor();
  if (n === 2) await answer(c.page, goLast).waitFor();
  assert.equal(
    await region(c.page, "当前会话").getByRole("article").count(),
    n,
  );
  assert.ok(!c.posts.includes(sendPath));
}

async function cross(browser, exe) {
  await withSample(exe, async (launch) => {
    await workbench(browser, launch, "close", (c) => interrupt(c, "close"));
    await workbench(browser, launch, "finish-go", (c) => openGo(c, 2));
  });
  await withSample(exe, async (launch) => {
    await workbench(browser, launch, "start-go", (c) => openGo(c, 1));
    await workbench(browser, launch, "continue", async (c) => {
      await settings(c, false, true);
      await openGo(c, 1);
      const submit = await chatSubmit(c, goNext, [goQuestion, goReply]);
      c.step("Go 签收的首轮由工作台续问");
      await submit.click();
      await answer(c.page, goLast).waitFor();
      assert.equal(c.posts.filter((p) => p === sendPath).length, 1);
    });
    await workbench(browser, launch, "check-go", (c) => openGo(c, 2), 0);
  });
  console.log("双向接手通过，各两轮，重开均未新增请求");
}

/** 四次正常请求各自核对，反例与换入口另计。 */
export async function checkDeepSeek(browser, part = "all") {
  assert.ok(
    [
      "all",
      "service",
      "daily",
      "custom",
      "maintenance",
      "daily-edges",
      "service-preview",
      "talk",
      "intent",
      "words",
      "edges",
      "visibility",
      "unversioned",
      "other",
      "clarify",
      "cross",
      "stop",
      "race",
    ].includes(part),
  );
  await withTestProgram(async (exe) => {
    if (["all", "service", "custom"].includes(part)) {
      await withSample(exe, async (launch) => {
        await workbench(browser, launch, "service-custom-first", (c) =>
          customChat(c, false),
        );
        await workbench(browser, launch, "service-custom-second", (c) =>
          customChat(c, true),
        );
      });
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-custom-intent", (c) =>
          intentFlow(c),
        ),
      );
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-custom-visibility", (c) =>
          wordsFlow(c, "unversioned"),
        ),
      );
      console.log(
        "自定义服务商首问、重启追问、换址停用、独立词典改码与笔记建议通过，本机 TLS 实收四次",
      );
    }
    if (["all", "service", "maintenance"].includes(part)) {
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-localbook", localBook, 0),
      );
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-maintenance", maintenance, 7),
      );
      console.log(
        "同段问答、查改、澄清及再追问通过，本机 TLS 实收七次。无服务时本机建表和续办零外发。",
      );
    }
    if (["all", "service", "daily"].includes(part)) {
      await withSample(exe, async (launch) => {
        await workbench(
          browser,
          launch,
          "service-daily",
          (c) => daily(c, false),
          4,
        );
        await workbench(browser, launch, "service-resume", (c) =>
          daily(c, true),
        );
      });
      console.log(
        "单页首问、切窗追问、仅本条、新会话和重启续聊均通过，五次实收与预期正文一致",
      );
    }
    if (["all", "service", "daily", "daily-edges"].includes(part)) {
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-daily-lost", dailyKeys),
      );
      for (const how of ["lost", "cancel"])
        await withSample(exe, (launch) =>
          workbench(browser, launch, "service-daily-" + how, (c) =>
            interrupt(c, "daily-" + how),
          ),
        );
      console.log(
        "连续对话丢回执、停止、双页更换与移除 Key 后拒绝旧提交，三组各实收一次",
      );
    }
    if (part === "all" || part === "service" || part === "service-preview") {
      await withSample(exe, async (launch) => {
        await workbench(browser, launch, "service-first", (c) => talk(c));
        await workbench(browser, launch, "service-second", (c) =>
          talk(c, true),
        );
      });
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-intent", (c) => intentFlow(c)),
      );
      await withSample(exe, (launch) =>
        workbench(browser, launch, "service-visibility", (c) =>
          wordsFlow(c, "unversioned"),
        ),
      );
      console.log(
        "3C 本机 TLS 逐项确认通过，跨重启问答、改码与笔记共接管和实收各 4 次，合成用量 640 Token",
      );
      for (const name of ["lost", "cancel", "decline"]) {
        await withSample(exe, (launch) =>
          workbench(browser, launch, "service-" + name, (c) =>
            name === "decline" ? wordsFlow(c, name) : interrupt(c, name),
          ),
        );
      }
      console.log(
        "3C 本机异常样本通过，丢签收回执、接管后停止和拒存各一次，未重发",
      );
    }
    if (part === "all" || part === "talk")
      await withSample(exe, async (launch) => {
        await workbench(browser, launch, "first", (c) => talk(c));
        await workbench(browser, launch, "second", (c) => talk(c, true));
        console.log("本机问答通过，接管与实收各 2 次，两轮分别 112、142 Token");
      });
    if (part === "all" || part === "intent") {
      await withSample(exe, (launch) =>
        workbench(browser, launch, "intent", (c) => intentFlow(c)),
      );
      console.log(
        "本机意图通过，接管与实收各 1 次，166 Token。两页同为第二版，零导出",
      );
    }
    if (part === "all" || part === "words") await compareWords(browser, exe);
    if (part === "all")
      console.log(
        "四次正常样本合计输入 540、输出 100、共 640 Token，以下复验单独计数",
      );
    if (part === "all" || part === "visibility")
      await withSample(exe, async (launch) => {
        await workbench(browser, launch, "visibility", (c) =>
          wordsFlow(c, "visibility"),
        );
        await workbench(browser, launch, "candidate", candidateFlow);
      });
    if (part === "all" || part === "unversioned")
      await withSample(exe, async (launch) => {
        await workbench(browser, launch, "visibility", (c) =>
          wordsFlow(c, "unversioned"),
        );
        await workbench(browser, launch, "first-candidate", candidateFlow);
      });
    if (part === "all" || part === "edges") {
      for (const name of ["empty", "decline"])
        await withSample(exe, (launch) =>
          workbench(browser, launch, name, (c) => wordsFlow(c, name)),
        );
    }
    for (const sample of ["other", "clarify"])
      if (part === "all" || part === sample)
        await withSample(exe, (launch) =>
          workbench(browser, launch, sample, (c) => intentFlow(c, sample)),
        );
    if (part === "all" || part === "cross") await cross(browser, exe);
    if (part === "all" || part === "stop")
      for (const name of ["lost", "cancel"])
        await withSample(exe, (launch) =>
          workbench(browser, launch, name, (c) => interrupt(c, name)),
        );
    if (part === "all" || part === "race")
      await withSample(exe, (launch) =>
        workbench(browser, launch, "lost", simultaneous),
      );
    if (part === "all")
      console.log(
        "撤权重授、待审候选、空列表、拒存、另一说法、双向接手、丢回执、停止与双页旧修订通过",
      );
  });
}
if (import.meta.main) {
  const browser = await chromium.launch();
  try {
    await checkDeepSeek(browser, process.argv[2]);
  } catch (e) {
    console.error(
      "联测中止",
      e.name,
      /deepseek-(?:trial|e2e)\.mjs:(\d+)/u.exec(e.stack ?? "")?.[1] ?? "",
    );
    process.exitCode = 1;
  } finally {
    await browser.close();
  }
}

// 模拟第三方只在回环 HTTPS 接收。重启后读取原回答再追问，改址后不得把原凭据带给另一接收方。
async function customChat(c, resume) {
  const { page, step, count, posts } = c;
  const room = region(page, "连续对话"),
    s = region(page, "模型 API 设置");
  const global = role(s, "group", "全局默认"),
    slot = region(s, "全局默认");
  const address = "https://api.synth.test:8443/v1/chat/completions";
  const name = "sample/chat:1";
  const editor = label(room, "消息");
  await noKeyInChat(page);
  if (!resume) {
    step("在设置页自定义全局平台，词典另用预设");
    await editor.fill(walk);
    await button(room, "前往设置").click();
    await button(s, "自定义服务商").click();
    await global.waitFor();
    assert.equal(await page.locator("input[type=password]").count(), 0);
    await label(global, "服务商").fill("合成平台");
    await label(global, "账号标识").fill("样例甲");
    await label(global, "模型标识").fill(name);
    step("整段接收粘贴内容，超出上限时不按截断后的路径和模型保存");
    const path = role(global, "textbox", "HTTPS 端点");
    const model = role(global, "textbox", "模型标识");
    for (const [field, text, expected, saved] of [
      [path, address.padEnd(513, "a"), /512 个字符/u, address],
      [model, name.padEnd(129, "m"), /128 个字符/u, name],
    ]) {
      await field.fill("");
      await field.focus();
      await page.keyboard.insertText(text);
      assert.equal(await field.inputValue(), text);
      await button(s, "保存模型设置").click();
      await s.getByRole("alert").filter({ hasText: expected }).waitFor();
      assert.ok(!posts.includes("/api/settings/models"));
      await field.fill(saved);
    }
    await role(global, "textbox", "HTTPS 端点").fill(address + "?test=1");
    await button(s, "保存模型设置").click();
    await s
      .getByRole("alert")
      .filter({ hasText: /完整 HTTPS/u })
      .waitFor();
    assert.ok(!posts.includes("/api/settings/models"));
    await role(global, "textbox", "HTTPS 端点").fill(address);
    await button(global, "DeepSeek 预设").click();
    assert.equal(
      await role(global, "combobox", "模型标识").inputValue(),
      "deepseek-flash",
    );
    await button(global, "自定义服务商").click();
    assert.equal(
      await role(global, "textbox", "HTTPS 端点").inputValue(),
      address,
    );
    await label(s, "词典使用专用设置").check();
    const dict = role(s, "group", "词典专用");
    await button(dict, "DeepSeek 预设").click();
    await label(dict, "账号标识").fill("样例乙");
    await page.setViewportSize({ width: 360, height: 740 });
    assert.ok(
      await page.evaluate(() => document.body.scrollWidth <= innerWidth),
    );
    await page.setViewportSize({ width: 1100, height: 800 });
    await button(s, "保存模型设置").click();
    await slot.getByText(address, { exact: true }).waitFor();
    await region(s, "词典专用").getByText("未配置", { exact: true }).waitFor();
    await count(0);
    step("自定义凭据超限时清空输入且不提交");
    await label(slot, "API Key").fill(customKey.padEnd(1025, "x"));
    await button(slot, "保存到本机").click();
    await slot
      .getByRole("alert")
      .filter({ hasText: /8 至 1024/u })
      .waitFor();
    assert.ok(!posts.includes("/api/settings/model-key"));
    step("自定义 Key 只经设置页录入，保存回到原草稿");
    await saveForm(c, slot, false, customKey);
  } else {
    step("重启读取自定义接收方和原会话");
    await room.getByText(name, { exact: true }).waitFor();
    await button(room, walk).click();
    await room.getByText("收到", { exact: true }).waitFor();
    if (process.platform === "linux") {
      await button(room, "前往设置").click();
      await saveForm(c, slot, false, customKey);
    } else {
      assert.equal(
        posts.filter((p) => p === "/api/settings/model-key").length,
        0,
      );
    }
  }
  if (process.platform === "linux") {
    await slot.getByText("仅本次运行", { exact: true }).waitFor();
    await link(page, "对话").click();
  }
  await noKeyInChat(page);
  await room.getByText(name, { exact: true }).waitFor();
  assert.match(
    await room.locator(".daily-top").innerText(),
    /合成平台.*api\.synth\.test:8443/u,
  );
  assert.ok(!(await room.innerText()).includes("DeepSeek"));
  assert.equal(await room.locator("input[type=checkbox]").count(), 0);
  const scope = button(room, resume ? "带上文 1 轮" : "不含上文");
  await scope.click();
  const summary = region(room, "本条消息的上文");
  await summary.getByText(address, { exact: true }).waitFor();
  await scope.click();
  if (resume) await editor.fill(askB);
  else assert.equal(await editor.inputValue(), walk);
  await count(0);
  step("Enter 一次直接发送，核对本次回答及任务");
  await editor.press("Enter");
  await room
    .getByText(resume ? ride : "收到", { exact: true })
    .waitFor({ timeout: 15000 });
  await count(1);
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 1);
  await link(page, "任务").click();
  const jobs = region(page, "模型调用与对话任务");
  await button(jobs, "打开原会话").first().waitFor();
  assert.match(await jobs.innerText(), /sample\/chat:1/u);
  await button(jobs, "打开原会话").first().click();
  await room.getByText(resume ? ride : "收到", { exact: true }).waitFor();
  if (!resume) {
    step("专用预设无凭据，词典请求不借用自定义全局模型");
    await editor.fill("我的词典现在怎么样？");
    await room.getByText("仅在本机处理", { exact: true }).waitFor();
    await editor.press("Enter");
    await region(room, "词典查询结果").waitFor();
    assert.equal(posts.filter((p) => p === sendPath).length, 1);
    await count(1);
    return;
  }
  step("更换地址后原凭据不得复用，仍可读取旧会话");
  await link(page, "设置").click();
  await button(s, "编辑模型设置").click();
  await role(global, "textbox", "HTTPS 端点").fill(
    "https://other.synth.test/v1/chat/completions",
  );
  await button(s, "保存模型设置").click();
  await slot.getByText(/与当前接收方不符/u).waitFor();
  await link(page, "对话").click();
  await button(room, "前往设置").waitFor();
  await room.getByText(ride, { exact: true }).waitFor();
  step("更换接收方后，跨账号上文提示随本条范围更新");
  const cross = room.getByText(/上文包含其他接收方/u);
  await cross.waitFor({ timeout: 2500 });
  step("短窗口有多行草稿和换址提醒时仍能关闭上文");
  await page.setViewportSize({ width: 360, height: 550 });
  const draft = "仅供合成验证\n第二行\n第三行\n第四行\n第五行";
  await editor.fill(draft);
  await button(room, "带上文 2 轮").click();
  for (const [width, height] of [
    [360, 550],
    [320, 480],
  ]) {
    await page.setViewportSize({ width, height });
    for (const choice of ["自动带上文", "仅本条"]) {
      // Playwright 在点击前会尝试滚动，额外核对面板的第一行没有被定位到滚动起点之外。
      const option = button(room, choice);
      await option.scrollIntoViewIfNeeded({ timeout: 3200 });
      const available = await option.evaluate((node) => {
        const r = node.getBoundingClientRect();
        const x = r.left + r.width / 2,
          y = r.top + r.height / 2;
        return node.contains(document.elementFromPoint(x, y));
      });
      step(`上文按钮在 ${width}×${height} 可达 · ${choice}`);
      assert.ok(available);
    }
  }
  await button(room, "仅本条").click({ timeout: 3200 });
  await cross.waitFor({ state: "detached" });
  assert.equal(await editor.inputValue(), draft);
  await page.setViewportSize({ width: 1100, height: 800 });
  await editor.fill("不应发送");
  await editor.press("Enter");
  assert.equal(await button(room, "发送").count(), 0);
  await editor.fill("");
  step("窄窗的长域名与标识不能挤掉正文或消息框");
  await link(page, "设置").click();
  await button(s, "编辑模型设置").click();
  const longHost = ("w".repeat(60) + ".").repeat(3) + "test";
  await role(global, "textbox", "HTTPS 端点").fill(
    "https://" + longHost + "/v1/chat/completions",
  );
  await label(global, "服务商").fill("平台".repeat(32));
  await label(global, "模型标识").fill("m".repeat(128));
  await button(s, "保存模型设置").click();
  await slot.getByText(new RegExp(longHost, "u")).first().waitFor();
  await link(page, "对话").click();
  await room.getByText(ride, { exact: true }).waitFor();
  await page.setViewportSize({ width: 360, height: 480 });
  const usable = await room.evaluate((el) => {
    const log = el.querySelector(".chat-log").getBoundingClientRect();
    const end = el.querySelector(".daily-tools").getBoundingClientRect();
    return (
      document.body.scrollWidth <= innerWidth &&
      log.height >= 58 &&
      end.bottom <= innerHeight &&
      end.top > log.top
    );
  });
  await page.setViewportSize({ width: 1100, height: 800 });
  step("从自定义快捷入口切回预设应保留原账号、模型和参数");
  await link(page, "设置").click();
  await button(s, "编辑模型设置").click();
  await button(global, "DeepSeek 预设").click();
  await label(global, "账号标识").fill("原预设");
  await role(global, "combobox", "模型标识").selectOption("deepseek-v4-pro");
  await global.getByText("高级参数", { exact: true }).click();
  await global.getByLabel("上下文容量").fill("32768");
  await button(s, "保存模型设置").click();
  await slot.getByText("原预设", { exact: true }).waitFor();
  await button(s, "自定义服务商").click();
  await button(global, "DeepSeek 预设").click();
  const kept =
    (await label(global, "账号标识").inputValue()) === "原预设" &&
    (await role(global, "combobox", "模型标识").inputValue()) ===
      "deepseek-v4-pro" &&
    (await global.getByLabel("上下文容量").inputValue()) === "32768";
  const words = role(s, "group", "词典专用");
  await button(words, "自定义服务商").click();
  await label(words, "服务商").fill("保留草稿");
  await button(words, "DeepSeek 预设").click();
  await label(s, "词典使用专用设置").uncheck();
  await label(s, "词典使用专用设置").check();
  await button(words, "自定义服务商").click();
  const keptWords = (await label(words, "服务商").inputValue()) === "保留草稿";
  await button(s, "退出编辑").click();
  step(
    "长地址可用、原预设保留、词典草稿保留 " +
      [usable, kept, keptWords].join("/"),
  );
  assert.ok(usable && kept && keptWords);
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 1);
  await count(1);
}

// 真实浏览器只发向工作台，Go 测试接收端另核对每次请求的完整字节和角色顺序。
async function daily(c, resume) {
  const { page, count, step, posts } = c;
  step("配对后的默认连续对话");
  const room = region(page, "连续对话");
  await room.waitFor({ timeout: 4000 });
  const editor = label(room, "消息");
  const key = region(region(page, "模型 API 设置"), "全局默认");
  const enter = button(room, "发送");
  assert.equal(await room.locator("input[type=checkbox]").count(), 0);
  assert.equal(await preview(page).count(), 0);
  step("对话页只引导前往设置，不展示密码框、凭据状态或管理按钮");
  await room.getByText("deepseek-flash", { exact: true }).waitFor();
  await noKeyInChat(page);
  if (!resume || process.platform !== "win32") {
    await editor.fill("测试草稿");
    await editor.press("Enter");
    assert.ok(!posts.includes("/api/chat/new"));
    await button(room, "前往设置").click();
    await key.waitFor();
    assert.equal(new URL(page.url()).hash, "#settings");
    assert.ok((await key.innerText()).includes("我的 DeepSeek"));
    assert.equal(await room.count(), 0);
    assert.equal(await page.getByText("测试草稿").count(), 0);
    const field = label(key, "API Key");
    await field.waitFor();
    if (!resume) {
      step("窄窗先看到默认接收方和密钥操作，高级参数按需展开");
      await page.setViewportSize({ width: 360, height: 740 });
      await page.evaluate(() => window.scrollTo(0, 0));
      const save = button(key, "保存到本机");
      assert.ok(
        await save.evaluate(
          (b) => b.getBoundingClientRect().bottom <= innerHeight,
        ),
      );
      assert.ok(
        await page.evaluate(() => document.body.scrollWidth <= innerWidth),
      );
      const settings = region(page, "模型 API 设置");
      await key
        .getByText("https://api.deepseek.com/chat/completions", { exact: true })
        .waitFor();
      await button(settings, "编辑模型设置").click();
      const global = role(settings, "group", "全局默认");
      const limit = label(global, "单次输出上限（Token）");
      assert.equal(await field.count(), 0);
      assert.equal(await limit.count(), 1);
      assert.equal(await limit.isVisible(), false);
      await global.getByText("高级参数", { exact: true }).press("Enter");
      assert.equal(await limit.inputValue(), "2048");
      assert.ok(await limit.isVisible());
      step("错误的输出上限会重新展开定位，不得把无效参数交给后台");
      await limit.fill("65536");
      await global.getByText("高级参数", { exact: true }).click();
      assert.equal(await limit.isVisible(), false);
      await button(settings, "保存模型设置").click();
      assert.ok(await limit.isVisible());
      await limit.fill("1536");
      await button(settings, "退出编辑").click();
      await field.waitFor();
      assert.ok(!posts.includes("/api/settings/models"));
      await count(0);
      await page.setViewportSize({ width: 1100, height: 800 });
      step("切出和取消均销毁旧输入");
      await field.fill(testKey);
      await page.evaluate(() => window.dispatchEvent(new Event("blur")));
      assert.equal(await field.inputValue(), "");
      await field.fill(testKey);
      await button(key, "取消").click();
      assert.equal(await field.count(), 0);
      await button(key, "设置 API Key").click();
      assert.equal(await field.inputValue(), "");
      assert.ok(!posts.includes("/api/settings/model-key"));
    }
    await saveForm(c, key);
    // Linux 只能用测试进程注入替身。保护失败不能离开设置或伪报成功。
    if (process.platform !== "win32") {
      await key.getByText("仅本次运行", { exact: true }).waitFor();
      await link(page, "对话").click();
    }
    await room.waitFor();
    await noKeyInChat(page);
    assert.ok(await editor.evaluate((el) => document.activeElement === el));
    assert.equal(await editor.inputValue(), "测试草稿");
    await editor.fill("");
  } else {
    assert.ok(!posts.includes("/api/settings/model-key"));
  }
  await count(0);
  async function send(q, reply, n) {
    await editor.fill(q);
    await enter.and(room.locator("button:enabled")).waitFor();
    await editor.press("Enter");
    if (!resume && n === 1) {
      step("先见首字，再见完整文字，收到结束回执前不可复制");
      for (const part of ["收", "收到"]) {
        await room
          .locator(".answer-text")
          .getByText(part, { exact: true })
          .waitFor({ timeout: 5000 });
        await room.getByText("正在回答", { exact: true }).waitFor();
        assert.equal(await button(room, "复制回答").count(), 0);
        assert.ok(await button(room, "停止").isVisible());
        if (part === "收到") {
          // 让整段会话晚于终态进度返回，观察交接过程中是否丢失回答。
          await room.evaluate((el) => {
            window.lostAnswer = false;
            const original = window.fetch;
            window.fetch = async (...args) => {
              const res = await original(...args);
              if (args[0] === "/api/chat/turns")
                await new Promise((resolve) => setTimeout(resolve, 350));
              return res;
            };
            const observer = new MutationObserver(() => {
              if (!el.querySelector(".answer-text")) window.lostAnswer = true;
              if (el.querySelector(".copy-answer")) {
                window.fetch = original;
                observer.disconnect();
              }
            });
            observer.observe(el, { subtree: true, childList: true });
          });
        }
        c.release();
      }
      await button(room, "复制回答").waitFor();
      assert.equal(await page.evaluate(() => window.lostAnswer), false);
      assert.equal(
        await room.getByText("正在回答", { exact: true }).count(),
        0,
      );
    }
    await room.getByText(reply, { exact: true }).waitFor({ timeout: 15000 });
    assert.equal(posts.filter((p) => p === "/api/chat/send").length, n);
    assert.equal(await editor.inputValue(), "");
    await count(n);
  }
  if (resume) {
    step("按标题打开原会话，自动取三轮完整问答");
    await button(room, walk).click();
    await room.getByText("带上文 3 轮", { exact: true }).waitFor();
    await send(goNext, goLast, 1);
    return;
  }
  step("首问发送前可选看本轮范围、接收方与输出上限");
  const empty = button(room, "不含上文");
  // Windows 保存后自动返回，输入框可能先于全局设置和凭据状态恢复。
  await empty.and(room.locator("button:enabled")).waitFor();
  await empty.click();
  const summary = region(room, "本条消息的上文");
  await summary.getByText(/DeepSeek 官方.*deepseek-flash.*2048/u).waitFor();
  assert.match(await summary.innerText(), /暂存/u);
  await empty.click();
  assert.ok(!posts.includes("/api/chat/new"));
  await count(0);
  step("中文输入法和换行不发送，首问只按一次回车");
  await editor.fill(walk);
  await editor.dispatchEvent("compositionstart");
  await editor.press("Enter");
  await editor.dispatchEvent("compositionend");
  await editor.press("Shift+Enter");
  assert.ok(!posts.includes("/api/chat/send"));
  await send(walk, "收到", 1);
  await room.getByText("带上文 1 轮", { exact: true }).waitFor();
  step("复制只取回答，本轮详情只计一次用量");
  const clip = await page.evaluateHandle(() => {
    let copied = "";
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        async writeText(text) {
          copied = text;
        },
      },
    });
    return () => copied;
  });
  await button(room, "复制回答").click();
  await room.getByText("已复制", { exact: true }).waitFor();
  assert.ok(await clip.evaluate((read) => read() === "收到"));
  await clip.dispose();
  const details = room.locator("details");
  await details.locator("summary").click();
  assert.match(
    await details.innerText(),
    /输入 101 Token.*输出 11 Token.*合计 112 Token/u,
  );
  assert.match(await details.innerText(), /全局设置第 1 版/u);
  await details.locator("summary").click();
  step("超过模型容量不截断，原稿和范围保留");
  const large = "问".repeat(21200);
  await editor.fill(large);
  await enter.click();
  await room.getByText(/超出本轮容量/u).waitFor();
  await button(room, "带上文 1 轮").waitFor();
  assert.ok((await editor.inputValue()) === large);
  assert.equal(posts.filter((p) => p === sendPath).length, 1);
  await count(1);
  step("保留草稿，切出再回来仍带完整上文");
  await editor.fill(askB);
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", {
      value: true,
      configurable: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await room.getByText("收到", { exact: true }).waitFor({ state: "hidden" });
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "hidden");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await room.getByText("带上文 1 轮", { exact: true }).waitFor();
  assert.equal(await editor.inputValue(), askB);
  step("追问签收后慢读本轮，历史和刚发的问题都不闪退");
  const path = c.base + "/api/chat/turns";
  // 只拦签收后的首次查询，使测试不依赖本机模型的回答速度。
  const held = Promise.withResolvers();
  const waitForTurn = async (route) => {
    if (posts.filter((p) => p === sendPath).length < 2) return route.fallback();
    held.resolve(route);
  };
  await page.route(path, waitForTurn);
  const accepted = page.waitForResponse(c.base + sendPath);
  await editor.press("Enter");
  assert.equal((await accepted).status(), 202);
  const limit = setTimeout(() => held.reject(new Error("未重查本轮")), 5000);
  const route = await held.promise.finally(() => clearTimeout(limit));
  try {
    assert.equal(await room.getByText("收到", { exact: true }).count(), 1);
    assert.equal(await room.getByText(askB, { exact: true }).count(), 1);
    await editor.fill("下一条草稿");
    assert.ok(!(await enter.isEnabled()));
  } finally {
    await route.continue();
    await page.unroute(path, waitForTurn);
  }
  await room.getByText(ride, { exact: true }).waitFor();
  assert.equal(await editor.inputValue(), "下一条草稿");
  assert.equal(posts.filter((p) => p === sendPath).length, 2);
  await count(2);
  step("仅本条在一次提交后恢复自动上文");
  await button(room, "带上文 2 轮").click();
  await button(room, "仅本条").click();
  await editor.fill(goQuestion);
  step("再次选中当前会话和切回会话都保持仅本条");
  await button(room, walk).click();
  assert.equal(await button(room, "仅本条").count(), 1);
  await button(room, "新对话").click();
  assert.equal(await editor.inputValue(), "");
  await button(room, walk).click();
  assert.ok((await editor.inputValue()) === goQuestion);
  await button(room, "仅本条").waitFor();
  step("去设置再回来，保留原会话、草稿和仅本条，不将原文带到设置或导航记录");
  await link(page, "设置").click();
  await key.waitFor();
  assert.equal(await room.count(), 0);
  assert.equal(await page.getByText(ride, { exact: true }).count(), 0);
  assert.ok(
    await page.evaluate(
      (draft) =>
        !JSON.stringify(history.state).includes(draft) &&
        !decodeURI(location.href).includes(draft),
      goQuestion,
    ),
  );
  step("设置里取消离开或停服，保留草稿且不提交");
  await button(page, "停止本机后台").click();
  const stopping = role(page, "group", "确认停服范围");
  assert.match(await stopping.innerText(), /未发送的对话草稿/u);
  await button(stopping, "继续运行").click();
  const leaving = page.waitForEvent("dialog");
  const nav = link(page, "任务").click();
  const confirm = await leaving;
  await confirm.dismiss();
  await nav;
  await page.waitForURL("**/#settings");
  await key.waitFor();
  assert.equal(await room.count(), 0);
  assert.ok(!posts.includes("/api/runtime/stop"));
  await link(page, "对话").click();
  await button(room, "仅本条").waitFor();
  assert.equal(await editor.inputValue(), goQuestion);
  await noKeyInChat(page);
  await count(2);
  await send(goQuestion, goReply, 3);
  await room.getByText("带上文 3 轮", { exact: true }).waitFor();
  step("另开会话不带旧上文");
  await button(room, "新对话").click();
  assert.equal(await room.getByText(ride, { exact: true }).count(), 0);
  await send("新话题，问候一下", "你好。", 4);
  await page.setViewportSize({ width: 320, height: 740 });
  step("历史抽屉打开时不能误发，关闭或拖宽恢复输入");
  await editor.fill("留在新话题的草稿");
  await button(room, "历史会话").click();
  assert.ok(
    await editor.evaluate((el) => {
      el.focus();
      return document.activeElement !== el;
    }),
  );
  await page.keyboard.press("Escape");
  await button(room, walk).waitFor({ state: "hidden" });
  await button(room, "历史会话").click();
  await page.setViewportSize({ width: 960, height: 740 });
  await room.locator(".daily-main:not([inert])").waitFor();
  await editor.focus();
  assert.ok(await editor.evaluate((el) => document.activeElement === el));
  await editor.fill("");
  await page.setViewportSize({ width: 320, height: 740 });
  await button(room, "历史会话").click();
  await button(room, walk).click();
  await room.getByText("带上文 3 轮", { exact: true }).waitFor();
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
  step("从普通问答任务返回同一段连续对话");
  await link(page, "任务").click();
  const jobs = region(page, "模型调用与对话任务");
  await button(jobs, "打开原会话").first().click();
  await room.waitFor({ timeout: 3500 });
  await room.getByRole("article").first().waitFor();
  await count(4);
}

async function noKeyInChat(page) {
  await region(page, "连续对话").waitFor();
  assert.equal(await page.locator("input[type=password]").count(), 0);
  assert.equal(await button(page, "管理 API Key").count(), 0);
  assert.doesNotMatch(
    await region(page, "连续对话").innerText(),
    /API Key|本机凭据|仅本次运行|更换 Key|移除本机 Key/u,
  );
}

// 保留一个真实的已准备命令，在另一页更换凭据后才交给后台。检验旧表单和旧命令分别失效。
async function dailyKeys(c) {
  const { page, pair, count, step, posts } = c;
  const room = region(page, "连续对话");
  const panel = region(region(page, "模型服务凭据"), "全局默认");
  const editor = label(room, "消息");
  const ready = (slot) =>
    slot.getByText(
      process.platform === "win32" ? "已在本机保存" : "仅本次运行",
      { exact: true },
    );
  step("离开设置页销毁未提交的输入，普通导航保存后留在设置");
  await link(page, "设置").click();
  await label(panel, "API Key").fill(testKey);
  await link(page, "对话").click();
  await noKeyInChat(page);
  assert.ok(!posts.includes("/api/settings/model-key"));
  await link(page, "设置").click();
  step("预设凭据格式不符时清空输入，不写入默认设置");
  for (const bad of ["sample7", testKey + " ", testKey + "?", customKey]) {
    const input = label(panel, "API Key");
    await input.fill(bad);
    await button(panel, "保存到本机").click();
    await panel
      .getByRole("alert")
      .filter({ hasText: /8 至 120/u })
      .waitFor();
    assert.ok(!(await input.inputValue()));
    assert.ok(!posts.includes("/api/settings/models"));
    assert.ok(!posts.includes("/api/settings/model-key"));
  }
  step("首次保存遇到权限刷新，只保留默认选项，不继续提交原输入");
  const url = c.base + "/api/settings/models";
  const heldProfile = Promise.withResolvers();
  const hold = async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    heldProfile.resolve(route);
  };
  await label(panel, "API Key").waitFor();
  await page.route(url, hold);
  await label(panel, "API Key").fill(testKey);
  const load = page.waitForRequest(
    (r) => r.method() === "POST" && r.url() === url,
  );
  await button(panel, "保存到本机").click();
  await load;
  const pendingProfile = await heldProfile.promise;
  const response = await pendingProfile.fetch({ maxRedirects: 0 });
  assert.equal(response.status(), 200);
  const checked = page.waitForResponse(c.base + "/api/permissions");
  await button(page, "刷新设置").click();
  await checked;
  await panel.getByText(/我的 DeepSeek/u).waitFor();
  await pendingProfile.fulfill({ response });
  await page.unroute(url, hold);
  await page.getByText(/录入已中断/u).waitFor({ timeout: 4000 });
  assert.ok(!posts.includes("/api/settings/model-key"));
  assert.equal(posts.filter((p) => p === "/api/settings/models").length, 1);
  await count(0);
  await saveForm(c, panel);
  await ready(panel).waitFor();
  await link(page, "对话").click();
  await noKeyInChat(page);
  const other = await pair(true);
  const key = region(region(other, "模型服务凭据"), "全局默认");
  await link(other, "设置").click();
  await button(key, "更换 Key").click();
  await label(key, "API Key").fill(rotatedKey);
  step("双击发送仍只生成一条，旧命令暂不送达");
  await editor.fill(goQuestion);
  const held = Promise.withResolvers();
  await page.route(c.base + sendPath, (r) => held.resolve(r), { times: 1 });
  const timer = setTimeout(
    () => held.reject(new Error("旧提交没有到达")),
    9000,
  );
  let pending;
  try {
    await button(room, "发送").evaluate((b) => {
      b.click();
      b.click();
    });
    pending = await held.promise;
  } finally {
    clearTimeout(timer);
  }
  try {
    step("另一页更换全局凭据");
    await label(key, "API Key").fill("");
    await saveForm({ ...c, page: other }, key, true);
    await ready(key).waitFor();
    await count(0);
  } catch (err) {
    await pending.abort();
    throw err;
  }
  step("原提交被拒，问题仍在，零派发");
  assert.ok([403, 409].includes(await c.deliver(pending)));
  await room
    .getByText(/已变化|许可已失效|核对本轮输入/u)
    .first()
    .waitFor();
  assert.ok((await editor.inputValue()) === goQuestion);
  assert.equal(posts.filter((p) => p === sendPath).length, 1);
  await count(0);
  step("另一页移除后旧密码框作废");
  await link(page, "设置").click();
  await button(panel, "更换 Key").click();
  const field = label(panel, "API Key");
  await field.fill(rotatedKey);
  await button(key, "移除").click();
  await button(key, "移除本机 Key").click();
  await panel.getByText("未配置", { exact: true }).waitFor();
  await button(panel, "保存到本机").waitFor();
  assert.equal(await field.inputValue(), "");
  assert.equal(await button(panel, "保存更换").count(), 0);
  assert.equal(posts.filter((p) => p === "/api/settings/model-key").length, 2);
  await count(0);
  await other.close();
  step("用户重新配置，再次主动发送原问题才产生一次实收");
  await saveForm(c, panel);
  await ready(panel).waitFor();
  await link(page, "对话").click();
  await noKeyInChat(page);
  assert.ok((await editor.inputValue()) === goQuestion);
  await button(room, "发送").click();
  await room.getByText(goReply, { exact: true }).waitFor();
  assert.equal(posts.filter((p) => p === sendPath).length, 2);
  await count(1);
  step("请求到达前断开，保留本条内容和原范围，禁止自动重发");
  await button(room, "带上文 1 轮").click();
  await button(room, "仅本条").click();
  await editor.fill("未到达后台的合成消息");
  await page.route(c.base + sendPath, (r) => r.abort(), { times: 1 });
  await button(room, "发送").click();
  await room.getByText(/未收到签收回执/u).waitFor();
  assert.ok((await editor.inputValue()) === "未到达后台的合成消息");
  assert.ok(await button(room, "发送").isDisabled());
  await button(room, "仅本条").waitFor();
  await button(room, "新对话").click();
  await button(room, goQuestion).click();
  await room.getByText(/未收到签收回执/u).waitFor();
  await button(room, "仅本条").waitFor();
  assert.ok(await button(room, "发送").isDisabled());
  assert.equal(posts.filter((p) => p === sendPath).length, 3);
  await count(1);
  step("移除本机凭据后仍能翻历史，不能再次发送");
  await link(page, "设置").click();
  await button(panel, "移除").click();
  await button(panel, "移除本机 Key").click();
  await panel.getByText("未配置", { exact: true }).waitFor();
  await link(page, "对话").click();
  await button(room, "前往设置").waitFor();
  await room.getByText(/未收到签收回执/u).waitFor();
  assert.ok((await editor.inputValue()) === "未到达后台的合成消息");
  await noKeyInChat(page);
  await button(room, "新对话").click();
  await button(room, goQuestion).click();
  await room.getByText(goReply, { exact: true }).waitFor();
  assert.equal(await button(room, "发送").count(), 0);
  await count(1);
}

async function maintenance(c) {
  const { page, count, step, posts } = c;
  await settings(c);
  await link(page, "对话").click();
  const room = region(page, "连续对话");
  const editor = label(room, "消息");
  const send = async (text) => {
    await editor.fill(text);
    await button(room, "发送").and(room.locator(":enabled")).waitFor();
    await editor.press("Enter");
  };
  step("普通首问，不选择会话类型");
  await editor.waitFor();
  assert.equal(await button(room, "词典维护").count(), 0);
  assert.equal(await button(room, "词典与逐条预览").count(), 0);
  assert.equal(await button(room, "逐条预览").count(), 1);
  assert.equal(await room.locator("textarea").count(), 1);
  await send("Go 的 goroutine 是什么？");
  await room
    .getByText("它是 Go 的轻量级并发执行单元。", { exact: true })
    .waitFor();
  await count(1);
  assert.ok(
    !posts.some((p) => ["/api/chat/edits", "/api/chat/dictionary"].includes(p)),
  );
  step("同一输入框一句加词，工具只收本句");
  await editor.fill("顺便把 goroutine 加到我的词典里");
  await room
    .getByText(/仅发送本句/u)
    .first()
    .waitFor();
  assert.equal(await button(room, "发送本句").count(), 0);
  step("词典请求丢失签收回执，查回后只接续一次");
  await page.route(
    c.base + sendPath,
    async (route) => {
      const res = await route.fetch({ maxRedirects: 0, timeout: 5000 });
      assert.equal(res.status(), 202);
      await route.abort();
    },
    { times: 1 },
  );
  await editor.press("Enter");
  await room.getByText(/请接着输入短码/u).waitFor();
  assert.ok(await button(room, "确认保存").isDisabled());
  await count(2);
  assert.equal(posts.filter((p) => p === sendPath).length, 2);
  assert.equal(posts.filter((p) => p === "/api/chat/dictionary").length, 1);
  await editor.fill("gor");
  await room.getByText("仅在本机处理", { exact: true }).waitFor();
  await editor.press("Enter");
  await region(room, "本次修改")
    .locator(".change-value")
    .getByText("gor", { exact: true })
    .waitFor();
  await button(room, "确认保存").click();
  await button(room, "允许读取并查看第 1 版").click();
  await region(room, "词典查询结果")
    .getByText("gor", { exact: true })
    .first()
    .waitFor();
  await count(2);
  step("查词后接着改码，不二次发送本机结果");
  const lookups = () =>
    posts.filter((p) => p === "/api/chat/dictionary").length;
  const n = lookups();
  const block = Promise.withResolvers();
  const recheck = c.base + "/api/chat/recheck";
  const checking = page.waitForRequest(
    (r) => r.url() === recheck && lookups() > n,
  );
  const done = Promise.withResolvers();
  const hold = async (route) => {
    if (lookups() <= n) return route.continue();
    await block.promise;
    await route.continue();
    done.resolve();
  };
  await page.route(recheck, hold);
  await send("查短码 gor");
  // 乐观显示的提问和读回的上一版都可能先于工具任务出现。先等该问题的模型回执。
  await room
    .locator(".chat-exchange")
    .filter({ hasText: "查短码 gor" })
    .locator(".tool-result")
    .filter({ hasText: "查询词典" })
    .waitFor();
  step("查词结果尚未核实，下一句保留在草稿，不能按日常问答误发");
  await checking;
  const changeCode = "太长了，以后敲 gr 就出这句吧";
  try {
    await editor.fill(changeCode);
    assert.ok(await button(room, "发送").isDisabled());
    await room.getByText("正在本机核对词条…").waitFor();
    await editor.press("Enter");
    assert.equal(posts.filter((p) => p === sendPath).length, 3);
  } finally {
    block.resolve();
    await done.promise;
    await page.unroute(recheck, hold);
  }
  await region(room, "词典查询结果")
    .getByText("gor", { exact: true })
    .first()
    .waitFor();
  await count(3);
  assert.equal(await editor.inputValue(), changeCode);
  await room
    .getByText(/仅发送本句/u)
    .first()
    .waitFor();
  await editor.press("Enter");
  const changeTurn = room
    .locator(".chat-exchange")
    .filter({ hasText: changeCode });
  await region(changeTurn, "本次修改")
    .locator(".change-value")
    .getByText("gr", { exact: true })
    .waitFor();
  await count(4);
  const history = await room.locator(".chat-log").innerText();
  assert.ok(
    history.indexOf("已保存第 1 版") < history.indexOf("太长了"),
    "回执与后来的提问顺序不对",
  );
  assert.ok(!history.includes("现在呢？"), "查看新版被记成用户输入");
  assert.deepEqual(await room.locator(".question-text").allTextContents(), [
    "Go 的 goroutine 是什么？",
    "顺便把 goroutine 加到我的词典里",
    "gor",
    "查短码 gor",
    "太长了，以后敲 gr 就出这句吧",
  ]);
  step("改口后只保存修订结果");
  await send("短码 grx");
  await region(room, "本次修改")
    .locator(".change-value")
    .getByText("grx", { exact: true })
    .waitFor();
  await send("还是用 grt 吧");
  await region(room, "本次修改")
    .locator(".change-value")
    .getByText("grt", { exact: true })
    .waitFor();
  step("新版回执先到，原会话权限追上前不能读取");
  const delayTurns = async (check, withList = false) => {
    const path =
      c.base + (withList ? "/api/chat/{turns,edits}" : "/api/chat/turns");
    const held = [];
    const release = Promise.withResolvers();
    const hold = (route) => {
      const done = release.promise.then(() => route.continue());
      held.push(done);
      return done;
    };
    await page.route(path, hold);
    try {
      await check();
    } finally {
      release.resolve();
      await Promise.all(held);
      await page.unroute(path, hold);
    }
  };
  const openSaved = button(room, "允许读取并查看第 2 版");
  await delayTurns(async () => {
    await button(room, "确认保存").click();
    await openSaved.waitFor();
    assert.ok(await openSaved.isDisabled());
  });
  await openSaved.and(room.locator(":enabled")).waitFor();
  step("新版读取授权先到，原会话权限追上前不能发送追问");
  await delayTurns(async () => {
    await openSaved.click();
    await region(room, "词典查询结果")
      .getByText("grt", { exact: true })
      .first()
      .waitFor();
    await editor.fill("排除它");
    assert.ok(await button(room, "发送").isDisabled());
    await editor.press("Enter");
    assert.equal(posts.filter((p) => p === sendPath).length, 4);
  }, true);
  await button(room, "发送").and(room.locator(":enabled")).waitFor();
  assert.equal(await editor.inputValue(), "排除它");
  await count(4);
  step("取消不增加版本，模型选择澄清时不执行工具");
  await editor.press("Enter");
  await button(room, "取消").click();
  await room.getByText("已取消，本次没有修改词典。").waitFor();
  await count(5);
  const before = lookups();
  await send("帮我整理一下个人词典");
  const clarify = room
    .locator(".chat-exchange")
    .filter({ hasText: "帮我整理一下个人词典" });
  await clarify.getByText("词条", { exact: true }).waitFor();
  assert.equal(await button(clarify, "复制回答").count(), 1);
  assert.equal(lookups(), before);
  await count(6);
  step("回到日常话题，只带前面的普通问答");
  await button(room, "带上文 1 轮").waitFor();
  await send("接着讲讲 Go 的 channel。");
  await room.getByText("channel 用于传递数据。", { exact: true }).waitFor();
  await count(7);
  assert.equal(posts.filter((p) => p === "/api/chat/new").length, 1);
  await editor.fill("原会话草稿");
  await button(room, "新对话").click();
  assert.equal(await editor.inputValue(), "");
  await room.locator(".daily-history nav button").first().click();
  assert.equal(await editor.inputValue(), "原会话草稿");
  await editor.fill("");
  await page.setViewportSize({ width: 360, height: 740 });
  await room.getByText("channel 用于传递数据。", { exact: true }).waitFor();
  assert.ok(await room.evaluate((el) => el.scrollWidth <= el.clientWidth + 1));
  step("任务页打开工具所在的原对话，无重放");
  await page.setViewportSize({ width: 1280, height: 720 });
  await link(page, "任务").click();
  const tasks = region(page, "模型调用与对话任务");
  await button(tasks, "打开原会话").nth(1).click();
  await editor.waitFor({ timeout: 4000 });
  await room
    .getByText("太长了，以后敲 gr 就出这句吧", { exact: true })
    .waitFor();
  await room.getByText("channel 用于传递数据。", { exact: true }).waitFor();
  assert.equal(lookups(), before);
  await count(7);
  step("已有模型也能只查本机，不产生新请求");
  await editor.fill("查短码 grt");
  await button(room, "只在本机处理").click();
  await region(room, "词典查询结果")
    .getByText("grt", { exact: true })
    .first()
    .waitFor();
  assert.equal(lookups(), before + 1);
  assert.equal(posts.filter((p) => p === "/api/chat/send").length, 7);
  await count(7);
}
async function localBook({ page, step, count, posts }) {
  step("无配置，从词表进入对话，尚未发送不创建会话");
  await link(page, "词表").click();
  await button(page, "在对话里维护").click();
  const room = region(page, "连续对话");
  const editor = label(room, "消息");
  await editor.waitFor();
  assert.equal(posts.filter((p) => p === "/api/chat/new").length, 0);
  const send = async (text) => {
    await editor.fill(text);
    await button(room, "发送").and(room.locator(":enabled")).waitFor();
    await editor.press("Enter");
  };
  assert.equal(await editor.inputValue(), "我的词典现在怎么样？");
  await send("短码是什么意思？");
  await room.getByText(/短码是快捷短语的输入码/u).waitFor();
  await room.getByText(/查改词典无需配置/u).waitFor();
  await send("把知年加到词典");
  step("只补拼音，不另建记录");
  await room.getByText(/请接着输入拼音/u).waitFor();
  assert.ok(await button(room, "确认保存").isDisabled());
  await send("zhi nian");
  await region(room, "本次修改")
    .locator(".change-value")
    .getByText("zhi nian", { exact: true })
    .waitFor();
  await send("好");
  await room.getByText(/请核对这条修改/u).waitFor();
  assert.ok(!posts.includes("/api/chat/maintenance"));
  await button(room, "稍后继续").click();
  await room.getByText("已保留待办，可以稍后继续。").waitFor();
  step("从历史接手待办");
  await button(room, "新对话").click();
  await room.locator(".daily-history nav button").first().click();
  await room.getByRole("button", { name: /继续待办/u }).click();
  await button(room, "确认保存").click();
  await button(room, "允许读取并查看第 1 版").click();
  await room.getByText("知年", { exact: true }).first().waitFor();
  step("排除后丢回执，只查原待办");
  await send("排除它");
  await page.route(
    "**/api/chat/maintenance",
    async (route) => {
      const res = await route.fetch({ maxRedirects: 0, timeout: 5000 });
      assert.equal(res.status(), 200);
      await route.abort();
    },
    { times: 1 },
  );
  await button(room, "确认保存").click();
  await button(room, "允许读取并查看第 2 版").click();
  await room.getByText(/已排除，仍在本版/u).waitFor();
  assert.equal(posts.filter((x) => x === "/api/chat/maintenance").length, 2);
  step("词面里的否定词按原文预览，取消不落库");
  await send("给我的词库加一条「不用客气」，短码 byk");
  const quoted = region(room, "本次修改");
  await quoted
    .getByRole("heading", { name: "不用客气", exact: true })
    .waitFor();
  await quoted
    .locator(".change-value")
    .getByText("byk", { exact: true })
    .waitFor();
  await button(quoted, "取消").click();
  await room.getByText("已取消，本次没有修改词典。").waitFor();
  assert.ok(!posts.includes("/api/chat/send"));
  await count(0);
}
