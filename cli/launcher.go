package cli

import (
	"context"
	"errors"
	"github.com/lengzhao/AgentDock/runtime/application/terminal"
	"github.com/lengzhao/pluginkit/app/launch"
	"io"
	"strings"
)

const LauncherKind = "agentdock/app/launcher"

type LauncherConfig struct {
	ProcessLogging bool `json:"processLogging,omitempty"`
}
type LauncherDeps struct {
	Source launch.Source `json:"source"`
}
type launcher struct {
	cfg    LauncherConfig
	source launch.Source
}

func NewLauncher(cfg LauncherConfig, deps LauncherDeps) (launch.Launcher, error) {
	if deps.Source == nil {
		return nil, errors.New("agentdock launcher requires source")
	}
	return &launcher{cfg: cfg, source: deps.Source}, nil
}
func (l *launcher) Execute(ctx context.Context, call launch.Invocation) error {
	if call.In == nil {
		call.In = strings.NewReader("")
	}
	if call.Out == nil {
		call.Out = io.Discard
	}
	if call.Err == nil {
		call.Err = io.Discard
	}
	cmd := newRootCmdWithSource(l.source, l.cfg.ProcessLogging)
	cmd.SetArgs(append([]string{}, call.Args...))
	cmd.SetIn(call.In)
	cmd.SetOut(call.Out)
	cmd.SetErr(call.Err)
	return terminal.Command(cmd.ExecuteContext(ctx))
}
