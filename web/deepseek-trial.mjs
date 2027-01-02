/** 只构建并启动测试程序。工作台不能设置接收地址、挂载个人目录或把口令放进命令行。 */
import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, mkdir, writeFile, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { createInterface } from "node:readline";
import { promisify } from "node:util";

const note =
  "---\ntitle: 重庆银行接口联调\ntags:\n  - PostgreSQL\n  - 内部样本\n---\n# 正文标题\n\n合成正文标记，不参与挑词。\n";

/** 从仓库根运行，使用与产品相同的已构建前端，不改普通程序的启动参数或监听范围。 */
export async function withTestProgram(run) {
  const build = await mkdtemp(join(tmpdir(), "zhinian-trial-build-"));
  try {
    const executable = join(
      build,
      process.platform === "win32" ? "workbench.test.exe" : "workbench.test",
    );
    await promisify(execFile)(
      "go",
      ["test", "-c", "-trimpath", "-o", executable, "./internal/httpui"],
      { env: { ...process.env, GOPROXY: "off" } },
    );
    return await run(executable);
  } finally {
    await rm(build, { recursive: true, force: true });
  }
}

/** 只把同一个回调里明确要求重开的轮次放在同一数据根。每份副本都有独立用户区。 */
export async function withSample(executable, run) {
  const root = await mkdtemp(join(tmpdir(), "zhinian-3b-"));
  try {
    const profile = join(root, "profile");
    await mkdir(profile);
    const target = join(root, "output");
    async function launch(name, work) {
      // 两个模式共用同一组合成材料，正式路径也只运行 Go 测试程序内的回环接收端。
      const sample = name.replace(/^service-(?:custom-)?/u, "");
      const fields = ["words", "decline", "empty", "visibility"].includes(
        sample,
      );
      const src = join(root, "vault", "合成编号.md");
      if (fields) {
        await mkdir(join(root, "vault"));
        await writeFile(src, note);
      }
      if (fields || ["intent", "manual", "other", "clarify"].includes(sample))
        await mkdir(target);
      const child = spawn(
        executable,
        ["-test.run=^TestDeepSeekWorkbench$", "-offline-sample=" + name],
        {
          cwd: root,
          stdio: ["pipe", "pipe", "pipe"],
          env: {
            HOME: profile,
            USERPROFILE: profile,
            LOCALAPPDATA: profile,
            APPDATA: profile,
            TEMP: profile,
            TMP: profile,
            TMPDIR: profile,
            SystemRoot: process.env.SystemRoot,
          },
        },
      );
      const done = once(child, "close");
      let unexpected = false;
      child.stderr.on("data", () => {
        unexpected = true;
      });
      child.stdin.on("error", () => {
        unexpected = true;
      });
      const stdout = createInterface({ input: child.stdout });
      const pinLine = /^配对码 ([A-Z2-7]{8})$/u;
      let renewed;
      stdout.on("line", (line) => {
        const code = pinLine.exec(line);
        if (code) renewed?.(code[1]);
        const failed = /deepseek_(?:workbench|receiver)?_?test\.go:(\d+)/u.exec(
          line,
        );
        if (failed) console.error("本机测试未通过", sample, "行号", failed[1]);
        if (
          !/^(?:知年 http:\/\/127\.0\.0\.1:\d+\/|配对码 [A-Z2-7]{8}|计数 \d+ \d+ \d+|核对完成|已装配合成样本|PASS)$/u.test(
            line,
          )
        )
          unexpected = true;
      });
      const lines = stdout[Symbol.asyncIterator]();
      async function next(pattern) {
        const limit = setTimeout(() => child.kill(), 15000);
        try {
          // 手动试用收到的新码已显示在启动窗口。计数命令须读到自己的答复。
          let line;
          do {
            line = (await lines.next()).value ?? "";
          } while (renewed && pattern !== pinLine && pinLine.test(line));
          const match = pattern.exec(line);
          assert.ok(match);
          return match[1];
        } finally {
          clearTimeout(limit);
        }
      }
      const control = (cmd) => child.stdin.write(cmd + "\n");
      const pin = async (show) => {
        const code = await next(pinLine);
        renewed = show;
        return code;
      };
      const counts = async () => {
        control("counts");
        return (await next(/^计数 (\d+ \d+ \d+)$/u)).split(" ").map(Number);
      };
      const verify = async () => {
        control("check");
        await next(/^(核对完成)$/u);
      };
      try {
        const base = await next(/^知年 (http:\/\/127\.0\.0\.1:\d+)\/$/u);
        const result = await work({
          base,
          pin,
          counts,
          verify,
          async linuxFixture() {
            assert.equal(process.platform, "linux");
            control("linux-fixture");
            await next(/^(已装配合成样本)$/u);
          },
          release: () => control("release"),
          target,
          root,
        });
        if (fields || sample === "candidate" || sample === "first-candidate")
          assert.ok((await readFile(src, "utf8")) === note);
        return result;
      } finally {
        if (child.exitCode === null) child.stdin.end("stop\n");
        const limit = setTimeout(() => child.kill(), 10000);
        try {
          const [exit] = await done;
          assert.equal(exit, 0);
          assert.ok(!unexpected);
        } finally {
          clearTimeout(limit);
        }
      }
    }
    return await run(launch);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}

// 只有用户亲自运行此命令时才向启动终端展示短码。自动检查不转发子进程输出。
if (import.meta.main) {
  const groups = {
    chat: ["first", "second"],
    intent: ["intent"],
    words: ["words"],
  };
  const selected = process.argv[2];
  if (!Object.hasOwn(groups, selected))
    throw new Error("请选择 chat、intent 或 words。");
  const input = createInterface({
    input: process.stdin,
    output: process.stdout,
  });
  const lines = input[Symbol.asyncIterator]();
  try {
    await withTestProgram((exe) =>
      withSample(exe, async (launch) => {
        for (const sample of groups[selected]) {
          const keep = await launch(sample, async ({ base, pin, counts }) => {
            const code = await pin((newCode) =>
              console.log("新配对码", newCode),
            );
            console.log("仅限合成样本 · 打开", base, "配对码", code);
            console.log(
              sample === "first"
                ? "完成首问后按回车重启后台，输入 q 退出。"
                : "本次结束时按回车，退出后清理测试目录。",
            );
            const line = await lines.next();
            const [sent, received, valid] = await counts();
            console.log(
              "本次启动接管",
              sent,
              "次，实收",
              received,
              "次，完整匹配",
              valid,
              "次。",
            );
            return !line.done && line.value !== "q" && valid === 1;
          });
          if (!keep) break;
        }
      }),
    );
  } catch {
    console.error(
      "隔离试用未完成。请核对工具链、前端构建、临时目录和本机端口。",
    );
    process.exitCode = 1;
  } finally {
    input.close();
  }
}
