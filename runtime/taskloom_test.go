package runtime_test

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/envslash"
	"github.com/lengzhao/AgentDock/runtime"
	"github.com/lengzhao/pluginkit/build"
)

func withTaskloom() config.Config {
	cfg := testConfig()
	cfg.Platforms = append(cfg.Platforms, config.Platform{
		Kind:        config.TaskloomKind,
		Credentials: map[string]string{"id": "env:TL_ID", "secret": "env:TL_SECRET"},
		Settings:    map[string]string{"baseUrl": "http://127.0.0.1:1/v1", "owners": "admin,bob"},
	})
	return cfg
}

func TestGraphWiresTaskloomBehindOwnerFilter(t *testing.T) {
	cfg := withTaskloom()
	layout := runtime.Layout{Home: "/tmp/ad", InstanceDir: "/tmp/ad/instance", StateDir: "/tmp/ad/instance/state"}
	graph, _, err := runtime.Graph(cfg, layout, runtime.Secrets{AppID: "app", AppSecret: "s", Platforms: map[string]runtime.Secrets{config.TaskloomKind: {AppID: "bot", AppSecret: "tl-secret"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(graph["platform.multiplex"].(runtime.Node)["deps"].(runtime.Node)["platforms"], []any{"platform.main", "platform.taskloom"}) {
		t.Fatal("taskloom not multiplexed")
	}
	filter := graph["platform.taskloom"].(runtime.Node)
	fc := filter["config"].(runtime.Node)
	if filter["use"] != "agentdock/taskloom-owners" || fc["secret"] != "tl-secret" || !reflect.DeepEqual(fc["owners"], []any{"admin", "bob"}) {
		t.Fatalf("filter node: %#v", filter)
	}
	feed := graph["platform.taskloom.feed"].(runtime.Node)
	if feed["use"] != "platform/taskloom" || feed["config"].(runtime.Node)["baseUrl"] != "http://127.0.0.1:1/v1" {
		t.Fatalf("feed node: %#v", feed)
	}
	for _, absent := range []string{"commands.taskloom", "env.taskloom"} {
		if _, ok := graph[absent]; ok {
			t.Fatalf("%s must not exist", absent)
		}
	}
	mcp := graph["session.taskloom-mcp"].(runtime.Node)
	if mcp["use"] != "agentdock/taskloom-session-mcp" || mcp["config"].(runtime.Node)["url"] != "http://127.0.0.1:1/v1/mcp" || mcp["deps"].(runtime.Node)["inner"] != "schedule.mcp" {
		t.Fatalf("session mcp node: %#v", mcp)
	}
	for _, entry := range graph["loop.default"].(runtime.Node)["deps"].(runtime.Node)["agents"].([]any) {
		if entry.(runtime.Node)["deps"].(runtime.Node)["sessionMcp"] != "session.taskloom-mcp" {
			t.Fatal("agent without taskloom MCP")
		}
	}
	paths := graph["schedule.scoped"].(runtime.Node)["config"].(runtime.Node)["accessPaths"].(runtime.Node)
	if _, ok := paths[config.TaskloomKind]; ok {
		t.Fatal("schedules must not target taskloom")
	}
}

func TestBuildWithTaskloomLeavesNoCredentialInEnvironment(t *testing.T) {
	cfg := withTaskloom()
	layout := runtime.Layout{Home: t.TempDir(), InstanceDir: t.TempDir(), StateDir: t.TempDir()}
	store := credentials.NewMemoryStore()
	for _, role := range []string{"app-id", "app-secret"} {
		if err := store.Set(context.Background(), "platform", role, "v"); err != nil {
			t.Fatal(err)
		}
	}
	res := credentials.NewResolver(store, func(string) (string, bool) { return "value", true })
	runner, result, err := runtime.Build(context.Background(), cfg, layout, res)
	if err != nil || runner == nil {
		t.Fatalf("assembly with taskloom: %v", err)
	}
	provider, ok := build.GetByID[*envslash.Provider](result, "env.default")
	if !ok || len(provider.Commands()) != 2 || provider.Commands()[1].Name() != config.TaskloomKind {
		t.Fatal("missing owner policy command")
	}
	if _, set := os.LookupEnv("AGENTDOCK_TASKLOOM_AUTHORIZATION"); set {
		t.Fatal("credential left in process environment")
	}
}
