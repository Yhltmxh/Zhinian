"""离线核对提交消息与 PR 文案的格式。"""

import argparse
import re
import subprocess
import sys
from pathlib import Path

from check import lint_source, read_source
from lint_docs import PLAN

TITLE = re.compile(
    r"(?:feat|fix|docs|test|refactor|perf|build|ci|style|chore|revert)"
    r"\([a-z][a-z0-9]*(?:-[a-z0-9]+)*\): \S.*"
)
PR_SECTIONS = ["变更内容", "验证结果", "风险与待办"]


def check_message(text, tasks, *, pr=False):
    """按同一份任务清单核对待提交的消息。"""
    lines = text.rstrip("\n").split("\n")
    title = lines[0]
    # 任务号可紧贴中文，不能误拦 SHA-256 等标识符。
    if (not TITLE.fullmatch(title) or not re.search(r"[\u3400-\u9fff]", title)
            or re.search(r"(?<![a-zA-Z0-9])A-[0-9]+|[。.\s]$|[\x00-\x1f]", title)):
        raise ValueError("标题应为 type(scope): 中文摘要，任务号移至末尾，结尾不加句号")
    if len(lines) > 1 and lines[1]:
        raise ValueError("标题与正文或尾注之间须留空行")

    lint_source(Path("pr.md" if pr else "message.txt"), "\n".join(lines) + "\n")
    body = lines[2:]
    for i, line in enumerate(lines):
        if not re.match(r"\s*task\s*[:：]", line, re.I):
            continue
        if i != len(lines) - 1 or lines[i - 1] or not line.startswith("Task: "):
            raise ValueError("Task 须独占最后一行，与上文空一行")
        ids = line[6:].split(", ")
        if not set(ids) <= tasks or len(ids) != len(set(ids)):
            raise ValueError("Task 需使用计划中的任务号，多个编号以逗号和空格分隔，不能重复")
        body = lines[2:i]
    if pr:
        _check_pr_sections("\n".join(body))


def _check_pr_sections(body):
    # 模板注释与任务号都不能充当验证证据或待办说明。
    visible = re.sub(r"<!--.*?(?:-->|\Z)", "", body, flags=re.S)
    parts = re.split(r"^## ([^\n]*)$", visible, flags=re.M)
    if parts[1::2] != PR_SECTIONS or not all(section.strip() for section in parts[2::2]):
        raise ValueError("请依次填写 PR 的三个小节（" + "、".join(PR_SECTIONS) + "）")


def check_range(revisions, tasks):
    """读取显式两端之间的提交，不更改工作区、索引或引用。"""
    endpoints = revisions.split("..")
    if (len(endpoints) != 2 or "..." in revisions
            or any(not re.fullmatch(r"\w[\w./+-]*(?:[~^][0-9]*)*", end) for end in endpoints)):
        raise ValueError("范围应为 基准..目标，例如 origin/main..HEAD")
    # 用 NUL 分隔完整消息，避免空行或多段正文被误认成下一笔提交。
    try:
        data = subprocess.check_output(
            ["git", "log", "-z", "--no-notes", "--no-show-signature", "--format=%H%x00%B",
             "--encoding=UTF-8", "--end-of-options", revisions, "--"],
            stderr=subprocess.PIPE,
        )
    except (OSError, subprocess.CalledProcessError):
        raise ValueError("无法读取提交范围，请核对 Git、引用和本地历史") from None
    if not data:
        raise ValueError("范围内没有提交")
    fields = data.split(b"\0")
    if len(fields) % 2 != 1 or fields[-1]:
        raise ValueError("提交记录不完整")
    for i in range(0, len(fields) - 1, 2):
        sha, message = fields[i:i + 2]
        if not re.fullmatch(rb"[0-9a-f]{40}|[0-9a-f]{64}", sha):
            raise ValueError("提交编号无法识别")
        try:
            check_message(message.decode("utf-8"), tasks)
        except UnicodeDecodeError:
            raise ValueError(f"{sha[:12].decode()} 消息需要 UTF-8 文本") from None
        except ValueError as exc:
            raise ValueError(f"{sha[:12].decode()} {exc}") from None
    return len(fields) // 2


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("commit", "range", "pr"))
    parser.add_argument("source", help="UTF-8 消息文件或 基准..目标")
    args = parser.parse_args()
    tasks = set(re.findall(r"^### (A-[0-9]{2}) ", read_source(PLAN), re.M))
    if args.mode == "range":
        count = check_range(args.source, tasks)
    else:
        check_message(read_source(Path(args.source)), tasks, pr=args.mode == "pr")
        count = 1
    print(f"{count} 份消息格式通过")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError) as exc:
        sys.exit(f"消息检查失败 {exc}")
