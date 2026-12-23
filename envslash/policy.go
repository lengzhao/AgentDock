package envslash

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"

	"github.com/lengzhao/AgentDock/config"
)

type policyCommand struct{ *command }

func (*policyCommand) Name() string { return config.TaskloomKind }
func (*policyCommand) Description() string {
	return "/taskloom policy [@instance] [self | ask | auto] 管理接单策略（仅主人私聊）"
}

const policyHelp = "/taskloom policy 查看当前策略\n/taskloom policy @实例名 [self | ask | auto] 查看或修改指定实例策略\n/taskloom policy self 只有我，转给我处理\n/taskloom policy ask 先问我（默认）\n/taskloom policy auto 直接开始，仅限我负责的未归档项目，其他任务先问我"

func (c *policyCommand) CommandExec(ctx context.Context, args string) (string, error) {
	if err := c.authorize(ctx); err != nil {
		return "", err
	}
	p := c.p
	sub, mode := takeToken(strings.TrimSpace(args))
	if sub != "policy" {
		return policyHelp, nil
	}
	key, intake := config.TaskloomKind, p.deps.Intake
	if strings.HasPrefix(mode, "@") {
		var name string
		name, mode = takeToken(mode)
		name = strings.TrimPrefix(name, "@")
		intake = nil
		for _, candidate := range p.deps.NamedIntakes {
			if candidate.IntakeName() == name {
				intake = candidate
				break
			}
		}
		if intake == nil {
			return "未找到该 Taskloom 实例", nil
		}
		key += "-" + name
	}
	if intake == nil {
		return "请指定 Taskloom 实例，例如 /taskloom policy @atlas", nil
	}
	if mode == "" || mode == "help" {
		return "当前策略 " + intake.Policy() + "\n" + policyHelp, nil
	}
	if !config.ValidPolicy(mode) {
		return policyHelp, nil
	}
	return p.withConfig(ctx, func(cfg config.Config, original []byte) (string, error) {
		tl, ok := cfg.Connection(key)
		if !ok {
			return "", errors.New("未配置 Taskloom")
		}
		tl.Settings["policy"] = mode
		if current, err := os.ReadFile(p.cfg.Path); err != nil || !bytes.Equal(original, current) {
			return "", errors.New("配置已变化，请重试")
		}
		if err := config.Save(p.cfg.Path, cfg); err != nil {
			return "", errors.New("策略保存失败，当前策略未变")
		}
		intake.SetPolicy(mode)
		return "Taskloom 接单策略已切换为 " + mode + "，下次唤醒生效。已启动的任务和待回答的问题保持不变。", nil
	})
}
