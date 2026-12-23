package taskloom

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLeaseRenewAndCancel(t *testing.T) {
	renewed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer personal" || r.Header.Get("Idempotency-Key") == "" || r.URL.Path != "/agents/bot/sessions/lease/renew" {
			t.Error("wrong renewal request")
		}
		fmt.Fprintf(w, `{"ExpiresAt":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
		renewed <- struct{}{}
	}))
	defer srv.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		NewAccount(srv.URL, "personal").Maintain(ctx, Lease{Subject: "bot", ID: "lease", ExpiresAt: time.Now().Add(time.Minute)})
	}()
	select {
	case <-renewed:
	case <-time.After(3 * time.Second):
		t.Fatal("no renew")
	}
	stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("renewal leaked")
	}
}
