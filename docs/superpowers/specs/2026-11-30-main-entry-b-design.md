# AgentDock 真正 app.Main 与 main 配置入口设计（B）

状态：用户已批准具体设计并授权顺序实施、独立审查和分别提 PR。
共同设计：[2026-11-30-consumer-main-host-design.md](https://github.com/lengzhao/pluginkit/blob/codex/pluginkit-host-profile/docs/superpowers/specs/2026-11-30-consumer-main-host-design.md)

## 目标、备选与边界

进程入口真正调用 app.Main(profile)；bootstrap 插件承载现有 Cobra 命令树，run 命令通过真实 main 配置图启动 AgentDock Runnable main，再调用现有 AgentKit Runner。用户已选 B，不实施仅 WithInstance 包装旧 cli.Execute 的 A，也不将 Cobra 强行转换成 standard CLI 而丢失操作体验。
保留 setup/onboard/run/service/status/doctor/verify/catalog/access/agents/tasks/config/version、全局参数、退出码、交互流、配置/凭据/安装锁和后台服务行为。AgentDock 继续依赖已发布 AgentKit v0.4.45，不依赖另一仓未发布的迁移代码。不改运行中的服务或用户安装，不实际操作 keyring/launchd/平台。

## 具体结构与依赖方向

- cmd/agentdock/main.go：显式注册 startup kinds，调用 app.Main(startup.Profile())；移走独立 os.Exit/最终打印，禁止 app 宿主和旧 main 双重报告。
- startup：组合根，声明 HostProfile、fresh 默认 bootstrap/main 图及终态 mapper；FrameworkPrefix/Signals 均 false。只配置，不执行用户操作。
- cli/launcher.go：新增实现 launch.Launcher 的适配，用 ExecuteContext、SetArgs/SetIn/SetOut/SetErr 把 Invocation 交给原 newRootCmd；保留 Cobra 行为，不建立第二套子命令路由。现有 cli.Execute() 库入口保留，复用同一内部构造/执行函数。
- cli/run.go：保留命令选项与已选安装定位，选择/解析 main 清单并调用 launch.RunMain，移走 Runner 构建/Run/Stop 等编排。
- runtime/application：Runnable main 与 InvocationReceiver，接收不含秘密的启动元数据，Run 内调用原 runtime.Build/Graph/凭据解析/owner 自动绑定流程；不依赖 cli/startup/Cobra，不另建 registry。
- 把 tryAutoBindApplicationOwner 及相关纯编排 helper 从 cli 移到合适的已有或新局部实现包（例如 ownerbinding），显式传 ctx/Writer/cfg/resolver；cli 与 main 共同复用，不通过 cli 回调或匿名接口藏业务依赖。
- startup/register.go 显式注册 agentdock/app/launcher（cli.NewLauncher）与 agentdock/app/main（runtime/application.New）。不将 launcher 注册加到被 cli 导入的 plugin 聚合包，否则会形成 cli -> plugin -> launcher -> cli 循环。原 plugin 槽位登记保留。

配置是两层，原安装 config.yaml 不改形状：

    bootstrap:
      use: agentdock/app/launcher
      deps: {source: files}
    files: {use: pluginkit/source/file}

    # agentdock run --app-config main.yaml
    main:
      use: agentdock/app/main
      config: {}

未指定 --app-config 则使用等价的内置 main 图。文件内容是 main 清单，原安装 config.yaml 仍通过 config.Load 读取和验证；不向 main 清单写 AppSecret、令牌、已解析环境、密钥内容或 IO。

## 参数、目录与 IO

--app-config 仅新增在 run 子命令；原 --home、--credential-store、--service-plugin、--catalog-plugin、--verbose 及后台服务执行 agentdock run 的命令保持。
Cobra 解析后、但在 run 的 PersistentPreRun 初始化安装目录/用户 presets 前，若显式给出 --app-config，才通过注入的 Source.Load/configio.Decode 读取 main 清单并求出启动元数据。help/version/其他命令不读它，不触发 Runner 或 keyring。
优先级是显式 Cobra Changed 参数 > main 清单值 > 原环境/默认。home 只解析一次成同一份绝对安装路径，随后 PersistentPreRun 的 EnsureUserFile/LoadFile 和 main 内所有路径都用它；不能先创建默认 home 的 presets，再让清单把运行目录切到别处。--credential-store 同理保留空/keyring/memory/kind 的原映射。未提供清单时 PreRun 顺序与旧行为一致。
对 main 清单可映射的内置字段限定为 home 与 credentialStoreKind 等实际运行元数据；service/catalog 选择属于相应操作命令，不悄悄变成运行节点依赖。manifest 不能注入已解析 cfg/凭据；文档来源/路径只用于安全诊断。
原 os.LookupEnv 仍由已有 credentials.Resolver 使用，不把所有进程环境复制到 YAML。IO 由 InvocationReceiver 在 Run 前绑定，owner 自动绑定提示使用同一 cmd.OutOrStdout 等效 writer，warning 与原stderr通道保持。TUI 输入输出不被最终宿主预读或关闭。
为了避免跨调用串状态，Launcher 为本次命令构造自己的 invocation/解析结果；现有 rootEnv 的重构范围只限必要的本次启动值传递，不顺便重新设计全部 CLI。若仍使用 rootEnv，不支持并发调用这一旧限制必须保留，不能虚构线程安全。

## 生命周期与 owner 顺序

应用 main 是启动层插件，在 Run 开头、EnsureDirs/config.Load 之前建立 NotifyContext(scopeCtx,Interrupt,SIGTERM)，继承原 cmd.Context 的上游 context。只有局部子 context 因信号取消；父 main scope 不被反向取消，避免 WithRoot 提前跳过原资源/配置错误或在 Stop 后重新解释旧结果。cli/run.go、Launcher 和 app 宿主均不再订阅同一信号；内部 Runner 不新增订阅。service/setup 等命令不执行 main，不增加共同宿主的取消行为。
内置 main Run 保持：
1. paths.EnsureDirs -> config.Load（原 KnownFields/default/Validate）。
2. Acquire 安装级 agent.lock；随后错误也必须 release。
3. state.Open -> defer Close；MarkInterrupted/Purge 的 warning/时间窗口不变，不自动重试旧任务。
4. 原凭据 store 选择 -> Resolver -> owner 自动绑定；依旧通过已注入凭据能力，不复制密钥。
5. runtime.Build(ctx,cfg,layout,resolver)，保留 BuildWithOverrides 后置的环境绑定、平台访问策略、记录/验证 hooks 等；不得替换成裸 build.Build 跳过它。
6. Runner.Run(ctx,同一Result)，按旧位置输出 shutting-down；独立 Background Stop context 20 秒，Stop 失败只 warning。
7. 与 AgentKit 不同，旧 AgentDock 在 Stop 完成后判断 runErr!=nil && ctx.Err()==nil；保留这个采样位置。随后按原 defer 顺序 cancel Stop context -> state.Close -> release 安装锁 -> stop 信号订阅。state.Close 的返回错误继续按旧 defer 方式忽略，不偷偷提升为框架 cleanup 失败。

Run/Stop/数据库/锁的唯一 owner 不变。原 Run panic 时只保留原有已安装的 defer，不额外声称会 Stop；新 main 不加重复 Stop 的 Close。构造器不打开目录、数据库、锁或凭据，不在 Prepare 启动这些资源。内层 Runner 图继续裸 Build，避免 double-close 和框架 5 秒清理预算干扰。

## 错误与命令兼容

保留 cli.ExitCode 的 exitCoder 链语义、codedError 原 code、agentdock: 前缀与 Cobra SilenceUsage/SilenceErrors。Launcher/命令内部返回错误或本项目终态，不 os.Exit；HostProfile.Finish 在 bootstrap 清理完成后只打印一次。
仅在本次已知 RunMain 和 bootstrap 边界拆开框架自己的包装；不能让新外层 OperationError 的 Error() 文本泄漏多余 pluginkit stage 前缀，也不能深搜任意业务错误并吞掉 unknown cleanup。普通旧 CLI cause 和 code 按原规则传出；框架新增 Close 失败非零，不伪装成信号成功。

## 工作区和验证

基线工作区干净，实施建独立分支/worktree。仅升级到共同宿主扩展发布后的 pluginkit 正式版，AgentKit 不联动升级，不提交 replace。
先补现有 Cobra 与真实子进程的 help/version/错误/code/IO 对照，service 生成命令、--home 位置、memory/keyring 选择、run 的 cfg/lock/db/MarkInterrupted/Purge/自动绑定/Build/Run/Stop/Close/release 次序、构造失败和取消分支。通过真实 PluginKit 路径测试 main 图，不仅断言 helper 转发。
执行 gofmt、go vet ./...、go build ./...、go test ./...、go test -race ./...；对照 CI 的 macOS/Linux 构建，launchd 不在共享机实际安装。OS keyring、真实扫码/消息平台和 launchd 服务运行只能在专门授权环境验收，不能用 mock 声称已上线。
成功标准：二进制使用共同 app.Main，Cobra 实际位于 bootstrap plugin，run 选择真实 main 图；正常旧命令不要求迁移用户配置，安装与安全边界、owner/关闭及输出通过对照；不实施部署/服务重启/应用发布。
