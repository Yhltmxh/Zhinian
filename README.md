# 知年（Zhinian）

知年是一款本地优先的个人知识助手。它的目标是把对话中的决定和经验整理成 Markdown 笔记，让你日后能从笔记回到原文，查清当初为什么选了某个方案。

**当前进度**　阶段 A 开发中。[需求说明书](docs/requirements/个人助手需求说明书-v1.0-完整版.md)是开发与验收依据，[架构设计](docs/architecture.md)和[阶段 A 计划](docs/phase-a-plan.md)用于实施。

## 运行本机工作台

按下方[工程命令](#工程规范)准备并构建后，在 Windows 双击 `build/zhinian.exe`，或在仓库根运行 `go run ./cmd/zhinian`。Windows 默认打开系统浏览器，也可自行打开启动窗口给出的本机地址。输入同一窗口显示的 8 位配对码，两分钟内有效。失效后点「获取新配对码」。保留启动窗口，按 Ctrl+C 停服。

默认数据目录在 Windows 的 `%LOCALAPPDATA%\Zhinian`，Linux 开发环境在用户配置目录下的 `Zhinian`。可用 `-data "D:\ZhinianDemo"` 指定独立的本地 NTFS 目录，用 `-no-browser` 禁止自动打开浏览器。首次运行会创建目录、锁文件和私有运行信息。重复启动同一目录时，原窗口显示新码。任一次指定了 `-no-browser`，这次唤醒就不会自动打开页面。若唤醒失败，先检查原进程和目录权限，勿删除锁文件。

点「预检演示样本」，可见 1 条可归档、1 条重复和 1 条异常。四条模拟消息取自需求 8.1。本次检查不保存会话，不连接模型。

要实际保存样本，在「数据源」点「允许临时接收并预检」。从 3 条可选会话中勾选，点「确认保存所选」。后台签收后可关页，下次从「任务」查看。程序在数据目录下的 `sources/` 生成 Markdown，私有区另存获准的证据。临时选择只在当前进程保留 15 分钟。

在「归档」按签收任务和序号选会话，点「允许阅读此会话」后再看标题、原话和来源。后续可从「管理本机权限」分别撤销接收、保存或阅读。撤销不会删除已存文件。原样重导只复用，不覆盖你在 Markdown 里的修改。网页展示导入时的证据，批注请在文件中查看。

切到「任务」，点「开始试跑」。后台会将三条合成输入和进度保存在数据目录的私有区。勾选「慢速演示」时每项约 3 秒，方便试用单项取消和「停止整批」。已完成的结果会保留。任务签收后可关页，重新配对查看同一条记录。重启程序会续办未完成的本地预检。

如果浏览器没有收到签收结果，先刷新列表。仍需确认时点「按原请求核对」，后台会按原命令键签收或返回已有进度。看到隔离提示时请保留原数据目录，不要自行删除或替换其中的记录。

## 阶段 A 的目标

在[阶段 A 的示例](docs/phase-a-plan.md#6-贯穿验收的一组数据)中，你可以分三步整理 100 条 ChatGPT 对话。

1. **本地归档**　从导出文件中导入对话。即使没有配置模型，也能在本机浏览原文。
2. **小批提炼**　选出 5 条，核对模型、发送内容和预估费用。确认后，知年只把获准的内容发给指定服务。
3. **逐篇审阅**　首次提炼只生成预览。假设得到 3 篇候选笔记，你可以核对出处和改动，只将 1 篇写入主知识库，其余 2 篇留待审阅。

继续提炼和长期自动写入需要分别授权。对你创建或改过的笔记，即使已开启自动写入，知年也要先请你确认每次改动。

## 技术栈

按当前设计，Go 后台采用模块化单体架构，在 Windows 上原生运行。内嵌的 React + TypeScript 工作台通过本机浏览器访问。数据以文件存储，原始资料库和主知识库可独立迁移。

## 开发计划

| 阶段 | 交付目标 |
|---|---|
| A · 知识归档 | 导入 ChatGPT 历史，试提炼、审阅并保存笔记 |
| B · 日常工作台 | 接入 Codex，支持跨来源检索、带出处的问答和 Markdown 编辑 |
| C · 个人成长 | 查看和纠正个人记忆，回顾学习进展与知识盲区 |
| D · 应用接入 | 整理 Chrome 收藏夹，筛选邮件，管理后台任务与提醒 |

## 工程规范

开发前请阅读 [AGENTS.md](AGENTS.md) 和[工程规范](docs/engineering/standards.md)。按[开发流程](docs/engineering/workflow.md)逐项实施、独立评审。改动行为或修复缺陷时采用测试驱动开发（TDD），同步更新[注释](docs/engineering/COMMENT-STANDARD.md)和文档。

本地与 [CI](.github/workflows/ci.yml) 共用[检查入口](docs/engineering/checks.md#统一检查入口)。准备 Python 3.9+、[指定版本的 Go](go.mod) 和 [Node.js](.node-version)，在仓库根目录安装锁定依赖、检查和构建。

```bash
go mod download
go mod verify
npm --prefix web ci --ignore-scripts
python3 -B scripts/check.py ci
go build -trimpath -o build/zhinian ./cmd/zhinian
```

Windows 本机构建将最后一行的输出名改为 `build/zhinian.exe`。在 Linux 或 WSL 为 Windows x64 构建可用以下命令。

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o build/zhinian.exe ./cmd/zhinian
```
