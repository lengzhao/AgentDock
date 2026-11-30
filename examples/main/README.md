# Application main graph

`agentdock run --app-config examples/main/app.yaml` selects the application graph.
The existing installation `config.yaml` continues to be loaded and validated.
Optional main fields are `home`, `credentialStoreKind`, and `verbose`.
Explicit Cobra flags override these values; absent values use the existing environment/default rules.
Relative paths remain relative to the current working directory.
`--app-config` is available only on `run`; an explicitly empty path is rejected.

`app.Main` builds the Cobra bootstrap; `run` builds the Runnable main graph.
The main owns the local signal subscription and the existing Runner lifecycle,
including its independent 20-second Stop budget and warning-only Stop failures.
The inner Runner graph still uses `runtime.Build`, preserving its post-build binding.

The CLI retains its existing process-wide `rootEnv` and is not safe for concurrent invocations.
Embedded launchers default to local application logging; the executable enables
its existing process logger on OS stderr. Invocation ports are borrowed and never closed.
