package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// TaskloomAccount shares one personal credential between owner chat and Agent leases.
type TaskloomAccount struct {
	BaseURL    string `yaml:"baseUrl"`
	Credential string `yaml:"credential"`
}

func (p Platform) DynamicTaskloom() bool {
	return p.Kind == TaskloomKind && p.Settings["subject"] != ""
}

// Effective expands only in memory. Saving the original keeps references editable.
func (c Config) Effective() (Config, error) {
	original := c
	c.Agents = slices.Clone(c.Agents)
	for i, a := range c.Agents {
		if a.Extends == "" {
			continue
		}
		base, ok := original.Agent(a.Extends)
		if !ok || base.Extends != "" || base.ID == a.ID {
			return c, fmt.Errorf("agents[%s].extends requires a concrete base", a.ID)
		}
		if len(a.Command) > 0 || a.Login != nil || a.AuthMethod != "" || a.AuthHint != "" || a.AutoApprove || a.Cwd != "" || a.PromptIdleTimeout != "" || a.CancelGrace != "" {
			return c, fmt.Errorf("agents[%s]: extends accepts model, effort and env overrides only", a.ID)
		}
		base.ID = a.ID
		if a.Model != "" {
			base.Model = a.Model
		}
		if a.Effort != "" {
			base.Effort = a.Effort
		}
		env := map[string]string{}
		maps.Copy(env, base.Env)
		maps.Copy(env, a.Env)
		base.Env = env
		c.Agents[i] = base
	}
	c.Platforms = slices.Clone(c.Platforms)
	if x := c.Taskloom; x != nil {
		if !strings.HasSuffix(x.BaseURL, "/v1") {
			return c, errors.New("taskloom.baseUrl must end in /v1")
		}
		m := MCPServer{URL: x.BaseURL + "/mcp", Secret: x.Credential}
		if err := m.ValidateURL(); err != nil {
			return c, err
		}
		if old, ok := c.MCP[TaskloomKind]; ok && old != m {
			return c, errors.New("conflicting taskloom and mcp.taskloom accounts")
		}
		c.MCP = maps.Clone(c.MCP)
		if c.MCP == nil {
			c.MCP = map[string]MCPServer{}
		}
		c.MCP[TaskloomKind] = m
	}
	seen := map[string]bool{}
	for i, p := range c.Platforms {
		if p.Kind != TaskloomKind {
			continue
		}
		if id := p.Settings["agentId"]; id != "" {
			if _, ok := c.Agent(id); !ok {
				return c, fmt.Errorf("%s: unknown agentId %q", p.ConnectionKey(), id)
			}
		}
		if !p.DynamicTaskloom() {
			continue
		}
		id := p.Settings["subject"]
		if c.Taskloom == nil || seen[id] || strings.TrimSpace(id) != id || strings.ContainsAny(id, "/\\?#") || id == "." || id == ".." {
			return c, fmt.Errorf("%s requires an account and unique Agent subject", p.ConnectionKey())
		}
		seen[id] = true
		if len(p.Credentials) != 0 || p.AppIDRef != "" || p.AppSecretRef != "" {
			return c, errors.New("Taskloom subject cannot have static credentials")
		}
		if u := p.Settings["baseUrl"]; u != "" && u != c.Taskloom.BaseURL {
			return c, errors.New("dynamic Taskloom connection cannot override account URL")
		}
		p.Settings = maps.Clone(p.Settings)
		p.Settings["baseUrl"] = c.Taskloom.BaseURL
		c.Platforms[i] = p
	}
	return c, nil
}
