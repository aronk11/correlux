# Correlux

[![Release](https://img.shields.io/github/v/release/aronk11/correlux)](https://github.com/aronk11/correlux/releases/latest)
[![CI](https://github.com/aronk11/correlux/actions/workflows/ci.yml/badge.svg)](https://github.com/aronk11/correlux/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/aronk11/correlux.svg)](https://pkg.go.dev/github.com/aronk11/correlux)
[![License](https://img.shields.io/github/license/aronk11/correlux)](LICENSE)

A terminal UI for Kubernetes that starts with your applications and tells you
why one is broken.

```
STATUS      APPLICATION  PODS   AGE    DETAIL
✖ down      payments     0/3    1h30m  3 pods restart in a loop
⚠ degraded  worker       7/8    4d2h   1 CrashLoopBackOff
✓ healthy   api          12/12  9d
✓ healthy   frontend     6/6    9d

NEEDS ATTENTION
✖ payments  3 pods restart in a loop — the container exceeded its memory limit
```

Correlux runs against the kubeconfig you already have, on macOS, Linux and
Windows. Nothing is installed in the cluster.

Website and live demo: <https://aronk11.github.io/correlux/>

## Why

During an incident you run `kubectl get`, `describe`, `logs`, `get events` and
`rollout status` one after another and join the output in your head. Correlux
does that join for you. It is built to shorten the time between "something is
wrong" and "I know why".

It is inspired by K9s and is not a clone of it: the first screen is
applications and their health, not a list of resource types.

## Install

```bash
brew install aronk11/tap/correlux                           # macOS
go install github.com/aronk11/correlux/cmd/correlux@latest  # anywhere with Go
```

Or take a binary from the [releases page](https://github.com/aronk11/correlux/releases).
The binaries are static, signed, and come with an SBOM; see
[verifying a release](docs/verifying-releases.md).

Install the Homebrew cask by its full name as shown. If Homebrew says it does
not exist, run `brew untap aronk11/tap` and try again: it is holding an old
copy of the tap.

For clusters without internet access, see the [air-gapped guide](docs/air-gapped.md).

## Quick start

```bash
correlux                    # your current context
correlux --context prod-eu  # another cluster
correlux -n payments        # one namespace
correlux --read-only        # look, and refuse every change
correlux doctor             # check kubeconfig, access and terminal
```

If it does not start, `correlux doctor` says which part failed and what to do.
Shell completion, including context names: `correlux completion bash|zsh|fish|powershell`
(`correlux completion zsh --help` shows where to put it).

| Key | What it does |
|-----|--------------|
| `Enter` / `Esc` | Open what is selected / go back one step |
| `Ctrl+W` | Why is this unhealthy? |
| `l` | Logs of the pod, workload or application |
| `O` | Ask the tool behind it: reconcile or suspend Flux, sync Argo CD, promote a Rollout |
| `I` | Incident layout: why, logs and events side by side |
| `/` | Filter (`pay`, `restarts>5`, `team=payments`) |
| `a` | Group by namespace, role, system, team or manager |
| `u` | Where the pods are and what they use |
| `F` | Several clusters at once |
| `:` | Run a kubectl command here, with completion on `Tab` |
| `Ctrl+P` | Every command, by name |
| `?` | All keys |

You do not need to remember these. `Ctrl+P` finds everything.

## What it does

- **Applications, not resource types.** Deployments, pods, services and
  ingresses are grouped by ownership, labels and selectors and sorted worst
  first. [More](docs/guide.md#applications-not-resource-types)
- **Why is it broken?** Rules read pod states, events, endpoints, rollouts and
  the tools around them (Helm, Flux, Argo CD, cert-manager) and state a cause
  with the evidence behind it. No model is involved. When the cluster does not
  say why, Correlux says that too. [More](docs/guide.md#why-is-it-broken)
- **Labels, roles and dependencies.** Team, system and version come from your
  labels. Ingress, DNS and other platform pieces are recognised, and an
  application shows what it depends on. [More](docs/guide.md#labels-roles-and-grouping)
- **Logs, usage and events.** Logs across every pod of an application; nodes
  by zone and pool; requests against real usage. [More](docs/guide.md#logs)
- **Changes behind a confirmation.** Scale, edit, restart, roll back, delete
  and cordon each state what they will do and name the cluster. Production
  asks you to type its name. [More](docs/guide.md#changing-something)
- **kubectl when you want it.** Every screen exports the kubectl command
  behind it, and `:` runs one in the session's cluster and namespace with
  kubectl's own completion. [More](docs/guide.md#kubectl-from-here)
- **Several clusters.** One table for the clusters you choose, including
  version drift between them. [More](docs/guide.md#several-clusters-at-once)
- **Custom resources.** Every kind the API server serves, with its own
  columns. [More](docs/guide.md#custom-resources-are-not-second-class)

The full walkthrough is the [user guide](docs/guide.md).

## Configuration

Correlux works without a config file. If you want one, it lives at
`~/.config/correlux/config.yaml` (`%APPDATA%\correlux\config.yaml` on
Windows). The [configuration reference](docs/guide.md#configuration) lists
every option.

## Documentation

| | |
|---|---|
| [User guide](docs/guide.md) | Every screen and key |
| [Permissions](docs/rbac.md) | The RBAC roles Correlux needs |
| [Air-gapped use](docs/air-gapped.md) | Installing and running offline |
| [Security software](docs/security-software.md) | Every file and program Correlux touches, for allow-listing |
| [Verifying releases](docs/verifying-releases.md) | Signatures, SBOM, provenance |
| [Stability](docs/stability.md) | What a release may change |
| [Architecture](docs/architecture.md) | How it is built |
| [Decision records](docs/adr/README.md) | Why it is built that way |
| [Specification](SPEC.md) | Where it is going |

## What it is not

Not a web dashboard, a hosted service, an operator, or a replacement for
`kubectl`, Helm or your GitOps tool. It has no AI in it; diagnosis is
deterministic ([ADR 10](docs/adr/0010-deterministic-diagnosis-before-ai.md)).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). The short version:

```bash
go install github.com/go-task/task/v3/cmd/task@latest
task check      # vet, lint and race tests, as CI runs them
task kind:up    # a local cluster
task kind:seed  # with deliberately broken workloads
task run:kind
```

## Licence

Apache 2.0, see [LICENSE](LICENSE).
