package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/platform"
	"github.com/lengzhao/AgentDock/runtime/application"
	"github.com/lengzhao/AgentDock/setup"
	"github.com/lengzhao/pluginkit"
	"github.com/lengzhao/pluginkit/app/configio"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/spf13/cobra"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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
			if rootEnv.home != want || source.calls != 1 {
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

func TestEmptyInvocationDoesNotReadProcessArguments(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"host", "--host-only-unknown-flag"}
	source := &appSource{}
	l, _ := NewLauncher(LauncherConfig{}, LauncherDeps{Source: source})
	var out, stderr bytes.Buffer
	if err := l.Execute(context.Background(), launch.Invocation{Out: &out, Err: &stderr}); err != nil {
		t.Fatal("read host args", err)
	}
	if source.calls != 0 || !strings.Contains(out.String(), "Available Commands:") {
		t.Fatal("not root help", out.String())
	}
}
func TestManifestNoncanonicalKeysFailBeforeInstallationWrites(t *testing.T) {
	previous := rootEnv
	defer func() { rootEnv = previous }()
	for _, field := range []string{"Home", "credentialstorekind", "Verbose", "unknown"} {
		rootEnv = &env{}
		home := filepath.Join(t.TempDir(), "untouched")
		t.Setenv("AGENTDOCK_HOME", home)
		source := &appSource{doc: configio.Document{Data: []byte("main:\n  use: " + application.Kind + "\n  config: {" + field + ": keyring}\n")}}
		l, _ := NewLauncher(LauncherConfig{}, LauncherDeps{Source: source})
		err := l.Execute(context.Background(), launch.Invocation{Args: []string{"run", "--app-config", "app.yaml", "--credential-store=memory"}})
		if err == nil {
			t.Fatalf("accepted %s", field)
		}
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatal("wrote home before validation", err)
		}
	}
}
func TestSecretReadsBorrowedInputWithoutConsumingNextLine(t *testing.T) {
	in := strings.NewReader("app-secret\nverification-code\n")
	var out bytes.Buffer
	secret, err := readAppSecret(&out, &setupFlags{input: in, secretStdin: true})
	if err != nil || secret != "app-secret" {
		t.Fatal("borrowed secret input failed", err)
	}
	code, err := promptSecretFrom(in, &out, "code: ")
	if err != nil || code != "verification-code" {
		t.Fatal("borrowed code input failed", err)
	}
	if onboardUseTUI(&setupFlags{}, in, &out) {
		t.Fatal("borrowed non-TTY enabled process TUI")
	}
}

type closingCustomMain struct {
	customMain
	closeErr error
}

func (m *closingCustomMain) Close(context.Context) error { return m.closeErr }
func TestExecuteLibraryKeepsFrameworkCleanupFailureNonzero(t *testing.T) {
	previous, args := rootEnv, os.Args
	defer func() { rootEnv = previous; os.Args = args }()
	rootEnv = &env{}
	home := t.TempDir()
	cause := WithExitCode(0, errors.New("nested success code"))
	cleanup := errors.New("main cleanup failed")
	kind := fmt.Sprintf("test/dock-library-%d", launcherTestIDs.Add(1))
	pluginkit.Register(kind, func() (pluginkit.Runnable, error) {
		return &closingCustomMain{customMain: customMain{run: func() error { return cause }}, closeErr: cleanup}, nil
	})
	manifest := filepath.Join(home, "app.yaml")
	if err := os.WriteFile(manifest, []byte("main: {use: "+kind+"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"agentdock", "run", "--home", home, "--app-config", manifest}
	// Custom roots reject explicit built-in metadata, so use the original environment default.
	os.Args = []string{"agentdock", "run", "--app-config", manifest}
	t.Setenv("AGENTDOCK_HOME", home)
	err := Execute()
	if ExitCode(err) != 1 || !errors.Is(err, cause) || !errors.Is(err, cleanup) {
		t.Fatal("library suppressed framework failure", err)
	}
}

type inputCheckingAuth struct {
	seen *[]string
	stop error
}

func (a *inputCheckingAuth) Login(_ context.Context, req platform.LoginRequest) (platform.LoginResult, error) {
	secret, err := req.ReadSecret()
	if err != nil {
		return platform.LoginResult{}, err
	}
	code, err := req.ReadCode()
	if err != nil {
		return platform.LoginResult{}, err
	}
	*a.seen = []string{secret, code}
	return platform.LoginResult{}, a.stop
}
func (*inputCheckingAuth) Owner(context.Context, map[string]string, map[string]string) (string, error) {
	return "", nil
}
func TestSetupAndOnboardCommandsUseBorrowedInput(t *testing.T) {
	previous := rootEnv
	defer func() { rootEnv = previous }()
	for _, command := range []string{"setup", "onboard"} {
		t.Run(command, func(t *testing.T) {
			home := t.TempDir()
			rootEnv = &env{}
			cfg := config.Default()
			cfg.Platforms = []config.Platform{{Kind: "lark", AppIDRef: "keyring://fixture/id", AppSecretRef: "keyring://fixture/secret"}}
			cfg.PrimaryKind = "lark"
			cfg.Agents = []config.Agent{{ID: "fixture", Command: []string{"fake"}}}
			cfg.Runtime.DefaultAgent = "fixture"
			if err := config.Save(config.ResolvePaths(home).ConfigFile, cfg); err != nil {
				t.Fatal(err)
			}
			// Mark agents complete for onboard, avoiding external command discovery.
			paths := config.ResolvePaths(home)
			if err := paths.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			progress := setup.State{}
			if err := progress.MarkDone(paths, setup.StepAgents); err != nil {
				t.Fatal(err)
			}
			kind := fmt.Sprintf("test/dock-input-%d", launcherTestIDs.Add(1))
			var seen []string
			stop := errors.New("fixture finished reading")
			pluginkit.Register(kind, func() (platform.Authenticator, error) { return &inputCheckingAuth{seen: &seen, stop: stop}, nil })
			l, _ := NewLauncher(LauncherConfig{}, LauncherDeps{Source: &appSource{}})
			err := l.Execute(context.Background(), launch.Invocation{Args: []string{command, "--home", home, "--credential-store=memory", "--platform-auth", kind, "--app-secret-stdin", "--non-interactive"}, In: strings.NewReader("secret-from-invocation\ncode-from-invocation\n")})
			if !errors.Is(err, stop) || len(seen) != 2 || seen[0] != "secret-from-invocation" || seen[1] != "code-from-invocation" {
				t.Fatalf("%s bypassed invocation input: %v", command, err)
			}
		})
	}
}

func TestRunManifestKeepsExplicitEmptyAndFalseFlags(t *testing.T) {
	previous, logger := rootEnv, slog.Default()
	defer func() { rootEnv = previous; slog.SetDefault(logger) }()
	rootEnv = &env{}
	home := t.TempDir()
	t.Setenv("AGENTDOCK_HOME", home)
	source := &appSource{doc: configio.Document{Data: []byte("main:\n  use: " + application.Kind + "\n  config: {home: invalid-manifest-home, credentialStoreKind: null, verbose: true}\n")}}
	cmd := newRootCmdWithSource(source, true)
	run, _, _ := cmd.Find([]string{"run"})
	run.RunE = func(cmd *cobra.Command, _ []string) error {
		if rootEnv.home != home || slog.Default().Enabled(cmd.Context(), slog.LevelDebug) {
			t.Fatal("lost explicit empty/false precedence")
		}
		return nil
	}
	cmd.SetArgs([]string{"run", "--app-config", "app.yaml", "--home=", "--credential-store=", "--verbose=false"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestResolvedMainConfigKeepsManifestAndExplicitValues(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			source := &appSource{doc: configio.Document{Data: []byte("main:\n  use: " + application.Kind + "\n  config: {home: manifest-home, credentialStoreKind: memory, verbose: true}\n")}}
			cmd, opts := newRunCmdWithSource(source)
			cmd.Flags().String("home", "", "home")
			cmd.Flags().String("credential-store", "", "store")
			cmd.Flags().Bool("verbose", false, "verbose")
			args := []string{"--app-config", "app.yaml"}
			if explicit {
				args = append(args, "--home=", "--credential-store=", "--verbose=false")
			}
			if err := cmd.ParseFlags(args); err != nil {
				t.Fatal(err)
			}
			selected, err := opts.resolve(cmd, application.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if explicit {
				if selected.Home != "" || selected.CredentialStoreKind != "" || selected.Verbose {
					t.Fatal("lost explicit zero values", selected)
				}
			} else if selected.Home != "manifest-home" || selected.CredentialStoreKind != "memory" || !selected.Verbose {
				t.Fatal("lost manifest values", selected)
			}
			opts.setConfig(selected)
			raw := opts.graph["main"].(map[string]any)["config"].(map[string]any)
			if explicit {
				if raw["home"] != "" || raw["credentialStoreKind"] != "" || raw["verbose"] != false {
					t.Fatal("graph differs from selection", raw)
				}
			} else if raw["home"] != "manifest-home" || raw["credentialStoreKind"] != "memory" || raw["verbose"] != true {
				t.Fatal("graph differs from selection", raw)
			}
		})
	}
}
