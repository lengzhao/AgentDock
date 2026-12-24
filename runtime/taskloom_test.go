package runtime_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lengzhao/AgentDock/access"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/envslash"
	"github.com/lengzhao/AgentDock/platform/taskloom"
	"github.com/lengzhao/AgentDock/runtime"
	"github.com/lengzhao/agentkit"
	capacp "github.com/lengzhao/agentkit/cap/acp"
	"github.com/lengzhao/agentkit/cap/ingress"
	"github.com/lengzhao/agentkit/cap/workspace"
	"github.com/lengzhao/agentkit/runtime/platform/multiplex"
	"github.com/lengzhao/agentkit/runtime/rctx"
	"github.com/lengzhao/agentkit/runtime/session/sessctx"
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

func TestNamedTaskloomConnections(t *testing.T) {
	cfg := withTaskloom()
	extra := withTaskloom().Platforms[1]
	extra.Settings["instance"] = "atlas"
	extra.Credentials = map[string]string{"id": "env:ATLAS_ID", "secret": "env:ATLAS_SECRET"}
	cfg.UpsertPlatform(extra)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Platforms) != 3 {
		t.Fatal("replaced default")
	}
	layout := runtime.Layout{Home: t.TempDir(), InstanceDir: t.TempDir(), StateDir: t.TempDir()}
	store := credentials.NewMemoryStore()
	for _, role := range []string{"app-id", "app-secret"} {
		if err := store.Set(t.Context(), "platform", role, "v"); err != nil {
			t.Fatal(err)
		}
	}
	res := credentials.NewResolver(store, func(key string) (string, bool) { return key, true })
	_, result, err := runtime.Build(t.Context(), cfg, layout, res)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := build.GetByID[*taskloom.SessionMCP](result, "session.taskloom-mcp")
	if !ok {
		t.Fatal("missing MCP")
	}
	for _, name := range []string{"ATLAS", "TL", "UNKNOWN"} {
		instance := "taskloom"
		if name == "ATLAS" {
			instance = "taskloom-atlas"
		}
		prefix := taskloom.SessionPrefix(extra.Settings["baseUrl"], "", name+"_ID")
		ctx := rctx.WithRoute(t.Context(), rctx.BuildSessionRoute(agentkit.SessionRouteInput{Platform: "taskloom", Instance: instance, ChannelID: prefix + "task123"}))
		ctx = rctx.WithConversation(ctx, prefix+"task123")
		defer m.ReleaseMCPSession(ctx)
		if _, err := m.SessionMCPServers(ctx); err == nil {
			t.Fatal("synthetic task route accepted without a feed delivery ID")
		}
	}
	wrong := rctx.WithRoute(t.Context(), rctx.BuildSessionRoute(agentkit.SessionRouteInput{Platform: "taskloom", Instance: "taskloom", ChannelID: taskloom.SessionPrefix(extra.Settings["baseUrl"], "", "ATLAS_ID") + "task123"}))
	wrong = rctx.WithConversation(wrong, "wrong")
	defer m.ReleaseMCPSession(wrong)
	if _, err := m.SessionMCPServers(wrong); err == nil {
		t.Fatal("mismatched instance accepted")
	}
	chat := rctx.WithConversation(t.Context(), "chat")
	defer m.ReleaseMCPSession(chat)
	servers, err := m.SessionMCPServers(chat)
	if err != nil || servers[len(servers)-1].HTTP.Headers["Authorization"] != "Bearer TL_SECRET" {
		t.Fatal("chat lost default", err)
	}
	if _, ok := os.LookupEnv("AGENTDOCK_TASKLOOM_AUTHORIZATION_atlas"); ok {
		t.Fatal("leaked credential")
	}
	cfg.Platforms = append(cfg.Platforms, extra)
	if cfg.Validate() == nil {
		t.Fatal("duplicate instance accepted")
	}
}

// Two servers can have identical tenant, Agent and task IDs.
func TestTaskloomFeedsWithOverlappingIDs(t *testing.T) {
	cfg := testConfig()
	cfg.MCP = map[string]config.MCPServer{"taskloom": {URL: "https://chat.example/v1/mcp", Secret: "env:PERSONAL"}}
	endpoints := map[string]string{}
	for _, name := range []string{"", "atlas"} {
		conn := withTaskloom().Platforms[1]
		conn.Settings["instance"] = name
		if name == "atlas" {
			conn.Settings["policy"] = "server"
		}
		conn.Settings["tenant"] = "default"
		key := conn.ConnectionKey()
		token := "TOKEN" + name
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Errorf("wrong credential for %s", key)
				w.WriteHeader(401)
				return
			}
			switch r.URL.Path {
			case "/v1/me":
				fmt.Fprintf(w, `{"Tenant":"default","Subject":"bot","Kind":"agent","Prompt":"role-from-%s"}`, key)
			case "/v1/changes":
				fmt.Fprint(w, `{"Cursor":"0","Changes":[]}`)
			case "/v1/tasks":
				fmt.Fprint(w, `[{"Task":{"ID":"A","Title":"same","Owner":"admin"},"NextActor":"assignee","ForMe":true},{"Task":{"ID":"B","Title":"same","Owner":"admin"},"NextActor":"assignee","ForMe":true}]`)
			case "/v1/tasks/A", "/v1/tasks/B":
				fmt.Fprintf(w, `{"Task":{"ID":"%s","Title":"same"},"Commits":[{"Sequence":1,"Kind":"create","Author":"admin"}]}`, filepath.Base(r.URL.Path))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		endpoints[key] = srv.URL + "/v1"
		conn.Settings["baseUrl"] = endpoints[key]
		conn.Credentials = map[string]string{"id": "env:BOT", "secret": "env:" + token}
		cfg.UpsertPlatform(conn)
	}
	cfg.Platforms[0].AppIDRef = "env:APP_ID"
	cfg.Platforms[0].AppSecretRef = "env:APP_SECRET"
	res := credentials.NewResolver(credentials.NewMemoryStore(), func(key string) (string, bool) {
		if key == "BOT" {
			return "bot", true
		}
		return key, true
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	home := t.TempDir()
	_, result, err := runtime.Build(ctx, cfg, runtime.Layout{Home: home, InstanceDir: t.TempDir(), StateDir: t.TempDir()}, res)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := build.GetByID[*taskloom.SessionMCP](result, "session.taskloom-mcp")
	if !ok {
		t.Fatal("no MCP")
	}
	mux, ok := build.GetByID[*multiplex.Platform](result, "platform.multiplex")
	if !ok {
		t.Fatal("missing multiplex")
	}
	if err := mux.SetContributions(build.CollectInstances[agentkit.Platform](result)); err != nil {
		t.Fatal(err)
	}
	ws, ok := build.GetByID[workspace.Service](result, "workspace.default")
	if !ok {
		t.Fatal("no workspace")
	}
	seen := map[string]bool{}
	for key, base := range endpoints {
		feed, ok := build.GetByID[agentkit.Platform](result, "platform."+key)
		if !ok {
			t.Fatal(key)
		}
		event, err := feed.Receive(ctx)
		if err != nil {
			t.Fatal(key, err)
		}
		env := rctx.ResolveEnvelope(event, rctx.RoutePolicy{})
		if env.Route.Instance != key || env.Conversation == "" || seen[env.Conversation] {
			t.Fatal("incorrect session", key, env.Conversation, env.Route.Instance)
		}
		seen[env.Conversation] = true
		turn := rctx.ApplyEnvelopeToContext(ctx, env)
		defer m.ReleaseMCPSession(turn)
		second, err := feed.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		otherTask := rctx.ResolveEnvelope(second, rctx.RoutePolicy{})
		if otherTask.Conversation == env.Conversation {
			t.Fatal("shared task session")
		}
		otherTurn := rctx.ApplyEnvelopeToContext(ctx, otherTask)
		predicted, err := sessctx.Resolve(turn, nil, ws)
		if err != nil {
			t.Fatal(err)
		}
		if _, leaked := env.Metadata[taskloom.ProfileMetadataKey]; leaked || env.Metadata["workspaceMode"] != "fixed" {
			t.Fatal("invalid workspace metadata")
		}
		dir := predicted.Cwd
		if key == "taskloom" && dir != filepath.Join(home, "taskloom", "agents", "bot") {
			t.Fatal(dir)
		}
		if key != "taskloom" && !strings.HasPrefix(dir, filepath.Join(home, "taskloom", "services")+"/") {
			t.Fatal(dir)
		}
		var wg sync.WaitGroup
		for _, session := range []context.Context{turn, otherTurn} {
			wg.Go(func() {
				prepared, err := sessctx.Prepare(session, nil, ws)
				if err != nil || workspace.WorkingDirectory(prepared) != dir {
					t.Errorf("concurrent prepare: %v", err)
				}
			})
		}
		wg.Wait()
		prepared, err := sessctx.Prepare(turn, nil, ws)
		if err != nil {
			t.Fatal(err)
		}

		if got := workspace.WorkingDirectory(prepared); got != dir {
			t.Fatalf("got %q want %q", got, dir)
		}
		for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !strings.HasPrefix(string(data), "role-from-"+key+"\n") {
				t.Fatalf("%s %q %v", name, data, err)
			}
		}
		instructions, err := m.SessionInstructions(prepared)
		if err != nil || !strings.Contains(instructions, "work/") || !strings.Contains(instructions, "role-from-"+key) || !strings.Contains(instructions, "same") {
			t.Fatalf("instructions %q %v", instructions, err)
		}
		servers, err := m.SessionMCPServers(turn)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, srv := range servers {
			if srv.HTTP != nil && srv.HTTP.Name == "taskloom" {
				count++
			}
		}
		if count != 1 {
			t.Fatal("expected one Taskloom MCP")
		}
		httpServer := servers[len(servers)-1].HTTP
		if httpServer.URL != base+"/mcp" || httpServer.Headers["Authorization"] != "Bearer TOKEN"+strings.TrimPrefix(strings.TrimPrefix(key, "taskloom"), "-") {
			t.Fatal("incorrect Taskloom endpoint", key)
		}
		wrong := "taskloom"
		if key == wrong {
			wrong = "taskloom-atlas"
		}
		other := rctx.WithRoute(turn, env.Route.WithInstance(wrong))
		if _, err := sessctx.Prepare(other, nil, ws); err == nil {
			t.Fatal("cross-account workspace accepted")
		}
		if _, err := m.SessionMCPServers(other); err == nil {
			t.Fatal("cross-account route accepted")
		}
	}
}

func TestPersonalMCPWithAndWithoutNamedAgent(t *testing.T) {
	for _, named := range []bool{false, true} {
		cfg := testConfig()
		cfg.Scheduling.Disabled = true
		cfg.Platforms[0].AppIDRef = "env:APP"
		cfg.Platforms[0].AppSecretRef = "env:APP_SECRET"
		cfg.MCP = map[string]config.MCPServer{"taskloom": {URL: "https://chat.example/v1/mcp", Secret: "env:PERSONAL"}}
		if named {
			conn := withTaskloom().Platforms[1]
			conn.Settings["instance"] = "atlas"
			cfg.UpsertPlatform(conn)
		}
		layout := runtime.Layout{Home: t.TempDir(), InstanceDir: t.TempDir(), StateDir: t.TempDir()}
		res := credentials.NewResolver(credentials.NewMemoryStore(), func(k string) (string, bool) { return k, true })
		_, result, err := runtime.Build(t.Context(), cfg, layout, res)
		if err != nil {
			t.Fatal(err)
		}
		if named {
			mux, ok := build.GetByID[*multiplex.Platform](result, "platform.multiplex")
			if !ok {
				t.Fatal("missing multiplex")
			}
			if err := mux.SetContributions(build.CollectInstances[agentkit.Platform](result)); err != nil {
				t.Fatal(err)
			}
		}
		p, ok := build.GetByID[*envslash.Provider](result, "env.default")
		if !ok {
			t.Fatal("missing ingress")
		}
		m, ok := build.GetByID[*taskloom.SessionMCP](result, "session.taskloom-mcp")
		if !ok {
			t.Fatal("missing mcp")
		}
		store := access.NewStore(filepath.Join(layout.StateDir, "access.json"))
		if _, err := store.Update(func(s *access.State) error { s.OwnerOpenID = "ou_owner"; return nil }); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			user, kind      string
			scheduled, want bool
		}{
			{"ou_owner", "direct", false, true}, {"ou_owner", "direct", true, false}, {"ou_owner", "group", false, false}, {"other", "direct", false, false},
		} {
			if _, err := p.Evaluate(t.Context(), ingress.Input{Platform: "lark", Kind: ingress.Message, ChatID: "chat", UserID: tc.user, ConversationKind: tc.kind}); err != nil {
				t.Fatal(err)
			}
			route := rctx.BuildSessionRoute(agentkit.SessionRouteInput{Platform: "lark", Instance: "lark", ChannelID: "chat"})
			if named {
				route = route.WithInstance("main")
			}
			env := agentkit.TurnEnvelope{Actor: agentkit.ActorRef{UserID: tc.user}, Route: route}
			if tc.scheduled {
				env.Metadata = map[string]any{"schedule": map[string]any{"fired": true, "jobId": "1"}}
			}
			ctx := rctx.ApplyEnvelopeToContext(t.Context(), env)
			ctx = capacp.WithSessionMCPBinding(ctx, "chat-binding")
			if tc.scheduled {
				if _, _, err := m.BeginMCPTurn(ctx); err == nil {
					t.Fatal("scheduled turn reused owner credential")
				}
				m.ReleaseMCPSession(ctx)
			}
			servers, err := m.SessionMCPServers(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want {
				if len(servers) != 1 || servers[0].HTTP.Name != "taskloom" || servers[0].HTTP.Headers["Authorization"] != "Bearer PERSONAL" {
					t.Fatalf("missing personal MCP named=%t", named)
				}
				if named {
					msg, err := p.Commands()[1].CommandExec(ctx, "policy")
					if err != nil || !strings.Contains(msg, "@atlas") {
						t.Fatal(msg, err)
					}
				}
			} else if len(servers) != 0 {
				t.Fatalf("unexpected MCP for %+v", tc)
			}
		}
	}
}

func TestDynamicTaskloomExecution(t *testing.T) {
	denied := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if strings.HasSuffix(r.URL.Path, "/sessions") {
			if auth != "Bearer PERSONAL" || r.Header.Get("Idempotency-Key") == "" || r.Method != "POST" {
				t.Error("wrong exchange")
			}
			id := strings.Split(r.URL.Path, "/")[3]
			if id == "offline" {
				denied <- struct{}{}
				w.WriteHeader(403)
				return
			}
			fmt.Fprintf(w, `{"ID":"sid-%s","Secret":"key-%s","ExpiresAt":%q}`, id, id, time.Now().Add(time.Hour).Format(time.RFC3339))
			return
		}
		if !strings.HasPrefix(auth, "Bearer key-") {
			t.Error("personal credential leaked into feed")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/me":
			fmt.Fprintf(w, `{"Kind":"agent","Subject":%q,"Tenant":"t","Prompt":%q}`, strings.TrimPrefix(auth, "Bearer key-"), "role-"+strings.TrimPrefix(auth, "Bearer key-"))
		case "/v1/tasks":
			fmt.Fprint(w, `[{"Task":{"ID":"A","Owner":"admin","Title":"test"},"NextActor":"assignee","ForMe":true}]`)
		case "/v1/tasks/A":
			fmt.Fprint(w, `{"Task":{"ID":"A","Title":"test"},"Commits":[{"Sequence":1,"Kind":"create","Author":"admin"}]}`)
		case "/v1/changes":
			fmt.Fprint(w, `{"Cursor":"0","Changes":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := testConfig()
	cfg.Platforms[0].AppIDRef = "env:APP_ID"
	cfg.Platforms[0].AppSecretRef = "env:APP_SECRET"
	cfg.Taskloom = &config.TaskloomAccount{BaseURL: srv.URL + "/v1", Credential: "env:PERSONAL"}
	cfg.Agents = append(cfg.Agents, config.Agent{ID: "fast", Extends: "codex", Model: "small", Effort: "low"})
	cfg.Scheduling.Disabled = true
	cfg.Agents[0].Command = []string{"npx", "-y", "@agentclientprotocol/claude-agent-acp@0.101.0"}
	bindings := map[string]string{"atlas": "claude", "forge": "fast"}
	for name, target := range bindings {
		cfg.UpsertPlatform(config.Platform{Kind: "taskloom", Settings: map[string]string{"subject": name, "instance": name, "agentId": target, "tenant": "t"}})
	}
	cfg.UpsertPlatform(config.Platform{Kind: "taskloom", Settings: map[string]string{"subject": "offline", "instance": "offline", "tenant": "t", "policy": "ask", "owners": "admin"}})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	res := credentials.NewResolver(credentials.NewMemoryStore(), func(k string) (string, bool) { return k, true })
	home := t.TempDir()
	_, result, err := runtime.Build(ctx, cfg, runtime.Layout{Home: home, StateDir: t.TempDir(), InstanceDir: t.TempDir()}, res)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-denied:
		t.Fatal("build exchanged a credential")
	default:
	}
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	account := taskloom.NewAccount(srv.URL+"/v1", "PERSONAL")
	for _, name := range []string{"offline", "atlas", "forge"} {
		feed, ok := build.GetByID[*taskloom.DynamicFeed](result, "platform.taskloom-"+name+".feed")
		if !ok {
			t.Fatal("missing feed", name)
		}
		wg.Go(func() { feed.Serve(ctx, account, name, "t") })
	}
	select {
	case <-denied:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	offline, _ := build.GetByID[*taskloom.DynamicFeed](result, "platform.taskloom-offline.feed")
	if _, err := offline.SessionMCPServers(ctx); err == nil {
		t.Fatal("offline feed accepted MCP")
	}
	mux, _ := build.GetByID[*multiplex.Platform](result, "platform.multiplex")
	if err = mux.SetContributions(build.CollectInstances[agentkit.Platform](result)); err != nil {
		t.Fatal(err)
	}
	m, _ := build.GetByID[*taskloom.SessionMCP](result, "session.taskloom-mcp")
	for name, target := range bindings {
		feed, _ := build.GetByID[agentkit.Platform](result, "platform.taskloom-"+name)
		event, err := feed.Receive(ctx)
		if err != nil || string(event.Envelope.AgentID) != target {
			t.Fatal(name, event.Envelope.AgentID, err)
		}
		ws, _ := build.GetByID[workspace.Service](result, "workspace.default")
		prepared, err := sessctx.Prepare(rctx.ApplyEnvelopeToContext(ctx, event.Envelope), nil, ws)
		if err != nil {
			t.Fatal(err)
		}
		dir := workspace.WorkingDirectory(prepared)
		data, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
		if err != nil || dir != filepath.Join(home, "taskloom", "agents", name) || !strings.HasPrefix(string(data), "role-"+name+"\n") {
			t.Fatalf("bad role directory %s: %v", dir, err)
		}
		instructions, err := m.SessionInstructions(prepared)
		if err != nil || strings.Contains(instructions, "role-") != (name == "forge") || !strings.Contains(instructions, "test") || strings.Contains(event.Message.Content[0].Text, "role-") {
			t.Fatal(name, instructions, err)
		}
		servers, err := m.SessionMCPServers(rctx.WithRoute(ctx, event.Envelope.Route))
		if err != nil || len(servers) != 1 || servers[0].HTTP.Headers["Authorization"] != "Bearer key-"+name {
			t.Fatal("wrong Agent credential", err)
		}
	}
}
