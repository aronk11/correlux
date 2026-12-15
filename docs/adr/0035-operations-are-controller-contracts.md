# 35. Operations are a table of controller contracts, behind one key

- Status: accepted
- Date: 2026-12-15
- Amends: [24](0024-helm-and-flux-operations.md)

## Context

[ADR 24](0024-helm-and-flux-operations.md) gave Flux objects reconcile,
suspend and resume, and Helm releases their lifecycle. Both were palette
entries on an object that had to be open first. During an incident that is
three steps too many: the question is "make Flux apply this again", asked
from the application that is broken, and nobody was finding the answer.

Flux is also not the only controller that takes instructions. An Argo CD
Application is synced, a Rollout promoted or aborted, a Certificate renewed, a
ScaledObject paused. Each has a CLI whose whole job is to write one field or
annotation, and none of that is discoverable from the API server: a patch with
the wrong key is accepted and does nothing.

## Decision

**One package holds the contracts.** `internal/domain/operations` maps an API
group and kind, plus the state of the object, to the operations its controller
accepts and the requests that carry each out. It is pure: a document in, a
list of merge patches, deletes and creates out. Every entry was read from the
controller's or its CLI's source, and says so where the contract is not
obvious. Kinds are matched by group as well as kind.

**State decides what is offered.** A suspended object offers resume and
nothing else; an Application with an operation running offers terminate, not
sync; an ExternalSecret that is created once offers no refresh, because the
operator ignores the request. An operation that would be accepted and ignored
is not listed.

**One key, `O`, on whatever is in hand.** It opens the list for the open
object, the row under the cursor, or — on the dashboard, in an application and
in WHY, when the row itself has none — the object that delivers the
application. A row whose document has not been read is read first. Helm's
release operations are in the same list.

**The list never runs anything.** Choosing a row builds a `pendingAction`
([ADR 20](0020-changes-go-through-one-gate.md)) with the effect in words, the
other objects the operation touches, and the cluster.

**The first patch to the object in hand carries its resourceVersion.** What
was confirmed is a statement about the state on screen. Requests to other
objects — the source of a Kustomization — are annotation-only and unguarded,
as the tools' own CLIs send them. An operation with several requests resolves
all of them against discovery before it is confirmed and stops at the first
refusal.

**Some instructions live in status.** A Rollout is promoted and aborted there
and a Certificate renewed there, so steps can address the `status`
subresource.

**Accepted is not finished.** The outcome says a request was accepted. The
controller's conditions say whether it worked, and the screen is reloaded so
they come into view.

What is covered: Flux (all kinds its CLI reconciles, suspends or resumes,
reconcile with source, HelmRelease reset and force), Argo CD (refresh, hard
refresh, sync, sync with prune, terminate; ApplicationSet refresh), Argo
Rollouts (promote, promote fully, abort, retry, pause, restart; terminate an
AnalysisRun or Experiment), Argo Workflows (stop and terminate a Workflow,
suspend and resume a CronWorkflow), cert-manager (renew), External Secrets
(refresh, push), KEDA (pause, resume), the Trivy Operator (scan again), and
from Kubernetes itself a CronJob's run-now, suspend and resume and a
Deployment's rollout pause and resume.

## Consequences

- A new tool is one `tool` value and its tests. Nothing in the UI changes.
- The table is knowledge about other projects and can go stale. A contract
  that changes upstream is a bug here; the tests pin the request bodies so
  the change is at least deliberate.
- An Argo CD sync written this way skips the API server's checks. The ones
  readable from the object are made (operation in progress, deletion). A sync
  window is not: the controller holds the operation instead of refusing it,
  and the confirmation says so.
- Reconcile with source sends its requests together. The flux CLI waits for
  the source to be ready in between; Correlux does not hold a confirmation
  open for a controller.
- KEDA's `paused` annotation is ignored by operators older than 2.12 (2.11
  for a ScaledJob). The confirmation names the version, because the request
  succeeds either way.
- Operations are single-cluster. The fleet stays read-only.
- Not covered, deliberately: resuming a Workflow stopped at a suspend node
  (it edits node status the server may have offloaded), Crossplane's pause
  annotation (its kinds cannot be told from anyone else's by group), turning
  Argo CD's automated sync off (a spec edit the app-of-apps reverts; `e` does
  it).
