package runtime

import (
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/platform/taskloom"
)

// taskloomAuthorizationEnv is set only while the runner graph is built.
const taskloomAuthorizationEnv = "AGENTDOCK_TASKLOOM_AUTHORIZATION"

// attachTaskloom adds the Taskloom connection: AgentKit's platform/taskloom
// behind AgentDock's owner allowlist. It has no chat commands, env slash or
// inbound policy: wakes come from Taskloom's authorized change feed, not from
// people. It returns the node ID to multiplex.
func attachTaskloom(graph map[string]any, connection config.Platform, secrets Secrets) string {
	base := connection.Settings["baseUrl"]
	graph["platform.taskloom.feed"] = Node{
		"use":    "platform/taskloom",
		"config": Node{"baseUrl": base, "authorizationEnv": taskloomAuthorizationEnv},
	}
	owners := make([]any, 0)
	for _, o := range connection.TaskloomOwners() {
		owners = append(owners, o)
	}
	graph["platform.taskloom"] = Node{
		"use":    taskloom.OwnersKind,
		"config": Node{"baseUrl": base, "secret": secrets.AppSecret, "owners": owners},
		"deps":   Node{"inner": "platform.taskloom.feed"},
	}
	return "platform.taskloom"
}
