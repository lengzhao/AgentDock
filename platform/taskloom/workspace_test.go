package taskloom

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/agentkit/runtime/rctx"
)

func TestRoleSyncPreservesWorkspace(t *testing.T) {
	home := t.TempDir()
	syncRole := func(body string) string {
		dir, err := syncWorkspace(home, "forge", body)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dir := syncRole("first")
	path := filepath.Join(dir, "AGENTS.md")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "work", "in-progress")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	syncRole("first")
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("rewrote unchanged role")
	}
	for _, body := range []string{"second", ""} {
		syncRole(body)
		if body != "" {
			body += "\n\n"
		}
		for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
			if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != body+workspaceRules {
				t.Fatal(name, err)
			}
		}
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "keep" {
		t.Fatal("lost work")
	}
	for _, id := range []string{"", "..", "../outside", "a/b", "."} {
		if _, err := syncWorkspace(home, id, "bad"); err == nil {
			t.Fatal(id)
		}
	}
	if err := os.Symlink(dir, filepath.Join(home, "agents", "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := syncWorkspace(home, "alias", "bad"); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestNamespaceSurvivesReorder(t *testing.T) {
	home := t.TempDir()
	a := namespace("https://example.org/v1", "a")
	b := namespace("https://example.org/v1", "b")
	c := namespace("https://other.example.org/v1", "a")
	root, err := namespaceDir(home, a, a, true)
	if err != nil || root != filepath.Join(home, "taskloom") {
		t.Fatal(root, err)
	}
	seen := map[string]bool{root: true}
	for _, id := range []string{b, c} {
		other, err := namespaceDir(home, id, id, true)
		if err != nil || seen[other] {
			t.Fatal(other, err)
		}
		seen[other] = true
	}
	if dir, err := namespaceDir(home, a, c, false); err != nil || dir != root {
		t.Fatal(dir, err)
	}
}

func TestWorkspaceProfileBoundary(t *testing.T) {
	home := t.TempDir()
	cfg := workspaceConfig{Home: home, Accounts: []connection{{Key: "taskloom-forge", Base: "https://example.test/v1", Tenant: "acme", Subject: "forge"}}}
	ws, err := newWorkspace(cfg, workspaceDeps{})
	if err != nil {
		t.Fatal(err)
	}
	w := ws.(*agentWorkspace)
	wake := func(subject string, version int64) error {
		ev := agentkit.MessageEvent{}
		ev.Envelope.Route = rctx.BuildSessionRoute(agentkit.SessionRouteInput{Platform: "taskloom", Instance: "taskloom-forge", ChannelID: "T"})
		ev.Envelope.Metadata = map[string]any{ProfileMetadataKey: map[string]any{"subject": subject, "tenant": "acme", "prompt": "role", "version": version}, "cwd": "/ignored"}
		ready, err := w.prepareWake(ev)
		if _, ok := ready.Envelope.Metadata[ProfileMetadataKey]; ok {
			t.Fatal("unconsumed role")
		}
		if err != nil {
			return err
		}
		dir, err := w.DefaultWorkingDirectory(rctx.ApplyEnvelopeToContext(t.Context(), ready.Envelope))
		if err != nil || dir != filepath.Join(home, "taskloom", "agents", "forge") {
			t.Fatal(dir, err)
		}
		return nil
	}
	if wake("other", 1) == nil {
		t.Fatal("wrong identity accepted")
	}
	if err := wake("forge", 2); err != nil {
		t.Fatal(err)
	}
	if wake("forge", 1) == nil {
		t.Fatal("stale role accepted")
	}
}
