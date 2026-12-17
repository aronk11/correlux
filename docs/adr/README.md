# Architecture Decision Records

Why Correlux is built the way it is. See
[ADR 1](0001-record-architecture-decisions.md) for the process; the format is
Michael Nygard's: context, decision, consequences.

| # | Decision | Status |
|---|----------|--------|
| [1](0001-record-architecture-decisions.md) | Record architecture decisions | accepted |
| [2](0002-go-and-bubble-tea.md) | Go and Bubble Tea v2 for a single static binary | accepted |
| [3](0003-application-first-navigation.md) | Applications, not resource types, are the primary navigation model | accepted |
| [4](0004-layered-architecture.md) | The domain layer must not know that a terminal exists | accepted |
| [5](0005-explicit-async-state.md) | Remote data carries an explicit lifecycle and a generation counter | accepted |
| [6](0006-lazy-scoped-loading.md) | No global cache at startup: load lazily, within the active scope | accepted |
| [7](0007-session-local-context-switching.md) | Switching context inside Correlux never writes to the kubeconfig | accepted |
| [8](0008-production-safety.md) | Production contexts are classified heuristically and guarded by default | accepted |
| [9](0009-accessibility-and-terminal-capabilities.md) | Never encode meaning in colour alone; degrade to ASCII | accepted |
| [10](0010-deterministic-diagnosis-before-ai.md) | The diagnosis engine is deterministic; AI is an optional explanation layer | accepted |
| [11](0011-development-workflow.md) | Trunk-based development with feature branches and Conventional Commits | accepted |
| [12](0012-task-instead-of-make.md) | Task instead of Make | accepted |
| [13](0013-server-side-tables.md) | Resources are rendered from the API server's own tables | accepted |
| [14](0014-load-testing-with-kind.md) | Load is tested on a real API server, with pods that never run | accepted |
| [15](0015-signed-commits.md) | Every commit is signed | accepted |
| [16](0016-application-inference.md) | Applications are inferred from the cluster, not declared to Correlux | accepted |
| [17](0017-timed-refresh-not-watches.md) | The screen reloads on a timer the user turns on, not on watches | accepted |
| [18](0018-evidence-on-demand.md) | A diagnosis is built from evidence fetched on demand, not from a cache | accepted |
| [19](0019-fleet-overview.md) | A fleet overview across several kubeconfig contexts, read-only | accepted |
| [20](0020-changes-go-through-one-gate.md) | Every change goes through one gate, and Correlux never edits for you | accepted |
| [21](0021-update-check.md) | Correlux says when it is out of date, and that is the only thing it asks | accepted |
| [22](0022-client-side-sorting-and-width-aware-columns.md) | A table is ordered on the client, and its columns follow the width | accepted |
| [23](0023-consistent-sibling-navigation.md) | A detour from an investigation remembers where it was opened from | accepted |
| [24](0024-helm-and-flux-operations.md) | Inspect Helm through Helm and reconcile Flux through its APIs | accepted |
| [25](0025-explicit-troubleshooting-sessions.md) | Explicit troubleshooting identities and bounded lifetimes | accepted |
| [26](0026-bounded-investigation-reports.md) | Bounded investigation reports with explicit evidence gaps | accepted |
| [27](0027-air-gapped-operation.md) | Air-gapped operation is an explicit session policy | accepted |
| [28](0028-read-only-contexts.md) | A read-only context is refused at the transport, not only in the UI | accepted |
| [29](0029-rollout-revisions-answer-what-changed.md) | Rollout revisions answer "what changed?", and roll back through the gate | accepted |
| [30](0030-labels-roles-and-grouping.md) | Labels are read, roles are recognised by name, and the dashboard groups by both | accepted |
| [31](0031-dependencies-and-placement.md) | Dependencies are read from configuration, and placement is a finding before it is an outage | accepted |
| [32](0032-ecosystem-kinds-and-permissions.md) | Ecosystem kinds are read where served, and permissions are asked rather than tried | accepted |
| [33](0033-panes-and-tabs.md) | Panes follow the selection beside them, and tabs hold whole investigations | accepted |
| [34](0034-what-is-on-screen-stays-true.md) | What is on screen stays true over a long session | accepted |
| [35](0035-operations-are-controller-contracts.md) | Operations are a table of controller contracts, behind one key | accepted |
| [36](0036-kubectl-prompt-and-named-kubeconfig.md) | kubectl runs from a prompt, through the gate, on the session's own kubeconfig files | accepted |
| [37](0037-health-waits-for-a-start-and-names-an-outage.md) | Health gives a starting pod its minute, and a workload with nothing ready is down | accepted |


## Adding one

Copy the structure of an existing record, take the next number, and open it with
your pull request. Never edit an accepted ADR to change its decision: write a new
one that supersedes it, and mark the old one `superseded by ADR N`.
