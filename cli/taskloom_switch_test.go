package cli

import (
	"bytes"
	"context"
	"github.com/lengzhao/AgentDock/service"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfirmTaskloom(t *testing.T) {
	old := map[string]string{"baseUrl": "https://a/v1", "tenant": "default"}
	for _, tc := range []struct {
		from, next, base, tenant string
		ok                       bool
	}{
		{"", "bot", "https://a/v1", "default", true},
		{"", "bot2", "https://a/v1", "default", false},
		{"wrong", "bot2", "https://a/v1", "default", false},
		{"bot", "bot2", "https://a/v1", "default", true},
		{"", "bot", "https://b/v1", "default", false},
		{"", "bot", "https://a/v1", "other", false},
	} {
		err := confirmTaskloom(io.Discard, &setupFlags{nonInteract: true, switchFrom: tc.from}, "bot", old, tc.next, map[string]string{"baseUrl": tc.base, "tenant": tc.tenant})
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}

type restartFake struct {
	service.ServiceManager
	path, line string
}

func (m restartFake) Restart(context.Context) error {
	f, err := os.OpenFile(m.path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.WriteString(f, m.line)
	return err
}
func (restartFake) Status(context.Context) (service.Status, error) {
	return service.Status{State: service.StateRunning, PID: 2}, nil
}
func TestRestartChecksFreshAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.err.log")
	line := "level=INFO msg=\"taskloom platform started\" agent=bot2 tenant=default\n"
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	if err := restartAndVerify(ctx, io.Discard, restartFake{nil, path, strings.ReplaceAll(line, "bot2", "bot")}, path, 1, "bot2", "default"); err == nil {
		t.Fatal("stale marker accepted")
	}
	var out bytes.Buffer
	ctx2, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := restartAndVerify(ctx2, &out, restartFake{nil, path, line}, path, 1, "bot2", "default"); err != nil || !strings.Contains(out.String(), "bot2") {
		t.Fatal(out.String(), err)
	}
}
