package taskloom

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/agentkit/runtime/ingress"
	"github.com/lengzhao/agentkit/runtime/rctx"
)

// ProfileMetadataKey exists only between the authenticated feed and intake.
// Never pass the role through to persisted event metadata or model messages.
const ProfileMetadataKey = "agentdock.taskloom.profile"

type connection struct {
	Key         string `json:"key"`
	Subject     string `json:"subject"`
	Tenant      string `json:"tenant"`
	Base        string `json:"base"`
	NativeAgent string `json:"nativeAgent,omitempty"`
}
type accountWorkspace struct {
	connection
	mu                  sync.RWMutex
	dir, tenant, prompt string
	version             int64
}

// prepareWake runs only after the local intake policy has accepted the wake.
func (w *agentWorkspace) prepareWake(ev agentkit.MessageEvent) (agentkit.MessageEvent, error) {
	if w == nil {
		return neutralWake(ev), nil
	}
	meta := ev.Envelope.Metadata
	profile, _ := meta[ProfileMetadataKey].(map[string]any)
	delete(meta, ProfileMetadataKey)
	if delivery, _ := ingress.EventDeliveryFrom(meta); delivery != nil && delivery.Type == "task.stop" {
		return ev, nil
	}
	route := ev.Envelope.Route
	a := w.accounts[route.DestinationID()]
	subject, _ := profile["subject"].(string)
	tenant, _ := profile["tenant"].(string)
	prompt, ok := profile["prompt"].(string)
	version, _ := profile["version"].(int64)
	if route.Platform != "taskloom" || a == nil || subject != a.Subject || tenant == "" || !ok || (a.Tenant != "" && tenant != a.Tenant) {
		return ev, errors.New("Taskloom workspace identity mismatch")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tenant != "" && a.tenant != tenant {
		return ev, errors.New("Taskloom workspace tenant changed")
	}
	if version < a.version {
		return ev, errors.New("stale Taskloom role version")
	}
	primary := w.primary
	if primary == namespace(a.Base, "") {
		primary = namespace(a.Base, tenant)
	}
	root, err := namespaceDir(w.home, namespace(a.Base, tenant), primary, true)
	if err != nil {
		return ev, err
	}
	dir, err := syncWorkspace(root, subject, prompt)
	if err != nil {
		return ev, err
	}
	a.dir, a.tenant, a.prompt, a.version = dir, tenant, prompt, version
	meta["workspaceMode"] = "fixed"
	meta["workspaceAccount"] = a.Key
	return neutralWake(ev), nil
}

func (w *agentWorkspace) account(ctx context.Context) (*accountWorkspace, error) {
	env := rctx.EnvelopeFromContext(ctx)
	a := w.accounts[env.Route.DestinationID()]
	if a == nil || env.Route.Platform != "taskloom" || env.Metadata["workspaceAccount"] != a.Key {
		return nil, errors.New("unknown Taskloom workspace route")
	}
	return a, nil
}
func (w *agentWorkspace) directory(ctx context.Context) (string, error) {
	a, err := w.account(ctx)
	if err != nil {
		return "", err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !filepath.IsAbs(a.dir) {
		return "", errors.New("Taskloom workspace not prepared")
	}
	return a.dir, nil
}
