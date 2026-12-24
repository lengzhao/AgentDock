# Taskloom 账号与执行器

已有聊天平台后，运行 `agentdock setup --taskloom-account --taskloom-url https://tasks.example.org/v1`。输入一次个人 Key，按列表序号选择本机接单的 Agent，例如输入 `atlas:1:codex`，每行一个，空行完成。保存的是稳定的 Subject，名称和序号只用于选择。再次运行复用凭证，未选中的已有连接保持原样。也可以用 `agentdock setup --platform taskloom` 进入交互设置（不带旧式连接参数）。

已有 `mcp.taskloom` 时直接复用其引用。账号提供主人私聊默认 MCP，所有已绑定聊天主人必须属于同一可信用户。任务会话始终使用自己的 Agent 凭证。配置文件只保存引用，优先用系统钥匙串。

## 迁移和更新

先升级支持 Agent 会话的 Taskloom 服务。AgentDock 已锁定 AgentKit v0.4.63，凭证自动续期和中断任务恢复均无需本地 go.work。若用 env: 引用个人 Key，AgentDock 会从 ACP 和登录子进程的环境中移除该变量。不要再将同一凭证映射到其他变量。

- 备份 config.yaml，在旧任务安全停下后运行 `agentdock setup --taskloom-migrate`。按地址、租户及稳定 ID 核对原连接，保留实例名和接单策略。未指定绑定时迁移同一服务的全部独立连接。只有显式迁移才会移除配置中的独立凭证引用，不吊销服务器凭证，不删除钥匙串条目。
- 只迁移一个并指定执行器可用 `agentdock setup --taskloom-migrate --taskloom-bind atlas:agent-001=codex-high`。已有动态连接可用 `--taskloom-bind` 单独更新。无名连接在参数中用 default。重名或身份不匹配时拒绝替换。
- 用 `agentdock setup --taskloom-account --app-secret-stdin --non-interactive` 从标准输入更新账号。运行 `agentdock doctor` 检查账号及目录，再重启服务。doctor 显示配置值，实际模型由 ACP 会话确认。
- 回退时恢复原配置并重启，前提是原长期凭证仍有效。重启会产生新凭证 ID，不会自动获得旧执行的写资格。

## 配置片段

```yaml
taskloom:
  baseUrl: https://tasks.example.org/v1
  credential: env:TASKLOOM_PERSONAL_KEY
agents:
  - id: codex
    command: [npx, -y, "@agentclientprotocol/codex-acp"]
  - id: codex-high
    extends: codex
    model: replace-with-adapter-model-id
    effort: high
platforms:
  # 保留现有主聊天平台
  - kind: taskloom
    settings:
      instance: atlas
      subject: agent-001
      agentId: codex-high
```

extends 只允许一层，继承启动命令、工作目录、鉴权、审批和环境，允许覆盖 model、effort、env。通过 ACP 配置查询实际可用值。新建会话时显式值优先于全局默认值，恢复会话只重设显式值。不支持的参数会报错。未指定 agentId 时沿用既有路由，独立 Key 连接也能指定 agentId。

动态连接未指定 policy 时使用 server。各实例在运行时独立申请临时凭证，申请失败的实例保持离线，每 30 秒重试，不影响聊天和其他实例。已知但停用的绑定可以保留，其他绑定仍可更新。提前十分钟续租，续租失败每 30 秒重试至到期，到期后自动重新申请并核对租户和 Agent 身份。过期期间不再使用旧凭证，成功后保留原订阅与游标，新请求及后续 ACP 会话使用新凭证。已经发出的工具调用不会自动重放。旧式独立 Key 连接无需迁移。仅更新本地引用不会吊销旧凭证。服务端撤销个人凭证后，由它派生的会话失效，不会回退到个人身份执行任务。

## ACP 会话初始化

任务接入自动启用 AgentKit 的 `acpInitialization`，按平台实例、租户、Agent 和任务隔离。角色变更在新建 ACP 会话后生效。恢复已有会话时只传递当前消息。等待、附件及写入需要的完整事实仍通过 Taskloom 工具获取。
