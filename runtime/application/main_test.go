package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/access"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/lock"
	"github.com/lengzhao/AgentDock/runtime"
	"github.com/lengzhao/AgentDock/state"
	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/pluginkit"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/lengzhao/pluginkit/build"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConstructorAndUnboundMainDoNotTouchHome(t *testing.T) {
	root, err := New(Config{Home: "/this/path/must/not/be/accessed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "invocation") {
		t.Fatalf("unexpected error: %v", err)
	}
}

type runnerProbe struct {
	run  func(context.Context, *build.Result) error
	stop func(context.Context) error
}

func (r *runnerProbe) Run(ctx context.Context, result *build.Result) error { return r.run(ctx, result) }
func (r *runnerProbe) Stop(ctx context.Context) error                      { return r.stop(ctx) }

var fixtureIDs atomic.Int64

func TestMainGraphPreservesResultStopAndResourceRelease(t *testing.T) {
	for _, lateCancel := range []bool{false, true} {
		t.Run(fmt.Sprint(lateCancel), func(t *testing.T) {
			home := t.TempDir()
			paths := config.ResolvePaths(home)
			cfg := config.Default()
			cfg.Platforms = []config.Platform{{Kind: "lark", AppIDRef: "keyring://fixture/id", AppSecretRef: "keyring://fixture/secret"}}
			cfg.PrimaryKind = "lark"
			cfg.Agents = []config.Agent{{ID: "fixture", Command: []string{"fake"}}}
			cfg.Runtime.DefaultAgent = "fixture"
			if err := config.Save(paths.ConfigFile, cfg); err != nil {
				t.Fatal(err)
			}
			// Existing owner avoids any network lookup in this lifecycle fixture.
			if err := paths.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			if _, err := access.NewStore(filepath.Join(paths.StateDir, "access.json")).Update(func(st *access.State) error { st.OwnerOpenID = "owner"; return nil }); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := &build.Result{}
			boom := errors.New("run failed")
			stops := 0
			probe := &runnerProbe{run: func(runCtx context.Context, got *build.Result) error {
				if got != result {
					t.Fatal("lost Result identity")
				}
				if release, err := lock.Acquire(filepath.Join(paths.RunDir, "agent.lock")); err == nil {
					release()
					t.Fatal("lock not held during Run")
				}
				return boom
			}, stop: func(stopCtx context.Context) error {
				stops++
				deadline, ok := stopCtx.Deadline()
				if !ok || stopCtx.Err() != nil || time.Until(deadline) > 20*time.Second {
					t.Fatal("lost independent Stop budget")
				}
				if lateCancel {
					cancel()
				}
				return errors.New("stop warning only")
			}}
			kind := fmt.Sprintf("test/agentdock-main-%d", fixtureIDs.Add(1))
			pluginkit.Register(kind, func(c Config) (pluginkit.Runnable, error) {
				r, _ := New(c)
				m := r.(*mainRoot)
				m.buildRunner = func(context.Context, config.Config, runtime.Layout, *credentials.Resolver) (agentkit.Runner, *build.Result, error) {
					return probe, result, nil
				}
				return m, nil
			})
			var stderr bytes.Buffer
			err := launch.RunMain(ctx, map[string]any{"main": map[string]any{"use": kind, "config": map[string]any{"home": home, "credentialStoreKind": "memory"}}}, "main", launch.Invocation{Err: &stderr})
			// Parent cancellation belongs to the managed scope; the local application
			// decision has already discarded the earlier Runner error after Stop.
			if lateCancel && (!errors.Is(err, context.Canceled) || errors.Is(err, boom)) {
				t.Fatal(err)
			}
			if !lateCancel && !errors.Is(err, boom) {
				t.Fatal(err)
			}
			if stops != 1 || !strings.Contains(stderr.String(), "warning: runner stop: stop warning only") {
				t.Fatal(stops, stderr.String())
			}
			release, err := lock.Acquire(filepath.Join(paths.RunDir, "agent.lock"))
			if err != nil {
				t.Fatal("lock leaked", err)
			}
			release()
			db, err := state.Open(filepath.Join(paths.StateDir, "state.db"))
			if err != nil {
				t.Fatal("DB leaked", err)
			}
			db.Close()
		})
	}
}

func TestDirectDefaultMainUsesExistingHomeEnvironment(t *testing.T) {
	home := filepath.Join(t.TempDir(), "environment-home")
	t.Setenv("AGENTDOCK_HOME", home)
	if _, ok := pluginkit.Lookup(Kind); !ok {
		pluginkit.Register(Kind, New)
	}
	err := launch.RunMain(context.Background(), map[string]any{"main": map[string]any{"use": Kind, "config": map[string]any{}}}, "main", launch.Invocation{})
	if !errors.Is(err, config.ErrNotConfigured) {
		t.Fatalf("default main did not reach original config loader: %v", err)
	}
	if _, err := os.Stat(config.ResolvePaths(home).RunDir); err != nil {
		t.Fatal("default installation home not used", err)
	}
}

type observedState struct {
	*state.Store
	close func()
}

func (s *observedState) Close() error { s.close(); return s.Store.Close() }
func TestDatabaseClosesBeforeUnlockOnBuildFailureAndPanic(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprint(panics), func(t *testing.T) {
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
			root, _ := New(Config{Home: home, CredentialStoreKind: "memory"})
			m := root.(*mainRoot)
			closes := 0
			m.openState = func(path string) (operationalState, error) {
				db, err := state.Open(path)
				if err != nil {
					return nil, err
				}
				return &observedState{Store: db, close: func() {
					closes++
					if release, err := lock.Acquire(filepath.Join(paths.RunDir, "agent.lock")); err == nil {
						release()
						t.Error("lock released before database Close")
					}
				}}, nil
			}
			boom := errors.New("build failure")
			m.buildRunner = func(context.Context, config.Config, runtime.Layout, *credentials.Resolver) (agentkit.Runner, *build.Result, error) {
				if panics {
					panic(boom)
				}
				return nil, nil, boom
			}
			m.SetInvocation(launch.Invocation{})
			func() {
				defer func() {
					if value := recover(); panics {
						if value != boom {
							t.Errorf("panic changed: %v", value)
						}
					} else if value != nil {
						t.Errorf("unexpected panic: %v", value)
					}
				}()
				err := m.Run(context.Background())
				if panics {
					t.Error("panic swallowed")
				} else if !errors.Is(err, boom) {
					t.Error(err)
				}
			}()
			if closes != 1 {
				t.Fatal("database Close count", closes)
			}
			release, err := lock.Acquire(filepath.Join(paths.RunDir, "agent.lock"))
			if err != nil {
				t.Fatal("lock leaked", err)
			}
			release()
		})
	}
}

type borrowedOutput struct {
	bytes.Buffer
	closes int
}

func (w *borrowedOutput) Close() error { w.closes++; return nil }
func TestMainDropsBindingAfterConfigFailureWithoutClosingPorts(t *testing.T) {
	root, _ := New(Config{Home: t.TempDir()})
	var out, stderr borrowedOutput
	root.(launch.InvocationReceiver).SetInvocation(launch.Invocation{Out: &out, Err: &stderr})
	if err := root.Run(context.Background()); !errors.Is(err, config.ErrNotConfigured) {
		t.Fatal(err)
	}
	if err := root.Run(context.Background()); err == nil || errors.Is(err, config.ErrNotConfigured) {
		t.Fatal("stale invocation binding", err)
	}
	if out.closes != 0 || stderr.closes != 0 {
		t.Fatal("closed borrowed output")
	}
}
