package taskloom

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type leaseTransport func(*http.Request) (*http.Response, error)

func (f leaseTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestDynamicFeedRetriesAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a := NewAccount("https://tasks.example.org/v1", "personal")
		var calls atomic.Int32
		a.client.Transport = leaseTransport(func(r *http.Request) (*http.Response, error) {
			code := 200
			body := ""
			switch r.URL.Path {
			case "/v1/agents/bot/sessions":
				calls.Add(1)
				if calls.Load() == 1 {
					code = 503
				} else {
					body = fmt.Sprintf(`{"ID":"sid","Secret":"agent","ExpiresAt":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
				}
			case "/v1/me":
				if r.Header.Get("Authorization") != "Bearer agent" {
					t.Error("unexpected identity")
				}
				body = `{"Kind":"agent","Tenant":"t","Subject":"bot"}`
			default:
				t.Error("unexpected request", r.URL.Path)
				code = 404
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		f := &DynamicFeed{ready: make(chan struct{})}
		f.cfg.BaseURL = a.base
		done := make(chan struct{})
		go func() { defer close(done); f.Serve(ctx, a, "bot", "t") }()
		synctest.Wait()
		if _, err := f.Authorization(); err == nil || calls.Load() != 1 {
			t.Fatal("expected one failed exchange")
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if auth, err := f.Authorization(); err != nil || auth != "Bearer agent" || calls.Load() != 2 {
			t.Fatal("failed to recover", err)
		}
		cancel()
		<-done
	})
}

func TestDynamicFeedReopensExpiredSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a := NewAccount("https://tasks.example.org/v1", "personal")
		var opens atomic.Int32
		a.client.Transport = leaseTransport(func(r *http.Request) (*http.Response, error) {
			var body string
			code := 200
			switch r.URL.Path {
			case "/v1/agents/bot/sessions":
				n := opens.Add(1)
				ttl := time.Hour
				if n == 1 {
					ttl = time.Minute
				}
				body = fmt.Sprintf(`{"ID":"s%d","Secret":"key%d","ExpiresAt":%q}`, n, n, time.Now().Add(ttl).Format(time.RFC3339))
			case "/v1/me":
				who := "bot"
				if r.Header.Get("Authorization") == "Bearer key2" {
					who = "someone-else"
				}
				body = fmt.Sprintf(`{"Tenant":"t","Subject":%q,"Kind":"agent"}`, who)
			case "/v1/agents/bot/sessions/s1/renew":
				code = 503
			default:
				t.Fatal("unexpected request", r.URL.Path)
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		f := &DynamicFeed{ready: make(chan struct{})}
		f.cfg.BaseURL = a.base
		done := make(chan struct{})
		go func() { defer close(done); f.Serve(ctx, a, "bot", "t") }()
		synctest.Wait()
		inner := f.inner
		if h, err := f.Authorization(); err != nil || h != "Bearer key1" {
			t.Fatal("initial", err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, err := f.Authorization(); err == nil || opens.Load() != 2 {
			t.Fatal("expired or mismatched credential exposed")
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if h, err := f.Authorization(); err != nil || h != "Bearer key3" || f.inner != inner {
			t.Fatal("failed to rotate in place", err)
		}
		cancel()
		<-done
	})
}
