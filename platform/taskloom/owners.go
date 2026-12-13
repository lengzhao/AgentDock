package taskloom

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/agentkit/runtime/rctx"
	"github.com/lengzhao/pluginkit"
)

// OwnersKind wraps AgentKit's platform/taskloom so that only tasks owned or
// explicitly delegated to their own Agent by an allowed user reach it. Anyone who can assign the Agent a
// task could otherwise drive this machine through an auto-approving agent.
const OwnersKind = "agentdock/taskloom-owners"

func init() { pluginkit.Register(OwnersKind, NewOwnerFilter) }

// OwnersConfig is built in memory by runtime assembly; Secret never sits on disk.
type OwnersConfig struct {
	Account string   `json:"account"`
	Tenant  string   `json:"tenant"`
	BaseURL string   `json:"baseUrl"`
	Secret  string   `json:"secret"`
	Owners  []string `json:"owners"`
}

type OwnersDeps struct {
	Inner agentkit.Platform `json:"inner"`
}

// OwnerFilter checks the current owner and delegation on every wake
// with the Agent's own credential, so it sees only what the Agent sees.
type OwnerFilter struct {
	sessionPrefix string
	inner         agentkit.Platform
	base          string
	auth          string
	allowed       map[string]bool
	http          *http.Client
	skipped       map[string]string // task -> owner already logged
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
	if cfg.BaseURL == "" || cfg.Secret == "" {
		return nil, errors.New("taskloom owner filter requires baseUrl and credential")
	}
	// Scope task conversations to the server, tenant and Agent. Never use
	// the rotating secret as part of the key.
	scope := sha256.Sum256([]byte(strings.TrimRight(cfg.BaseURL, "/") + "\x00" + cfg.Tenant + "\x00" + cfg.Account))
	return &OwnerFilter{
		sessionPrefix: fmt.Sprintf("%x-", scope[:16]),
		inner:         deps.Inner, base: strings.TrimRight(cfg.BaseURL, "/"), auth: "Bearer " + cfg.Secret,
		allowed: allowed, http: &http.Client{Timeout: 15 * time.Second}, skipped: map[string]string{},
	}, nil
}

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
		source, err := f.source(ctx, task)
		if err != nil {
			if ctx.Err() != nil {
				return agentkit.MessageEvent{}, ctx.Err()
			}
			slog.Warn("taskloom owner lookup failed; wake dropped", "task", task, "err", err)
			continue
		}
		owner := source.Task.Owner
		if !f.allowed[owner] && !f.allowed[source.DelegatedBy] {
			if f.skipped[task] != owner {
				f.skipped[task] = owner
				slog.Info("taskloom skip owner", "task", task, "owner", owner)
			}
			continue
		}
		delete(f.skipped, task)
		// Keep the original task ID for the lookup and the model message.
		// Only the local conversation address is account-specific.
		ev = rctx.WithInboundRoute(ev, agentkit.SessionRouteInput{Platform: "taskloom", Instance: ev.Envelope.Route.Instance, ChannelID: f.sessionPrefix + task})
		return neutralWake(ev), nil
	}
}

type wakeSource struct {
	Task struct{ ID, Owner string }
	// Only returned by Taskloom when the authenticated Agent's own user
	// made the current assignment to it. Older servers omit this field.
	DelegatedBy string
}

func (f *OwnerFilter) source(ctx context.Context, task string) (wakeSource, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.base+"/tasks?id="+url.QueryEscape(task), nil)
	if err != nil {
		return wakeSource{}, err
	}
	req.Header.Set("Authorization", f.auth)
	resp, err := f.http.Do(req)
	if err != nil {
		return wakeSource{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wakeSource{}, fmt.Errorf("GET /tasks?id: HTTP %d", resp.StatusCode)
	}
	var rows []wakeSource
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return wakeSource{}, err
	}
	for _, r := range rows {
		if r.Task.ID == task && r.Task.Owner != "" {
			return r, nil
		}
	}
	return wakeSource{}, errors.New("task not readable")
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
