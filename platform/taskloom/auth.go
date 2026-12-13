// Package taskloom connects AgentDock to a Taskloom task system as one of its
// Agents. Waking, steering and cursors are AgentKit's platform/taskloom; this
// package owns the AgentDock pieces: login (credential check and storage) and
// the owner allowlist that decides whose tasks may drive this machine.
package taskloom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lengzhao/pluginkit"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/platform"
)

// DefaultBaseURL is the API root of a Taskloom running on this machine.
const DefaultBaseURL = "http://127.0.0.1:8899/v1"

// Auth checks an Agent credential against Taskloom. Persistence is owned by
// platform.SaveLogin; the secret is read through LoginRequest.ReadSecret only.
type Auth struct{ HTTP *http.Client }

func init() {
	pluginkit.Register("platform/auth-taskloom", func() (platform.Authenticator, error) { return Auth{}, nil })
}

// Viewer is the part of GET /me this package reads.
type Viewer struct{ Tenant, Subject, Kind string }

// Me returns who the credential belongs to.
func Me(ctx context.Context, client *http.Client, baseURL, secret string) (Viewer, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/me", nil)
	if err != nil {
		return Viewer{}, err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := client.Do(req)
	if err != nil {
		return Viewer{}, fmt.Errorf("taskloom unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Viewer{}, fmt.Errorf("taskloom rejected the credential (HTTP %d)", resp.StatusCode)
	}
	var v Viewer
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return Viewer{}, fmt.Errorf("decode taskloom /me: %w", err)
	}
	return v, nil
}

func (a Auth) Login(ctx context.Context, req platform.LoginRequest) (platform.LoginResult, error) {
	base := strings.TrimRight(strings.TrimSpace(req.Options["baseUrl"]), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	owners := config.Platform{Settings: map[string]string{"owners": req.Options["owners"]}}.TaskloomOwners()
	if len(owners) == 0 {
		return platform.LoginResult{}, errors.New("--taskloom-owners is required: list the Taskloom users whose tasks may run on this machine")
	}
	if req.ReadSecret == nil {
		return platform.LoginResult{}, errors.New("no way to read the Taskloom credential")
	}
	if req.Out != nil {
		fmt.Fprintf(req.Out, "Taskloom API: %s\n", base)
	}
	secret, err := req.ReadSecret()
	if err != nil {
		return platform.LoginResult{}, err
	}
	secret = strings.TrimPrefix(strings.TrimSpace(secret), "Bearer ")
	if secret == "" {
		return platform.LoginResult{}, errors.New("empty Taskloom credential")
	}
	v, err := Me(ctx, a.HTTP, base, secret)
	if err != nil {
		return platform.LoginResult{}, err
	}
	if v.Kind != "agent" {
		return platform.LoginResult{}, fmt.Errorf("credential belongs to a %s, not an agent; issue an Agent credential", displayKind(v.Kind))
	}
	if req.Out != nil {
		fmt.Fprintf(req.Out, "Taskloom agent %s (tenant %s); tasks owned by %s or delegated by its listed human owner may wake it.\n", v.Subject, v.Tenant, strings.Join(owners, ", "))
	}
	return platform.LoginResult{
		Credentials: map[string]string{"id": v.Subject, "secret": secret},
		Settings:    map[string]string{"baseUrl": base, "tenant": v.Tenant, "owners": strings.Join(owners, ",")},
	}, nil
}

// Owner is the Agent itself: a Taskloom connection has no chat owner to bind.
func (Auth) Owner(_ context.Context, values, _ map[string]string) (string, error) {
	if values["id"] == "" {
		return "", errors.New("no Taskloom agent identity; run setup --platform taskloom")
	}
	return values["id"], nil
}

func displayKind(kind string) string {
	if kind == "" {
		return "unknown account"
	}
	return kind
}
