package taskloom

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/agentkit"
	capacp "github.com/lengzhao/agentkit/cap/acp"
	"github.com/lengzhao/agentkit/runtime/ingress"
	"github.com/lengzhao/agentkit/runtime/rctx"
	"github.com/lengzhao/pluginkit"
)

// OwnersKind checks Taskloom authorization before any wake reaches the model.
const OwnersKind = "agentdock/taskloom-owners"

func init() { pluginkit.Register(OwnersKind, NewOwnerFilter) }

// OwnersConfig is built in memory by runtime assembly; Secret never sits on disk.
type OwnersConfig struct {
	Instance string   `json:"instance"`
	StateDir string   `json:"stateDir"`
	Policy   string   `json:"policy"`
	Account  string   `json:"account"`
	Tenant   string   `json:"tenant"`
	BaseURL  string   `json:"baseUrl"`
	Secret   string   `json:"secret"`
	Owners   []string `json:"owners"`
}

type AuthorizationSource interface{ Authorization() (string, error) }

type OwnersDeps struct {
	Workspace     *agentWorkspace     `json:"workspace,omitempty"`
	Authorization AuthorizationSource `json:"authorization,omitempty"`
	Inner         agentkit.Platform   `json:"inner"`
}

// OwnerFilter checks the current owner and delegation on every wake
// with the Agent's own credential, so it sees only what the Agent sees.
type OwnerFilter struct {
	workspace     *agentWorkspace
	instance      string
	sessionPrefix string
	inner         agentkit.Platform
	base          string
	authSource    AuthorizationSource
	auth          string
	allowed       map[string]bool
	http          *http.Client
	stateDir      string
	account       string
	policy        atomic.Value
}

// SessionPrefix is used for approval records and duplicate account checks.
func SessionPrefix(base, tenant, account string) string {
	scope := sha256.Sum256([]byte(strings.TrimRight(base, "/") + "\x00" + tenant + "\x00" + account))
	return fmt.Sprintf("%x-", scope[:16])
}

func NewOwnerFilter(cfg OwnersConfig, deps OwnersDeps) (agentkit.Platform, error) {
	if deps.Inner == nil {
		return nil, errors.New("taskloom owner filter requires the inner taskloom platform")
	}
	allowed := map[string]bool{}
	for _, o := range cfg.Owners {
		if o = strings.TrimSpace(o); o != "" {
			allowed[o] = true
		}
	}
	if len(allowed) == 0 {
		return nil, errors.New("taskloom owner filter requires at least one owner")
	}
	if cfg.BaseURL == "" || (cfg.Secret == "" && deps.Authorization == nil) {
		return nil, errors.New("taskloom owner filter requires baseUrl and credential")
	}
	if cfg.Policy == "" {
		cfg.Policy = "ask"
	}
	if !config.ValidPolicy(cfg.Policy) {
		return nil, errors.New("invalid intake policy")
	}
	f := &OwnerFilter{workspace: deps.Workspace,
		instance:      cfg.Instance,
		sessionPrefix: SessionPrefix(cfg.BaseURL, cfg.Tenant, cfg.Account),
		inner:         deps.Inner,
		authSource:    deps.Authorization,
		base:          strings.TrimRight(cfg.BaseURL, "/"),
		auth:          "Bearer " + cfg.Secret,
		allowed:       allowed,
		http:          &http.Client{Timeout: 15 * time.Second},
		stateDir:      cfg.StateDir,
		account:       cfg.Account,
	}
	f.SetPolicy(cfg.Policy)
	return f, nil
}

func (f *OwnerFilter) IntakeName() string { return f.instance }

func (f *OwnerFilter) PlatformID() string {
	if id, ok := f.inner.(agentkit.PlatformIdentifier); ok {
		return id.PlatformID()
	}
	return "taskloom"
}

func (f *OwnerFilter) SetPlatformInstance(instance string) {
	if setter, ok := f.inner.(agentkit.PlatformInstanceSetter); ok {
		setter.SetPlatformInstance(instance)
	}
}

func (f *OwnerFilter) Send(ctx context.Context, out agentkit.OutboundEvent) error {
	return f.inner.Send(ctx, out)
}

// Receive passes on wakes for trusted tasks only. A task whose source cannot
// be read is dropped (fail closed); its next change wakes it again.
func (f *OwnerFilter) Receive(ctx context.Context) (agentkit.MessageEvent, error) {
	for {
		ev, err := f.inner.Receive(ctx)
		if err != nil {
			return ev, err
		}
		target, ok := rctx.DecodeSessionRoute(ev.Envelope.Route)
		if !ok || target.ChannelID == "" {
			slog.Warn("taskloom wake without task id dropped")
			continue
		}
		task := target.ChannelID
		delivery, _ := ingress.EventDeliveryFrom(ev.Envelope.Metadata)
		if delivery != nil && delivery.Type == "task.stop" {
			return ev, nil
		}
		finish := func(failed bool) {
			if delivery != nil && delivery.Type == "task.update" {
				return
			}
			data := []byte(`{"cancelled":true}`)
			if failed {
				data = []byte(`{"failed":true}`)
			}
			if err := f.inner.Send(ctx, agentkit.OutboundEvent{Type: agentkit.EventTurnEnd, Route: ev.Envelope.Route, Data: data}); err != nil {
				slog.Warn("taskloom intake outcome failed", "err", err)
			}
		}
		source, err := f.source(ctx, task)
		if err != nil {
			if ctx.Err() != nil {
				return agentkit.MessageEvent{}, ctx.Err()
			}
			finish(!errors.Is(err, errIntakeDenied))
			slog.Warn("taskloom owner lookup failed; wake dropped", "task", task, "err", err)
			continue
		}
		owner := source.Task.Owner
		if !f.allowed[owner] && !f.allowed[source.DelegatedBy] {
			run, err := f.review(ctx, source)
			if err != nil {
				slog.Warn("taskloom intake blocked", "task", task, "err", err)
			}
			if !run || err != nil {
				finish(false)
				continue
			}
		}
		// Preserve AgentKit’s account-bound delivery ID for MCP and recovery.
		ready, err := f.workspace.prepareWake(ev)
		if err != nil {
			slog.Warn("Taskloom workspace unavailable", "err", err)
			finish(true)
			continue
		}
		return ready, nil
	}
}

type wakeSource struct {
	Task struct {
		ID, Owner, ProjectID string
		BasisVersion         int64
	}
	Position            struct{ RoundID string }
	Assignee, NextActor string
	ForMe               bool
	// Only returned by Taskloom when the authenticated Agent's own user
	// made the current assignment to it. Older servers omit this field.
	DelegatedBy string
}

func (f *OwnerFilter) source(ctx context.Context, task string) (wakeSource, error) {
	var rows []wakeSource
	if err := f.request(ctx, "/tasks?id="+url.QueryEscape(task), "", nil, &rows); err != nil {
		return wakeSource{}, err
	}
	for _, r := range rows {
		if r.Task.ID == task && r.Task.Owner != "" {
			return r, nil
		}
	}
	return wakeSource{}, errIntakeDenied
}

// neutralWake drops AgentKit's instruction to call finish, a tool that only
// AgentKit's own coding agent has; ACP agents simply end their turn.
func neutralWake(ev agentkit.MessageEvent) agentkit.MessageEvent {
	parts := append([]agentkit.ContentPart(nil), ev.Message.Content...)
	for i, p := range parts {
		if p.Type == "text" {
			parts[i].Text = strings.ReplaceAll(p.Text, "调用 finish", "结束本轮")
		}
	}
	ev.Message.Content = parts
	return ev
}

func feedMCP(ctx context.Context, inner agentkit.Platform) ([]capacp.SessionMCPServer, error) {
	provider, ok := inner.(capacp.SessionMCPProvider)
	if !ok {
		return nil, errors.New("Taskloom feed lacks session MCP")
	}
	return provider.SessionMCPServers(ctx)
}
func (f *OwnerFilter) SessionMCPServers(ctx context.Context) ([]capacp.SessionMCPServer, error) {
	return feedMCP(ctx, f.inner)
}
func (r *accountRoute) SessionMCPServers(ctx context.Context) ([]capacp.SessionMCPServer, error) {
	return feedMCP(ctx, r.inner)
}

const RouteKind = "agentdock/taskloom-route"

type accountRoute struct {
	inner     agentkit.Platform
	workspace *agentWorkspace
}

func init() {
	pluginkit.Register(RouteKind, func(_ struct{}, d OwnersDeps) (agentkit.Platform, error) {
		if d.Inner == nil {
			return nil, errors.New("missing taskloom account route")
		}
		return &accountRoute{inner: d.Inner, workspace: d.Workspace}, nil
	})
}
func (r *accountRoute) PlatformID() string { return "taskloom" }
func (r *accountRoute) SetPlatformInstance(instance string) {
	if s, ok := r.inner.(agentkit.PlatformInstanceSetter); ok {
		s.SetPlatformInstance(instance)
	}
}
func (r *accountRoute) Send(ctx context.Context, out agentkit.OutboundEvent) error {
	return r.inner.Send(ctx, out)
}
func (r *accountRoute) Receive(ctx context.Context) (agentkit.MessageEvent, error) {
	for {
		ev, err := r.inner.Receive(ctx)
		if err != nil {
			return ev, err
		}
		target, ok := rctx.DecodeSessionRoute(ev.Envelope.Route)
		if !ok || target.ChannelID == "" {
			return agentkit.MessageEvent{}, errors.New("missing taskloom task id")
		}
		ready, err := r.workspace.prepareWake(ev)
		if err == nil {
			return ready, nil
		}
		slog.Warn("Taskloom workspace unavailable", "err", err)
		if err := r.inner.Send(ctx, agentkit.OutboundEvent{Type: "error", Route: ev.Envelope.Route, Data: []byte(`{"error":"workspace initialization failed"}`)}); err != nil {
			return agentkit.MessageEvent{}, err
		}
	}
}

func feedInstructions(ctx context.Context, inner agentkit.Platform) (string, error) {
	p, ok := inner.(capacp.SessionInitializer)
	if !ok {
		return "", errors.New("missing Taskloom feed initializer")
	}
	return p.SessionInstructions(ctx)
}
func (f *OwnerFilter) SessionInstructions(ctx context.Context) (string, error) {
	return feedInstructions(ctx, f.inner)
}
func (r *accountRoute) SessionInstructions(ctx context.Context) (string, error) {
	return feedInstructions(ctx, r.inner)
}
