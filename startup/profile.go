// Package startup composes the executable's bootstrap without owning Runner resources.
package startup

import (
	"github.com/lengzhao/AgentDock/cli"
	"github.com/lengzhao/AgentDock/runtime/application"
	"github.com/lengzhao/AgentDock/runtime/application/terminal"
	"github.com/lengzhao/pluginkit"
	"github.com/lengzhao/pluginkit/app"
	"github.com/lengzhao/pluginkit/app/plugins/file"
	"io"
)

func init() {
	pluginkit.Register(cli.LauncherKind, cli.NewLauncher)
	pluginkit.Register(application.Kind, application.New)
}
func Profile() app.HostProfile {
	return app.HostProfile{Bootstrap: map[string]any{
		"bootstrap": map[string]any{"use": cli.LauncherKind, "config": map[string]any{"processLogging": true}, "deps": map[string]any{"source": "files"}}, "files": map[string]any{"use": file.Kind},
	}, Finish: func(err error, w io.Writer) int {
		return terminal.Report(terminal.Project(err, "bootstrap", cli.LauncherKind), w)
	}}
}
