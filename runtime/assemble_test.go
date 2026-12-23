package runtime_test

import (
	"context"
	"testing"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/runtime"
	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/pluginkit/build"
)

func testConfig() config.Config {
	cfg := config.Default()
	// Services are bare names; the keyring store adds the install prefix, so the
	// reference stays stable if the prefix ever changes.
	cfg.PrimaryKind = "lark"
	cfg.Platforms = []config.Platform{{
		Kind:         "lark",
		AppIDRef:     "keyring://platform/app-id",
		AppSecretRef: "keyring://platform/app-secret",
		AllowFrom:    "ou_owner",
	}}
	cfg.Agents = []config.Agent{
		{ID: "claude", Command: []string{"npx", "-y", "pkg@1.0.0"}, Cwd: "work"},
		{ID: "codex", Command: []string{"npx", "-y", "pkg2@2.0.0"}, Cwd: "work"},
	}
	cfg.Runtime.DefaultAgent = "claude"
	return cfg
}

func TestGraphContainsResolvedSecretsAndAgents(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	graph, rootID, err := runtime.Graph(cfg, runtime.Layout{Home: "/tmp/ad", InstanceDir: "/tmp/ad/instance", StateDir: "/tmp/ad/instance/state"},
		runtime.Secrets{AppID: "cli_x", AppSecret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if rootID != "runner.default" {
		t.Fatalf("root = %q", rootID)
	}
	platform, ok := graph["platform.main"].(map[string]any)
	if !ok {
		t.Fatal("platform.main missing")
	}
	if platform["use"] != "platform/lark" {
		t.Fatalf("platform kind = %v", platform["use"])
	}
	platformCfg := platform["config"].(map[string]any)
	if platformCfg["appId"] != "cli_x" || platformCfg["appSecret"] != "s3cret" {
		t.Fatalf("secrets not injected: %v", platformCfg)
	}
	if platformCfg["domain"] != "https://open.larksuite.com" {
		t.Fatalf("domain = %v", platformCfg["domain"])
	}
	if platformCfg["dmThreadMode"] != true {
		t.Fatal("private messages must use Lark topics by default")
	}
	loopCfg := graph["loop.default"].(map[string]any)["config"].(map[string]any)
	if loopCfg["defaultAgent"] != "claude" {
		t.Fatalf("defaultAgent = %v", loopCfg["defaultAgent"])
	}
	agents := graph["loop.default"].(map[string]any)["deps"].(map[string]any)["agents"].([]any)
	if len(agents) != 2 {
		t.Fatalf("agents = %d", len(agents))
	}
}

func TestGraphWiresUnifiedEnvProvider(t *testing.T) {
	cfg := testConfig()
	graph, _, err := runtime.Graph(cfg, runtime.Layout{Home: "/tmp/ad", StateDir: "/tmp/ad/state"}, runtime.Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	provider, ok := graph["env.default"].(map[string]any)
	if !ok || provider["use"] != "agentdock/env" {
		t.Fatal("env provider missing")
	}
	platform := graph["platform.main"].(map[string]any)
	if platform["deps"].(map[string]any)["inboundPolicy"] != "env.default" {
		t.Fatal("env provider must receive trusted conversation facts")
	}
}

func TestGraphUsesFeishuDomainForFeishu(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Platforms[0].Kind = "feishu"
	cfg.PrimaryKind = "feishu"
	graph, _, err := runtime.Graph(cfg, runtime.Layout{Home: "/tmp/ad", InstanceDir: "/tmp/ad/i", StateDir: "/tmp/ad/i/state"},
		runtime.Secrets{AppID: "a", AppSecret: "b"})
	if err != nil {
		t.Fatal(err)
	}
	platform := graph["platform.main"].(map[string]any)
	if platform["use"] != "platform/feishu" {
		t.Fatalf("kind = %v", platform["use"])
	}
	if got := platform["config"].(map[string]any)["domain"]; got != "https://open.feishu.cn" {
		t.Fatalf("domain = %v", got)
	}
}

func TestGraphRejectsInvalidConfig(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Runtime.DefaultAgent = "missing"
	if _, _, err := runtime.Graph(cfg, runtime.Layout{}, runtime.Secrets{}); err == nil {
		t.Fatal("invalid config must not produce a graph")
	}
}

// TestBuildAssemblesRunner is the regression test that keeps the AgentKit wiring
// honest: if an AgentKit upgrade renames a dep or a kind, this fails here rather
// than at a user's first start.
func TestBuildAssemblesRunner(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Agents[1].Login = &config.AgentLogin{Command: []string{"codex", "login", "--device-auth"}}
	store := credentials.NewMemoryStore()
	ctx := context.Background()
	if err := store.Set(ctx, "platform", "app-id", "cli_x"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(ctx, "platform", "app-secret", "s3cret"); err != nil {
		t.Fatal(err)
	}
	resolver := credentials.NewResolver(store, nil)

	runner, result, err := runtime.Build(ctx, cfg, runtime.Layout{Home: t.TempDir(), InstanceDir: t.TempDir(), StateDir: t.TempDir()}, resolver)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if runner == nil {
		t.Fatal("nil runner")
	}
	providers := []agentkit.CommandProvider{}
	for _, instance := range build.CollectInstances[agentkit.CommandProvider](result) {
		providers = append(providers, agentkit.CommandProviderInstance{CommandProvider: instance.Value, ID: instance.ID})
	}
	for _, collector := range build.CollectInstances[agentkit.CommandCollector](result) {
		if err := collector.Value.SetCommands(providers); err != nil {
			t.Fatal(err)
		}
	}
	commands, ok := build.GetByID[agentkit.Commands](result, "commands.default")
	if !ok {
		t.Fatal("missing commands.default")
	}
	found := false
	for _, cmd := range commands.List(ctx) {
		if cmd.Name() == "acp-codex-login" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing ACP login command")
	}
	if len(result.Instances) < 10 {
		t.Fatalf("instances = %d, want the full graph", len(result.Instances))
	}
}

func TestWeixinGraphAndRunnerAssembly(t *testing.T) {
	cfg := testConfig()
	cfg.PrimaryKind = "weixin"
	cfg.Platforms = []config.Platform{{
		Kind: "weixin",
		Credentials: map[string]string{
			"id": "env:WEIXIN_ID", "secret": "env:WEIXIN_TOKEN", "owner": "env:WEIXIN_OWNER",
		},
		Settings: map[string]string{"baseUrl": "https://ilinkai.weixin.qq.com"},
	}}
	layout := runtime.Layout{Home: t.TempDir(), InstanceDir: t.TempDir(), StateDir: t.TempDir()}
	graph, _, err := runtime.Graph(cfg, layout, runtime.Secrets{AppID: "bot", AppSecret: "token"})
	if err != nil {
		t.Fatal(err)
	}
	node := graph["platform.main"].(runtime.Node)
	if node["use"] != "platform/weixin" {
		t.Fatalf("kind %v", node["use"])
	}
	if node["config"].(runtime.Node)["token"] != "token" {
		t.Fatal("token not injected")
	}
	res := credentials.NewResolver(credentials.NewMemoryStore(), func(string) (string, bool) { return "value", true })
	runner, _, err := runtime.Build(context.Background(), cfg, layout, res)
	if err != nil || runner == nil {
		t.Fatalf("weixin assembly: %v", err)
	}
}

func TestACPLoginConfig(t *testing.T) {
	cfg := testConfig()
	a := &cfg.Agents[1]
	a.AuthHint = "Use device login"
	a.PromptIdleTimeout = "12m"
	a.CancelGrace = "20s"
	a.Login = &config.AgentLogin{Command: []string{"codex", "login", "--device-auth"}, StatusCommand: []string{"codex", "login", "status"}, Timeout: "5m"}
	graph, _, err := runtime.Graph(cfg, runtime.Layout{}, runtime.Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	agents := graph["loop.default"].(runtime.Node)["deps"].(runtime.Node)["agents"].([]any)
	if _, ok := agents[0].(runtime.Node)["config"].(runtime.Node)["login"]; ok {
		t.Fatal("login enabled by default")
	}
	adapter := agents[1].(runtime.Node)["config"].(runtime.Node)
	login := adapter["login"].(runtime.Node)
	if adapter["promptIdleTimeout"] != "12m" || adapter["cancelGrace"] != "20s" {
		t.Fatal("missing ACP watchdog config")
	}
	if adapter["authHint"] != a.AuthHint || login["timeout"] != "5m" || login["command"].([]any)[2] != "--device-auth" || login["statusCommand"].([]any)[2] != "status" {
		t.Fatal(adapter)
	}
	for _, invalid := range []config.AgentLogin{{}, {Command: a.Command, Input: "file"}, {Command: a.Command, Timeout: "0s"}, {Command: a.Command, StatusCommand: []string{" "}}} {
		a.Login = &invalid
		if cfg.Validate() == nil {
			t.Errorf("accepted invalid login %+v", invalid)
		}
	}
}

func TestPersonalEnvExcludedFromEveryAgent(t *testing.T) {
	cfg := testConfig()
	cfg.Taskloom = &config.TaskloomAccount{BaseURL: "https://example.org/v1", Credential: "env:PERSONAL"}
	graph, _, err := runtime.Graph(cfg, runtime.Layout{Home: t.TempDir(), StateDir: t.TempDir(), InstanceDir: t.TempDir()}, runtime.Secrets{AppID: "id", AppSecret: "secret", MCP: map[string]string{"taskloom": "test"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range graph["loop.default"].(runtime.Node)["deps"].(runtime.Node)["agents"].([]any) {
		excluded, _ := agent.(runtime.Node)["config"].(runtime.Node)["excludeEnv"].([]any)
		if len(excluded) != 1 || excluded[0] != "PERSONAL" {
			t.Fatal("missing exclusion", excluded)
		}
	}

	cfg.Agents[0].Env = map[string]string{"ALIAS": "env:PERSONAL"}
	_, _, err = runtime.Graph(cfg, runtime.Layout{Home: t.TempDir(), StateDir: t.TempDir(), InstanceDir: t.TempDir()}, runtime.Secrets{AppID: "id", AppSecret: "secret", MCP: map[string]string{"taskloom": "test"}, AgentEnv: map[string]map[string]string{"claude": {"ALIAS": "test"}}})
	if err == nil {
		t.Fatal("personal key accepted through alias")
	}
}
