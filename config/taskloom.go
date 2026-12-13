package config

import (
	"errors"
	"strings"
)

// TaskloomKind is the Taskloom task-system connection. It wakes agents for
// tasks assigned to the connection's Taskloom Agent account; it never carries
// human chat, so it cannot be the primary platform.
const TaskloomKind = "taskloom"

// TaskloomOwners returns the users trusted for task ownership or delegation to their own agent,
// parsed from the comma-separated settings.owners (trimmed, de-duplicated).
func (p Platform) TaskloomOwners() []string {
	var out []string
	seen := map[string]bool{}
	for _, owner := range strings.Split(p.Settings["owners"], ",") {
		owner = strings.TrimSpace(owner)
		if owner == "" || seen[owner] {
			continue
		}
		seen[owner] = true
		out = append(out, owner)
	}
	return out
}

func validateTaskloom(p Platform) error {
	base := p.Settings["baseUrl"]
	if !(strings.HasPrefix(base, "http://") || strings.HasPrefix(base, "https://")) || !strings.HasSuffix(base, "/v1") {
		return errors.New("taskloom settings.baseUrl must be an http(s) URL ending in /v1")
	}
	if len(p.TaskloomOwners()) == 0 {
		return errors.New("taskloom settings.owners must list at least one task owner")
	}
	return nil
}
