package taskloom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lengzhao/AgentDock/platform"
)

func fakeMe(t *testing.T, kind string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/me" || r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(Viewer{Tenant: "default", Subject: "bot", Kind: kind})
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func login(base, owners, secret string) (platform.LoginResult, error) {
	return Auth{}.Login(context.Background(), platform.LoginRequest{
		Options:    map[string]string{"baseUrl": base, "owners": owners},
		ReadSecret: func() (string, error) { return secret, nil },
	})
}

func TestLoginReturnsSubjectAndSettings(t *testing.T) {
	base := fakeMe(t, "agent")
	got, err := login(base+"/", " admin,bob,admin ", "Bearer good")
	if err != nil {
		t.Fatal(err)
	}
	if got.Credentials["id"] != "bot" || got.Credentials["secret"] != "good" {
		t.Fatalf("credentials = %v", got.Credentials)
	}
	want := map[string]string{"baseUrl": base, "tenant": "default", "owners": "admin,bob"}
	for k, v := range want {
		if got.Settings[k] != v {
			t.Fatalf("settings[%s] = %q, want %q", k, got.Settings[k], v)
		}
	}
}

func TestLoginRejectsHumanCredential(t *testing.T) {
	if _, err := login(fakeMe(t, "user"), "admin", "good"); err == nil || !strings.Contains(err.Error(), "not an agent") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoginRejectsBadCredentialWithoutEchoingIt(t *testing.T) {
	_, err := login(fakeMe(t, "agent"), "admin", "wrong-secret")
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoginRequiresOwners(t *testing.T) {
	if _, err := login(fakeMe(t, "agent"), " , ", "good"); err == nil || !strings.Contains(err.Error(), "owners") {
		t.Fatalf("err = %v", err)
	}
}
