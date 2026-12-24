# AgentDock

**让你常用的 Agent 成为随时可用的常驻助手。**

[English](README.md) | 简体中文

AgentDock 希望让已有 Agent 更容易接入消息平台：选择 Agent，通过引导连接平台，然后让它在本机后台持续运行。

你可以继续使用熟悉的 Claude Code、Codex、Pi、Grok、Kimi 等 Agent，由 AgentDock 负责平台连接、本地服务管理和凭据存储。

> **当前状态：早期开发。** 第一个代码里程碑已完成：可用的 `agentdock` CLI（配置引导、前台与 launchd 后台运行、分层诊断、ACP 适配器目录、所有者绑定、任务运行记录）。尚未提供发布安装包，也尚未在真实 Lark 租户上完成经过验证的端到端联调。已实现与规划中的能力分界见 `docs/development.md`。

## 为什么做 AgentDock？

把 Agent 接入消息平台，往往需要自己安装 CLI、获取平台凭据、编辑配置并管理后台进程。AgentDock 希望把这些操作收敛为一次配置引导。

- **直接使用已有 Agent**：复用它们的执行能力和受支持的登录流程。
- **连接消息平台**：引导配置平台权限、验证凭据，并通过测试消息确认连接。
- **后台持续运行**：管理本地后台服务，提供启动、停止、重启和状态查看。
- **使用系统凭据库**：API Key、App Secret、Token 等敏感值不写入普通配置文件。
- **提供可操作的诊断**：发现缺失依赖、凭据过期和连接失败，并给出修复步骤。

## 目标使用流程

1. 安装 AgentDock。
2. 运行 `agentdock onboard`（显式命令；TTY 下为分步 TUI，进度可恢复）。
3. 按引导选择 Agent、登录、连接消息平台并保存凭据。
4. 安装后台服务，可选发送测试消息做端到端验证。

`agentdock setup` 仍可用于脚本或非交互场景。

目标是让用户无需手工拼装运行配置，就能获得一个可用的助手。必要的平台权限、管理员审批和 Agent 登录仍会在引导中明确呈现。

## 架构与职责

```text
消息平台
   │
   ▼
AgentDock
  配置引导 · 凭据管理 · 服务生命周期 · 状态诊断
   │
   ▼
AgentKit
  平台集成 · 会话 · 路由 · Agent 适配
   │
   ▼
已有 Agent
  Claude Code · Codex · Pi · Grok · Kimi · …
```

AgentDock 是基于 [AgentKit](https://github.com/lengzhao/agentkit) 的独立产品。AgentKit 提供可复用的运行能力，AgentDock 负责安装和日常使用体验。AgentDock 不依赖 agent-harness。

Agent 适配优先采用受支持的 ACP 接口，其他接入机制按 Agent 分别评估。流式输出、权限确认、取消和会话恢复能力取决于具体适配器，后续将明确记录。上面列出的 Agent 是接入目标，不代表已经兼容。

## 平台接入引导

平台引导应尽量自动完成官方支持的操作：

- 平台提供授权流程或应用创建 API 时，优先使用官方能力。
- 必须人工创建应用、配置权限或等待审批时，提供清晰的操作引导。
- 通过受支持的流程获取凭据，安全保存并验证访问能力。
- 连接验证通过后，才报告配置完成。

自动获取凭据是平台能力允许时的目标，不意味着所有平台都能通过 API 创建应用或读取 Secret。

## 凭据与后台服务

计划使用 [`zalando/go-keyring`](https://github.com/zalando/go-keyring) 访问操作系统凭据库。普通配置仅保存凭据引用，日志和诊断输出必须对敏感值脱敏。

已有 Agent 尽量继续管理自身的登录状态。AgentDock 复用其支持的登录流程，避免另行复制和保管 Agent 的认证信息。

后台运行需要在实际服务身份下验证，包括可执行文件查找和凭据读取。用户登录要求、凭据库锁定、无桌面 Linux 环境都需要明确处理；仅对已验证的配置声明支持无人值守。凭据库不可用或已锁定时，应给出可操作的错误提示，不静默降级为明文存储。

## 路线图

- [ ] 确定首批操作系统、消息平台和 Agent 适配器。
- [ ] 打通从首次配置到测试消息的完整流程。
- [ ] 实现系统凭据存储和凭据验证。
- [ ] 实现后台服务安装与生命周期管理。
- [ ] 验证重启行为，记录会话恢复的能力边界。
- [ ] 提供状态查看、故障诊断和凭据修复流程。
- [ ] 发布安装包，提供升级路径。
- [ ] 扩展经过验证的 Agent 与平台兼容矩阵。

首个里程碑优先保证少量组合完整可用，再扩大支持范围。

## 参与贡献

项目目前处于设计阶段。欢迎通过 Issue 讨论具体使用流程、Agent 接入需求和平台配置限制。请区分方案设想与已核实的上游能力，不要在 Issue 或日志中提交凭据。

## 许可证

[MIT](LICENSE)

## 微信 / Weixin ClawBot

Go iLink 平台插件及统一登录插件已实现，支持私聊文本；真实账号联通仍需扫码验证。登录、限制和扩展方式见 [微信接入说明](docs/weixin.md)。

## 定时任务 / Scheduling

支持持久化一次性与 cron 任务、聊天 `/cron` 管理，以及通过 ACP MCP 创建计划。默认上海时区，执行与投递分开记录。详见 [定时任务与 meta 上下文](docs/scheduling.md)。

## Cursor

支持本机 Cursor 原生 ACP；已有安装可用 `agentdock agents add cursor` 添加并保留其他 Agent。详见 [Cursor 接入](docs/cursor.md)。

Claude 登录与专用配置目录见 [Claude 登录与配置目录](docs/claude.md)。

## 连接多个 Taskloom

推荐运行 `agentdock setup --taskloom-account`，一次配置个人 Key，按需选择 Agent 和执行器。详见[动态凭证、模型配置和迁移](docs/taskloom-account.md)。以下独立凭证模式仍可用。

已有聊天配置后，运行以下命令，按提示输入一次个人凭证。命令会通过 `/me` 确认身份为人，并将凭证保存在系统凭证库。

```sh
agentdock setup --taskloom-user-mcp --taskloom-url https://tasks.example.org/v1
```

也可在顶层配置 HTTP MCP。每个名称对应完整的 URL 和 Bearer 凭证引用，`agentdock` 保留给内置工具。

```yaml
mcp:
  taskloom:
    url: https://tasks.example.org/v1/mcp
    secret: env:TASKLOOM_USER_KEY
```

所有已绑定的聊天平台主人私聊共用这组默认 MCP，群聊、非主人和定时任务不注入个人凭证。只在这些主人属于同一可信用户时启用。平台提供的同名 MCP 整体优先。未配置顶层 MCP 时，聊天保留原先使用无名 Taskloom Agent 的行为。

接收任务时，每个 Agent 单独配置平台凭证，可直接添加命名实例。配置完成后重启服务。

```sh
agentdock setup --platform taskloom --taskloom-instance atlas \
  --taskloom-url https://atlas.example.org/v1 --taskloom-owners alice
```

实例名保存在 `settings.instance`，以小写字母开头，只允许小写字母、数字和连字符。使用相同实例名重新配置时只更新该连接。服务器、租户和 Agent 都相同的账号不能重复添加。

任务会话只使用接收该任务的连接提供的 Taskloom MCP，路由失败时不会回退到个人凭证。各连接分别保存凭据、审批记录和恢复状态。升级后使用 AgentKit 原生账号路由，旧任务可能开启新会话。在主人私聊中，发送 `/taskloom policy @atlas` 查看指定实例的本地策略，发送 `/taskloom policy @atlas ask` 修改策略。只有配置了无名本地策略连接时才可省略实例名。

### Taskloom Agent 工作目录

主服务的任务会话使用 `~/.agentdock/taskloom/agents/<Subject>/`，同一服务和租户下的多个 Agent 各有自己的根目录。其他服务或租户使用 `~/.agentdock/taskloom/services/<服务与租户摘要>/agents/<Subject>/`。自定义 AgentDock Home 时，以上路径随之改变。

首次准备工作区时，优先选取无名连接所属的服务和租户作为主服务，否则使用第一个配置的 Taskloom 连接。其标识保存在 `taskloom/.primary`。不要手工删除或编辑该文件。连接改名、调整顺序或切换引擎不会重新分配目录。更换服务 URL 或租户会使用不同的工作区。旧工作目录不会自动迁移。

Taskloom Feed 复用已认证的账号资料，缓存 30 秒，过期后在下次唤醒刷新。通过配置项 `profileMetadataKey` 临时传递角色资料。AgentDock 接单后消费并移除该字段，只用 `workspaceMode: fixed` 和 `workspaceAccount` 选择本地已校验的目录。消息中的路径不会用作 cwd。执行前将角色和工作目录规范同步到 `AGENTS.md`、`CLAUDE.md`，本地修改会被覆盖。角色清空后保留工作目录规范。已有会话不会因角色更新强制重建，是否重新读取文件由引擎决定。

明确绑定执行器且使用已验证的固定版本命令（`npx -y @agentclientprotocol/claude-agent-acp@0.101.0`、Claude ACP 0.91.0 或 Codex ACP 2.18.0 的同形式命令）时，角色由指令文件加载。其余场景保留新会话的文本角色说明，包括未锁定版本的命令。任务目标和动态仍通过 Taskloom 消息传递。

同一 Agent 的任务各有独立会话，共享根目录。工作规范要求 Agent 在 `work/` 下自行管理任务目录，为并行修改使用独立 Git worktree。`memory/`、`skills/` 由 Agent 自行维护。工作目录不限制进程访问其他路径，也不会强制隔离同一 Agent 的并发写入。

## Taskloom 接单策略

配置 Taskloom 后，在已绑定主人的私聊中发 `/taskloom policy` 查看当前设置。修改会写入 Taskloom 连接的 `settings.policy`，从下一次唤醒起生效。不会中止已运行的任务，也不会自动撤回已发出的提问。

| 私聊命令 | 别人把任务分给我的 Agent 时 |
| --- | --- |
| `/taskloom policy self` | 只有我。转给我处理，Agent 不启动。 |
| `/taskloom policy ask` | 先问我（默认）。在 Taskloom 里选「交给 Agent」授权这一次，或选「自己处理」接手。 |
| `/taskloom policy auto` | 直接开始。仅对我负责且未归档的项目自动执行，其他项目和无项目任务仍需确认。 |

名单 `settings.owners` 内的负责人和 Taskloom 验证过的名单内本人转交仍可直接唤醒。任务负责人为 Agent 时，若成员目录确认它与当前 Agent 同属名单内的同一人，也直接唤醒（含本人负责的子任务验收）。其他分配通过成员目录核对 Agent 所属人，所属人须在名单内。无法核实时不执行。策略仅适用于任务分配，外部任务单独向 Agent 提问不会自动触发代答。

确认采用 Taskloom 原生问题，会把被询问人加入任务参与者，提问和回答对任务读者可见。任务轮次、需求版本或时间线发生变化时可能需要再次确认。只在信任任务内容时允许使用本机账号与文件。该策略控制自动唤醒，无法隔离已运行会话中的其他工具调用。

### Taskloom 运行看板

设置 `runtime.debugPort` 为本机空闲端口（默认 0 关闭），启动前通过环境变量 `AGENTDOCK_DEBUG_TOKEN` 传入至少 24 字符的随机令牌。打开 `http://127.0.0.1:<端口>/debug/` 输入令牌。平台配置不代表实时在线。看板只展示本地会话和任务执行记录。确认旧进程及外部操作已停止后才能手动重试，恢复前会重新检查 Taskloom 待办。

每个任务独立会话。`runtime.maxConcurrentTurns` 为 0 时不设全局并发上限，已有正数配置仍生效。Taskloom 提供等待条件编辑和解除入口。

Taskloom 服务端唤醒模式使用 settings.policy=server，可省略 owners。仅用于由 Taskloom 校验任务来源和下一处理人的服务。此模式跳过本地接单与审批，保留账号会话和凭证隔离。旧 self、ask、auto 连接仍走本地策略。

## 可选的 ACP 登录

仅建议在限本人访问的私聊环境使用。将以下字段添加到 `agents` 中现有的 Codex 条目，与 `id` 同级。默认关闭，服务的 PATH 需要能找到 codex。请勿在命令参数或提示中填写凭据。

```yaml
authHint: "/acp-codex-login"
login:
  command: [codex, login, --device-auth]
  statusCommand: [codex, login, status]
  timeout: 10m
```

重启服务后，发送 `/acp-codex-login` 启动登录，发送 `/acp-codex-login status` 查询状态。
