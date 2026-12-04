package taskloom

import (
	"context"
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

// OwnersKind wraps AgentKit's platform/taskloom so that only tasks owned by
// an allowed Taskloom user reach the agent. Anyone who can assign the Agent a
// task could otherwise drive this machine through an auto-approving agent.
const OwnersKind = "agentdock/taskloom-owners"

func init() { pluginkit.Register(OwnersKind, NewOwnerFilter) }

// OwnersConfig is built in memory by runtime assembly; Secret never sits on disk.
type OwnersConfig struct {
	BaseURL string   `json:"baseUrl"`
	Secret  string   `json:"secret"`
	Owners  []string `json:"owners"`
}

type OwnersDeps struct {
	Inner agentkit.Platform `json:"inner"`
}

// OwnerFilter drops wakes for tasks whose owner is not allowed. It reads the
// owner with the Agent's own credential, so it sees only what the Agent sees.
type OwnerFilter struct {
	inner   agentkit.Platform
	base    string
	auth    string
	allowed map[string]bool
	http    *http.Client
	skipped map[string]string // task -> owner already logged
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
	return &OwnerFilter{
		inner: deps.Inner, base: strings.TrimRight(cfg.BaseURL, "/"), auth: "Bearer " + cfg.Secret,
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

// Receive passes on wakes for allowed owners only. A task whose owner cannot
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
		owner, err := f.owner(ctx, task)
		if err != nil {
			if ctx.Err() != nil {
				return agentkit.MessageEvent{}, ctx.Err()
			}
			slog.Warn("taskloom owner lookup failed; wake dropped", "task", task, "err", err)
			continue
		}
		if !f.allowed[owner] {
			if f.skipped[task] != owner {
				f.skipped[task] = owner
				slog.Info("taskloom skip owner", "task", task, "owner", owner)
			}
			continue
		}
		delete(f.skipped, task)
		return neutralWake(ev), nil
	}
}

func (f *OwnerFilter) owner(ctx context.Context, task string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.base+"/tasks?id="+url.QueryEscape(task), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", f.auth)
	resp, err := f.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET /tasks?id: HTTP %d", resp.StatusCode)
	}
	var rows []struct{ Task struct{ ID, Owner string } }
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Task.ID == task {
			return r.Task.Owner, nil
		}
	}
	return "", errors.New("task not readable")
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
