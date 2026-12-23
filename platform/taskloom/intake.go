package taskloom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/lengzhao/AgentDock/config"
)

const (
	approve = "交给 Agent"
	take    = "自己处理"
	prefix  = "有人希望你的 Agent 处理任务\n"
)

func (f *OwnerFilter) Policy() string { return f.policy.Load().(string) }
func (f *OwnerFilter) SetPolicy(mode string) {
	if config.ValidPolicy(mode) {
		f.policy.Store(mode)
	}
}

var errIntakeDenied = errors.New("taskloom access denied")

func (f *OwnerFilter) request(ctx context.Context, path, key string, input, output any) error {
	method := http.MethodGet
	var data []byte
	if input != nil {
		method = http.MethodPost
		var err error
		data, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, f.base+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	auth := f.auth
	if f.authSource != nil {
		auth, err = f.authSource.Authorization()
		if err != nil {
			return err
		}
	}
	req.Header.Set("Authorization", auth)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := f.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: HTTP %d", errIntakeDenied, resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: HTTP %d", method, req.URL.Path, resp.StatusCode)
	}
	if output != nil {
		return json.NewDecoder(resp.Body).Decode(output)
	}
	return nil
}

// Owners can include aliases. Never pick the first one as a handoff target.
func (f *OwnerFilter) human(ctx context.Context) (string, error) {
	human, err := f.listedOwner(ctx, f.account)
	if err == nil && human == "" {
		return "", errors.New("no verified listed human for agent")
	}
	return human, err
}

// Only an exact active Agent in this credential's tenant can establish ownership.
func (f *OwnerFilter) listedOwner(ctx context.Context, subject string) (string, error) {
	if subject == "" {
		return "", nil
	}
	q := url.Values{"kind": {"agent"}, "q": {subject}}
	for {
		var page struct {
			Items []struct{ Subject, Kind, OwnerID string }
			Next  string
		}
		if err := f.request(ctx, "/people?"+q.Encode(), "", nil, &page); err != nil {
			return "", err
		}
		for _, m := range page.Items {
			if m.Subject == subject && m.Kind == "agent" && f.allowed[m.OwnerID] {
				return m.OwnerID, nil
			}
		}
		if page.Next == "" || page.Next <= q.Get("after") {
			return "", nil
		}
		q.Set("after", page.Next)
	}
}

func (f *OwnerFilter) trustedProject(ctx context.Context, id, human string) bool {
	if id == "" {
		return false
	}
	var projects []struct {
		ID, Owner string
		Archived  bool
	}
	if err := f.request(ctx, "/projects", "", nil, &projects); err != nil {
		slog.Warn("taskloom project lookup failed; asking owner", "err", err)
		return false
	}
	for _, p := range projects {
		if p.ID == id && !p.Archived && p.Owner == human {
			return true
		}
	}
	return false
}

type entry struct {
	ID, Kind, Body, Author, RefID string
	BasisVersion                  int64
}
type detail struct {
	wakeSource
	Viewer    string
	Commits   []entry
	Questions []struct{ Asker, Body string }
}

func (f *OwnerFilter) fingerprint(s wakeSource, human, last string) string {
	raw, _ := json.Marshal([]any{f.sessionPrefix, s.Task.ID, s.Task.Owner, s.Task.ProjectID, s.Task.BasisVersion, s.Position.RoundID, s.Assignee, human, last})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func prompt(key string) string {
	return prefix + "仅本次允许使用你的本地文件和账号。请核对任务内容，选择「" + approve + "」或「" + take + "」。（" + key[:16] + "）"
}

// The feed has one Receive loop. Consume before delivery so restarting the
// process cannot reuse an answer even if the model never claimed the task.
func (f *OwnerFilter) consume(key string) (bool, error) {
	if f.stateDir == "" {
		return false, errors.New("missing approval directory")
	}
	if err := os.MkdirAll(f.stateDir, 0700); err != nil {
		return false, err
	}
	marker, err := os.OpenFile(filepath.Join(f.stateDir, key), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, marker.Close()
}

func (f *OwnerFilter) review(ctx context.Context, s wakeSource) (bool, error) {
	if f.account == "" {
		return false, nil
	}
	human, err := f.human(ctx)
	if err != nil {
		return false, err
	}
	// An Agent may review its own subtasks or delegate to a sibling.
	// Verify both identities at each wake, even if several humans are listed.
	if s.Task.Owner == f.account {
		return true, nil
	}
	other, err := f.listedOwner(ctx, s.Task.Owner)
	if err != nil {
		return false, err
	}
	if other == human {
		return true, nil
	}
	if !s.ForMe || s.NextActor != "assignee" || s.Assignee != f.account || s.Position.RoundID == "" || s.Task.BasisVersion < 1 {
		return false, nil
	}
	mode := f.Policy()
	path := "/tasks/" + url.PathEscape(s.Task.ID)
	var v detail
	if err = f.request(ctx, path, "", nil, &v); err != nil {
		return false, err
	}
	if v.Viewer != f.account || v.Task != s.Task || !v.ForMe || v.Assignee != s.Assignee || v.NextActor != s.NextActor || v.Position != s.Position || len(v.Commits) == 0 || mode != f.Policy() {
		return false, errors.New("task or policy changed during intake")
	}
	n := len(v.Commits)
	last := v.Commits[n-1]
	key := f.fingerprint(s, human, last.ID)
	handoff := func() (bool, error) {
		return false, f.request(ctx, path+"/assign", "take-"+key, map[string]string{"Subject": human}, nil)
	}
	if mode == "self" {
		return handoff()
	}
	// Only a direct answer to our exact question for this revision is authority.
	// A new intervening commit requires a fresh decision.
	if n >= 3 {
		q := v.Commits[n-2]
		if q.Kind == "question" && q.Author == f.account && strings.HasPrefix(q.Body, prefix) && last.RefID == q.ID {
			if last.Kind == "question.closed" {
				return false, nil
			}
			if last.Kind == "answer" && last.Author == human {
				if last.Body == take {
					return handoff()
				}
				if last.Body != approve {
					return false, nil
				}
				if q.BasisVersion == s.Task.BasisVersion && last.BasisVersion == s.Task.BasisVersion && q.Body == prompt(f.fingerprint(s, human, v.Commits[n-3].ID)) {
					return f.consume(key)
				}
			}
		}
	}
	if mode == "auto" && f.trustedProject(ctx, s.Task.ProjectID, human) && f.Policy() == mode {
		return true, nil
	}
	for _, q := range v.Questions {
		if q.Asker == f.account && strings.HasPrefix(q.Body, prefix) {
			return false, nil
		}
	}
	return false, f.request(ctx, path+"/questions", "ask-"+key, map[string]any{
		"RoundID": s.Position.RoundID, "Addressee": human, "Body": prompt(key), "Options": []string{approve, take}, "Recommended": take,
	}, nil)
}
