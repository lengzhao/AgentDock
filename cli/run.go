package cli

import (
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/runtime/application"
	"github.com/lengzhao/AgentDock/runtime/application/terminal"
	"github.com/lengzhao/pluginkit/app/configio"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/spf13/cobra"
)

type runOptions struct {
	path   string
	source launch.Source
	graph  map[string]any
	kind   string
}

func newRunCmd() *cobra.Command { cmd, _ := newRunCmdWithSource(nil); return cmd }
func newRunCmdWithSource(source launch.Source) (*cobra.Command, *runOptions) {
	o := &runOptions{source: source}
	cmd := &cobra.Command{Use: "run", Short: "Run the bot in the foreground", Long: `Run the bot in the foreground.

This is the same process the background service runs; the only difference is who
supervises it. A single-instance lock prevents a foreground run and the service
from consuming the same installation at once.`, RunE: func(cmd *cobra.Command, args []string) error {
		return terminal.Command(terminal.Project(launch.RunMain(cmd.Context(), o.graph, "main", launch.Invocation{Args: args, In: cmd.InOrStdin(), Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}), "main", o.kind))
	}}
	cmd.Flags().StringVar(&o.path, "app-config", "", "application main graph YAML path")
	return cmd, o
}

// resolve runs before presets or installation directories can be written.
func (o *runOptions) resolve(cmd *cobra.Command, selected application.Config) (application.Config, error) {
	o.graph = map[string]any{"main": map[string]any{"use": application.Kind}}
	if cmd.Flags().Changed("app-config") {
		if o.path == "" {
			return selected, WithExitCode(2, errors.New("--app-config requires a non-empty path"))
		}
		if o.source == nil {
			return selected, errors.New("application configuration source unavailable")
		}
		doc, err := o.source.Load(cmd.Context(), o.path)
		if err != nil {
			return selected, err
		}
		o.graph, err = configio.Decode(doc)
		if err != nil {
			return selected, err
		}
	}
	node, ok := o.graph["main"].(map[string]any)
	if !ok {
		return selected, errors.New("application graph requires a main object")
	}
	kind, ok := node["use"].(string)
	if !ok || kind == "" {
		return selected, errors.New("application main requires a non-empty use string")
	}
	o.kind = kind
	if kind != application.Kind {
		for _, name := range []string{"home", "credential-store", "verbose"} {
			if cmd.Flags().Changed(name) {
				return selected, WithExitCode(2, fmt.Errorf("explicit --%s requires agentdock/app/main", name))
			}
		}
		return selected, nil
	}
	cfg, ok := node["config"].(map[string]any)
	if raw := node["config"]; raw != nil && !ok {
		return selected, errors.New("application main config must be an object")
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	// JSON struct matching is case-insensitive; reject noncanonical or unknown
	// keys before writing installation metadata or merging explicit flags.
	for key := range cfg {
		switch key {
		case "home", "credentialStoreKind", "verbose":
		default:
			return selected, fmt.Errorf("unsupported application main config field %q", key)
		}
	}
	for _, field := range []struct {
		flag, key string
		dest      *string
	}{{"home", "home", &selected.Home}, {"credential-store", "credentialStoreKind", &selected.CredentialStoreKind}} {
		if raw, exists := cfg[field.key]; exists && !cmd.Flags().Changed(field.flag) {
			v, ok := raw.(string)
			if !ok {
				return selected, fmt.Errorf("application main %s must be a string", field.key)
			}
			*field.dest = v
		}
	}
	if raw, exists := cfg["verbose"]; exists && !cmd.Flags().Changed("verbose") {
		v, ok := raw.(bool)
		if !ok {
			return selected, errors.New("application main verbose must be a boolean")
		}
		selected.Verbose = v
	}
	return selected, nil
}

// setConfig writes the resolved values once, after installation setup succeeds.
func (o *runOptions) setConfig(selected application.Config) {
	if o.kind != application.Kind {
		return
	}
	o.graph["main"].(map[string]any)["config"] = map[string]any{
		"home": selected.Home, "credentialStoreKind": selected.CredentialStoreKind, "verbose": selected.Verbose,
	}
}

func platformNames(cfg config.Config) []string { return application.PlatformNames(cfg) }
