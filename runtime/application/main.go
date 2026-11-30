package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/assembly"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/lock"
	"github.com/lengzhao/AgentDock/ownerbinding"
	"github.com/lengzhao/AgentDock/plugin"
	"github.com/lengzhao/AgentDock/runtime"
	"github.com/lengzhao/AgentDock/runtime/application/terminal"
	"github.com/lengzhao/AgentDock/state"
	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/pluginkit"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/lengzhao/pluginkit/build"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const Kind = "agentdock/app/main"

type Config struct {
	Home                string `json:"home"`
	CredentialStoreKind string `json:"credentialStoreKind"`
	Verbose             bool   `json:"verbose,omitempty"`
}
type operationalState interface {
	Close() error
	MarkInterrupted(context.Context, string) (int64, error)
	Purge(context.Context, time.Time) (int64, error)
}
type outputPorts struct{ out, err io.Writer }

type mainRoot struct {
	openState   func(string) (operationalState, error)
	cfg         Config
	outputs     *outputPorts
	buildRunner func(context.Context, config.Config, runtime.Layout, *credentials.Resolver) (agentkit.Runner, *build.Result, error)
}

func New(cfg Config) (pluginkit.Runnable, error) {
	return &mainRoot{cfg: cfg, buildRunner: runtime.Build, openState: func(path string) (operationalState, error) { return state.Open(path) }}, nil
}
func (m *mainRoot) SetInvocation(call launch.Invocation) {
	out, stderr := call.Out, call.Err
	if out == nil {
		out = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	m.outputs = &outputPorts{out: out, err: stderr}
}
func (m *mainRoot) logLevel() slog.Level {
	if m.cfg.Verbose {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
func (m *mainRoot) warnf(format string, args ...any) {
	fmt.Fprintf(m.outputs.err, "warning: "+format+"\n", args...)
}

// OpenStore preserves the CLI's credential kind aliases and namespace.
func OpenStore(kind string) (credentials.Store, error) {
	switch kind {
	case "", "keyring":
		kind = plugin.KindCredentialsKeyring
	case "memory":
		kind = plugin.KindCredentialsMemory
	}
	var options map[string]any
	if kind == plugin.KindCredentialsKeyring {
		options = map[string]any{"servicePrefix": "io.agentdock"}
	}
	return assembly.Open[credentials.Store](context.Background(), kind, options)
}
func (m *mainRoot) Run(parent context.Context) (resultErr error) {
	defer func() { resultErr = terminal.Command(resultErr) }()
	if m.outputs == nil {
		return errors.New("agentdock main requires invocation binding")
	}
	defer func() { m.outputs = nil }()
	if parent == nil {
		return errors.New("nil application context")
	}
	logger := slog.New(slog.NewTextHandler(m.outputs.err, &slog.HandlerOptions{Level: m.logLevel()}))
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	home := m.cfg.Home
	if home == "" {
		var err error
		home, err = config.Home()
		if err != nil {
			return err
		}
	}
	if !filepath.IsAbs(home) {
		var err error
		home, err = filepath.Abs(home)
		if err != nil {
			return err
		}
	}
	paths := config.ResolvePaths(home)
	if err := paths.EnsureDirs(); err != nil {
		return err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return err
	}

	// Single instance per installation (SRV-03).
	release, err := lock.Acquire(filepath.Join(paths.RunDir, "agent.lock"))
	if err != nil {
		return err
	}
	defer release()

	// Reconcile the operational record before serving traffic: a task left in
	// accepted/running by a previous process is reported as interrupted, never
	// retried (restart honesty).
	stateStore, err := m.openState(filepath.Join(paths.StateDir, "state.db"))
	if err != nil {
		return err
	}
	defer stateStore.Close()
	if n, err := stateStore.MarkInterrupted(ctx, ""); err != nil {
		m.warnf("could not reconcile interrupted tasks: %v", err)
	} else if n > 0 {
		logger.Warn("marked tasks interrupted", "count", n)
	}
	if n, err := stateStore.Purge(ctx, time.Now().Add(-30*24*time.Hour)); err != nil {
		m.warnf("could not purge old tasks: %v", err)
	} else if n > 0 {
		logger.Info("purged old task records", "count", n)
	}

	store, err := OpenStore(m.cfg.CredentialStoreKind)
	if err != nil {
		return err
	}
	resolver := credentials.NewResolver(store, os.LookupEnv)
	ownerbinding.TryBind(ctx, m.outputs.out, cfg, resolver, paths)
	layout := runtime.Layout{Home: paths.Home, InstanceDir: paths.InstanceDir, StateDir: paths.StateDir}

	runner, result, err := m.buildRunner(ctx, cfg, layout, resolver)
	if err != nil {
		return err
	}
	logger.Info("agentdock starting",
		"platforms", PlatformNames(cfg),
		"defaultAgent", cfg.Runtime.DefaultAgent,
		"agents", len(cfg.Agents))

	runErr := runner.Run(ctx, result)
	if ctx.Err() != nil {
		logger.Info("shutting down", "reason", ctx.Err())
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := runner.Stop(stopCtx); err != nil {
		m.warnf("runner stop: %v", err)
	}
	if runErr != nil && ctx.Err() == nil {
		return fmt.Errorf("runner exited: %w", runErr)
	}
	return nil
}

func PlatformNames(cfg config.Config) []string {
	names := make([]string, 0, len(cfg.Connections()))
	for _, p := range cfg.Connections() {
		names = append(names, p.Kind)
	}
	return names
}
