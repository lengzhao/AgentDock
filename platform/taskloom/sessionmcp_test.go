package taskloom

import (
	"context"
	"testing"

	capacp "github.com/lengzhao/agentkit/cap/acp"
)

type fakeInnerMCP struct{ begins, ends, releases int }

func (f *fakeInnerMCP) SessionMCPServers(context.Context) ([]capacp.SessionMCPServer, error) {
	return []capacp.SessionMCPServer{{Stdio: &capacp.StdioMCPServer{Name: "agentdock", Command: "x"}}}, nil
}
func (f *fakeInnerMCP) BeginMCPTurn(ctx context.Context) (context.Context, func() error, error) {
	f.begins++
	return ctx, func() error { f.ends++; return nil }, nil
}
func (f *fakeInnerMCP) ReleaseMCPSession(context.Context) { f.releases++ }

func TestSessionMCPAppendsTaskloomAndForwards(t *testing.T) {
	inner := &fakeInnerMCP{}
	p, err := NewSessionMCP(SessionMCPConfig{URL: "http://127.0.0.1:8899/v1/mcp", Secret: "s"}, SessionMCPDeps{Inner: inner})
	if err != nil {
		t.Fatal(err)
	}
	servers, err := p.SessionMCPServers(context.Background())
	if err != nil || len(servers) != 2 || servers[0].Stdio == nil {
		t.Fatalf("servers = %+v, err %v", servers, err)
	}
	tl := servers[1].HTTP
	if tl == nil || tl.Name != "taskloom" || tl.URL != "http://127.0.0.1:8899/v1/mcp" || tl.Headers["Authorization"] != "Bearer s" {
		t.Fatalf("taskloom server = %+v", tl)
	}
	_, end, err := p.(capacp.SessionMCPTurnProvider).BeginMCPTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_ = end()
	p.(capacp.SessionMCPReleaser).ReleaseMCPSession(context.Background())
	if inner.begins != 1 || inner.ends != 1 || inner.releases != 1 {
		t.Fatalf("inner lifecycle not forwarded: %+v", inner)
	}
}

func TestSessionMCPWithoutInner(t *testing.T) {
	p, err := NewSessionMCP(SessionMCPConfig{URL: "http://x/v1/mcp", Secret: "s"}, SessionMCPDeps{})
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := p.SessionMCPServers(context.Background())
	if len(servers) != 1 {
		t.Fatalf("servers = %+v", servers)
	}
	if _, end, err := p.(capacp.SessionMCPTurnProvider).BeginMCPTurn(context.Background()); err != nil || end() != nil {
		t.Fatal("no-op turn binding failed")
	}
	p.(capacp.SessionMCPReleaser).ReleaseMCPSession(context.Background())
}
