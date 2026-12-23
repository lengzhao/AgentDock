package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lengzhao/AgentDock/config"
)

func TestSetupTaskloomAddsConnectionAndKeepsPrimary(t *testing.T) {
	previousEnv, previousStdin := rootEnv, os.Stdin
	t.Cleanup(func() { rootEnv, os.Stdin = previousEnv, previousStdin })
	dir := t.TempDir()
	rootEnv = &env{paths: config.ResolvePaths(filepath.Join(dir, "home")), storeOverride: "memory"}
	if err := rootEnv.paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	existing := config.Default()
	existing.Platforms[0].AppIDRef, existing.Platforms[0].AppSecretRef = "keyring://platform/app-id", "keyring://platform/app-secret"
	existing.Agents = []config.Agent{{ID: "claude", Command: []string{"npx", "-y", "pkg@1.0.0"}}}
	existing.Runtime.DefaultAgent = "claude"
	if err := config.Save(rootEnv.paths.ConfigFile, existing); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tl-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"Tenant": "default", "Subject": "bot", "Kind": "agent"})
	}))
	defer srv.Close()
	secretPath := filepath.Join(dir, "secret")
	if err := os.WriteFile(secretPath, []byte("tl-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	os.Stdin = f

	var out bytes.Buffer
	cmd := newSetupCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--platform", "taskloom", "--app-secret-stdin", "--taskloom-url", srv.URL + "/v1", "--taskloom-owners", "admin"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	cfg, err := config.Load(rootEnv.paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PrimaryKind != "lark" || len(cfg.Agents) != 1 || cfg.Agents[0].ID != "claude" {
		t.Fatalf("existing install changed: primary %q agents %v", cfg.PrimaryKind, cfg.Agents)
	}
	tl, ok := cfg.Connection(config.TaskloomKind)
	if !ok || tl.Settings["owners"] != "admin" || tl.Settings["baseUrl"] != srv.URL+"/v1" {
		t.Fatalf("taskloom connection = %+v", tl)
	}
	tl.Settings["agentId"] = "claude"
	tl.Settings["policy"] = "auto"
	tl.Credentials = map[string]string{"id": "env:OLD_AGENT", "secret": "env:OLD_KEY"}
	t.Setenv("OLD_AGENT", "bot")
	cfg.UpsertPlatform(tl)
	if err := config.Save(rootEnv.paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	cmd = newSetupCmd()
	cmd.SetIn(strings.NewReader("tl-secret\n"))
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--platform", "taskloom", "--app-secret-stdin", "--taskloom-url", srv.URL + "/v1", "--taskloom-owners", "admin"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(rootEnv.paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	tl, _ = cfg.Connection("taskloom")
	if tl.Settings["agentId"] != "claude" || tl.Settings["policy"] != "auto" {
		t.Fatal("lost route or policy")
	}
	raw, _ := os.ReadFile(rootEnv.paths.ConfigFile)
	if strings.Contains(string(raw), "tl-secret") || strings.Contains(out.String(), "tl-secret") {
		t.Fatal("credential leaked into config or output")
	}
	if strings.Contains(out.String(), "Owner bound") {
		t.Fatal("taskloom must not bind a chat owner")
	}

	cmd = newSetupCmd()
	cmd.SetIn(strings.NewReader("tl-secret\n"))
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--platform", "taskloom", "--taskloom-instance", "atlas", "--app-secret-stdin", "--taskloom-url", srv.URL + "/atlas/v1", "--taskloom-owners", "alice"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(rootEnv.paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	named, ok := cfg.Connection("taskloom-atlas")
	original, _ := cfg.Connection("taskloom")
	if !ok || named.Settings["owners"] != "alice" || original.Settings["owners"] != "admin" || original.Credentials["id"] != tl.Credentials["id"] || !strings.Contains(named.Credentials["id"], ".taskloom-atlas.") {
		t.Fatal("named setup did not preserve independent credentials")
	}
}

func TestPersonalMCPSetup(t *testing.T) {
	prev := rootEnv
	t.Cleanup(func() { rootEnv = prev })
	rootEnv = &env{paths: config.ResolvePaths(t.TempDir()), storeOverride: "memory"}
	if err := rootEnv.paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Platforms[0].AppIDRef = "env:ID"
	cfg.Platforms[0].AppSecretRef = "env:SECRET"
	cfg.Agents = []config.Agent{{ID: "claude", Command: []string{"npx"}}}
	cfg.Runtime.DefaultAgent = "claude"
	if err := config.Save(rootEnv.paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/me" {
			t.Error("wrong identity endpoint")
		}
		kind := "agent"
		if r.Header.Get("Authorization") == "Bearer personal-value" {
			kind = "human"
		}
		json.NewEncoder(w).Encode(map[string]string{"Kind": kind, "Subject": "rock"})
	}))
	defer srv.Close()
	for _, secret := range []string{"agent-value", "personal-value"} {
		var out bytes.Buffer
		cmd := newSetupCmd()
		cmd.SetIn(strings.NewReader(secret + "\n"))
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--taskloom-user-mcp", "--taskloom-url", srv.URL + "/v1", "--app-secret-stdin"})
		err := cmd.Execute()
		if (err == nil) != (secret == "personal-value") {
			t.Fatalf("unexpected setup result %v", err)
		}
		raw, err := os.ReadFile(rootEnv.paths.ConfigFile)
		if err != nil || strings.Contains(out.String()+string(raw), secret) {
			t.Fatal("secret leaked or config unreadable")
		}
		saved, err := config.Load(rootEnv.paths.ConfigFile)
		if err != nil || len(saved.Platforms) != 1 {
			t.Fatal("platforms changed", err)
		}
		server, ok := saved.MCP["taskloom"]
		if ok != (secret == "personal-value") || ok && (!strings.HasPrefix(server.Secret, "keyring://") || server.URL != srv.URL+"/v1/mcp") {
			t.Fatal("wrong personal MCP config")
		}
	}
}

func TestTaskloomAccountDiscoveryAndMigration(t *testing.T) {
	prev := rootEnv
	t.Cleanup(func() { rootEnv = prev })
	rootEnv = &env{paths: config.ResolvePaths(t.TempDir()), storeOverride: "memory"}
	if err := rootEnv.paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer owner-value" {
			t.Error("unexpected mutation or token")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/v1/me":
			w.Write([]byte(`{"Kind":"human","Subject":"rock","Tenant":"t"}`))
		case "/v1/agents":
			w.Write([]byte(`[{"Kind":"agent","Subject":"a","Name":"Atlas","OwnerID":"rock","Active":true},{"Kind":"agent","Subject":"b","Name":"Forge","OwnerID":"rock","Active":true},{"Kind":"agent","Subject":"inactive","OwnerID":"rock","Active":false}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.Platforms[0].AppIDRef = "env:ID"
	cfg.Platforms[0].AppSecretRef = "env:SECRET"
	cfg.Agents = []config.Agent{{ID: "codex", Command: []string{"npx"}}, {ID: "fast", Extends: "codex", Effort: "low"}}
	cfg.Runtime.DefaultAgent = "codex"
	cfg.MCP = map[string]config.MCPServer{"taskloom": {URL: srv.URL + "/v1/mcp", Secret: "env:PERSONAL"}}
	cfg.UpsertPlatform(config.Platform{Kind: "taskloom", Settings: map[string]string{"instance": "atlas", "tenant": "t", "policy": "server", "baseUrl": srv.URL + "/v1"}, Credentials: map[string]string{"id": "env:BOT", "secret": "env:STATIC"}})
	t.Setenv("PERSONAL", "owner-value")
	t.Setenv("BOT", "a")
	if err := config.Save(rootEnv.paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	run := func(input string, args ...string) error {
		cmd := newSetupCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(strings.NewReader(input))
		cmd.SetArgs(args)
		err := cmd.Execute()
		if strings.Contains(out.String(), "owner-value") {
			t.Fatal("credential printed")
		}
		return err
	}
	if run("", "--taskloom-migrate", "--taskloom-bind", "atlas:b=fast") == nil {
		t.Fatal("changed an existing identity")
	}
	if err := run("", "--taskloom-migrate"); err != nil {
		t.Fatal(err)
	}
	migrated, err := config.Load(rootEnv.paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	migrated.UpsertPlatform(config.Platform{Kind: "taskloom", Settings: map[string]string{"instance": "inactive", "subject": "inactive", "tenant": "t"}})
	if err := config.Save(rootEnv.paths.ConfigFile, migrated); err != nil {
		t.Fatal(err)
	}
	if err := run("forge:2:fast\n\n", "--taskloom-account"); err != nil {
		t.Fatal(err)
	}
	after, err := config.Load(rootEnv.paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	atlas, _ := after.Connection("taskloom-atlas")
	forge, _ := after.Connection("taskloom-forge")
	if after.Taskloom == nil || after.Taskloom.Credential != "env:PERSONAL" || after.MCP["taskloom"].Secret != "" || atlas.Settings["subject"] != "a" || len(atlas.References()) != 0 || forge.Settings["subject"] != "b" || forge.Settings["agentId"] != "fast" {
		t.Fatal("incorrect migration")
	}
}
