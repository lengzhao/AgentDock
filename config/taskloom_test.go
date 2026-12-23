package config

import (
	"reflect"
	"strings"
	"testing"
)

func taskloomConnection() Platform {
	return Platform{
		Kind:        TaskloomKind,
		Credentials: map[string]string{"id": "env:TL_ID", "secret": "env:TL_SECRET"},
		Settings:    map[string]string{"baseUrl": "http://127.0.0.1:8899/v1", "owners": "admin"},
	}
}

func TestTaskloomConnectionValid(t *testing.T) {
	cfg := validConfig()
	cfg.UpsertPlatform(taskloomConnection())
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.PrimaryKind != "lark" {
		t.Fatalf("primary changed to %q", cfg.PrimaryKind)
	}
}

func TestTaskloomValidationErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Platform)
		want   string
	}{
		{"no owners", func(p *Platform) { p.Settings["owners"] = " , " }, "owners"},
		{"no base url", func(p *Platform) { delete(p.Settings, "baseUrl") }, "baseUrl"},
		{"bad scheme", func(p *Platform) { p.Settings["baseUrl"] = "ftp://x/v1" }, "baseUrl"},
		{"no v1", func(p *Platform) { p.Settings["baseUrl"] = "http://x" }, "baseUrl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			p := taskloomConnection()
			tt.mutate(&p)
			cfg.UpsertPlatform(p)
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want mention of %q", err, tt.want)
			}
		})
	}
}

func TestTaskloomCannotBePrimary(t *testing.T) {
	cfg := validConfig()
	cfg.Platforms = []Platform{taskloomConnection()}
	cfg.PrimaryKind = TaskloomKind
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "primary") {
		t.Fatalf("err = %v", err)
	}
}

func TestTaskloomUpsertIntoEmptyInstallKeepsPrimary(t *testing.T) {
	cfg := Default()
	cfg.UpsertPlatform(taskloomConnection())
	if cfg.PrimaryKind == TaskloomKind {
		t.Fatal("taskloom became primary")
	}
}

func TestTaskloomOwnersParsing(t *testing.T) {
	p := Platform{Settings: map[string]string{"owners": " admin, bob ,admin,"}}
	if got := p.TaskloomOwners(); !reflect.DeepEqual(got, []string{"admin", "bob"}) {
		t.Fatalf("owners = %v", got)
	}
}

func TestPersonalMCPValidation(t *testing.T) {
	for _, tc := range []struct{ name, url, ref string }{
		{"taskloom", "https://example.org/mcp", "literal"},
		{"agentdock", "https://example.org/mcp", "env:KEY"},
		{"taskloom", "https://example.org/mcp?token=literal", "env:KEY"},
		{"taskloom", "https://me:literal@example.org/mcp", "env:KEY"},
		{"taskloom", "file:///mcp", "env:KEY"},
	} {
		cfg := validConfig()
		cfg.MCP = map[string]MCPServer{tc.name: {URL: tc.url, Secret: tc.ref}}
		if err := cfg.Validate(); err == nil || strings.Contains(err.Error(), "literal") {
			t.Fatal("invalid MCP accepted or secret echoed")
		}
	}
}

func TestNamedTaskloomValidation(t *testing.T) {
	cfg := validConfig()
	named := taskloomConnection()
	named.Settings["instance"] = "atlas"
	cfg.UpsertPlatform(named)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.UpsertPlatform(taskloomConnection())
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../escape", "x/y", "a b", "ABC"} {
		named.Settings["instance"] = name
		if cfg.Validate() == nil {
			t.Fatal("accepted", name)
		}
	}
	named.Settings["instance"] = "atlas"
	cfg.PrimaryKind = named.ConnectionKey()
	if cfg.Validate() == nil {
		t.Fatal("named connection selected as primary")
	}
}
