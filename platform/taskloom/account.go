package taskloom

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Account is owned by the host. Only the resulting Agent secret goes to a feed.
type Account struct {
	base, token string
	client      *http.Client
}
type OwnedAgent struct {
	Subject, Name, OwnerID, Kind string
	Active                       bool
}
type Lease struct {
	Subject, ID, Secret string
	ExpiresAt           time.Time
}

func NewAccount(base, token string) *Account {
	return &Account{base: base, token: token, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (a *Account) Discover(ctx context.Context) (Viewer, []OwnedAgent, error) {
	v, err := Me(ctx, a.client, a.base, a.token)
	if err != nil {
		return Viewer{}, nil, err
	}
	if v.Kind != "human" || v.Subject == "" || v.Tenant == "" {
		return Viewer{}, nil, errors.New("Taskloom requires a personal credential")
	}
	var agents []OwnedAgent
	if err := a.call(ctx, "/agents", "", &agents); err != nil {
		return Viewer{}, nil, err
	}
	for _, agent := range agents {
		if agent.Kind != "agent" || agent.Subject == "" || agent.OwnerID != v.Subject {
			return Viewer{}, nil, errors.New("invalid Taskloom ownership response")
		}
	}
	return v, agents, nil
}
func (a *Account) call(ctx context.Context, path, key string, out any) error {
	method := http.MethodGet
	var body io.Reader
	if key != "" {
		method = http.MethodPost
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return errors.New("invalid Taskloom endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if key != "" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("Taskloom request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Taskloom %s rejected (HTTP %d)", path, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out); err != nil {
		return errors.New("invalid Taskloom response")
	}
	return nil
}
func requestID() string { var bytes [16]byte; rand.Read(bytes[:]); return hex.EncodeToString(bytes[:]) }
func (a *Account) Open(ctx context.Context, subject, tenant string) (Lease, error) {
	var l Lease
	if err := a.call(ctx, "/agents/"+url.PathEscape(subject)+"/sessions", requestID(), &l); err != nil {
		return Lease{}, err
	}
	if l.ID == "" || l.Secret == "" || !l.ExpiresAt.After(time.Now()) {
		return Lease{}, errors.New("invalid or expired Agent session")
	}
	l.Subject = subject
	v, err := Me(ctx, a.client, a.base, l.Secret)
	if err != nil || v.Kind != "agent" || v.Subject != subject || tenant != "" && v.Tenant != tenant {
		return Lease{}, errors.New("Taskloom session identity mismatch")
	}
	return l, nil
}

func (a *Account) renew(ctx context.Context, l Lease, key string) (time.Time, error) {
	var response struct{ ExpiresAt time.Time }
	err := a.call(ctx, "/agents/"+url.PathEscape(l.Subject)+"/sessions/"+url.PathEscape(l.ID)+"/renew", key, &response)
	return response.ExpiresAt, err
}

// Maintain renews one grant until cancellation or expiry.
func (a *Account) Maintain(ctx context.Context, l Lease) {
	a.maintain(ctx, l, func(Lease) {})
}

// Use wall time from the server for both deadlines. A long monotonic timer
// alone may not advance while the laptop sleeps.
func (a *Account) maintain(ctx context.Context, l Lease, publish func(Lease)) {
	renewAt := l.ExpiresAt.Add(-10 * time.Minute)
	key := requestID()
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(l.ExpiresAt) {
			return
		}
		if now.Before(renewAt) {
			timer := time.NewTimer(min(30*time.Second, time.Until(renewAt), time.Until(l.ExpiresAt)))
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}
		request, cancel := context.WithDeadline(ctx, l.ExpiresAt)
		expiry, err := a.renew(request, l, key)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("Taskloom lease renewal failed; retrying", "subject", l.Subject, "expires", l.ExpiresAt, "error", err)
			renewAt = time.Now().UTC().Add(30 * time.Second)
			continue
		}
		if !expiry.After(l.ExpiresAt) {
			slog.Warn("Taskloom personal credential near expiry", "subject", l.Subject, "expires", l.ExpiresAt)
			renewAt = l.ExpiresAt
			continue
		}
		l.ExpiresAt = expiry
		publish(l)
		key = requestID()
		renewAt = expiry.Add(-10 * time.Minute)
	}
}
