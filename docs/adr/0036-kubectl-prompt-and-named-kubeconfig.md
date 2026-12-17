# 36. kubectl runs from a prompt, through the gate, on the session's own kubeconfig files

- Status: accepted
- Date: 2026-12-17
- Amends: [20](0020-changes-go-through-one-gate.md), [24](0024-helm-and-flux-operations.md), [28](0028-read-only-contexts.md)

## Context

Two requests kept arriving together. People want the kubectl command behind
what they are looking at, to hand to a colleague or put in a runbook; "Copy the
equivalent kubectl command" existed, but only for one open object. And people
who know kubectl want to type the one command Correlux has no screen for
without leaving the session, losing its context and namespace, and retyping
both in a shell.

A third report explained itself only when the first two were built. Endpoint
protection blocked Correlux on some machines. For every Helm call, Correlux
wrote the selected context, tokens and client keys included, to a file in the
temp directory. A program that reads `~/.kube/config` and then writes
credentials somewhere else is what those products exist to stop.

## Decision

**Every screen with one command behind it exports it.** The dashboard and an
application export a `get` of their workloads, a resource table its list, an
object its `get -o yaml`, the log view one `logs` per container with the
switches that are on. The command always names the session's context first.

**A prompt runs kubectl in the session.** `:` opens it. What is typed is split
into arguments by Correlux and passed to the installed kubectl as an argument
vector; no shell is involved, so there are no pipes, variables or
substitutions to reason about. The session's context is always added, and its
namespace unless the command names one. Output is captured, bounded at 4 MiB
and one minute, and opened as a report.

**Completion is kubectl's.** Tab calls the hidden `__complete` command every
kubectl carries for its shell completion scripts. The candidates are the ones
a shell would offer, including names read from the cluster, and there is no
second list of verbs and kinds here to fall out of step.

**The verb decides what happens**, in `internal/domain/kubectl`, from the
arguments alone:

- a known read (`get`, `describe`, `logs`, `top`, `explain`, `rollout status`,
  `auth can-i`, …) runs at once;
- everything else is treated as a change, a plugin or an unknown verb
  included, and goes through the confirmation of [ADR 20](0020-changes-go-through-one-gate.md),
  with the production challenge where it applies;
- a read-only context ([ADR 28](0028-read-only-contexts.md)) refuses every
  command that is not a known read. The transport guard of ADR 28 cannot see a
  kubectl process, so here the allowlist is the enforcement;
- a command that would leave the session (`--context`, `--kubeconfig`,
  `--as`, …) or rewrite the kubeconfig (`config`) is refused;
- a command that needs the terminal (`exec -it`, `edit`, `port-forward`,
  `logs -f`, `-w`) is declined with what to use instead.

**External tools are given file names, not credentials.** `kubectl` and
`helm` are started with `KUBECONFIG` set to the files the session was loaded
from and the context passed by flag. Nothing is copied. A configuration that
exists in memory only still gets a private temporary file, because there is
nothing to name.

## Consequences

- kubectl becomes an optional dependency of one feature. Without it the key
  says so and nothing else changes.
- The prompt is not a terminal. Following a log or watching a list stays with
  the log view and the timed refresh, and that is a limit somebody will ask to
  lift; it needs a streaming pane, not a change to this decision.
- A command's class is read from its verb, so `kubectl get` through a
  kubeconfig whose exec helper misbehaves is still "a read". That is the same
  trust kubectl itself is given.
- Helm now sees the whole kubeconfig rather than one minified context. It
  always could; the selected context is still pinned by flag, and inherited
  `HELM_KUBE*` overrides are still stripped.
- [Security software](../security-software.md) lists every file and program
  Correlux touches, which had not been written down anywhere.
