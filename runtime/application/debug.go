package application

import (
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/config"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

//go:embed debug.html
var debugHTML []byte

type inspector struct {
	dir, sessions, token string
	platforms            []string
	namedDirs            map[string]string
}
type workSummary struct {
	Status       string
	Sequence     int64
	Updated, Due time.Time
	Retries      int
	Reminded     bool
	Waiting      bool
}
type sessionRow struct {
	ID, Scope, Revision, Connection string
	retryBase                       string
	workSummary
}

func serveDebug(cfg config.Config, paths config.Paths) (func(), error) {
	secret := os.Getenv("AGENTDOCK_DEBUG_TOKEN")
	if len(secret) < 24 {
		return nil, errors.New("debugPort requires AGENTDOCK_DEBUG_TOKEN (at least 24 characters)")
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", cfg.Runtime.DebugPort))
	if err != nil {
		return nil, err
	}
	ui := inspector{dir: filepath.Join(paths.StateDir, "taskloom-work"), sessions: filepath.Join(paths.InstanceDir, "sessions"), token: secret, platforms: cfg.PlatformNames(), namedDirs: map[string]string{}}
	for _, p := range cfg.Platforms {
		if p.Kind == config.TaskloomKind && p.Settings["instance"] != "" {
			ui.namedDirs[p.ConnectionKey()] = filepath.Join(p.TaskloomStateDir(paths.StateDir), "taskloom-work")
		}
	}
	server := &http.Server{Handler: ui, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	return func() { _ = server.Close(); <-done }, nil
}

// The inspector exposes only routing metadata and counters. It never reads
// message bodies, model arguments, credentials or raw tool results.
func (ui inspector) rows() ([]sessionRow, error) {
	out := []sessionRow{}
	dirs := map[string]string{config.TaskloomKind: ui.dir}
	for key, dir := range ui.namedDirs {
		dirs[key] = dir
	}
	for key, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return nil, err
			}
			var data struct{ Tasks map[string]workSummary }
			if err = json.Unmarshal(b, &data); err != nil {
				return nil, err
			}
			for id, w := range data.Tasks {
				rev := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d", id, w.Sequence, w.Updated.UnixNano()))))
				scope := entry.Name()
				if key != config.TaskloomKind {
					scope = key + "/" + scope
				}
				out = append(out, sessionRow{ID: id, Scope: scope, Connection: key, Revision: rev, workSummary: w, retryBase: filepath.Join(dir, entry.Name())})
			}
		}
	}
	files, err := os.ReadDir(ui.sessions)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, f := range files {
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".jsonl") {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(f.Name(), ".jsonl")
		out = append(out, sessionRow{ID: id, Scope: "history", workSummary: workSummary{Status: "history", Updated: info.ModTime()}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}
func (ui inspector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/debug" {
		http.Redirect(w, r, "/debug/", http.StatusFound)
		return
	}
	if r.URL.Path == "/debug/" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(debugHTML)
		return
	}
	if ui.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+ui.token)) != 1 {
		http.Error(w, "unauthorized", 401)
		return
	}
	rows, err := ui.rows()
	if err != nil {
		http.Error(w, "cannot read local state", 500)
		return
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/debug/sessions":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Platforms []string
			Sessions  []sessionRow
		}{ui.platforms, rows})
	case r.Method == "POST" && r.URL.Path == "/debug/retry":
		var in struct {
			Scope, Revision string
			Stopped         bool
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in) != nil || !in.Stopped {
			http.Error(w, "confirm previous tools have stopped", 400)
			return
		}
		for _, row := range rows {
			if row.Scope != in.Scope || row.Revision == "" || row.Revision != in.Revision {
				continue
			}
			switch row.Status {
			case "failed", "unfinished", "interrupted":
			default:
				continue
			}
			// The adapter compares revision and rechecks Taskloom before dispatch.
			path := row.retryBase + "." + row.Revision + ".retry"
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err == nil {
				_ = f.Close()
			} else if !os.IsExist(err) {
				http.Error(w, "cannot request recovery", 500)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.Error(w, "stale or ineligible session", 409)
	default:
		http.NotFound(w, r)
	}
}
