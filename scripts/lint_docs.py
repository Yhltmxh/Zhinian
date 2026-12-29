"""核对知年的文档、规则和阶段 A 验收映射。"""

import re
from graphlib import CycleError, TopologicalSorter
from pathlib import Path

ENGINEERING = Path("docs/engineering")
ENTRY = Path("AGENTS.md")
DOCS_ENTRY = Path("docs/AGENTS.md")
RULES = ENGINEERING / "standards.md"
COMMENTS = ENGINEERING / "COMMENT-STANDARD.md"
GUIDE = ENGINEERING / "checks.md"
WORKFLOW = ENGINEERING / "workflow.md"
PLAN = Path("docs/phase-a-plan.md")
ARCHITECTURE = Path("docs/architecture.md")
REQ = Path("docs/requirements/个人助手需求说明书-v1.0-完整版.md")
REQUIRED = (
    ENTRY, DOCS_ENTRY, RULES, COMMENTS, GUIDE, WORKFLOW,
    ENGINEERING / "references.md", PLAN, ARCHITECTURE, REQ,
)
LIMITS = {ENTRY: (1200, 1400), DOCS_ENTRY: (1200, 1400), RULES: (15000, 16000)}
LAST = {
    RULES: dict(DEV=6, ARCH=5, GO=5, DATA=5, SEC=3, WEB=5, AI=8, QA=4),
    COMMENTS: dict(CMT=8),
}
PREFIXES = "|".join(area for areas in LAST.values() for area in areas)
KEY = rf"(?:{PREFIXES})-\d+"


def _require(ok, *issue):
    if not ok:
        raise ValueError(" ".join(map(str, issue)))


def _check_dependencies(path, graph):
    # TopologicalSorter 会自动补上未知节点，须先核对前置项有独立定义。
    for node, deps in graph.items():
        for dep in deps:
            _require(dep in graph, path, node, "未知依赖", dep)
            _require(deps.count(dep) == 1, path, node, "重复依赖", dep)
    try:
        TopologicalSorter(graph).prepare()
    except CycleError as exc:
        raise ValueError(f"{path} 依赖循环 {' → '.join(exc.args[1])}") from None


def _check_architecture(text):
    """按架构第 2 节的表头定位，核对设计中的短包名和直接依赖上限。"""
    header = " | A 允许直接引用的项目包 |\n"
    _require(text.count(header) == 1, ARCHITECTURE, "缺唯一依赖表")
    rows = text.split(header)[1].split("\n\n")[0].splitlines()
    _require(len(rows) > 1, ARCHITECTURE, "空依赖表")
    _require(re.fullmatch(r"\|(?: *:?-+:? *\|){4}", rows[0]), ARCHITECTURE, "依赖表缺分隔行")
    graph = {}
    for row in rows[1:]:
        cells = [c.strip() for c in row.strip("|").split("|")]
        _require(len(cells) == 4, ARCHITECTURE, "依赖表列数")
        location = re.fullmatch(r"`(?:cmd|internal)/(\w+)`", cells[0])
        _require(location, ARCHITECTURE, "包位置格式")
        name = location[1]
        _require(name not in graph, ARCHITECTURE, "重复包名", name)
        deps = cells[3]
        _require(re.fullmatch(r"无|`\w+`(?:、`\w+`)*", deps), ARCHITECTURE, name, "依赖列格式")
        graph[name] = re.findall(r"`(\w+)`", deps)
    _check_dependencies(ARCHITECTURE, graph)
    return len(graph)


def _prose(path, text):
    """围栏内的示例不参与编号和链接校验。保留行号供定位。"""
    lines = text.split("\n")
    fence = None
    for i, line in enumerate(lines):
        if fence:
            if fence.fullmatch(line):
                fence = None
            lines[i] = ""
        elif match := re.match(r"^ {0,3}(`{3,}|~{3,})(.*)", line):
            marker, language = match.groups()
            start = i + 1
            _require(language.strip(), f"{path}:{start} 代码围栏缺语言")
            fence = re.compile(rf" {{0,3}}{marker[0]}{{{len(marker)},}}[ \t]*")
            lines[i] = ""
    if fence:
        raise ValueError(f"{path}:{start} 代码围栏未闭合")
    return "\n".join(lines)


def _slug(title):
    return re.sub(r"[^\w -]", "", title.lower()).replace(" ", "-")


def _rules(texts):
    owner = {}
    retired = 0
    for path, areas in LAST.items():
        body = texts[path]
        expected = {f"{area}-{i:02}" for area, end in areas.items() for i in range(1, end + 1)}
        active = re.findall(r"^### ([A-Z]+-\d+) ", body, re.M)
        merged = re.findall(rf"^({KEY}) 已并入 \[({KEY})\]\(#[^)]+\)。$", body, re.M)
        ids = active + [old for old, new in merged]
        _require(len(ids) == len(set(ids)) and not set(ids).intersection(owner), path, "规则重号")
        _require(set(ids) == expected, path, "编号与已分配范围不符", sorted(expected ^ set(ids)))
        for old, new in merged:
            _require(new in active, "退役指引须直达本页有效规则", old, new)
        retired += len(merged)
        for code in ids:
            owner[code] = path
            anchor = f'<a name="{code.lower()}"></a>'
            title = ("### " if code in active else "") + code + " "
            _require(body.count(anchor) == 1 and anchor + "\n\n" + title in body, path, "锚点错位", code)
            if code in active:
                section = body.split(anchor)[1].split('<a name="')[0]
                for marker in ("**正例**", "**反例**", "**验证**"):
                    _require(marker in section, path, code, "缺", marker)

    return owner, retired


def _tasks(body, requirements):
    tasks, scenes, prerequisites = {}, {}, {}
    for block in re.split(r"(?m)^### (?=A-\d+ )", body)[1:]:
        title = block.splitlines()[0]
        task = title.split()[0]
        _require(re.fullmatch(r"A-\d\d", task) and task not in tasks, PLAN, "任务编号错误或重复", task)
        if task == "A-01":
            _require("SEC-02" in block, PLAN, task, "缺 SEC-02")
        tasks[task] = _slug(title)
        info = re.findall(r"^- \*\*前置\*\*　(.+?)　·　.*\*\*场景\*\*　(.+)$", block, re.M)
        _require(len(info) == 1, PLAN, task, "缺唯一前置与场景清单")
        deps, nums = info[0]
        prerequisites[task] = [] if deps == "无" else deps.split("、")
        scenes[task] = sorted(nums.split("、"))
    _check_dependencies(PLAN, prerequisites)

    sections = re.findall(r"(?ms)^### 7\.[126] .*?(?=^##|\Z)", requirements)
    required = sorted(re.findall(r"^\| (\d\d) \|", "\n".join(sections), re.M))
    trace = re.findall(r"^\| (\d\d) \| [^|]+ \| ([^|]+) \|", body, re.M)
    acceptance = scenes.pop("A-26", [])
    _require(required and required == sorted(n for n, _ in trace) == acceptance, PLAN, "核需求、追溯表与 A-26")
    mapped = {task: [] for task in scenes}
    for n, ids in trace:
        for task in ids.split("、"):
            _require(task in mapped and n not in mapped[task], PLAN, n, task)
            mapped[task].append(n)
    for task, nums in scenes.items():
        _require(nums == sorted(mapped[task]), PLAN, task, nums, mapped[task])

    return tasks, len(trace)


def _links(texts, owner, tasks, prompt):
    nav = {ENTRY: [DOCS_ENTRY, RULES, WORKFLOW, GUIDE], DOCS_ENTRY: [ENTRY], RULES: [COMMENTS, GUIDE]}
    base = Path.cwd()
    anchors = {
        p: {_slug(h) for h in re.findall(r"^#+ (.+)$", s, re.M)}
        | set(re.findall(r'<a name="([^"]+)"></a>', s))
        for p, s in texts.items()
    }
    for path, text in texts.items():
        refs = text + (prompt if path == PLAN else "")
        for code in re.findall(rf"(?<![A-Z])(?:{KEY}|A-\d+)", refs):
            _require(code in owner or code in tasks, path, code)
        linked = set()
        text = re.sub(r"(`+).*?\1", "", text)
        for match in re.finditer(r"\[([^\]\n]*)\]\(([^)\s]+)\)", text):
            label, url = match.groups()
            line = text.count("\n", 0, match.start()) + 1
            where = f"{path}:{line}"
            if url.startswith(("https://", "http://")):
                _require(label not in owner and label not in tasks, f"{where} 编号须指向本地定义")
                continue
            name, _, anchor = url.partition("#")
            dest = (path.parent / name if name else path).resolve()
            _require(not Path(name).is_absolute() and dest.is_relative_to(base), f"{where} 链接越界")
            _require(dest.is_file(), f"{where} 链接目标文件不存在")
            dest = dest.relative_to(base)
            linked.add(dest)
            if label in owner or label in tasks:
                target, fragment = (PLAN, tasks[label]) if label in tasks else (owner[label], label.lower())
                _require(dest == target and anchor == fragment, f"{where} {label} 须指向本号定义")
            if anchor:
                _require(anchor in anchors.get(dest, set()), f"{where} 未找到文档锚点")
        for dest in nav.get(path, []):
            _require(dest in linked, path, "缺入口链接", dest)


def validate(documents):
    """用仓库相对路径和已转 LF 的正文核对本地引用、规则、依赖与验收。"""
    for path in REQUIRED:
        _require(path in documents, path, "缺少必要文档")
    for path, (_, ceiling) in LIMITS.items():
        _require(len(documents[path]) <= ceiling, path, "超过上限", ceiling)

    texts = {p: _prose(p, s) for p, s in documents.items()}
    owner, retired = _rules(texts)
    rows = re.findall(r"^\| (\d{2}) \|", texts[GUIDE], re.M)
    _require(rows == [f"{i:02}" for i in range(1, 11)], "场景", rows)

    packages = _check_architecture(texts[ARCHITECTURE])
    tasks, count = _tasks(texts[PLAN], texts[REQ])
    section = documents[PLAN].partition("\n## 8 ")[2]
    prompt = re.search(r"(?ms)^`{3}text\n(.*?)^`{3}", section)
    _require(prompt, PLAN, "缺独立提示词")
    for code in ("A-01", "DEV-06", "SEC-02"):
        _require(code in prompt[1], PLAN, "独立提示词缺", code)
    _links(texts, owner, tasks, prompt[1])
    return (
        f"{len(owner) - retired} 条有效规则，{retired} 个退役指引，{len(rows)} 个场景，"
        f"{packages} 个设计包，{len(tasks)} 项任务，{count} 项验收，结构检查通过"
    )
