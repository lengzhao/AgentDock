# Claude 登录与配置目录

AgentDock 通过 `claude-agent-acp` 启动 Claude。它使用 Claude Code 的登录和配置目录。先选一种目录，再登录。

## 选哪种目录

| | 共用目录 `~/.claude` | 专用目录（推荐） |
| --- | --- | --- |
| 登录 | 沿用本机现有登录 | 需在专用目录单独登录一次 |
| 加载内容 | 你的全部全局插件、MCP、skills、钩子 | 只有 AgentDock 下发的 MCP（如定时任务、Taskloom）和专用目录里的 skills |
| 适合 | 想让 AgentDock 里的 Claude 和你平时用的一模一样 | 不想让个人插件影响 AgentDock |

不要用 `CLAUDE_CODE_SAFE_MODE=1` 来避开个人插件：safe mode 会屏蔽所有 MCP，包括 AgentDock 自己下发的定时任务和 Taskloom 工具。

## 共用目录

```bash
claude auth status
```

`loggedIn` 为 `true` 即可；否则运行 `claude auth login`。config.yaml 里 Claude 的 `env` 不要设置 `CLAUDE_CONFIG_DIR`。

## 专用目录

1. 建目录（以默认 home `~/.agentdock` 为例）：

   ```bash
   mkdir -p ~/.agentdock/claude/skills && chmod 700 ~/.agentdock/claude
   ```

2. 在专用目录登录，浏览器里完成授权：

   ```bash
   CLAUDE_CONFIG_DIR=~/.agentdock/claude claude auth login
   ```

   确认结果：

   ```bash
   CLAUDE_CONFIG_DIR=~/.agentdock/claude claude auth status
   ```

3. 修改 `~/.agentdock/config.yaml` 中 `id: claude` 的 `env`（路径写绝对路径，删除 `CLAUDE_CODE_SAFE_MODE`）：

   ```yaml
   env:
     CLAUDE_CONFIG_DIR: /Users/<你>/.agentdock/claude
   ```

4. 重启生效：

   ```bash
   agentdock service restart
   ```

需要给 AgentDock 的 Claude 加 skill 时，放进 `~/.agentdock/claude/skills/<名称>/SKILL.md`。

## 登录到期

普通登录会按账号或组织策略到期，到期后后台服务里的 Claude 会无法回复。查看到期时间（专用目录加上 `CLAUDE_CONFIG_DIR=...`）：

```bash
claude auth status
```

`loginExpiresAt` 即到期时间；到期前在同一目录再运行一次 `claude auth login`；若之后 Claude 仍无法回复，再执行 `agentdock service restart`。

想一年只登录一次，可改用长期令牌：

1. 运行 `claude setup-token`，复制打印出的令牌。令牌可能折成两行显示，要把两行拼成一整行（以 `sk-ant-oat` 开头，约 108 个字符）。
2. 存入钥匙串（提示时粘贴两次）：

   ```bash
   security add-generic-password -U -s io.agentdock.agent-env-claude -a CLAUDE_CODE_OAUTH_TOKEN -w
   ```

3. 在 Claude 的 `env` 中加入引用（不是令牌本身）：

   ```yaml
   CLAUDE_CODE_OAUTH_TOKEN: keyring://agent-env-claude/CLAUDE_CODE_OAUTH_TOKEN
   ```

4. 执行 `agentdock service restart`。

也可以在飞书私聊里用 `/env set claude CLAUDE_CODE_OAUTH_TOKEN=<令牌>` 写入（见 [Agent 环境变量](env.md)），但令牌会留在聊天记录中。
