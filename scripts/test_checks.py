"""用内存副本验证检查器，保留合法改动和应拒绝的单点反例。"""

import io
import re
import tempfile
import unittest
from contextlib import redirect_stderr
from pathlib import Path
from unittest.mock import patch

from check import check_product_scope, check_sources, lint_source, read_source, run_tests
from check_messages import check_message, check_range
from lint_docs import ARCHITECTURE, COMMENTS, ENTRY, GUIDE, PLAN, RULES, WORKFLOW, validate


class EntryTests(unittest.TestCase):
    def test_format_and_script_syntax(self):
        lint_source(Path("example.py"), "value = 1\n")
        lint_source(Path("example.md"), "换行  \n下一行\n")
        for text, reason in [("x = 1", "换行"), ("x = 1 \n", "行尾"), ("x =\n", "语法")]:
            with self.subTest(reason=reason), self.assertRaisesRegex(ValueError, reason):
                lint_source(Path("example.py"), text)

    def test_no_token_in_diagnostics(self):
        lint_source(Path("test.md"), "task-" + "x" * 40 + "\n")
        for marker in ["sk-" + "Z" * 30, "ghp_" + "A" * 36, "-----BEGIN " + "PRIVATE KEY-----"]:
            with self.subTest(prefix=marker[:3]):
                with self.assertRaisesRegex(ValueError, "凭据") as error:
                    lint_source(Path("test.md"), f"示例\n{marker}\n")
                self.assertIn("test.md:2", str(error.exception))
                self.assertNotIn(marker, str(error.exception))

    def test_fixture_checks_do_not_treat_notes_as_repository_docs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            guide = root / "README.md"
            guide.write_text("工程指南\n", encoding="utf-8")
            folder = root / "internal/app/testdata/vault/合成"
            folder.mkdir(parents=True)
            for suffix in (".md", ".txt", ".json"):
                with self.subTest(suffix=suffix):
                    path = folder / ("样本" + suffix)
                    path.write_text("sk-" + "x" * 32 + "\n", encoding="utf-8")
                    with self.assertRaisesRegex(ValueError, "凭据"):
                        check_sources(root)
                    path.write_bytes(b"bad \n")
                    with self.assertRaisesRegex(ValueError, "行尾"):
                        check_sources(root)
                    path.write_text("合成样本\n", encoding="utf-8")
                    self.assertEqual(check_sources(root), {Path("README.md"): "工程指南\n"})
                    path.unlink()

    def test_invalid_text(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "bad.md"
            path.write_bytes(b"\xff")
            with self.assertRaisesRegex(ValueError, r"bad.md.*UTF-8"):
                read_source(path)

    def test_no_read_through_link(self):
        # Windows 创建符号链接可能需要额外权限，模拟解析后路径发生变化。
        with patch.object(Path, "resolve", return_value=Path("outside")), patch.object(Path, "read_text") as read:
            with self.assertRaisesRegex(ValueError, "链接"):
                read_source(GUIDE)
            read.assert_not_called()

    def test_no_empty_or_incomplete_suite(self):
        def skip():
            raise unittest.SkipTest("模拟缺少环境")

        def fail():
            self.fail("模拟断言失败")

        # 内层套件刻意失败，只核外层入口是否正确拒绝，避免把预期的失败混进日志。
        with redirect_stderr(io.StringIO()):
            for cases, reason in [([], "未发现"), ([skip], "跳过"), ([fail], "失败")]:
                with self.subTest(reason=reason), self.assertRaisesRegex(ValueError, reason):
                    run_tests(unittest.TestSuite(map(unittest.FunctionTestCase, cases)))
            run_tests(unittest.TestSuite([unittest.FunctionTestCase(lambda: None)]))

    def test_product_code_needs_product_checks(self):
        for name in ("go.mod", "internal/app/app.go", "web/package.json", "web/src/app.tsx"):
            with self.subTest(name=name), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                check_product_scope(root)
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.touch()
                with self.assertRaisesRegex(ValueError, "接入"):
                    check_product_scope(root)


class MessageTests(unittest.TestCase):
    title = "feat(archive): 支持按版本核对归档证据"
    tasks = {"A-03", "A-05"}
    template = Path(".github/pull_request_template.md")

    def test_template_in_text_checks(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            path = root / self.template
            path.parent.mkdir()
            path.write_text("## 变更内容 \n", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "行尾"):
                check_sources(root)
            path.write_text("## 变更内容\n", encoding="utf-8")
            self.assertEqual(check_sources(root), {})

    def test_title_and_task_footer(self):
        check_message("docs(git): 说明提交和推送流程", self.tasks)
        check_message("fix(backup): 核对 ZIP 的 SHA-256 摘要", self.tasks)
        check_message("fix(httpui): 拒绝过期配对码\n\nTask: A-03\n", self.tasks)
        check_message(self.title + "\n\n只返回获准版本。\n\nTask: A-03, A-05\n", self.tasks)
        for wrong in ("A-05 核对归档证据", "change(archive): 核对证据", "feat: 核对证据",
                      "feat(Archive): 核对证据", "feat(archive)：核对证据", "feat(archive):  核对证据",
                      "feat(archive): [A-05] 核对证据", "feat(archive): ", "feat(archive): 核对证据。"):
            with self.subTest(title=wrong), self.assertRaisesRegex(ValueError, "标题"):
                check_message(wrong, self.tasks)
        for wrong in ("\n没有空行", "\n\n正文\nTask: A-05", "\n\nTask: A-05\n\n后续正文",
                      "\n\ntask: A-05", "\n\nTask：A-05", "\n\nTask: A-5", "\n\nTask: A-99",
                      "\n\nTask: A-03, A-03", "\n\nTask: A-03\nTask: A-05"):
            with self.subTest(footer=wrong), self.assertRaisesRegex(ValueError, "空行|Task"):
                check_message(self.title + wrong, self.tasks)

    def test_pending_range(self):
        # 首尾均合法，中间的多行消息有误，必须定位到出错提交且不得回显正文。
        def record(digit, title):
            return (digit * 40 + "\0" + title + "\n\n内部说明\n\nTask: A-05\n\0").encode()

        head = record("1", self.title)
        tail = record("3", "test(archive): 验证重启恢复")
        with patch("check_messages.subprocess.check_output", return_value=head + tail):
            self.assertEqual(check_range("origin/main..HEAD", self.tasks), 2)
            self.assertEqual(check_range("HEAD^..topic/phase-a", self.tasks), 2)
        bad = head + record("2", "A-05 核对证据") + tail
        with patch("check_messages.subprocess.check_output", return_value=bad):
            with self.assertRaisesRegex(ValueError, "2222222.*标题") as error:
                check_range("origin/main..HEAD", self.tasks)
            self.assertNotIn("内部说明", str(error.exception))
        with patch("check_messages.subprocess.check_output", return_value=b""):
            with self.assertRaisesRegex(ValueError, "没有提交"):
                check_range("HEAD..HEAD", self.tasks)

    def test_range_requires_two_explicit_endpoints(self):
        with patch("check_messages.subprocess.check_output", return_value=b"") as run:
            for value in ("HEAD", "--all", "main...HEAD", "..HEAD", "main..", "main..topic..HEAD"):
                with self.subTest(value=value), self.assertRaisesRegex(ValueError, "基准"):
                    check_range(value, self.tasks)
            run.assert_not_called()

    def test_range_rejects_broken_output_without_disclosing_messages(self):
        sha = b"1" * 40 + b"\0"
        marker = b"ghp_" + b"a" * 30
        for raw, problem in [(sha + b"unfinished", "不完整"), (b"not-a-sha\0text\0", "提交编号"),
                             (sha + b"\xff\0", "UTF-8"), (sha + self.title.encode() + b"\n\n" + marker + b"\0", "凭据")]:
            with self.subTest(problem=problem), patch("check_messages.subprocess.check_output", return_value=raw):
                with self.assertRaisesRegex(ValueError, problem) as error:
                    check_range("main..HEAD", self.tasks)
                self.assertNotIn(marker.decode(), str(error.exception))

    def test_pr_sections_need_content(self):
        start = self.title + "\n\n"
        body = "## 变更内容\n\n按版本查原文。\n\n## 验证结果\n\n已测重导。\n\n## 风险与待办\n\n尚待复核。"
        footer = "\n\nTask: A-03, A-05\n"
        check_message(start + body + footer, self.tasks, pr=True)
        for wrong in ("", "只有简述", body.replace("## 验证结果", "## 变更内容"),
                      body.replace("已测重导。", "<!-- 在此记录验证 -->"), body.replace("尚待复核。", "")):
            with self.subTest(body=wrong), self.assertRaisesRegex(ValueError, "PR"):
                check_message(start + wrong + footer, self.tasks, pr=True)

    def test_workflow_example_and_pr_template(self):
        example = re.search(r"(?ms)^```text\n(.*?)^```$", read_source(WORKFLOW))
        self.assertIsNotNone(example)
        check_message(example[1], self.tasks)
        template = read_source(self.template)
        with self.assertRaisesRegex(ValueError, "PR"):
            check_message(self.title + "\n\n" + template, self.tasks, pr=True)
        filled = re.sub(r"(?m)^## (.+)$", r"## \1\n\n示例说明。", template)
        check_message(self.title + "\n\n" + filled, self.tasks, pr=True)


class DocumentTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        paths = [*Path(".").glob("*.md"), *Path("docs").rglob("*.md")]
        cls.docs = {p: read_source(p) for p in paths}

    def reject(self, path, old, new, reason):
        """先确认样本确实变了，防止文案调整后误测原文。"""
        self.assertTrue(old in self.docs[path] and old != new, f"{path} 反例需要更新")
        changed = self.docs[path].replace(old, new, 1)
        with self.assertRaisesRegex(ValueError, reason):
            validate({**self.docs, path: changed})

    def test_current_documents(self):
        self.assertIn("结构检查通过", validate(self.docs))

    def test_rule_retirement_and_non_rule_number(self):
        body = re.sub(
            r"(?ms)^### CMT-08 .*?(?=^<a name=|\Z)",
            "CMT-08 已并入 [CMT-07](#cmt-07)。\n\nUTF-16\n",
            self.docs[COMMENTS],
        )
        self.assertIn("UTF-16", body)
        validate({**self.docs, COMMENTS: body})

    def test_rule_identity(self):
        self.reject(RULES, "### DEV-01 ", "### ", "编号")
        self.reject(RULES, "### DEV-02 ", "### DEV-01 ", "重号")
        self.reject(COMMENTS, "### CMT-01 ", "### DEV-01 ", "重号|编号")
        self.reject(COMMENTS, "**反例**", "反例", "CMT-01")
        self.reject(ENTRY, "# ", "# " + "字" * 1400, "上限")

    def test_navigation_and_numbered_links(self):
        self.reject(GUIDE, "| 01 |", "| 02 |", "场景")
        nav = re.search(r"\[[^]]+\]\(docs/AGENTS.md\)", self.docs[ENTRY])[0]
        self.reject(ENTRY, nav, f"`{nav}`", "入口")
        link = re.search(r"\[A-01\]\(([^)]+)\)", self.docs[GUIDE])[1]
        target = re.search(r"\[A-11\]\(([^)]+)\)", self.docs[GUIDE])[1]
        self.reject(GUIDE, target, link, "A-11")
        self.reject(ENTRY, "docs/engineering/workflow.md", "docs/engineering/checks.md", "入口")

    def test_additional_documents(self):
        page = Path("docs/engineering/new.md")
        for link, reason in [
            ("absent.md", "文件"),
            ("../architecture.md#absent", "锚点"),
            ("../../../outside.md", "越界"),
        ]:
            with self.subTest(link=link), self.assertRaisesRegex(ValueError, rf"new.md:2.*{reason}"):
                validate({**self.docs, page: f"# 新文档\n[示例]({link})\n"})
        validate({**self.docs, page: "# 新文档\n[示例](../architecture.md#agent-native)\n"})

    def test_prompt_and_trace(self):
        prompt = self.docs[PLAN].split("\n## 8 ")[1]
        self.reject(PLAN, prompt, prompt.replace("SEC-02", ""), "提示词")
        self.reject(PLAN, "**场景**　32、12", "**场景**　32", "A-01")
        self.reject(PLAN, "### A-02 ", "### A-01 ", "重复")

    def test_prerequisites(self):
        for value, reason in [
            ("A-99", "未知.*A-99"),
            ("A-01、A-01", "重复.*A-01"),
            ("A-02", "循环.*A-02"),
            ("A-03", "循环.*A-02"),
        ]:
            with self.subTest(value=value):
                self.reject(PLAN, "**前置**　A-01　", f"**前置**　{value}　", reason)

    def test_architecture_graph(self):
        row = re.search(r"^\| `internal/local` .+$", self.docs[ARCHITECTURE], re.M)[0]
        self.reject(ARCHITECTURE, row, row.replace("| 无 |", "| `app` |"), "循环.*local")
        self.reject(ARCHITECTURE, row, row.replace("| 无 |", "| `ghost` |"), "未知.*ghost")
        self.reject(ARCHITECTURE, row, row + "\n" + row, "重复.*local")
        self.reject(ARCHITECTURE, "|---|---|---|---|\n| `cmd/zhinian`", "| `cmd/zhinian`", "分隔")

    def test_fences(self):
        self.reject(COMMENTS, "```go\n", "```\n", "语言")
        self.reject(COMMENTS, "```go\n", "````go\n", "未闭合")
        example = "\n~~~text\n[A-99](absent.md)\n~~~\n"
        validate({**self.docs, GUIDE: self.docs[GUIDE] + example})

class ProductTests(unittest.TestCase):
    def test_go_integration(self):
        # 合法工程不再被旧的“出现产品代码就失败”兜底拦截。
        # 只建立入口标记，禁止复制源码目录时跟随无关文件或链接。
        with tempfile.TemporaryDirectory() as temp, patch("shutil.copytree") as copy:
            root = Path(temp)
            (root / "go.mod").write_text("module example.org/demo\n")
            (root / "internal/app").mkdir(parents=True)
            (root / "internal/app/app.go").write_text("package app\n")
            check_product_scope(root)
            copy.assert_not_called()

    def test_go_dependencies(self):
        from product import check_imports
        module = "example.org/demo"
        graph = {"app": [], "httpui": ["app"], "local": [], "distill": [],
                 "model": [], "library": ["archive"], "archive": []}

        def package(name, target):
            return {"ImportPath": f"{module}/internal/{name}", "Module": {"Path": module},
                    "Imports": [f"{module}/internal/{target}", "time"],
                    "TestImports": [f"{module}/internal/model"]}

        check_imports([package("httpui", "app"), package("library", "archive")], graph)
        for source, dest in [("local", "app"), ("distill", "model"), ("other", "app")]:
            with self.subTest(source=source), self.assertRaisesRegex(ValueError, f"ARCH-01.*{source}"):
                check_imports([package(source, dest)], graph)
        with self.assertRaisesRegex(ValueError, "未发现"):
            check_imports([], graph)

    def test_missing_tool(self):
        from product import run
        with self.assertRaisesRegex(ValueError, "absent-tool"):
            run("zhinian-absent-tool")

    def test_go_unexecuted(self):
        from product import check_tests
        passed = '{"Action":"pass","Test":"TestRequired","Package":"example.org/demo/internal/app"}'
        required = {'example.org/demo/internal/app'}
        check_tests(passed, required)
        tools_only = passed.replace("internal/app", "scripts/godoc")
        with self.assertRaisesRegex(ValueError, "未执行.*godoc"):
            check_tests(passed, required | {"example.org/demo/scripts/godoc"})
        for events in ("", '{"Action":"pass"}', tools_only, passed + '\n{"Action":"skip","Test":"TestMissing"}'):
            with self.assertRaisesRegex(ValueError, "未执行|跳过"):
                check_tests(events, required)

    def test_tools_also_require_tests(self):
        from product import go_packages
        packages = {p["ImportPath"] for p in go_packages({})}
        self.assertTrue(any(p.endswith("/scripts/godoc") for p in packages))
        self.assertTrue(any(p.endswith("/internal/app") for p in packages))
        self.assertFalse(any("/web/node_modules/" in p for p in packages))

    def test_complete_web_project(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for name in ("package.json", "package-lock.json", "tsconfig.json", "src/app.tsx"):
                path = root / "web" / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.touch()
            check_product_scope(root)

    def test_embedded_resources(self):
        from product import check_assets
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for name in ("app.js", "app.css"):
                (root / name).write_text("local")
            with self.assertRaisesRegex(ValueError, "index.html"):
                check_assets(root)
            html = '<link rel="stylesheet" href="/app.css"><script src="/app.js"></script>'
            (root / "index.html").write_text(html)
            check_assets(root)
            for bad in (html.replace("app.css", "missing.css"), html + '<script src="//invalid.example"></script>'):
                (root / "index.html").write_text(bad)
                with self.assertRaisesRegex(ValueError, "资源"):
                    check_assets(root)

    def test_typescript_rejects_invalid_code(self):
        from product import typecheck
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            source = root / "input.ts"
            config = root / "tsconfig.json"
            source.write_text("const n: number = 1;")
            config.write_text('{"compilerOptions":{"strict":false}}')
            with self.assertRaisesRegex(ValueError, "strict"):
                typecheck(config)
            config.write_text('{"compilerOptions":{"strict":true,"noCheck":true}}')
            with self.assertRaisesRegex(ValueError, "noCheck"):
                typecheck(config)
            config.write_text('{"compilerOptions":{"strict":true}}')
            typecheck(config)
            for code, error in [
                ("const n: number = null;", "TS2322"),
                ("function run(s:'a'|'b'){if(s==='a')return;const x:never=s;}", "TS2322"),
            ]:
                source.write_text(code)
                with redirect_stderr(io.StringIO()), self.assertRaisesRegex(ValueError, error):
                    typecheck(config)

    def test_typescript_entries_cannot_shadow_each_other_on_windows(self):
        from product import typecheck
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            config = root / "tsconfig.json"
            config.write_text('{"compilerOptions":{"strict":true}}', encoding="utf-8")
            (root / "src").mkdir()
            (root / "src/view.ts").touch()
            page = root / "src/View.tsx"
            page.touch()
            with self.assertRaisesRegex(ValueError, "Windows"):
                typecheck(config)
            page = page.rename(root / "src/View.d.ts")
            with self.assertRaisesRegex(ValueError, "Windows"):
                typecheck(config)
            page.rename(root / "src/ViewPane.d.ts")
            (root / "src/Straße.tsx").touch()
            (root / "src/Strasse.ts").touch()
            typecheck(config)

    def test_web_test_counts(self):
        from product import web_counts
        result = "# tests 3\n# pass 3\n# skipped 0\n# todo 0\n"
        self.assertEqual(web_counts(result), 3)
        for bad in ("", result.replace("3", "0"), result.replace("pass 3", "pass 2"), result.replace("todo 0", "todo 1")):
            with self.assertRaisesRegex(ValueError, "Web"):
                web_counts(bad)

    def test_go_pipeline_catches_missing_tool_events(self):
        # 同时覆盖清单过滤与测试汇总，单测两端看不出中间漏传工具包。
        import json
        from product import check_go
        module = "example.org/demo"
        packages = [{"Module": {"Path": module}, "ImportPath": f"{module}/{name}",
                     "Dir": str(Path.cwd() / name)} for name in ("internal/app", "scripts/godoc")]
        app_only = json.dumps({"Action": "pass", "Test": "TestApp", "Package": packages[0]["ImportPath"]})

        def commands(*cmd, **kwargs):
            if cmd[:2] == ("go", "env"):
                return "go" + Path("go.mod").read_text().split("\ngo ")[1].split()[0]
            if cmd[:2] == ("go", "list"):
                return "\n".join(map(json.dumps, packages))
            if cmd[:2] == ("go", "test"):
                return app_only
            return ""

        with patch("product.run", side_effect=commands), patch("builtins.print"):
            with self.assertRaisesRegex(ValueError, "未执行.*godoc"):
                check_go("ci", read_source(ARCHITECTURE))

    def test_full_executes_browser_on_built_program(self):
        from product import build_program
        with patch("product.run") as invoke, patch("builtins.print"):
            build_program("full")
        calls = [c.args for c in invoke.call_args_list]
        native = next(cmd for cmd in calls if cmd[:2] == ("go", "build"))
        self.assertIn(("node", "web/e2e.mjs", native[native.index("-o") + 1]), calls)
