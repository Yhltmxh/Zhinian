# 离线试用 DeepSeek

**请只使用合成资料和新建的临时目录。** 普通 Windows 程序可以配置合成凭据、核对请求、在本机查改词典。它不能调用模型。要看固定回答，使用[演示副本](chat-trial.md)。三种模式分别建立会话，不能互借历史或批准。

## 普通 Windows 实例

在 Windows x64 的本机 NTFS 卷上，按[工程规范](../README.md#工程规范)准备仓库锁定的工具和依赖。从仓库根目录的 PowerShell 构建。已有本次构建的程序时，直接到程序目录执行第二段。

```powershell
npm.cmd --prefix web run build
go build -trimpath -o build/ai-3ab/zhinian.exe ./cmd/zhinian
Set-Location .\build\ai-3ab
```

```powershell
$root = Join-Path ([IO.Path]::GetTempPath()) ("zhinian-3ab-" + [guid]::NewGuid().ToString("N"))
$null = New-Item -ItemType Directory -Path $root -ErrorAction Stop
$data = Join-Path $root "data"
.\zhinian.exe -data $data -no-browser
```

只打开这个窗口显示的回环地址并配对。无需主库、导出目录、输入法或 `-ime-demo`。在「对话」新建并允许本机保存，另点「允许读取并打开」。输入“查看词典”，选「允许接收并在本机核对」。空白实例会提示尚无已存版本。也可先[手填词表](../README.md#整理输入法词表)，保存并允许读取，再回到会话查短码。

### 配置和移除

1. 到「设置 → 模型 API 设置 → 编辑模型设置」。核对[平台的数据用途和条款](engineering/references.md#deepseek-开放平台)。全局账号别名填“合成预览”，固定端点是 `https://api.deepseek.com/chat/completions`。保留默认 `deepseek-flash`、上下文 65536 和输出上限 2048。
2. 勾选「词典使用专用设置」，另填别名“独立词典”，选择 `deepseek-v4-pro` 后保存。两组都应显示「未配置」。处于「尚未连接服务」状态是正常现象。
3. 全局点「在本机保存」，在 **Windows 遮蔽窗口** 输入合成值 `ZHINIAN-OFFLINE-DEMO01`。词典专用点「仅本次运行」，在另一个窗口输入 `ZHINIAN-OFFLINE-DEMO02`。这两个字符串仅作本机样本。勿在网页、命令行或聊天消息中填写凭据。每次录入最多约两分钟。保护失败时可以暂停，或主动改选仅本次运行。
4. 在会话中选择普通问答，填“今天的 A 是步行。”并允许接收与预览。核对只有固定指令与本句，使用全局模型。返回编辑，选择「请模型理解本句」，应改用词典专用设置并标明 JSON 对象。两种预览都没有发送按钮。浏览器刷新后重新配对即可查看仍有权打开的会话。
5. 在启动窗口按 Ctrl+C，等程序退出。保留同一 PowerShell 窗口，重跑 `.\zhinian.exe -data $data -no-browser`。全局应仍显示「已在本机保存」，词典专用应显示「未配置」。此时不能借用全局凭据预览词典请求。要改用全局，须明确取消专用设置并保存。
6. 可在另一页同名替换，再回到原页核对预览已失效。点「移除本机凭据」并确认，重启后仍应为「未配置」。移除只影响本机，不改变原有会话的读权。合成试用不需要也不会撤销任何平台密钥。

若旧设置已不适用，可在原修订上重新选择。切回演示时点「填入离线示例」再保存。旧版离线记录中的服务商名称不能改变会话模式。旧别名若像凭据，历史会隐藏它。疑似凭据的旧模型名在任务、会话和用量中使用相同的 `hidden-model-` 加 20 位十六进制展示编号，不能把这种编号另存成新模型。原记录不改写。

## 核对离线协议

在仓库根目录用锁定工具链运行下列检查。Windows 的遮蔽窗口测试只在本进程操作自建控件，当前用户保护与重启要在原生 Windows 上验证。

```sh
go test -count=1 ./internal/local -run 'TestCredential'
go test -count=1 ./internal/app -run 'Test(Ordinary|IsolatedKeys|HistoryReconciles)'
go test -count=1 ./internal/model -run 'Test(DeepSeek|Usage)'
```

`TestDeepSeekTrialExactBytes` 分别核对问答、理解本句和笔记建议，预览与批准均为零请求。三次接管、三次实收，每次合成用量是输入 120、输出 30、合计 150 Token。缓存和推理明细已包含在内。其余拒绝、中断与用量用例各用独立副本，不能与这三次相加。详见[第三阶段的离线检查](engineering/checks.md#第三阶段的离线检查)。

以上不验证真实服务、平台账号或付费能力。[3C Windows 实连](roadmap.md#首次真实-api-交付怎样验收)须另获凭据使用、外发和付费授权。
