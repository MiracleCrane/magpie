# Codex 补丁维护

此分支是个人使用的 Magpie fork，不是官方发布。源码基线为上游
`v0.1.5874`。

## 保留的改动

| 改动 | 来源 | 行为及边界 |
| --- | --- | --- |
| 上游关闭状态和中断耗时诊断 | 原本机提交 `5e33655c14aba54514de5e608ec16f656aea1315` | 在异常被转成 EOF 前记录关闭码、帧计数、时间和取消标记；不记录请求正文、鉴权头或关闭原因原文。诊断不是断流修复。 |
| Windows 完整构建 | `build/windows/build-codex-patches.ps1` | 沿用官方图标、DPI manifest、版本资源、UI 打包和控制台 launcher。避免只执行 GUI 编译而漏掉 exe 图标资源。 |

[上游 #6443](https://github.com/yetone/magpie/issues/6443) 已在 v0.1.5077 发布。使用上游续接实现和回归测试，仅保留独立的中断耗时诊断。它不覆盖 #6301 的完成/中断竞态，也不解决跨模型普通回合长度超限。

## 更新与自动更新

同一会话的大请求（完整 WebSocket 消息至少 1 MiB）在新连接上发送成功后，
若首个应用数据帧之前收到 1011，仍按原有流程回退 HTTP。此后五分钟内，
同一后端、账户、会话和模型的同类请求优先复用已有 WebSocket，没有可用
连接才直接走 HTTP。冷却不因命中延长，只保存在进程内，最多记录 128 项。
显式携带 previous_response_id 的请求不使用该捷径。慢但健康的连接沿用原有
等待行为。阈值与五分钟期限是本 fork 的传输策略，线上收益须以首字耗时验证。

在 `lzc/codex-patches` 分支上，把选定的官方发布合入并解决冲突；保留
每项补丁的来源和测试。基线和所需回归通过后，再移植尚未由上游覆盖的改动。不要重复移植 #6443。

补丁版标识为 `dev-lzc-<上游版本>`。这是有意保留的 source build：官方
自动替换会覆盖尚未合并的补丁，不能只伪装成官方版本来打开自动更新。
当前采用人工审核后更新 fork；没有后台自动拉取、自动合并或自动发版。
待所需修复全部进入官方且不再需要本机诊断时，可安装校验过的官方包，恢复
官方自动更新。不改变或绕过官方更新签名检查。

## 构建与安装

需要对应 `go.mod` 的 Go 工具链。Windows x64：

```powershell
& ./build/windows/build-codex-patches.ps1 -OutputDirectory C:\path\outside-repo\package -Go C:\path\go.exe
```

版本从当前提交可达的上游发布标签推导；没有标签时先执行仓库的 `git fetch upstream --tags`。脚本生成 `magpie.exe` 和包含源码 revision、SHA-256、版本的 `build.json`。
输出必须在工作树外；图标生成器固定为官方使用的 `go-winres@v0.3.3`。

等正在使用网关的任务结束，再正常退出 Magpie（包括托盘）。只更新 Magpie 时，Codex 可以保持打开。

```powershell
& ./build/windows/install-codex-patches.ps1 -PackageDirectory C:\path\outside-repo\package -Target C:\path\magpie.exe -ExpectedCurrentSha256 <安装前核实的SHA256>
```

安装器检查旧文件和新包摘要、图标资源，检测活动进程并拒绝打断会话，备份
原 exe，再替换文件。不修改快捷方式，也不修改
账户、模型、路由、代理和用量。备份位置写入本机 `installed.json`。
只有明确涉及 Codex 且需要退出它的变更，才额外传入 `-RequireCodexClosed`。若本机的 Magpie 网关不是默认 3425 端口，请传入实际的 `-GatewayPort`。回退也应先退出 Magpie，检查当前文件和备份摘要，再恢复该备份。

重开后通过 `magpie status --json` 确认真正运行的版本，再检查任务栏图标和
正常聊天/工具调用。磁盘文件已更新不等于运行中的进程已更新。

## 验证

相关用例：

```text
go test -tags nogui ./internal/gateway -run '^TestResponsesSocketInterruptedResponseContinues$' -count=1
go test -tags nogui ./internal/gateway -run 'TestResponsesSocket|TestCodexSocket|TestCodexKept|TestCodexTurn' -count=1
```

中断续接回归覆盖新会话、有已完成历史、输入不丢失/不重复、丢弃部分输出、
继续后的正常增量续接。关闭码测试覆盖正常关闭、策略关闭和无关闭帧。
测试使用项目已有隔离入口及本地模拟上游，不调用真实模型或账户。
完整检查要求见 `docs/code-standards.md`；每次交付应如实记录已跑和未跑项，
构建成功不等于真实桌面验收。机器日志、凭据、配置、安装备份和产物不入 Git。


## 独立保留的补丁

- Codex 普通回合超窗：只有完整输入、输出前明确报 `context_length_exceeded` 的新用户回合才会在同模型、同账号上原生压缩一次，再发原用户消息；增量、工具续接和侧请求不重放。
- Codex 压缩：使用目标账户窗口与完整请求的本地估算，在可识别的超长压缩请求发送前优先缩减较老且特别长的工具文本。只缩减重发给模型的旧工具文本，不改原始会话、用户和助手消息、图片与最近 24 条工具结果。不改变普通聊天、凭据或路由账户，也不依赖 Neon 余额。此补丁不实现多轮分段压缩。
- AGY 额度：移除 fork 的重复额度卡入口，使用上游专用入口。旧 `agyQuotaCards` 选项停用，不迁移或删除账号和历史。独立的 AGY 周额度保护继续保留：短暂的滚动满额占位不覆盖仍有效的已测周窗口；读到已测新窗口或原窗口到期时，允许换窗。五小时窗不做这项判定。
- AGY 社区插件超时：仅归档旧版本的 [AGY CLI 0.1.121 补丁](../build/windows/patches/agy-cli-0.1.121-usage-timeout.patch)。在对应插件目录先运行 `git apply --check <补丁路径>`，再运行 `git apply <补丁路径>`。直查限时仍为 5 秒，总预算提高到 18 秒。补丁不嵌入 Magpie.exe，禁止直接套到新版插件；新插件需单独验证。

回归使用本地模拟上游；示例中不含聊天记录。旧会话端到端需要单独验收。

```text
go test ./internal/gateway -run 'TestCodexNativeCompactRetriesOversizedHistory|TestRoutedCodexCompactRetriesWithoutChangingAccounts|TestCodexCompactPreflight|TestCodexCompactTooLarge' -count=1
go test ./internal/provider -run 'TestAgyAutoReadsTheAccountAgyIsOn|TestAgyUsageReadWhenAsked|TestAgyCardHasQuotaHistory|TestQuotaStale|TestAGYRollingWeek' -count=1
```

已有传输补丁：无帧 1011 后同后端、账户、会话和模型短暂优先走 HTTP；同次重试不因冷却到期切回，健康连接正常复用。大请求仍是一个 WebSocket 文本消息，按 16 KiB 分片写入，由上游的长驻读循环独占读取、处理 Ping；本地补丁在上传期间有界暂存提前到达的响应帧。诊断记录关闭状态以及中断处理阶段耗时，不记录正文或凭据。
