# AgentDock startup simplification

Approved for implementation by the user, in the order discussed.

## Approaches
Use local simplification and deletion. Do not add a cross-repository framework or merge lifecycle/terminal policies with different semantics.

## Scope and constraints
- Use one local resolved main config; preserve Changed flags, strict canonical keys, home/presets ordering and custom roots.
- Remove unused newRunCmd, promptSecret and credentialServicePrefix. Retain only output ports with nullable binding.
- Move credential assembly to a shared implementation. Unify warning formatting while preserving platform selection and exact text.

Except the confirmed AgentKit case-alias override bug, preserve commands, config, error causes/phases, Result identity, signal ownership, Stop budgets and cleanup ordering. No public kernel/root/cap changes, replace directives, releases, merges, deployments or service operations. Independent branch review and separate PR per repository.
