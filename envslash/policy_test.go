package envslash

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/agentkit/cap/ingress"
	rtcommand "github.com/lengzhao/agentkit/runtime/command"
	"github.com/lengzhao/agentkit/runtime/platform/common"
	"github.com/lengzhao/agentkit/runtime/rctx"
)

type testIntake struct{ mode string }

func (i *testIntake) Policy() string        { return i.mode }
func (i *testIntake) SetPolicy(mode string) { i.mode = mode }
func (i *testIntake) IntakeName() string    { return "atlas" }
func TestPolicySlash(t *testing.T) {
	p, _, ctx := fixture(t)
	cfg, err := config.Load(p.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpsertPlatform(config.Platform{Kind: "taskloom", Credentials: map[string]string{"id": "env:TL_ID", "secret": "env:TL_SECRET"}, Settings: map[string]string{"owners": "alice,admin", "baseUrl": "https://example.org/v1"}})
	cfg.UpsertPlatform(config.Platform{Kind: "taskloom", Credentials: map[string]string{"id": "env:OTHER_ID", "secret": "env:OTHER_SECRET"}, Settings: map[string]string{"instance": "atlas", "owners": "admin", "baseUrl": "https://example.org/v1"}})
	if err = config.Save(p.cfg.Path, cfg); err != nil {
		t.Fatal(err)
	}
	if len(p.Commands()) != 1 {
		t.Fatal("command visible without connection")
	}
	i := &testIntake{"ask"}
	p.deps.Intake = i
	reg, err := rtcommand.NewFromProviders(rtcommand.Config{}, []agentkit.CommandProvider{p})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"auto", "self", "ask"} {
		out, err := common.ProcessPlatformSlash(ctx, common.AgentRoutingConfig{}, reg, common.SlashContext{Route: rctx.EnvelopeFromContext(ctx).Route, UserID: "ou_owner", SessionScope: "thread"}, "/taskloom policy "+mode)
		if err != nil || out.Kind != common.SlashHandled || i.mode != mode {
			t.Fatal(err, out, i.mode)
		}
		saved, err := config.Load(p.cfg.Path)
		if err != nil {
			t.Fatal(err)
		}
		tl, _ := saved.Connection("taskloom")
		if tl.TaskloomPolicy() != mode || tl.Settings["owners"] != "alice,admin" {
			t.Fatal(tl)
		}
	}
	other := &testIntake{"ask"}
	p.deps.NamedIntakes = []NamedIntake{other}
	c := p.Commands()[1]
	if _, err := c.CommandExec(ctx, "policy @atlas self"); err != nil || other.mode != "self" || i.mode != "ask" {
		t.Fatal("named policy isolation", err)
	}
	saved, err := config.Load(p.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	named, _ := saved.Connection("taskloom-atlas")
	original, _ := saved.Connection("taskloom")
	if named.TaskloomPolicy() != "self" || original.TaskloomPolicy() != "ask" {
		t.Fatal("wrong policy persisted")
	}
	if c.Name() != "taskloom" || c.Alias() != "" {
		t.Fatal("unexpected command registration", c.Name(), c.Alias())
	}
	if reply, err := c.CommandExec(ctx, "policy"); err != nil || !strings.Contains(reply, "当前策略 ask") || !strings.Contains(reply, "/taskloom policy auto") {
		t.Fatal(reply, err)
	}
	for _, args := range []string{"auto", "other auto", "policy auto extra"} {
		if _, err := c.CommandExec(ctx, args); err != nil || i.mode != "ask" {
			t.Fatal(args, err, i.mode)
		}
	}
	if _, err = c.CommandExec(context.Background(), "policy auto"); !errors.Is(err, agentkit.ErrCommandForbidden) {
		t.Fatal(err)
	}
	_, _ = p.Evaluate(ctx, ingress.Input{Platform: "lark", Kind: ingress.Message, ChatID: "oc_private", UserID: "ou_owner", ConversationKind: "group"})
	if _, err = c.CommandExec(ctx, "policy auto"); !errors.Is(err, agentkit.ErrCommandForbidden) || i.mode != "ask" {
		t.Fatal(err)
	}
}
