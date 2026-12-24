package taskloom

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/lengzhao/agentkit"
	capacp "github.com/lengzhao/agentkit/cap/acp"
	"github.com/lengzhao/agentkit/runtime/platform/common"
	feed "github.com/lengzhao/agentkit/runtime/platform/taskloom"
	"github.com/lengzhao/pluginkit"
)

const DynamicKind = "agentdock/taskloom-dynamic"

func init() {
	pluginkit.Register(DynamicKind, func(cfg feed.Config) (agentkit.Platform, error) {
		cfg.SetDefaults()
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
		return &DynamicFeed{cfg: cfg, ready: make(chan struct{})}, nil
	})
}

// DynamicFeed publishes a single verified identity to the feed, intake and MCP.
// Serve owns lease replacement. The feed, cursor and active turns are
// independent of the credential lifetime.
type DynamicFeed struct {
	common.InstanceIdentity
	cfg   feed.Config
	ready chan struct{}
	inner agentkit.Platform
	lease atomic.Pointer[Lease]
}

func (f *DynamicFeed) PlatformID() string { return "taskloom" }

func (f *DynamicFeed) Serve(ctx context.Context, account *Account, subject, tenant string) {
	publish := func(l Lease) { f.lease.Store(&l) }
	defer f.lease.Store(nil)
	for ctx.Err() == nil {
		l, err := account.Open(ctx, subject, tenant)
		if err == nil {
			publish(l)
			if f.inner == nil {
				inner, e := feed.NewWithAuthorizationSource(f.cfg, f.Authorization)
				if e != nil {
					slog.Error("Taskloom feed configuration failed", "subject", subject, "error", e)
					return
				}
				f.inner = inner
				close(f.ready)
			} else {
				slog.Info("Taskloom Agent session restored", "subject", subject)
			}
			account.maintain(ctx, l, publish)
			f.lease.Store(nil)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		slog.Warn("Taskloom Agent offline; retrying in 30s", "subject", subject, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

func (f *DynamicFeed) Receive(ctx context.Context) (agentkit.MessageEvent, error) {
	select {
	case <-ctx.Done():
		return agentkit.MessageEvent{}, ctx.Err()
	case <-f.ready:
	}
	if setter, ok := f.inner.(agentkit.PlatformInstanceSetter); ok {
		setter.SetPlatformInstance(f.PlatformInstance())
	}
	return f.inner.Receive(ctx)
}

func (f *DynamicFeed) Authorization() (string, error) {
	select {
	case <-f.ready:
		if l := f.lease.Load(); l != nil && time.Now().Before(l.ExpiresAt) {
			return "Bearer " + l.Secret, nil
		}
		return "", errors.New("Taskloom Agent session expired")
	default:
		return "", errors.New("Taskloom Agent offline")
	}
}

func (f *DynamicFeed) Send(ctx context.Context, out agentkit.OutboundEvent) error {
	// Turn completion is local and must survive renewal failures.
	select {
	case <-f.ready:
		return f.inner.Send(ctx, out)
	default:
		return errors.New("Taskloom Agent offline")
	}
}
func (f *DynamicFeed) SessionMCPServers(ctx context.Context) ([]capacp.SessionMCPServer, error) {
	if _, err := f.Authorization(); err != nil {
		return nil, err
	}
	return feedMCP(ctx, f.inner)
}

func (f *DynamicFeed) SessionInstructions(ctx context.Context) (string, error) {
	if _, err := f.Authorization(); err != nil {
		return "", err
	}
	return feedInstructions(ctx, f.inner)
}
