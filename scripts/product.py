"""只调用已安装的工具，离线核对产品构建、测试和直接依赖。"""

import json
import os
import subprocess
import sys
from pathlib import Path

from lint_docs import architecture_graph


def run(*cmd, env=None, capture=False, **kwargs):
    """测试只继承构建环境，不把当前终端的业务凭据交给子进程。"""
    allowed = ("PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "SystemRoot", "TEMP", "TMP", "TMPDIR",
               "LOCALAPPDATA", "APPDATA", "GOPATH", "GOCACHE", "GOMODCACHE", "GOROOT", "LANG",
               "PLAYWRIGHT_BROWSERS_PATH", "CI", "COMSPEC", "PATHEXT")
    clean = {key: os.environ[key] for key in allowed if key in os.environ}
    clean.update(GOPROXY="off", GOTOOLCHAIN="local", GOENV="off", GOWORK="off",
                 GOFLAGS="-mod=readonly", npm_config_offline="true", npm_config_update_notifier="false")
    clean.update(env or {})
    try:
        result = subprocess.run(cmd, env=clean, encoding="utf-8",
                                stdout=subprocess.PIPE if capture else None, **kwargs)
    except OSError as exc:
        raise ValueError(f"无法运行 {cmd[0]}，请检查工具和版本 {exc.strerror}") from None
    if result.returncode:
        if capture:
            print(result.stdout, file=sys.stderr)
        raise ValueError(f"{' '.join(map(str, cmd[:4]))} 退出码 {result.returncode}")
    return result.stdout


def check_imports(packages, graph):
    """只看生产直连，不把测试或间接依赖算到调用者头上。"""
    if not packages:
        raise ValueError("未发现 Go 产品包")
    for package in packages:
        prefix = package["Module"]["Path"] + "/"
        location = package["ImportPath"].removeprefix(prefix)
        name = location.split("/")[-1]
        if location != ("cmd/" if name == "zhinian" else "internal/") + name or name not in graph:
            raise ValueError(f"ARCH-01 未登记包 {location}，请核对 architecture.md 第 2 节")
        allowed = {prefix + "internal/" + dep for dep in graph[name]}
        for dep in package.get("Imports", []):
            if (dep.startswith(prefix) and dep not in allowed) or dep == prefix[:-1]:
                raise ValueError(f"ARCH-01 {location} → {dep} 越层，请核对 architecture.md 第 2 节")


def check_tests(events, required):
    missing = set(required)
    cases = 0
    for line in events.splitlines():
        event = json.loads(line)
        if event.get("Test") and event["Action"] == "skip":
            raise ValueError(f"Go 跳过 {event['Test']}")
        if event.get("Test") and event["Action"] == "pass":
            missing.discard(event.get("Package"))
            cases += 1
    if not cases or missing:
        raise ValueError(f"Go 测试未执行 {' '.join(sorted(missing))}")
    return cases


def go_packages(env):
    # go list 输出连续 JSON 对象，按解码边界拆分，不依赖字段换行。
    raw = run("go", "list", "-json", "./...", env=env, capture=True)
    packages = []
    while raw.strip():
        raw = raw.lstrip()
        item, end = json.JSONDecoder().raw_decode(raw)
        packages.append(item)
        raw = raw[end:]
    return packages


def check_go(mode, architecture):
    version = next(line.split()[1] for line in Path("go.mod").read_text().splitlines()
                   if line.startswith("go "))
    if run("go", "env", "GOVERSION", capture=True).strip() != "go" + version:
        raise ValueError(f"请使用 Go {version}")
    print("Go 格式与 vet", flush=True)
    names = [str(p) for pattern in ("*.go", "cmd/**/*.go", "internal/**/*.go", "scripts/**/*.go")
             for p in Path(".").glob(pattern)]
    bad = run("gofmt", "-l", *names, capture=True)
    if bad:
        raise ValueError(f"请运行 gofmt 检查\n{bad}")
    run("go", "vet", "./...")
    if mode == "quick":
        return
    graph = architecture_graph(architecture)
    required = set()
    for target in ({}, {"GOOS": "windows", "GOARCH": "amd64", "CGO_ENABLED": "0"}):
        listed = go_packages(target)
        if not target:
            required = {p["ImportPath"] for p in listed}
        # 工具包同样必须运行测试，只有业务架构和声明检查限定在产品包。
        packages = [p for p in listed if p["ImportPath"] != p["Module"]["Path"] + "/scripts/godoc"]
        check_imports(packages, graph)
        sources = [str(Path(p["Dir"]).relative_to(Path.cwd()) / f)
                   for p in packages for f in p.get("GoFiles", []) + p.get("CgoFiles", [])]
        print(f"{target.get('GOOS', '本机')} {len(packages)} 个产品包，核对直接依赖和声明", flush=True)
        run("go", "run", "./scripts/godoc", *sources)
        if target:
            run("go", "vet", "./...", env=target)
    cases = check_tests(run("go", "test", "-count=1", "-json", "./...", capture=True), required)
    print(f"Go 测试通过 {cases} 项（含子用例）", flush=True)
