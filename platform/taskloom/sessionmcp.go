package taskloom

import (
	"context"
	"errors"
	"strings"

	capacp "github.com/lengzhao/agentkit/cap/acp"
	"github.com/lengzhao/pluginkit"
)

// SessionMCPKind adds the Taskloom MCP server, with the Agent credential, to
// every ACP session next to the servers AgentDock already provides. Agents do
// not need their own MCP configuration (which safe mode may ignore anyway).
const SessionMCPKind = "agentdock/taskloom-session-mcp"

func init() { pluginkit.Register(SessionMCPKind, NewSessionMCP) }

type SessionMCPConfig struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

type SessionMCPDeps struct {
	Inner capacp.SessionMCPProvider `json:"inner,omitempty"`
}

// SessionMCP appends the Taskloom server and forwards the inner provider's
// turn binding and release, which scheduled tools depend on.
type SessionMCP struct {
	inner  capacp.SessionMCPProvider
	server capacp.SessionMCPServer
}

func NewSessionMCP(cfg SessionMCPConfig, deps SessionMCPDeps) (capacp.SessionMCPProvider, error) {
	if !strings.HasPrefix(cfg.URL, "http://") && !strings.HasPrefix(cfg.URL, "https://") {
		return nil, errors.New("taskloom session MCP requires an http(s) url")
	}
	if cfg.Secret == "" {
		return nil, errors.New("taskloom session MCP requires the Agent credential")
	}
	return &SessionMCP{inner: deps.Inner, server: capacp.SessionMCPServer{HTTP: &capacp.HTTPMCPServer{
		Name: "taskloom", URL: cfg.URL, Type: "http",
		Headers: map[string]string{"Authorization": "Bearer " + cfg.Secret},
	}}}, nil
}

func (s *SessionMCP) SessionMCPServers(ctx context.Context) ([]capacp.SessionMCPServer, error) {
	var out []capacp.SessionMCPServer
	if s.inner != nil {
		servers, err := s.inner.SessionMCPServers(ctx)
		if err != nil {
			return nil, err
		}
		for _, srv := range servers {
			if srv.HTTP != nil && srv.HTTP.Name == "taskloom" || srv.SSE != nil && srv.SSE.Name == "taskloom" || srv.Stdio != nil && srv.Stdio.Name == "taskloom" {
				return nil, errors.New("another session MCP server is already named taskloom")
			}
		}
		out = append(out, servers...)
	}
	return append(out, s.server), nil
}

func (s *SessionMCP) BeginMCPTurn(ctx context.Context) (context.Context, func() error, error) {
	if turn, ok := s.inner.(capacp.SessionMCPTurnProvider); ok {
		return turn.BeginMCPTurn(ctx)
	}
	return ctx, func() error { return nil }, nil
}

func (s *SessionMCP) ReleaseMCPSession(ctx context.Context) {
	if r, ok := s.inner.(capacp.SessionMCPReleaser); ok {
		r.ReleaseMCPSession(ctx)
	}
}
