// Package credentialstore assembles AgentDock's credential store selection.
package credentialstore

import (
	"context"
	"github.com/lengzhao/AgentDock/assembly"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/plugin"
)

// Open preserves the CLI's credential kind aliases and namespace.
func Open(kind string) (credentials.Store, error) {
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
