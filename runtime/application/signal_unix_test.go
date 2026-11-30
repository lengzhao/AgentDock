//go:build unix

package application

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/access"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/runtime"
	"github.com/lengzhao/AgentDock/runtime/application/terminal"
	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/pluginkit"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/lengzhao/pluginkit/build"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLocalSignalDuringRunAndStopKeepsLegacySuccess(t *testing.T) {
	if mode := os.Getenv("AGENTDOCK_MAIN_SIGNAL_HELPER"); mode != "" {
		home := t.TempDir()
		paths := config.ResolvePaths(home)
		if err := paths.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Platforms = []config.Platform{{Kind: "lark", AppIDRef: "keyring://fixture/id", AppSecretRef: "keyring://fixture/secret"}}
		cfg.PrimaryKind = "lark"
		cfg.Agents = []config.Agent{{ID: "fixture", Command: []string{"fake"}}}
		cfg.Runtime.DefaultAgent = "fixture"
		if err := config.Save(paths.ConfigFile, cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := access.NewStore(filepath.Join(paths.StateDir, "access.json")).Update(func(st *access.State) error { st.OwnerOpenID = "owner"; return nil }); err != nil {
			t.Fatal(err)
		}
		var runCtx context.Context
		probe := &runnerProbe{run: func(ctx context.Context, _ *build.Result) error {
			runCtx = ctx
			if mode == "late" {
				return errors.New("failure before late signal")
			}
			fmt.Println("ready")
			<-ctx.Done()
			return ctx.Err()
		}, stop: func(ctx context.Context) error {
			if mode == "late" {
				fmt.Println("ready")
				select {
				case <-runCtx.Done():
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if ctx.Err() != nil {
				return errors.New("Stop inherited cancellation")
			}
			return os.WriteFile(os.Getenv("AGENTDOCK_MAIN_SIGNAL_MARKER"), []byte("stop\n"), 0600)
		}}
		pluginkit.Register("test/dock-signal-main", func(c Config) (pluginkit.Runnable, error) {
			root, _ := New(c)
			m := root.(*mainRoot)
			m.buildRunner = func(context.Context, config.Config, runtime.Layout, *credentials.Resolver) (agentkit.Runner, *build.Result, error) {
				return probe, &build.Result{}, nil
			}
			return m, nil
		})
		err := launch.RunMain(context.Background(), map[string]any{"main": map[string]any{"use": "test/dock-signal-main", "config": map[string]any{"home": home, "credentialStoreKind": "memory"}}}, "main", launch.Invocation{Out: os.Stdout, Err: os.Stderr})
		os.Exit(terminal.Report(err, os.Stderr))
	}
	for _, mode := range []string{"run", "late"} {
		t.Run(mode, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "stopped")
			cmd := exec.Command(os.Args[0], "-test.run=^TestLocalSignalDuringRunAndStopKeepsLegacySuccess$")
			cmd.Env = append(os.Environ(), "AGENTDOCK_MAIN_SIGNAL_HELPER="+mode, "AGENTDOCK_MAIN_SIGNAL_MARKER="+marker)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			ready := make(chan string, 1)
			go func() { s, _ := bufio.NewReader(stdout).ReadString('\n'); ready <- s }()
			select {
			case s := <-ready:
				if s != "ready\n" {
					t.Fatalf("no readiness: %q %s", s, &stderr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("readiness timeout")
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("signal exit: %v %s", err, &stderr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("exit timeout")
			}
			if b, err := os.ReadFile(marker); err != nil || string(b) != "stop\n" {
				t.Fatal("Stop lost", err)
			}
		})
	}
}
