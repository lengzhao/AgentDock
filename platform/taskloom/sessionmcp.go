package taskloom

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"

	capacp "github.com/lengzhao/agentkit/cap/acp"
	capschedule "github.com/lengzhao/agentkit/cap/schedule"
	"github.com/lengzhao/agentkit/runtime/rctx"
	"github.com/lengzhao/pluginkit"
)

// SessionMCPKind retains the existing graph identifier.
const SessionMCPKind = "agentdock/taskloom-session-mcp"

func init() { pluginkit.Register(SessionMCPKind, NewSessionMCP) }

type Endpoint struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}
type SessionMCPConfig struct {
	Defaults map[string]Endpoint `json:"defaults"`
	URL      string              `json:"url"`
	Secret   string              `json:"secret"`
}
type OwnerCheck interface{ OwnerDM(context.Context) bool }
type SessionMCPDeps struct {
	Workspace *agentWorkspace           `json:"workspace,omitempty"`
	Inner     capacp.SessionMCPProvider `json:"inner,omitempty"`
	Platform  capacp.SessionMCPProvider `json:"platform,omitempty"`
	Owners    []OwnerCheck              `json:"owners,omitempty"`
}
type SessionMCP struct {
	workspace *agentWorkspace
	inner     capacp.SessionMCPProvider
	platform  capacp.SessionMCPProvider
	owners    []OwnerCheck
	defaults  []capacp.SessionMCPServer
	legacy    bool
	personal  sync.Map // ACP bridge ID -> owner identity, cleared on bridge retirement
}

type ownerIdentity struct{ platform, instance, user, chat string }

func (s *SessionMCP) personalOwner(ctx context.Context) (ownerIdentity, bool) {
	env := rctx.EnvelopeFromContext(ctx)
	target, ok := rctx.DecodeSessionRoute(env.Route)
	if !ok || env.Route.Platform == "taskloom" || capschedule.IsFireTurn(env.Metadata) {
		return ownerIdentity{}, false
	}
	for _, owner := range s.owners {
		if owner.OwnerDM(ctx) {
			return ownerIdentity{env.Route.Platform, env.Route.Instance, env.Actor.UserID, target.ChannelID}, true
		}
	}
	return ownerIdentity{}, false
}

func NewSessionMCP(cfg SessionMCPConfig, deps SessionMCPDeps) (capacp.SessionMCPProvider, error) {
	s := &SessionMCP{inner: deps.Inner, platform: deps.Platform, owners: deps.Owners}
	s.workspace = deps.Workspace
	if len(cfg.Defaults) == 0 && (cfg.URL != "" || cfg.Secret != "") {
		s.legacy = true
		cfg.Defaults = map[string]Endpoint{"taskloom": {URL: cfg.URL, Secret: cfg.Secret}}
	}
	names := make([]string, 0, len(cfg.Defaults))
	for name := range cfg.Defaults {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ep := cfg.Defaults[name]
		if ep.Secret == "" || !(strings.HasPrefix(ep.URL, "http://") || strings.HasPrefix(ep.URL, "https://")) {
			return nil, errors.New("invalid MCP endpoint")
		}
		s.defaults = append(s.defaults, capacp.SessionMCPServer{HTTP: &capacp.HTTPMCPServer{Name: name, URL: ep.URL, Type: "http", Headers: map[string]string{"Authorization": "Bearer " + ep.Secret}}})
	}
	return s, nil
}
func serverName(server capacp.SessionMCPServer) string {
	switch {
	case server.HTTP != nil:
		return server.HTTP.Name
	case server.Stdio != nil:
		return server.Stdio.Name
	case server.SSE != nil:
		return server.SSE.Name
	}
	return ""
}
func (s *SessionMCP) SessionMCPServers(ctx context.Context) ([]capacp.SessionMCPServer, error) {
	env := rctx.EnvelopeFromContext(ctx)
	task := env.Route.Platform == "taskloom"
	var out []capacp.SessionMCPServer
	seen := map[string]bool{}
	for i, provider := range []capacp.SessionMCPProvider{s.inner, s.platform} {
		if provider == nil {
			continue
		}
		servers, err := provider.SessionMCPServers(ctx)
		if err != nil {
			return nil, err
		}
		for _, server := range servers {
			name := serverName(server)
			if name == "" || seen[name] || (i == 0 && name == "taskloom") {
				return nil, errors.New("invalid or duplicate session MCP server")
			}
			seen[name] = true
			out = append(out, server)
		}
	}
	if task {
		if !seen["taskloom"] {
			return nil, errors.New("missing Taskloom platform MCP")
		}
		return out, nil
	}
	owner, personal := s.personalOwner(ctx)
	if s.legacy || personal {
		for _, server := range s.defaults {
			if !seen[server.HTTP.Name] {
				if id := capacp.SessionMCPBindingFromContext(ctx); id != "" && !s.legacy {
					s.personal.Store(id, owner)
				}
				out = append(out, server)
			}
		}
	}
	return out, nil
}

func (s *SessionMCP) BeginMCPTurn(ctx context.Context) (context.Context, func() error, error) {
	// ACP reuses a live session without requesting its MCP servers again.
	if previous, ok := s.personal.Load(capacp.SessionMCPBindingFromContext(ctx)); ok {
		if current, allowed := s.personalOwner(ctx); !allowed || current != previous {
			return ctx, nil, errors.New("personal MCP owner changed; start a new session")
		}
	}
	if turn, ok := s.inner.(capacp.SessionMCPTurnProvider); ok {
		return turn.BeginMCPTurn(ctx)
	}
	return ctx, func() error { return nil }, nil
}

func (s *SessionMCP) ReleaseMCPSession(ctx context.Context) {
	s.personal.Delete(capacp.SessionMCPBindingFromContext(ctx))
	if r, ok := s.inner.(capacp.SessionMCPReleaser); ok {
		r.ReleaseMCPSession(ctx)
	}
}

func (s *SessionMCP) SessionInstructions(ctx context.Context) (string, error) {
	if rctx.RouteRefFromContext(ctx).Platform != "taskloom" {
		return "", nil
	}
	provider, ok := s.platform.(capacp.SessionInitializer)
	if !ok {
		return "", errors.New("missing Taskloom session initializer")
	}
	instructions, err := provider.SessionInstructions(ctx)
	if err != nil || s.workspace == nil {
		return instructions, err
	}
	a, err := s.workspace.account(ctx)
	if err != nil {
		return "", err
	}
	if a.NativeAgent != "" && a.NativeAgent == string(rctx.AgentIDFromContext(ctx)) {
		return instructions, nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.dir == "" {
		return "", errors.New("missing Taskloom role")
	}
	return "[Taskloom Agent 角色说明]\n" + roleText(a.prompt) + "\n" + instructions, nil
}
