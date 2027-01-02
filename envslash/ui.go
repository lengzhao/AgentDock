package envslash

import (
	"context"
	"errors"
	"strconv"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/agentkit/cap/commandui"
	"github.com/lengzhao/agentkit/cap/delivery"
)

// Keep credential arguments on the text path, outside panel state and callbacks.
func (c *command) CommandUI(ctx context.Context, req commandui.Request) (*delivery.Card, error) {
	if req.Args != "" {
		return nil, nil
	}
	if err := c.authorize(ctx); err != nil {
		return nil, err
	}
	cfg, err := config.Load(c.p.cfg.Path)
	if err != nil {
		return nil, errors.New("配置无效，请在本机运行 config validate")
	}
	base := "/" + req.Name
	b := delivery.NewCard().Title("Agent 环境变量", "blue").Note("仅列出变量名，修改后重启 AgentDock 生效。")
	const size = 6
	page, _ := strconv.Atoi(req.Page)
	if page < 0 || page > max(0, len(cfg.Agents)-1)/size {
		page = 0
	}
	for _, a := range cfg.Agents[page*size : min(len(cfg.Agents), (page+1)*size)] {
		b.ListItemBtnExtra(a.ID, "查看变量名", "default", "cmd:"+base+" list "+a.ID, nil)
	}
	if page > 0 {
		b.ListItemBtnExtra("上一页", "←", "default", "nav:"+base+"#"+strconv.Itoa(page-1), nil)
	}
	if (page+1)*size < len(cfg.Agents) {
		b.ListItemBtnExtra("下一页", "→", "default", "nav:"+base+"#"+strconv.Itoa(page+1), nil)
	}
	return b.Note(help).Build(), nil
}

func (c *policyCommand) CommandUI(ctx context.Context, req commandui.Request) (*delivery.Card, error) {
	if req.Args != "" {
		return nil, nil
	}
	if err := c.authorize(ctx); err != nil {
		return nil, err
	}
	base := "/" + req.Name
	b := delivery.NewCard().Title("Taskloom 接单策略", "blue")
	// Resolve the selected instance from live dependencies, never from unchecked callback text.
	var selected Intake
	args := " policy"
	if i := c.p.deps.Intake; i != nil {
		if req.Page == "" {
			selected = i
			b.Note("默认实例 · " + i.Policy())
		} else {
			b.ListItemBtnExtra("默认实例 · "+i.Policy(), "查看", "default", "nav:"+base, nil)
		}
	}
	for _, i := range c.p.deps.NamedIntakes {
		name := "@" + i.IntakeName()
		if req.Page == name {
			selected = i
			args += " " + name
			b.Note(name + " · " + i.Policy())
			continue
		}
		b.ListItemBtnExtra(name+" · "+i.Policy(), "查看", "default", "nav:"+base+"#"+name, nil)
	}
	if selected != nil {
		current := selected.Policy()
		for _, option := range []struct{ mode, label string }{
			{"self", "交给我处理"}, {"ask", "先问我"}, {"auto", "我负责的未归档项目自动开始，其他任务先问我"},
		} {
			label := option.mode + " · " + option.label
			if current == option.mode {
				b.Note("✓ " + label)
				continue
			}
			b.ListItemBtnExtra(label, "切换", "default", "act:"+base+args+" "+option.mode, nil)
		}
		b.Note("切换后下次唤醒生效，已启动的任务和待回答的问题保持不变。")
	}
	return b.Build(), nil
}
