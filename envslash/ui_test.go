package envslash

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/agentkit/cap/commandui"
	"github.com/lengzhao/agentkit/cap/delivery"
)

func TestPrivateCommandPanels(t *testing.T) {
	p, _, ctx := fixture(t)
	base, named := &testIntake{"ask"}, &testIntake{"self"}
	p.deps.Intake = base
	p.deps.NamedIntakes = []NamedIntake{named}
	for _, cmd := range p.Commands() {
		ui := cmd.(commandui.Provider)
		req := commandui.Request{Name: cmd.Name() + "-test"}
		if card, err := ui.CommandUI(context.Background(), req); card != nil || !errors.Is(err, agentkit.ErrCommandForbidden) {
			t.Fatal("unauthorized panel", err)
		}
		req.Args = "set claude-acp TOKEN=secret"
		if card, err := ui.CommandUI(ctx, req); card != nil || err != nil {
			t.Fatal("expected text dispatch", err)
		}
		req.Args = ""
		actions := func(page string) []string {
			req.Page = page
			card, err := ui.CommandUI(ctx, req)
			if err != nil || card == nil {
				t.Fatal(err)
			}
			var values []string
			for _, e := range card.Elements {
				if item, ok := e.(delivery.CardListItem); ok {
					values = append(values, item.BtnValue)
				}
			}
			return values
		}
		got := actions("")
		if cmd.Name() == "env" {
			if !slices.Equal(got, []string{"cmd:/env-test list claude-acp", "cmd:/env-test list codex-acp"}) {
				t.Fatal(got)
			}
			continue
		}
		if !slices.Contains(got, "nav:/taskloom-test#@atlas") || !slices.Contains(got, "act:/taskloom-test policy self") {
			t.Fatal(got)
		}
		if got := actions("@atlas"); !slices.Equal(got, []string{"nav:/taskloom-test", "act:/taskloom-test policy @atlas ask", "act:/taskloom-test policy @atlas auto"}) {
			t.Fatal(got)
		}
		if base.mode != "ask" || named.mode != "self" {
			t.Fatal("render mutated policy")
		}
	}
}
