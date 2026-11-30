package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/runtime/application"
	"github.com/lengzhao/pluginkit"
	"github.com/lengzhao/pluginkit/app/configio"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/spf13/cobra"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type appSource struct {
	calls int
	doc   configio.Document
	err   error
}

func (s *appSource) Load(context.Context, string) (configio.Document, error) {
	s.calls++
	return s.doc, s.err
}
func TestLauncherHelpAndEmptyPathHaveNoInstallationEffects(t *testing.T) {
	previous := rootEnv
	defer func() { rootEnv = previous }()
	for _, args := range [][]string{{"--help"}, {"run", "--help", "--app-config", "missing"}, {"run", "--app-config="}} {
		rootEnv = &env{}
		home := filepath.Join(t.TempDir(), "untouched")
		t.Setenv("AGENTDOCK_HOME", home)
		source := &appSource{err: errors.New("must not load")}
		l, _ := NewLauncher(LauncherConfig{}, LauncherDeps{Source: source})
		var out, stderr bytes.Buffer
		err := l.Execute(context.Background(), launch.Invocation{Args: args, Out: &out, Err: &stderr})
		if len(args) == 2 && args[1] == "--app-config=" {
			if ExitCode(err) != 2 {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if source.calls != 0 {
			t.Fatal("unexpected Source load")
		}
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatal("help or invalid argument touched home", err)
		}
	}
}
func TestRunManifestLocationIsResolvedBeforePresets(t *testing.T) {
	previous := rootEnv
	defer func() { rootEnv = previous }()
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "manifest", true: "explicit"}[explicit], func(t *testing.T) {
			rootEnv = &env{}
			base := t.TempDir()
			manifestHome := filepath.Join(base, "manifest")
			explicitHome := filepath.Join(base, "explicit")
			fallback := filepath.Join(base, "fallback")
			t.Setenv("AGENTDOCK_HOME", fallback)
			if err := os.MkdirAll(manifestHome, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(explicitHome, 0700); err != nil {
				t.Fatal(err)
			}
			source := &appSource{doc: configio.Document{Data: []byte("main:\n  use: " + application.Kind + "\n  config:\n    home: " + manifestHome + "\n    credentialStoreKind: memory\n")}}
			cmd := newRootCmdWithSource(source, false)
			// Stop at RunE after exercising real Cobra and PersistentPreRun path selection.
			run, _, _ := cmd.Find([]string{"run"})
			run.RunE = func(_ *cobra.Command, _ []string) error { return nil }
			args := []string{"run", "--app-config", "main.yaml"}
			want := manifestHome
			if explicit {
				args = append(args, "--home", explicitHome)
				want = explicitHome
			}
			cmd.SetArgs(args)
			if err := cmd.ExecuteContext(context.Background()); err != nil {
				t.Fatal(err)
			}
			if rootEnv.home != want || rootEnv.storeOverride != "memory" || source.calls != 1 {
				t.Fatal(rootEnv.home, source.calls)
			}
			if _, err := os.Stat(config.ResolvePaths(want).AgentPresetsFile); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(fallback); !os.IsNotExist(err) {
				t.Fatal("default home touched")
			}
		})
	}
}

type customMain struct{ run func() error }

func (m *customMain) Run(context.Context) error { return m.run() }

var launcherTestIDs atomic.Int64

func TestLauncherRunsCustomMainAndPreservesFrameworkFailure(t *testing.T) {
	previous := rootEnv
	defer func() { rootEnv = previous }()
	for _, override := range []bool{false, true} {
		rootEnv = &env{}
		home := t.TempDir()
		t.Setenv("AGENTDOCK_HOME", home)
		calls := 0
		cause := WithExitCode(0, errors.New("business error is not success"))
		kind := fmt.Sprintf("test/dock-custom-%d", launcherTestIDs.Add(1))
		pluginkit.Register(kind, func() (pluginkit.Runnable, error) {
			return &customMain{run: func() error { calls++; return cause }}, nil
		})
		source := &appSource{doc: configio.Document{Data: []byte("main: {use: " + kind + "}\n")}}
		l, _ := NewLauncher(LauncherConfig{}, LauncherDeps{Source: source})
		args := []string{"run", "--app-config", "custom.yaml"}
		if override {
			args = append(args, "--home", home)
		}
		err := l.Execute(context.Background(), launch.Invocation{Args: args, Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
		if override {
			if ExitCode(err) != 2 || calls != 0 {
				t.Fatal(err, calls)
			}
		} else {
			if ExitCode(err) != 1 || calls != 1 || !errors.Is(err, cause) {
				t.Fatal(err, calls)
			}
		}
	}
}
