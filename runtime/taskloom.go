package runtime

import (
	"errors"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/platform/taskloom"
)

// taskloomAuthorizationEnv is set only while the runner graph is built.
const taskloomAuthorizationEnv = "AGENTDOCK_TASKLOOM_AUTHORIZATION"

func authorizationEnv(p config.Platform) string {
	if name := p.Settings["instance"]; name != "" {
		return taskloomAuthorizationEnv + "_" + name
	}
	return taskloomAuthorizationEnv
}

// attachTaskloom adds the Taskloom connection: AgentKit's platform/taskloom
// behind AgentDock's intake policy. It has no chat commands, env slash or
// inbound policy: wakes come from Taskloom's authorized change feed, not from
// people. It returns the node ID to multiplex.
func attachTaskloom(graph map[string]any, connection config.Platform, secrets Secrets) string {
	base := connection.Settings["baseUrl"]
	id := "platform." + connection.ConnectionKey()
	graph[id+".feed"] = Node{
		"use":    "platform/taskloom",
		"config": Node{"baseUrl": base, "authorizationEnv": authorizationEnv(connection)},
	}
	if connection.TaskloomPolicy() == "server" {
		graph[id] = Node{"use": taskloom.RouteKind, "config": Node{"prefix": taskloom.SessionPrefix(base, connection.Settings["tenant"], secrets.AppID)}, "deps": Node{"inner": id + ".feed"}}
		return id
	}
	owners := make([]any, 0)
	for _, o := range connection.TaskloomOwners() {
		owners = append(owners, o)
	}
	graph[id] = Node{
		"use":    taskloom.OwnersKind,
		"config": Node{"instance": connection.Settings["instance"], "baseUrl": base, "secret": secrets.AppSecret, "owners": owners, "policy": connection.TaskloomPolicy(), "account": secrets.AppID, "tenant": connection.Settings["tenant"]},
		"deps":   Node{"inner": id + ".feed"},
	}
	return id
}

// attachTaskloomMCP gives every ACP agent the Taskloom MCP server with the
// Agent credential, wrapping whatever session MCP provider it already has
// (the schedule tools). Chat and task sessions alike can then use Taskloom.
func attachTaskloomMCP(cfg config.Config, secrets Secrets, graph map[string]any) error {
	connection, ok := cfg.Connection(config.TaskloomKind)
	if !ok {
		return nil
	}
	node := Node{
		"use": taskloom.SessionMCPKind,
		"config": Node{
			"url":    connection.Settings["baseUrl"] + "/mcp",
			"secret": secrets.Platforms[config.TaskloomKind].AppSecret,
		},
	}
	routes := Node{}
	for _, p := range cfg.Connections() {
		if p.Kind != config.TaskloomKind {
			continue
		}
		s := secrets.Platforms[p.ConnectionKey()]
		prefix := taskloom.SessionPrefix(p.Settings["baseUrl"], p.Settings["tenant"], s.AppID)
		if _, exists := routes[prefix]; exists {
			return errors.New("duplicate Taskloom account")
		}
		routes[prefix] = Node{"instance": p.ConnectionKey(), "url": p.Settings["baseUrl"] + "/mcp", "secret": s.AppSecret}
	}
	node["config"].(Node)["routes"] = routes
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
	return nil
}
