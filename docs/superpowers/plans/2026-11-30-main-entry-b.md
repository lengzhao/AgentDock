# AgentDock 真正 app.Main / main 配置入口实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use executing-plans inline in the current session, followed by one independent whole-branch review. 本稿仅计划，未授权执行。

**Goal:** 实施已选 B，真正通过 app.Main、bootstrap 和 main 配置图启动，同时保留旧命令、配置和生命周期。
**Architecture:** 应用宿主 profile -> launch.Launcher -> 原命令适配 -> RunMain -> Runnable main -> 原 Runner 图。共同宿主前置先单独落地；两个消费方无需彼此等待新版本。
**Tech Stack:** Go1.26.1、PluginKit 共同宿主正式发布版（v0.2.0 不足），原 Cobra。
**Spec:** [具体设计](../specs/2026-11-30-main-entry-b-design.md) 及其中引用的共同宿主设计。

## Global Constraints

- 只在获得具体设计与执行授权后改代码。当前不执行本计划。
- 不改变 AgentKit Runner/cap 契约、业务配置形状、Result identity、原错误/退出/日志/IO 语义。
- main 必须真实图装配并实际 Run，不能 WithInstance 包装替代 B；配置和业务实例不放 context/全局请求缓存，不序列化 IO、Result 或已解析凭据。
- 单一 Runner owner；独立 Background Stop，20 秒预算与原采样点不变，Stop 失败仍 warning-only。构造和帮助无业务资源副作用。
- 测试先锁定原行为；新能力 RED->GREEN；旧行为不能通过改 golden/预期来消除真实回归。
- 发布前置、实现、验证、审查、提交、合并、发布和环境验收分别记录。

## Review Focus

1. 通用帮助/信号/退出策略不抢占原 CLI，所有内部 os.Exit 移到唯一宿主后仍保持 code 和输出。
2. 显式参数/清单/env/default 优先级、空值/false、cwd 相对路径与 help 无 IO。
3. 同一 Result、贡献/init hooks、动态装配、可选 main 依赖不丢失，内部图无重复 Prepare/Close。
4. 取消采样点与独立 Stop、失败/异常路径资源 owner、部分初始化不泄漏。
5. 注册无导入环、借用 IO 不关、不串 invocation、未知框架 cleanup 不吞、凭据和日志不泄漏。

## Task 1: 共同宿主正式版和旧行为基线

**Files:** go.mod/go.sum；cli/root_test.go、run 相关测试、cmd/agentdock 子进程测试。
**Interfaces:** 共同设计的 HostProfile、可选 profile Main、InvocationReceiver、RunMain；AgentKit 固定 v0.4.45 不动。
- [ ] 核对工作区/分支/CI，在独立 worktree 建迁移分支。先跑 gofmt/vet/build/test/race；留存旧命令、输出与事件基线。
- [ ] 等待共同 PluginKit 宿主设计批准、独立实现/验证/审查并发布正式版本；验证其零参数 Main 保持默认行为，再升级依赖并提交。不得在此重复实现宿主或提交 replace/未发布 SHA。
- [ ] 特征测试覆盖原 Cobra command tree、help/version、全局 flag 位置、codedError code、未知命令、service 安装命令文本与父 context 传播；只检查命令，不安装/重启真实服务。
- [ ] 确认与当前发布 AgentKit 的编译/装配兼容，不把 AgentKit 本次迁移变为发布前置。

## Task 2: 主应用编排与 owner 辅助提取

**Files:** runtime/application/*.go、必要 ownerbinding 实现包、cli/run.go/owner.go、真实 runtime/assemble.go 调用边界测试。
**Interfaces:** Runnable main、具名 InvocationReceiver，类型化 Config（home/store kind 等）；cfg、解析后的凭据、Result 仅在 Run 内传递。
- [ ] 先给旧 runForeground 补可核验事件测试：EnsureDirs/Load -> lock -> DB -> interrupted/purge -> credentials/resolver -> owner -> runtime.Build -> Run -> Stop -> DB.Close -> release，失败分支也断言正确 owner。
- [ ] 提取 owner 自动绑定实现，显式 ctx/writer/cfg/resolver，不让 runtime/application import cli，也不改变权限来源。原 cli 调用方保留兼容适配，先跑旧特征测试 GREEN。
- [ ] 新 main 注册缺失时先 RED，再实现只保存配置的 New 与 Run；保持 runtime.Build 的后置环境/平台/记录/验证绑定，禁止绕过成裸 build.Build。
- [ ] 应用 main Run 内建立原 NotifyContext 后执行原资源次序；保留安装隔离、内存/系统凭据 kind 映射、state warning 与 30 天 purge 窗口。
- [ ] Runner.Run 收到同一 Result，Stop 独立 Background 20 秒/只 warning；AgentDock 在 Stop 后检查取消，锁在 DB 之后释放；不增加重复 Stop 的 Close。
- [ ] 测 Run/Stop/错误/中途取消/late cancel/部分初始化失败，IO 原端口/不被关闭，构造与 help 不触及配置/锁/DB/凭据，panic 仅沿用旧 defer 责任。提交 feat(agentdock): add runnable main orchestration。

## Task 3: main 清单与安装定位闭合

**Files:** cli/root.go/run.go 选项桥、runtime/application/config.go、main 配置解析/优先级测试。
**Interfaces:** run --app-config 选择严格 main 图，Cobra Changed 驱动显式覆盖，安装路径只解析一次。
- [ ] 先写 main 清单 home 与 --home/env/default 的矩阵：原 flag 优先，清单其次，无清单仍旧 env/default。测试显式空值/false 不被当成缺失。
- [ ] 在 run 选中后、PersistentPreRun 任何安装目录/presets 写入前读取清单并求出同一绝对 home；传递本次解析结果，避免先写默认 home 再切换清单 home。help 和其他命令不能读清单。
- [ ] run 清单只映射实际运行 home/credentialStoreKind；service/catalog 等其他操作选择保持原 CLI；路径基准保持 cwd，无新 env 展开。
- [ ] config.yaml 仍由 config.Load 严格解码/default/Validate，凭据仍由 Resolver 解析；不复制密钥、整个 cfg 或环境到 JSON 图。配置错误不得泄漏值。
- [ ] 实测 main 图的额外依赖、非法根/类型、清单重复键、未知 kind、安全诊断和 Source cause 保留；提交 feat(agentdock): select main graph without changing installation semantics。

## Task 4: Cobra bootstrap 与真正 app.Main

**Files:** cli/launcher.go、startup/profile.go/register.go/result.go、cmd/agentdock/main.go；Cobra 透传与子进程测试。
**Interfaces:** cli.NewLauncher -> launch.Launcher；Invocation/RunMain；cli.Execute/ExitCode 的现有外部行为保持。
- [ ] 新 launcher kind 缺失先 RED；通过 ExecuteContext/SetArgs/In/Out/Err 使用原 newRootCmd，保留 SilenceErrors/Usage 和全部命令，不写第二套 router。
- [ ] registration 留在 startup，不能放进被 cli 依赖的原 plugin 聚合包造成循环；runtime/application 不 import CLI/startup。
- [ ] cmd 真正切换 app.Main(startup.Profile())；profile 关闭框架 prefix/help 截取与默认信号。前台 RunE 调 RunMain 真实装配 main，不能降格成 typed WithInstance 包装。
- [ ] 终态 mapper 只解本次已知边界、保存 codedError code 与原 agentdock: 前缀；有框架 cleanup 失败不吞。测试只有一个最终错误输出、非 0/1/2 的既有 code、嵌套业务错误、取消成功和 warning-only Stop。
- [ ] 保留 cli.Execute() 库入口但复用同一 Cobra 构造/执行函数；移除旧 main 二次 os.Exit/打印及前台重复编排。提交 feat(agentdock): host Cobra and main graph in app.Main。

## Task 5: 跨平台对照、文档与独立审查

- [ ] 原/新二进制子进程比较全命令行为、安装定位、输出流和退出码；验证 service 仍执行相同 agentdock run，不安装真实 launchd。
- [ ] gofmt -l、go vet ./...、go build ./...、go test ./...、go test -race ./...；按 CI 在 macOS/Linux 各验证可用项，不能把交叉编译当目标平台运行。
- [ ] 新默认图与 --app-config 示例可真实装配；文档区分 main 清单和已有安装 config.yaml，说明外层 main 与 Runner 唯一 owner、无用户配置迁移要求。
- [ ] 新鲜上下文独立审查资源次序/部分初始化/错误映射/安全权限/注册依赖，修复有效问题后重新通过相关和完整验证；保留真实 keyring、扫码租户和 launchd 未验收清单。
- [ ] 交付独立变更与验证证据。没有后续授权不合并、不发应用版本、不升级其他仓库、不重启用户服务。
