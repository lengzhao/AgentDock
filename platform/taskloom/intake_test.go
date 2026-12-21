package taskloom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestIntakeDecisions(t *testing.T) {
	var mu sync.Mutex
	var v detail
	v.Task.ID = "A"
	v.Task.Owner = "external"
	v.Task.BasisVersion = 1
	v.Position.RoundID = "round"
	v.Assignee = "bot"
	v.Viewer = "bot"
	v.NextActor = "assignee"
	v.ForMe = true
	v.Commits = []entry{{ID: "initial", Kind: "task.created"}}
	var post, body string
	human := "alice"
	archived := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing credential")
		}
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/tasks":
			enc.Encode([]wakeSource{v.wakeSource})
		case "/people":
			enc.Encode(map[string]any{"Items": []map[string]string{{"Subject": "bot", "Kind": "agent", "OwnerID": human}}})
		case "/projects":
			enc.Encode([]map[string]any{{"ID": "trusted", "Owner": "alice", "Archived": archived}})
		case "/tasks/A":
			enc.Encode(v)
		case "/tasks/A/assign", "/tasks/A/questions":
			var data struct {
				Subject, Addressee, Body, RoundID string
				Options                           []string
			}
			if r.Method != "POST" || r.Header.Get("Idempotency-Key") == "" || json.NewDecoder(r.Body).Decode(&data) != nil {
				t.Error("invalid write")
			}
			post = r.URL.Path
			if post == "/tasks/A/assign" {
				if data.Subject != "alice" {
					t.Error("wrong handoff")
				}
			} else {
				if data.Addressee != "alice" || data.RoundID != "round" || len(data.Options) != 2 || data.Options[0] != "交给 Agent" || data.Options[1] != "自己处理" {
					t.Error("bad approval request")
				}
				if !strings.HasPrefix(data.Body, "有人希望你的 Agent 处理任务\n") {
					t.Error("wrong confirmation title")
				}
				body = data.Body
			}
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	q := &queuePlatform{}
	makeFilter := func() *OwnerFilter {
		p, err := NewOwnerFilter(OwnersConfig{Account: "bot", BaseURL: srv.URL, Owners: []string{"admin", "alice"}, Secret: "test", StateDir: dir}, OwnersDeps{Inner: q})
		if err != nil {
			t.Fatal(err)
		}
		return p.(*OwnerFilter)
	}
	f := makeFilter()
	mu.Lock()
	defer mu.Unlock()
	check := func(run bool, write string) {
		t.Helper()
		post = ""
		q.events = append(q.events, wake("A"))
		mu.Unlock()
		_, err := f.Receive(context.Background())
		mu.Lock()
		if (err == nil) != run || post != write {
			t.Fatalf("mode=%s err=%v write=%s, want run=%t write=%s", f.Policy(), err, post, run, write)
		}
	}
	const ask = "/tasks/A/questions"
	const assign = "/tasks/A/assign"
	check(false, ask)
	v.Commits = append(v.Commits, entry{ID: "q", Kind: "question", Author: "bot", Body: body, BasisVersion: 1}, entry{ID: "a", Kind: "answer", Author: "alice", Body: approve, RefID: "q", BasisVersion: 1})
	check(true, "")
	f = makeFilter()
	check(false, "")
	v.Commits[2].Author = "other"
	check(false, ask)
	v.Commits[2].Author = "alice"
	v.Task.BasisVersion++
	check(false, ask)
	v.Commits[2].Body = take
	check(false, assign)
	v.Commits = v.Commits[:1]
	f.SetPolicy("self")
	check(false, assign)
	human = "stranger"
	check(false, "")
	human = "alice"
	f.SetPolicy("auto")
	check(false, ask)
	v.Task.ProjectID = "trusted"
	check(true, "")
	archived = true
	check(false, ask)
	v.Assignee = "other"
	check(false, "")
}

func TestSharedHumanOwner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/people" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("unexpected request")
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Items": []map[string]string{
			{"Subject": "atlas", "Kind": "agent", "OwnerID": "alice"},
			{"Subject": "arch", "Kind": "agent", "OwnerID": "alice"},
			{"Subject": "other", "Kind": "agent", "OwnerID": "bob"},
		}})
	}))
	defer srv.Close()
	p, err := NewOwnerFilter(OwnersConfig{Account: "arch", BaseURL: srv.URL, Owners: []string{"alice", "bob"}, Secret: "secret"}, OwnersDeps{Inner: &queuePlatform{}})
	if err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]bool{"arch": true, "atlas": true, "other": false, "atl": false, "unknown": false} {
		var v wakeSource
		v.Task.Owner = who
		got, err := p.(*OwnerFilter).review(t.Context(), v)
		if err != nil || got != want {
			t.Fatalf("%s: %v %v", who, got, err)
		}
	}
}
