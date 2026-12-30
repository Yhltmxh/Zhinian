"""本地和 CI 共用的离线检查入口。"""

import argparse
import os
import re
import subprocess
import sys
import unittest
from pathlib import Path

from lint_docs import ARCHITECTURE, LIMITS, validate
from product import build_program, check_go, check_web

TOKEN = re.compile(
    r"-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----|\b(?:sk-|gh[pousr]_|github_pat_)[\w-]{24,}",
    re.ASCII,
)
FILES = ("*.md", "docs/**/*.md", ".gitattributes", ".gitignore", "scripts/**/*.py",
         ".github/pull_request_template.md", ".github/workflows/*.yml", ".github/workflows/*.yaml",
         "go.mod", "go.sum", "*.go", "cmd/**/*.go", "internal/**/*.go", "scripts/**/*.go",
         "internal/**/testdata/**/*.json", "internal/**/testdata/**/*.md", "internal/**/testdata/**/*.txt",
         ".node-version", "web/*.json", "web/*.mjs", "web/*.html", "web/src/**/*.tsx", "web/src/**/*.ts",
         "web/src/**/*.css", "web/tests/**/*.mjs")


def read_source(path):
    """读取仓库中的 UTF-8 检查对象。"""
    # 先检查路径，避免项目内的链接把个人文件带入检查范围。
    if path.resolve() != path.absolute() or not path.is_file():
        raise ValueError(f"{path} 检查对象不能是链接或特殊文件")
    try:
        return path.read_text(encoding="utf-8")
    except UnicodeDecodeError:
        raise ValueError(f"{path} 需要 UTF-8 文本") from None


def lint_source(path, text):
    """检查文本格式、凭据标记和脚本语法。"""
    for number, line in enumerate(text.splitlines(), 1):
        if TOKEN.search(line):
            # 禁止把匹配行或原始标记写入本地和远程日志。
            raise ValueError(f"{path}:{number} 疑似凭据，请移出并核查泄露范围")
        trailing = line[len(line.rstrip(" \t")):]
        if trailing and not (path.suffix == ".md" and trailing == "  " and line.strip()):
            raise ValueError(f"{path}:{number} 行尾多余空白")
    if text and not text.endswith("\n"):
        raise ValueError(f"{path} 缺末尾换行")
    if path.suffix == ".py":
        try:
            compile(text, str(path), "exec")
        except SyntaxError as exc:
            raise ValueError(f"{path}:{exc.lineno} Python 语法错误") from None


def check_product_scope(root):
    """产品代码出现时，防止仅靠文档检查报绿。"""
    markers = ("go.mod", "*.go", "cmd/**/*.go", "internal/**/*.go")
    if any(any(root.glob(pattern)) for pattern in markers):
        if not (root / "go.mod").is_file() or not any(root.glob("internal/**/*.go")):
            raise ValueError("Go 工程不完整，请按 checks.md 接入检查")
    markers = ("web/package.json", "web/tsconfig.json", "web/src/**/*.ts", "web/src/**/*.tsx")
    if any(any(root.glob(pattern)) for pattern in markers):
        for name in ("package.json", "package-lock.json", "tsconfig.json", "src/app.tsx"):
            if not (root / "web" / name).is_file():
                raise ValueError(f"Web 工程缺 {name}，请按 checks.md 接入检查")


def run_tests(suite):
    """执行自测并检查是否有用例未运行。"""
    result = unittest.TextTestRunner().run(suite)
    if result.skipped or result.expectedFailures:
        raise ValueError("自测包含跳过或预期失败的用例")
    if not result.testsRun:
        raise ValueError("未发现自测用例")
    if not result.wasSuccessful():
        raise ValueError("自测失败")


def check_sources(root):
    """检查仓库文本，只将工程文档交给结构和链接检查。"""
    documents = {}
    for pattern in FILES:
        for path in sorted(root.glob(pattern)):
            name = path.relative_to(root)
            text = read_source(path)
            lint_source(name, text)
            if name.suffix == ".md" and (name.parent == Path(".") or name.parts[0] == "docs"):
                documents[name] = text
    return documents


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("quick", "ci", "full"))
    mode = parser.parse_args().mode
    os.chdir(Path(__file__).resolve().parents[1])
    documents = check_sources(Path("."))
    print(validate(documents), flush=True)
    for path, (target, _) in LIMITS.items():
        if len(documents[path]) > target:
            print(f"警告 {path} 超出 {target} 字目标，先精简", flush=True)
    check_product_scope(Path("."))
    check_web(mode)
    check_go(mode, documents[ARCHITECTURE])
    if mode != "quick":
        run_tests(unittest.defaultTestLoader.discover("scripts"))
        build_program(mode)
    if mode == "full":
        # 独立解释器才能验证 -O 移除 assert 后，违规样本仍被拒绝。
        print("以 Python 优化模式复跑 CI 检查", flush=True)
        result = subprocess.run([sys.executable, "-B", "-O", __file__, "ci"])
        if result.returncode:
            sys.exit(result.returncode)
    print(f"{mode} 通过。覆盖范围见 checks.md。干净 Windows 环境和阶段验收另验。")


if __name__ == "__main__":
    try:
        main()
    except ValueError as exc:
        sys.exit(f"检查失败 {exc}")
