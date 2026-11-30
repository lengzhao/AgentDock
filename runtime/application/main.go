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
type mainRoot struct {
	cfg         Config
	call        launch.Invocation
	bound       bool
	buildRunner func(context.Context, config.Config, runtime.Layout, *credentials.Resolver) (agentkit.Runner, *build.Result, error)
}

func New(cfg Config) (pluginkit.Runnable, error) {
	return &mainRoot{cfg: cfg, buildRunner: runtime.Build}, nil
}
func (m *mainRoot) SetInvocation(call launch.Invocation) {
	call.Args = append([]string(nil), call.Args...)
	if call.Out == nil {
		call.Out = io.Discard
	}
	if call.Err == nil {
		call.Err = io.Discard
	}
	m.call = call
	m.bound = true
}
func (m *mainRoot) logLevel() slog.Level {
	if m.cfg.Verbose {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
func (m *mainRoot) warnf(format string, args ...any) {
	fmt.Fprintf(m.call.Err, "warning: "+format+"\n", args...)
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
	if !m.bound {
		return errors.New("agentdock main requires invocation binding")
	}
	defer func() { m.call = launch.Invocation{}; m.bound = false }()
	if parent == nil {
		return errors.New("nil application context")
	}
	logger := slog.New(slog.NewTextHandler(m.call.Err, &slog.HandlerOptions{Level: m.logLevel()}))
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	paths := config.ResolvePaths(m.cfg.Home)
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
	stateStore, err := state.Open(filepath.Join(paths.StateDir, "state.db"))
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
	ownerbinding.TryBind(ctx, m.call.Out, cfg, resolver, paths)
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
