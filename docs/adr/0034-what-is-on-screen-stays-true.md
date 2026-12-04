# 34. What is on screen stays true over a long session

- Status: accepted
- Date: 2026-11-28
- Amends: [16](0016-application-inference.md), [18](0018-evidence-on-demand.md), [30](0030-labels-roles-and-grouping.md), [32](0032-ecosystem-kinds-and-permissions.md)

## Context

Correlux is left open. With the timed refresh on, the pods on the dashboard
are half a second old for hours — and several things drawn next to them were
read once and never again, or remembered for good:

- The evidence behind findings ([ADR 18](0018-evidence-on-demand.md)) was
  refreshed on the timer only in the WHY view. On the dashboard and in an open
  application, health badges, the detail column and "depends on postgres,
  which is down" kept describing the cluster as it was when the evidence was
  first read.
- An optional kind answered "not served" once was never asked again
  ([ADR 32](0032-ecosystem-kinds-and-permissions.md)), so a refusal during a
  token refresh removed every Argo Rollout until restart.
- Namespace labels were read on every tick, and one failed read emptied every
  application's team for that tick.
- The version shown was the version *label*, which is written once, while the
  image is bumped every release.

Each is small. Together they are a screen that is right when opened and
quietly wrong by the afternoon.

## Decision

**Evidence has a maximum age while its findings are on screen.** Once it has
been asked for, it is reloaded when older than ten seconds with an application
open and thirty on the dashboard, and on every manual refresh. A dashboard
nobody asked "why" on still never reads it, which is what ADR 18 was
protecting.

**Negative answers expire.** "This cluster does not serve that kind" is
believed for five minutes. An expired token is not such an answer.

**Slow-changing reads are cached with their last good answer.** Namespace
labels are read once a minute, and a failed read keeps the previous labels
rather than replacing them with nothing.

**Where a label and the running state differ, the running state is shown and
the label beside it.** The version is the image tag of the main container;
the version label is used where the tag is not a version (`latest`, a digest,
a commit hash) or nothing runs. Neither is called wrong — a label is sometimes
a chart's or a distribution's version on purpose. "Two tags mean a rollout"
holds for one image only: an application of several images shows the version
label most of its workloads carry, or `mixed`, and every workload shows its
own.

**A label of the application is one its workloads agree on.** System, team
and environment are the value most workloads carry; a tie is shown as
nothing. These rules are held to the labels real charts ship, in a fixture
test (`charts_test.go`), because they read well on a hand-written Deployment
and went wrong on Argo CD, Flux and kube-prometheus-stack.

**What the objects cannot say is read where it is written.** Argo CD's label
tracking leaves nothing on a workload that names Argo CD, so the manager is
taken from the Application whose name is the workloads' instance label and
whose destination is their namespace. It fills a gap only: a manager the
objects name themselves is never overridden, and two candidates decide
nothing.

**The label that names an application is configurable**
(`labels.application`). The instance label means "one installation" in a Helm
cluster and "one app-of-apps" under Argo CD's label tracking, and no rule can
tell which from the objects.

**One health, everywhere.** The header's counts, the filter, the sort and the
default order use the health the rows show — pods with the findings folded in
— through one function. Counting one and drawing the other printed "2 healthy"
above a row marked down, and `status=down` did not find it.

**Everything on screen is on the timer.** An open object, and the fleet, are
reloaded like the lists beside them: the object every few seconds, the fleet
every half minute, keeping what it shows until each cluster answers. A read in
flight blocks only itself, never the other reads of its pane or the panes
beside it, and a value that is reset takes its in-flight marker with it.

**A selection is an object, not a row number.** The cursor inside an open
application follows the object it was on across a reload, as the dashboard's
already did. A place saved inside one application is not restored into
another.

**Evidence that cannot be read is trusted for two minutes.** One timeout does
not flip the badges; a revoked permission does not freeze them.

**The connection is asked again when a read fails**, and once more when reads
recover, so the header does not vouch for a cluster on the strength of the
probe at start-up.

## Consequences

- The evidence pass now runs on a timer, at most every ten seconds and only
  after it was asked for. A large scope pays roughly fifteen list requests
  each time.
- A manager can change on screen a moment after the dashboard appears, when
  the Applications arrive.
- The caches are keyed by client, so they end with the session; nothing is
  written to disk.
