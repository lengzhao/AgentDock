# AgentDock startup simplification plan

> REQUIRED SUB-SKILL: executing-plans inline; one independent whole-branch review.

**Goal:** Execute the approved simplifications; preserve behavior except the confirmed override vulnerability.
**Architecture:** Local configuration ownership, minimal borrowed ports, shared implementation helpers, private bootstrap execution.
**Tech Stack:** Go1.26.1, published PluginKit v0.2.1.
**Spec:** ../specs/2026-11-30-main-startup-simplification-design.md

## Global Constraints
- Keep explicit empty/false, null and unknown fields, error causes/phases and IO behavior.
- No root/cap/kernel public contract changes, global request IO or context values.
- Preserve 3s/20s Stop, cancellation sampling and database-before-lock cleanup.

## Review Focus
- Case aliases and canonical overrides; unknown fields and explicit empty/false.
- Help without IO, home/presets ordering and custom main behavior.
- Borrowed port ownership, missing binding and release after Run.
- Library entry errors/cleanup, owner filtering and credential namespace.
- Default/profile policy differences; cancellation before file IO/default graph creation.

### Task 1: Resolve startup configuration

**Files:** cli/run.go, root.go, launcher_test.go
**Interfaces:** Use one local resolved main config; preserve Changed flags, strict canonical keys, home/presets ordering and custom roots.
- [ ] Read tests and add observable regressions. Watch the bug test fail; use characterization tests for equivalent refactors.
  Expected: old bug fails, original behavior baseline passes.
- [ ] Apply the smallest local change.
  Expected: targeted tests and formatting/diff checks pass.
- [ ] Commit and record verification.
  Expected: independently reviewable task commit.

### Task 2: Dead code and ports

**Files:** cli/run.go, root.go, setup.go, runtime/application/main.go
**Interfaces:** Remove unused newRunCmd, promptSecret and credentialServicePrefix. Retain only output ports with nullable binding.
- [ ] Read tests and add observable regressions. Watch the bug test fail; use characterization tests for equivalent refactors.
  Expected: old bug fails, original behavior baseline passes.
- [ ] Apply the smallest local change.
  Expected: targeted tests and formatting/diff checks pass.
- [ ] Commit and record verification.
  Expected: independently reviewable task commit.

### Task 3: Shared helper ownership

**Files:** assembly/credentials.go, cli/root.go, owner.go, runtime/application/main.go, ownerbinding/owner.go
**Interfaces:** Move credential assembly to a shared implementation. Unify warning formatting while preserving platform selection and exact text.
- [ ] Read tests and add observable regressions. Watch the bug test fail; use characterization tests for equivalent refactors.
  Expected: old bug fails, original behavior baseline passes.
- [ ] Apply the smallest local change.
  Expected: targeted tests and formatting/diff checks pass.
- [ ] Commit and record verification.
  Expected: independently reviewable task commit.

## Final validation
AgentKit: scripts/test.sh unit and integration. AgentDock/PluginKit: full race tests, vet, build. Cross-build Linux and compare original/candidate CLI where applicable. One independent whole-branch review, one Important/Critical fix pass and full revalidation. Create/read back/attach separate PRs; check CI.
