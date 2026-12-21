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
