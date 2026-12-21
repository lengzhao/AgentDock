package taskloom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/agentkit/runtime/rctx"
)

type queuePlatform struct{ events []agentkit.MessageEvent }

func (q *queuePlatform) Receive(ctx context.Context) (agentkit.MessageEvent, error) {
	if len(q.events) == 0 {
		return agentkit.MessageEvent{}, context.Canceled
	}
	ev := q.events[0]
	q.events = q.events[1:]
	return ev, nil
}
func (q *queuePlatform) Send(context.Context, agentkit.OutboundEvent) error { return nil }

func wake(task string) agentkit.MessageEvent {
	ev := agentkit.MessageEvent{Message: agentkit.ModelMessage{Role: "user", Content: []agentkit.ContentPart{{
		Type: "text", Text: "[Taskloom] 任务 " + task + " 现在等你处理。只处理这个任务：先 read_task(task_id=\"" + task + "\")；处理完或需要等待别人时调用 finish。",
	}}}}
	return rctx.WithInboundRoute(ev, agentkit.SessionRouteInput{Platform: "taskloom", Instance: "taskloom", ChannelID: task})
}

func ownersServer(t *testing.T, owners map[string]string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s" || r.URL.Path != "/v1/tasks" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		type row struct{ Task struct{ ID, Owner string } }
		rows := []row{}
		if owner, ok := owners[r.URL.Query().Get("id")]; ok {
			var rr row
			rr.Task.ID, rr.Task.Owner = r.URL.Query().Get("id"), owner
			rows = append(rows, rr)
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func filterFor(t *testing.T, base string, events ...agentkit.MessageEvent) agentkit.Platform {
	t.Helper()
	p, err := NewOwnerFilter(OwnersConfig{BaseURL: base, Secret: "s", Owners: []string{"admin"}}, OwnersDeps{Inner: &queuePlatform{events: events}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOwnerFilterPassesAllowedAndDropsOthers(t *testing.T) {
	base := ownersServer(t, map[string]string{"A": "mallory", "B": "admin"})
	p := filterFor(t, base, wake("A"), wake("C"), wake("B"))
	ev, err := p.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	text := ev.Message.Content[0].Text
	if !strings.Contains(text, "任务 B") {
		t.Fatalf("got %q, want task B (A unlisted owner, C unreadable)", text)
	}
	if strings.Contains(text, "finish") || !strings.Contains(text, "结束本轮") {
		t.Fatalf("wake text not neutral: %q", text)
	}
	if _, err := p.Receive(context.Background()); err == nil {
		t.Fatal("expected inner end of stream")
	}
}

func TestOwnerFilterRequiresOwners(t *testing.T) {
	if _, err := NewOwnerFilter(OwnersConfig{BaseURL: "http://x/v1", Secret: "s"}, OwnersDeps{Inner: &queuePlatform{}}); err == nil {
		t.Fatal("empty allowlist accepted")
	}
}

func TestOwnerFilterKeepsPlatformID(t *testing.T) {
	p := filterFor(t, "http://x/v1")
	if id := p.(agentkit.PlatformIdentifier).PlatformID(); id != "taskloom" {
		t.Fatalf("id = %q", id)
	}
}

func TestOwnerFilterRechecksDelegation(t *testing.T) {
	replies := make(chan string, 3)
	replies <- `[{"Task":{"ID":"A","Owner":"other"},"DelegatedBy":"stranger"}]`
	replies <- `[{"Task":{"ID":"A","Owner":"other"},"DelegatedBy":"admin"}]`
	replies <- `[{"Task":{"ID":"A","Owner":"other"}}]`
	close(replies)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(<-replies))
	}))
	defer srv.Close()
	p := filterFor(t, srv.URL+"/v1", wake("A"), wake("A"), wake("A"))
	if _, err := p.Receive(context.Background()); err != nil || len(replies) != 1 {
		t.Fatal("expected only second wake to pass", err)
	}
	if _, err := p.Receive(context.Background()); err != context.Canceled {
		t.Fatal("stale delegation accepted", err)
	}
}

func TestAccountSessionIsolation(t *testing.T) {
	base := ownersServer(t, map[string]string{"A": "admin"})
	route := func(id, tenant string) string {
		p, err := NewOwnerFilter(OwnersConfig{Account: id, Tenant: tenant, Secret: "s", Owners: []string{"admin"}, BaseURL: base}, OwnersDeps{Inner: &queuePlatform{events: []agentkit.MessageEvent{wake("A")}}})
		if err != nil {
			t.Fatal(err)
		}
		ev, err := p.Receive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		target, ok := rctx.DecodeSessionRoute(ev.Envelope.Route)
		if !ok || !strings.HasSuffix(target.ChannelID, "-A") || !strings.Contains(ev.Message.Content[0].Text, "任务 A") {
			t.Fatal(target)
		}
		return target.ChannelID
	}
	a := route("bot", "default")
	if a != route("bot", "default") || a == route("bot2", "default") || a == route("bot", "other") {
		t.Fatal("account session collision")
	}
}

type intakeOutcome struct {
	queuePlatform
	result agentkit.OutboundEvent
}

func (q *intakeOutcome) Send(_ context.Context, out agentkit.OutboundEvent) error {
	q.result = out
	return nil
}
func TestIntakeDeniedDoesNotRetry(t *testing.T) {
	for _, code := range []int{401, 403, 404, 503} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		q := &intakeOutcome{}
		q.events = []agentkit.MessageEvent{wake("A")}
		filter, err := NewOwnerFilter(OwnersConfig{BaseURL: srv.URL, Secret: "s", Owners: []string{"alice"}}, OwnersDeps{Inner: q})
		if err != nil {
			t.Fatal(err)
		}
		filter.Receive(context.Background())
		srv.Close()
		var v struct{ Failed, Cancelled bool }
		if q.result.Type != agentkit.EventTurnEnd || json.Unmarshal(q.result.Data, &v) != nil || v.Failed != (code == 503) || v.Cancelled != (code != 503) {
			t.Fatalf("%d: %s", code, q.result.Data)
		}
	}
}

func TestServerRouteWithoutOwnerLookup(t *testing.T) {
	r := accountRoute{&queuePlatform{[]agentkit.MessageEvent{wake("sibling")}}, "account-"}
	ev, err := r.Receive(context.Background())
	target, ok := rctx.DecodeSessionRoute(ev.Envelope.Route)
	if err != nil || !ok || target.ChannelID != "account-sibling" {
		t.Fatalf("route %v %v", target, err)
	}
}
