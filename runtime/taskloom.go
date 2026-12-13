package runtime

import (
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/platform/taskloom"
)

// taskloomAuthorizationEnv is set only while the runner graph is built.
const taskloomAuthorizationEnv = "AGENTDOCK_TASKLOOM_AUTHORIZATION"

// attachTaskloom adds the Taskloom connection: AgentKit's platform/taskloom
// behind AgentDock's intake policy. It has no chat commands, env slash or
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
		"config": Node{"baseUrl": base, "secret": secrets.AppSecret, "owners": owners, "policy": connection.TaskloomPolicy(), "account": secrets.AppID, "tenant": connection.Settings["tenant"]},
		"deps":   Node{"inner": "platform.taskloom.feed"},
	}
	return "platform.taskloom"
}

// attachTaskloomMCP gives every ACP agent the Taskloom MCP server with the
// Agent credential, wrapping whatever session MCP provider it already has
// (the schedule tools). Chat and task sessions alike can then use Taskloom.
func attachTaskloomMCP(cfg config.Config, secrets Secrets, graph map[string]any) {
	connection, ok := cfg.Connection(config.TaskloomKind)
	if !ok {
		return
	}
	node := Node{
		"use": taskloom.SessionMCPKind,
		"config": Node{
			"url":    connection.Settings["baseUrl"] + "/mcp",
			"secret": secrets.Platforms[config.TaskloomKind].AppSecret,
		},
	}
	var inner any
	for _, entry := range graph["loop.default"].(Node)["deps"].(Node)["agents"].([]any) {
		deps := entry.(Node)["deps"].(Node)
		if inner == nil {
			inner = deps["sessionMcp"]
		}
		deps["sessionMcp"] = "session.taskloom-mcp"
	}
	if inner != nil {
		node["deps"] = Node{"inner": inner}
	}
	graph["session.taskloom-mcp"] = node
}
