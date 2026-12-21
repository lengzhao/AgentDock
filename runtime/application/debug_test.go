package application

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectorRecovery(t *testing.T) {
	ui := inspector{dir: t.TempDir(), sessions: t.TempDir(), token: "local-debug-token"}
	if err := os.WriteFile(filepath.Join(ui.dir, "scope.json"), []byte(`{"Tasks":{"task1":{"Sequence":8,"Status":"interrupted","Waiting":true,"Updated":"2026-12-16T01:02:03Z","Prompt":"do-not-display"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	send := func(method, path, auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+auth)
		res := httptest.NewRecorder()
		ui.ServeHTTP(res, req)
		return res
	}
	if r := send("GET", "/debug/sessions", "", ""); r.Code != 401 {
		t.Fatal(r.Code)
	}
	r := send("GET", "/debug/sessions", ui.token, "")
	var resp struct{ Sessions []sessionRow }
	if r.Code != 200 || strings.Contains(r.Body.String(), "do-not-display") || json.Unmarshal(r.Body.Bytes(), &resp) != nil || len(resp.Sessions) != 1 {
		t.Fatal(r.Body.String())
	}
	row := resp.Sessions[0]
	if !row.Waiting || row.Status != "interrupted" {
		t.Fatal(row)
	}
	click := func(rev string, confirmed bool) int {
		b, _ := json.Marshal(map[string]any{"Scope": row.Scope, "Revision": rev, "Stopped": confirmed})
		return send(http.MethodPost, "/debug/retry", ui.token, string(b)).Code
	}
	if click("stale", true) != 409 || click(row.Revision, false) != 400 || click(row.Revision, true) != 202 || click(row.Revision, true) != 202 {
		t.Fatal("unexpected operator control status")
	}
	named := t.TempDir()
	ui.namedDirs = map[string]string{"taskloom-atlas": named}
	data, err := os.ReadFile(filepath.Join(ui.dir, row.Scope))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(named, row.Scope), data, 0600); err != nil {
		t.Fatal(err)
	}
	original := row.Scope
	row.Scope = "taskloom-atlas/" + original
	if click(row.Revision, true) != 202 {
		t.Fatal("named retry failed")
	}
	if _, err = os.Stat(filepath.Join(named, original+"."+row.Revision+".retry")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ui.dir, original+"."+row.Revision+".retry")); err != nil {
		t.Fatal(err)
	}
}
