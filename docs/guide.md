# Correlux user guide

Everything Correlux does, screen by screen. For installing it and a first look,
start with the [README](../README.md). The reasoning behind the design is in
the [decision records](adr/README.md).

## Use

```bash
correlux                              # start in your current context
correlux --context prod-eu            # start somewhere specific
correlux -n payments                  # start in a namespace
correlux -A                           # start scoped to all namespaces
correlux --read-only                  # look, and refuse every change
correlux doctor                       # why doesn't it work here?
correlux version
```

### Keys

| Key | Action |
|-----|--------|
| `Ctrl+P` | Command palette — every action, searchable by name |
| `Ctrl+A` | Back to the application dashboard |
| `F` | The fleet: every configured cluster at once |
| `Ctrl+O` | Switch namespace — in the fleet, scope every cluster to a few |
| `Enter` | Open the application under the cursor |
| `Ctrl+W` | Why is this unhealthy? |
| `y` | Show the document the server holds, and back |
| `b` | Decode the base64 values in it — a Secret's, above all |
| `e` | Edit the open object in your editor |
| `S` | Scale the selected workload |
| `R` | Roll the selected workload: every pod replaced as its rollout allows |
| `U` | Roll a Deployment back to an earlier revision, after showing what changes back |
| `D` | Delete the selected object, and what Kubernetes deletes with it |
| `C` | Cordon the node in hand so it takes no new pods, or uncordon it |
| `O` | Operations of the tool behind it: reconcile, suspend, sync, promote, renew and more |
| `x` | Open an interactive shell in the pod, or a running pod of the workload |
| `:` | Run a kubectl command here, with kubectl's own completion on `Tab` |
| `c` | Copy its namespace/name to the clipboard — YAML, JSON, the kubectl command and more are in `Ctrl+P` |
| `l` | Read the logs of the pod, workload or application in hand |
| `u` | Where the pods are, and what they use against what they asked for |
| `E` | Recent Kubernetes Events in the active scope, newest first |
| `\|` / `_` | Split: open logs, why, details, YAML, events or another view beside or below |
| `Tab` / `Shift+Tab` | Move between panes (a click does too) |
| `z` | Zoom the focused pane, and back |
| `P` | Pin a companion to what it shows, or let it follow again |
| `X` | Close the focused pane, or the tab when it is its last (`Esc` closes a companion) |
| `I` | Incident layout: why, logs and events of the application in hand |
| `T` | Open a tab |
| `[` / `]` | Previous / next tab (`Alt+1` to `Alt+9` jump to one) |
| `Ctrl+B` | Browse resource kinds, custom resources included |
| `Enter` | Open the object under the cursor |
| `Ctrl+K` | Switch cluster |
| `Ctrl+O` | Switch namespace |
| `/` | Filter the list on screen |
| `s` | Sort the table by a column; the same column again reverses it |
| `a` | Group the dashboard: by namespace, role, system, team, or what manages them |
| `Ctrl+R` | Refresh |
| `Ctrl+F` | Refresh on a timer, until you turn it off (`auto 2s` appears in the header) |
| `w` | Show or hide the wide columns; they appear on their own where they fit |
| `?` | Help |
| `Esc` | Back one step: the screen you came from, or the overlay you opened |
| `Ctrl+A` | Home: the application dashboard, from anywhere |
| `Ctrl+C` / `q` | Quit |

`Esc` always goes back exactly one step and never further — from an
explanation to the application it is about, from that application to the
dashboard — and the bottom row names the screen it will land on. Getting out
in one keystroke is `Ctrl+A`.

You are not expected to memorise those. Press `Ctrl+P` and type what you want.

### Panes and tabs

Reading the logs of a pod should not mean leaving the list it was picked from.
`|` or `_` splits the screen and asks what to open:

```text
 Applications                      | Logs of checkout
 ! checkout    payments  crash     | 12:01:44 connecting to db:5432
 > checkout-db payments  degraded  | 12:01:44 dial tcp: i/o timeout
   cart        shop      healthy   | 12:01:49 retrying in 5s
```

Logs, Why, Details, YAML and Events are companions: they show the selection of
the pane beside them and change when it does, a moment after you stop moving,
so holding the down key does not open a log stream per row. `P` pins a
companion to what it shows now, and again lets it follow. "Another view" is an
independent pane with its own navigation. `I` opens the incident layout for the
application in hand: why it is unhealthy, what it is printing and what the
cluster did to it, next to the list.

The layout is one arrangement, not a tree: the first pane keeps one side and
the others share the other, side by side from 120 columns and stacked below
that. Where neither fits, one pane is shown at a time and its title says "pane
2 of 3". There are at most four panes. `T` opens a tab, a second investigation
with its own panes, up to nine; a tab that is not on screen stops reading its
logs. All panes and tabs share one cluster and one namespace scope; for two
clusters at once, use the fleet. An interactive shell (`x`) still takes the
whole terminal. Saved investigations remember the panes. The reasoning is in
[ADR 33](adr/0033-panes-and-tabs.md).

### Applications, not resource types

The first screen is what is deployed in the current scope, worst first:

```
STATUS      APPLICATION  PODS   AGE    DETAIL
✖ down      payments     0/3    1h30m  0 of 3 pods ready
⚠ degraded  worker       7/8    4d2h   1 CrashLoopBackOff
✓ healthy   api          12/12  9d
✓ healthy   frontend     6/6    9d
```

The four states are read from what the cluster reports, never guessed:

| State | Means |
|-------|-------|
| `healthy` | Every wanted replica is ready. A pod still starting during a rollout is named ("1 starting") and does not change the state. |
| `degraded` | Serving, but not fully: replicas missing, a pod not ready after its first minute, a pod in a state worth naming, a rollout its controller gave up on. Also an application applied seconds ago, shown as "starting". |
| `down` | Nothing is ready although something should be, or one of its workloads has no ready pod at all. That workload is named: "Deployment db has no ready pods; 3 of 4 pods ready overall". |
| `unknown` | Nothing to judge: scaled to zero on purpose, a CronJob between runs. |

A pod gets one minute to become ready before it counts against its
application, the same minute WHY gives it, so a deploy does not turn the
dashboard yellow ([ADR 37](adr/0037-health-waits-for-a-start-and-names-an-outage.md)).

Where the table leaves room, a **NEEDS ATTENTION** strip under it names each
unhealthy application's leading finding and its cause — the WHY engine's first
line, without opening anything. It never takes a line the table needs.

Kubernetes has no application object, so Correlux infers one: pods are walked up
their owner references to the controller that owns them, workloads sharing an
`app.kubernetes.io/instance` label are one release, services join by selector
and ingresses through the service they route to. Nothing has to be installed,
labelled or configured first, and `Enter` opens an application to show the
workloads, pods and network it is actually made of
([ADR 16](adr/0016-application-inference.md)).

The things operators run are kept together as well: every revision of a
Knative service, every run of a Tekton pipeline, the head and workers of a Ray
cluster, the instances of a CloudNativePG or Strimzi cluster. The control
plane's static pods are named after what they are — `kube-apiserver`, three
pods on three nodes — not after the machine they run on.

### Labels, roles and grouping

What an application's labels say about it is on the dashboard, and never more
than they say:

```
ROLE                 STATUS      APPLICATION    PODS  RESTARTS  AGE    DETAIL
ingress (1) ✖1       ✖ down      ingress-nginx  0/2          0  41d    0 of 2 pods ready
applications (2) ⚠1  ⚠ degraded  checkout       2/3         14  9d     1 CrashLoopBackOff
                     ✓ healthy   cart           3/3          0  9d
dns (1)              ✓ healthy   coredns        2/2          0  41d
```

| Column | Read from |
|--------|-----------|
| Role | what the application is to the cluster — ingress, dns, networking, service mesh, certificates, gitops, monitoring, autoscaling, storage, secrets, policy, database, … — recognised from the name its own chart gives it or the image it runs |
| System | `app.kubernetes.io/part-of` |
| Version | the image tag the pods run — or `app.kubernetes.io/version` where the tag is `latest`, a digest or a commit hash, or nothing is running; two values mean a rollout is in progress |
| Team | `team`, `owner`, `app.kubernetes.io/team`, `a8r.io/owner` and a few other spellings |
| Env | `environment`, `env`, `stage` |

The version is what is running, not what a label claims: a version label is
written once and the image is bumped every release, so where the two differ
both are shown — `version 1.9.2 (label: 1.0.0)` — and neither is called wrong,
because a label is sometimes a chart's own version on purpose. An application
made of several images (Argo CD and its Redis, a monitoring stack) shows the
version most of its workloads are labelled with, or `mixed`; each workload's
own version is in the application's WORKLOADS table.

System, team and environment are shown when the workloads agree. A release
whose parts are "part of" two different things is shown as part of neither,
rather than of whichever part sorts first.

If one application on your dashboard is really many — Argo CD's label
tracking writes the name of a whole app-of-apps into `app.kubernetes.io/instance`
— name the label that identifies an application in your cluster:
`labels.application: [app.kubernetes.io/name]`. It is read before the built-in
ones, and `r` shows it as the reason for every object it grouped.

Team, environment and system are read from the **namespace** where no workload
carries them — most teams label the namespace they were given, not every
Deployment in it — and the application says which it was: `team payments
(namespace)`. An organisation that spells them differently names its keys
under `labels:` in the [configuration](#configuration), and those are read
first.

A column appears only where some application carries the label, and each can be
filtered on: `/role=ingress`, `/team=payments health!=healthy`, `/version=1.9`.
`a` groups the dashboard by one of them — or by namespace, or by Helm, Flux and
Argo CD — with the group named once and how many of its applications are unwell
beside it. Groupings that would say nothing here are skipped.

A role is recognised by whole names against a list, with what it was recognised
from shown in the application (`Role: ingress (app.kubernetes.io/name=ingress-nginx)`);
an application nobody listed has no role rather than a guessed one. When a
piece of the platform is unwell, the application and the NEEDS ATTENTION strip
say what leans on it — *traffic from outside the cluster enters through it* —
because the ingress controller being down and one frontend being down are not
the same size of problem. `a8r.io/runbook`, `a8r.io/repository` and
`a8r.io/chat` annotations are shown where the workloads carry them
([ADR 30](adr/0030-labels-roles-and-grouping.md)).

### What it depends on

Kubernetes records no dependencies, and two things in a cluster still say what
an application talks to: an `a8r.io/dependencies` annotation, where somebody
wrote it down, and the environment of its pods, where a `DATABASE_URL` names a
Service. Correlux reads both, resolves them against the Services that actually
exist — `postgres`, `postgres.data`, `kafka-0.kafka.data.svc.cluster.local` —
and shows the result with each one's health:

```
checkout  payments
⚠ degraded   1 of 3 pods ready
3 pods restart in a loop — the process exits with code 1; depends on postgres, which is down
Depends on: ✖ postgres down (env DATABASE_URL) · ✓ redis healthy (env REDIS_URL)
```

and from the other side, `Used by: checkout, cart` on the database — how far
its outage reaches. A failing application whose dependency is failing too says
so on the dashboard and in WHY, as its own finding.

It is a reading of configuration, not of traffic, and it says that: the finding
never outranks what the pods themselves report, never changes how unhealthy an
application is counted, and states that whether one failure caused the other
is not something the cluster shows. A variable counts only when its value is a
URL or cluster DNS name, or its own name says it holds an address
(`REDIS_HOST`, `KAFKA_BROKERS`): `MODE=api` next to a Service called `api` is a
coincidence. Only the host is kept — never the value, which is where the
password is. Variables that come from a ConfigMap (`envFrom`,
`configMapKeyRef`) are followed only if you turn it on with
`dependencies.fromConfigMaps: true`, because Correlux otherwise reads no
ConfigMap on its own. Then exactly the ConfigMaps the pods name are read, by
name, when an application's evidence is loaded, and shown as
`ConfigMap/shop-config key DATABASE_URL`. Secrets are never read for this ([ADR 31](adr/0031-dependencies-and-placement.md)).

Health starts with what the cluster reports in replica counts and pod states.
Evicted pods that were already replaced do not count against an application;
a CronJob whose newest run failed does.
After evidence has been loaded, delivery failures such as a Service with no
ready endpoints are folded into the displayed health as well. *Why* something
is broken is the next section's question.

The command palette action **Show cluster problems and session details** opens
a bounded triage overview. It combines unhealthy applications, standalone node
conditions and recent problem events in the active scope. This also catches
operator and custom-resource failures generically—for example cert-manager's
`IssuerNotFound` event—even when a controller labels such an event `Normal`.
The scan is capped, respects RBAC, and never attempts to list every custom
resource installed in the cluster.

The same screen says **what you may do** in the active scope, asked of the API
server rather than found out by trying:

```
What you may do in payments
  Allowed   ✓ read pods, read logs, read events, port-forward, read nodes
  Refused   ⚠ read secrets, open a shell, debug containers, scale workloads,
              edit and restart workloads, delete pods, cordon nodes
```

Learning that a restart is forbidden by attempting one in production is the
expensive way to learn it. The questions are `SelfSubjectAccessReview`s for
Deployments and Pods; a question the server did not answer is listed as
exactly that, never as a no.

### Why is it broken?

`Ctrl+W` explains the selected application, deterministically and without a
model anywhere near it:

```
✖ 3 pods restart in a loop
  Deployment/payments → Pods → CrashLoopBackOff → OOMKilled
  WHY
    the container is killed for exceeding its memory limit (exit 137)
  EVIDENCE
    Pod/payments-7d8f-0
      container payments was killed for exceeding its memory limit, restarted 12 times
    Event/payments-7d8f-0  1m ago
      BackOff: Back-off restarting failed container payments (x41)
  WHAT TO CHECK
    • Read the logs of the run that failed, not of the one waiting to start
      kubectl logs -n shop payments-7d8f-0 -c payments --previous
  confidence: high
```

Twenty-nine rules cover crash loops (including the liveness probe that causes
them), image pulls (including registry rate limits), missing config, pods stuck
creating their containers or stuck terminating, OOM kills, unschedulable pods,
failing probes, missing replicas and the quota that blocks them, failed Jobs,
CronJobs whose last run did not succeed (even after the Job was cleaned up),
stalled rollouts, autoscalers that cannot read their metrics or are at their
maximum, PodDisruptionBudgets that block node drains, services without
endpoints or with a targetPort nothing listens on, NetworkPolicies that cut an
application off, ingresses without a backend, Gateway routes that were not
accepted, unhealthy nodes, unbound volumes,
a dependency that is itself down, replicas that all sit on one node or in one
zone — and what the last rollout changed.

The tools most clusters run are read when they are there and skipped when they
are not, with nothing to configure: cert-manager certificates that cannot be
issued or are about to expire, Flux Kustomizations and HelmReleases that fail
to reconcile or are suspended, and Helm releases that failed or are stuck in
`pending-upgrade` ("another operation is in progress"). Helm's status is read
from the labels on its release Secrets, never from their contents.
Each one reads what the cluster reported and stops there: where the cluster did
not say why, Correlux says so and lowers its confidence rather than inventing a
plausible cause. Every finding carries the evidence it rests on, attributed to
the object that stated it.

That last one answers the question most incidents start with. A Deployment
keeps its previous ReplicaSets, each with the pod template it was made from, and
Correlux compares the one rolling out with the one before it:

```
⚠ revision 14 of Deployment/payments is failing while revision 13 still serves
  Deployment/payments → revision 13 → 14 → container payments image
  WHY
    3 of 3 pods of the new revision are not ready, and 3 of the previous one are,
    so the difference between the two templates is the likeliest place to look
  EVIDENCE
    ReplicaSet/payments-7d8f  revision 14, 0 of 3 ready
    ReplicaSet/payments-5c4b  revision 13, 3 of 3 ready
    ReplicaSet/payments-7d8f  container payments image: registry/payments:1.8 → registry/payments:1.9
    ReplicaSet/payments-7d8f  container payments env FEATURE_LEDGER added
  confidence: medium
```

With more than one finding, WHY lists them all first, so the rollout is on
screen even when a crash loop leads, and offers `U` to roll that Deployment
back. It never claims the change caused the failure: when the previous revision is
not running to compare against, a change in the last six hours is reported as
exactly what it is — a coincidence in time, with low confidence. Environment
values are compared but never printed, because WHY is read on shared screens
([ADR 29](adr/0029-rollout-revisions-answer-what-changed.md)).

The evidence — events, endpoints, node conditions, volume claims, revisions — is fetched
when you open an application, ask the question, or explicitly open the cluster
problem overview. Once it has been asked for it is kept current while its
findings are on screen: every tick in WHY, no older than ten seconds with an
application open, no older than thirty on the dashboard. A dashboard nobody
asked "why" on never pays for it
([ADR 18](adr/0018-evidence-on-demand.md)).

### From an application to the object, and back

`Enter` on an application opens what it is made of; `Enter` again opens the
object under the cursor. The same key does the same thing in the resource
browser, custom resources included. From there, its relations lead up to the controller
that made it and down to the objects it made, so Deployment to ReplicaSet to Pod
is three keystrokes in either direction, and `Esc` retraces the path it came in
by.

Each object is described from the document it came as — a pod by its containers,
their images, states, restarts and limits; a workload by its replicas and pod
template — and `y` shows that document unabridged. A kind Correlux has never
heard of is described from its own status and conditions, which is where a
custom controller reports itself anyway.

References in that document are navigable too. A Pod leads directly to the
PersistentVolumeClaims, ConfigMaps, Secrets and ServiceAccount it actually
names; a claim leads on to its bound PersistentVolume and StorageClass. These
links are explicit references from the server's document, never guesses based
on a similar name. `Enter` follows one and `Esc` walks back.

`E` opens recent activity for the current scope: Kubernetes Events ordered
newest first, with namespace, reason, affected object, occurrence count and the
cluster's own message. `Enter` opens the affected object. Events are operational
breadcrumbs with cluster-defined retention, not an audit log; Correlux says so
on screen and does not claim they identify every change or actor.

`b` decodes the base64 in that document, which is what makes a Secret readable
without copying a blob out to `base64 -d`:

```
Secret/database  shop
v1   age 9d   3 values decoded from base64

data:
  keystore.jks: <binary, 2048 bytes>
  password: hunter2
  tls.crt: |
    -----BEGIN CERTIFICATE-----
```

The scope comes from the document rather than from a list of kinds: `data` and
`binaryData` are decoded, a value that is not base64 stays exactly as it was,
and one that decodes to bytes nobody can read is shown as its size instead of
being dumped into the terminal. The subtitle says which of the two you are
reading, and the toggle changes only that: `e` still hands your editor — and the
cluster — the document the server holds.

### Logs

`l` reads the logs of whatever is in hand: a pod, or every pod of a workload or
an application at once, each line attributed to the container it came from. It
opens following; `f` pauses so you can read what is there, `p` switches to the
previous run of a container that restarted — the only log that explains a crash
loop — `t` adds the server's timestamps and `w` wraps long lines.

A container that cannot be read yet says so on its own line instead of silencing
the others, the oldest lines are dropped once the buffer is full and the header
admits it, and leaving the view closes every connection it opened.

### Where the pods are, and what they use

`u` answers the two questions a full cluster raises: which machine everything
landed on, and how much of what it reserved each application is actually using.
Cluster-wide it opens on the namespaces, largest reservation first, because a
flat list of every application in the cluster is a scrolling problem rather than
an answer:

```
Resource usage in all namespaces
2 nodes   8 pods of 220 slots   live usage measured 30s ago over 30s

NAMESPACES
  NAMESPACE  APPLICATIONS  PODS  NODES  CPU USED/REQ/LIMIT    MEMORY USED/REQ/LIMIT
  payments   2             5     2      620m / 1000m / 2000m  1Gi / 2Gi / 4Gi
  jobs       1             3     1      180m / 500m / 1000m   512Mi / 1Gi / 2Gi
```

A namespace is shown in absolute numbers rather than as a percentage: without a
ResourceQuota there is nothing it is a percentage *of*, and a node's capacity is
shared by every namespace on it.

`↑`/`↓` selects a namespace and `Enter` narrows the scope to it — the
applications, the machines they landed on, and what each is using against what
it asked for. `Esc` widens the scope back out, and leaves the screen for anyone
who opened it in a namespace to begin with:

```
Resource usage in payments

NODES
  NODE    STATE    PODS   CPU USED    CPU REQUESTED  MEM USED    MEM REQUESTED
  node-1  ✓ Ready  2/110  ████░░ 65%  ░░░░░░ 6%      ████░░ 63%  ░░░░░░ 6%
  node-2  ✓ Ready  1/110  no sample   ░░░░░░ 6%      no sample   ░░░░░░ 6%

APPLICATIONS
  APPLICATION  PODS  NODES  CPU USED/REQ/LIMIT  MEMORY USED/REQ/LIMIT
  api          2     2      — / 500m / 1000m    — / 1Gi / 2Gi
  batch        1     1      — / — / —           — / — / —
```

The live column comes from the metrics API, which is optional. Without Metrics
Server the column is not there at all and the rest of the screen still answers
from the pod specs and the machines themselves — requests, limits, allocatable
and how full each node is. A node the metrics API said nothing about reads `no
sample`, a pod that reserved nothing reads `none set`, and neither is ever drawn
as a zero: an unsized pod is placed anywhere and throttled by nothing, which is
the opposite of idle.

On a cloud the nodes say which zone and pool they are in, and the screen uses
it: each node row carries its zone, pool, machine type and whether it is spot,
and two roll-ups follow, fullest first — which is how "the nodes are full"
turns into "the batch pool has to grow" or "eu-1a is carrying the cluster":

```
ZONES
  ZONE   NODES                   PODS     CPU REQUESTED  MEM REQUESTED  MACHINES
  eu-1a  4                       212/440  █████░ 81%     ████░░ 64%     m6i.xlarge
  eu-1b  4 (1 not schedulable)   96/440   ██░░░░ 37%     ██░░░░ 31%     m6i.xlarge · 2 spot
NODE POOLS
  POOL     NODES  PODS     CPU REQUESTED  MEM REQUESTED  MACHINES
  general  6      250/660  ████░░ 66%     ███░░░ 52%     m6i.xlarge
  batch    2      58/220   ██░░░░ 40%     ██░░░░ 35%     c6i.2xlarge · spot
```

The labels of EKS, GKE, AKS, Karpenter, kOps and Cluster API are all read. WHY
uses the same placement: an application whose replicas all landed on one node,
or in one zone of a cluster that has several, is told so while it is still
healthy — three replicas on one machine are one drain away from none — along
with whether its pod template asked to be spread at all.

With live metrics the application rows carry a **Sizing** remark where there is
one to make, and only for applications every pod of which was measured:

```
APPLICATIONS
  APPLICATION  PODS  NODES  CPU USED/REQ/LIMIT    MEMORY USED/REQ/LIMIT  SIZING
  ledger       3     3      120m / 1500m / 3000m  2.8Gi / 2Gi / 3Gi      memory at 93% of its limit
  reports      2     2      40m / 2000m / —       210Mi / 4Gi / —        reserves 20×+ CPU, 19× memory of use
  batch        4     2      — / — / —             — / — / —              no requests set
```

Memory near its limit is an OOM kill waiting; no requests means the scheduler
places the pods blind and the kubelet evicts them first. A note above adds up
what the scope reserves and is not using. It says "right
now" on purpose: this is one sample, and an API at three in the morning looks
idle. It is where to look, not a sizing recommendation.

Pods that no node has taken get their own section with the scheduler's own
verdict, because "where are the pods" is not answered by the ones that are
somewhere. `Ctrl+R` measures again.

### Finding something

`/` narrows whatever list is on screen — a resource table, the dashboard, or one
kind across the whole fleet. The match is fuzzy and covers the whole row, so
typing `crashloop` finds the pods that are in it and `pay` finds `payments`
wherever the name sits.

```
/pay  2 of 4213 loaded rows   Ctrl+P Commands   Ctrl+K Cluster   ? Help
```

A word that names a **column** is a comparison instead, which is what the
questions during an incident actually are:

```
/restarts>5          the ones that keep dying
/age<1h              what appeared since this started
/health=down         everything that is not running
/ns=shop age<1h      terms are and-ed
/!kube-system        everything the word is not in
/pay restarts>5      text and comparison compose
```

The operators are `>` `>=` `<` `<=` `=` `!=` `==`, and `=` is *contains*,
because somebody typing `status=crash` means "has crash in it". The columns are
the ones on screen, so what you can read is what you can filter on — including a
custom resource's own columns, straight from the API server, with no code that
knows what it is. An age column is compared as a duration and every other one as
a number, `500m` included: that rule is worth stating, because 500m is five
hundred minutes in one column and half a CPU in another.

A column this screen does not have is said out loud rather than answered with an
empty list — an empty list looks exactly like a cluster with nothing in it:

```
no cpu column here. The columns here are Status, Application, Namespace, Pods…
```

It is a filter, not a query: Correlux narrows the rows it has rather than asking
the server a different question, and the bar says how much it is showing — with
`loaded` when the table is paged and rows below have not been fetched. The order
never changes; a filtered list is the same list with fewer rows.

### Putting the worst first

`/restarts>5` is "show me the ones that keep dying". `s` is "show me the worst
one first", and during an incident that is usually the faster of the two,
because it needs no threshold guessed in advance.

`s` lists the columns the table is drawing and orders by the one you pick.
Clicking a heading does the same thing, and choosing the column it is already
in reverses it:

```
STATUS     APPLICATION  PODS  RESTARTS ↓  AGE    DETAIL
✖ down     payments     0/3          412  1h30m  3 CrashLoopBackOff
⚠ degraded worker       7/8           38  4d2h   1 OOMKilled
✓ healthy  api          12/12          0  9d
```

The heading says which column and which way, so the order on screen is never
something you have to remember having asked for. A column counted rather than
named — restarts, age, a count of errors — opens at the top, because the reason
to order a table by restarts is never to find the pod that has not restarted.

It reads a cell exactly as the filter does: an age column is a duration, every
other one is a number with the suffixes Kubernetes prints, so `500m` is half a
CPU in one column and five hundred minutes in another. A table where `age<1h`
and ordering by age disagreed about what an age is would be worse than one that
could not sort at all.

Cells with nothing in them — an empty column, a `—` — go last whichever way the
sort runs: an unset value is not a small one, and a column sorted worst-first
should not open on a screen of blanks. Rows the column cannot tell apart keep
the order they arrived in, so a sorted table does not reshuffle itself on every
reload.

Sorting is client-side, over the rows Correlux has, and each screen keeps its
own order: ordering the dashboard by restarts says nothing about how you want a
list of nodes. The way back is in the picker — *worst first* on the dashboard,
the server's own order in a resource table.

Where a table is paged and rows below have not been fetched, the order says so
— `500+ rows, sorted among those loaded` — because the first row of a sorted
page is the worst of what is *loaded*, and on a paged table that is not the
same claim ([ADR 22](adr/0022-client-side-sorting-and-width-aware-columns.md)).

### The columns you have room for

A resource table draws every column that fits. On a wide terminal that is all
of them, including the ones `kubectl get -o wide` hides; on a narrow one the
secondary columns go first and the ones that identify the object stay.

`w` overrides it in whichever direction the screen is currently in — hiding the
extra columns where they are shown, and squeezing them in where they are not,
narrowing their neighbours rather than answering the key with no visible change
at all.

Marking a column wide says it is the first to go when space runs out. It does
not say it should be hidden while space remains: a 200-column terminal drawing
the same four columns an 80-column one draws, and leaving the rest blank, costs
the reader the information and gains them nothing. `kubectl` cannot know how
wide your terminal is; Correlux lays out the frame and does
([ADR 22](adr/0022-client-side-sorting-and-width-aware-columns.md)).

### Changing something

`S` scales the selected workload, `e` opens the object in `$EDITOR`. Both end at
the same screen, which states what the change does before it happens:

```
Scale Deployment/payments
This removes 2 replicas.
Deployment/payments in shop
3 replicas → 1 replica

Cluster   ⬤ PROD prod-eu   shop

This context is production. Type prod-eu to confirm.
❯
```

The consequence, the object, and the cluster — because the mistake worth
guarding against is not a mistyped number, it is a correct action on the wrong
cluster ([ADR 20](adr/0020-changes-go-through-one-gate.md)). An edit shows
its diff first, is refused if it renames the object or is not valid YAML, and is
refused by the server if somebody else changed the object while it sat in the
editor.

`R` rolls the selected workload: Correlux stamps its pod template the way
`kubectl rollout restart` does, and the controller replaces the pods at the
pace its own strategy allows. It is offered where the object itself carries a
pod template, an operator's custom resource included, and refused with the
reason where it does not. `D` deletes the object in hand, in the foreground,
pinned to the object Correlux read — so a delete decided a minute ago cannot
land on a namesake a controller has recreated since.

`U` rolls a Deployment back, the way `kubectl rollout undo` does. It reads the
revisions the Deployment keeps, offers the previous one, and says while you type
the number what that revision changes back; the confirmation carries the field
list and the template diff. The write is pinned to the version Correlux read, so
a Deployment somebody changed in the meantime is refused rather than
overwritten, and a paused rollout is refused as kubectl refuses it. A Deployment
that Flux or Argo CD manages will be reconciled back to its source, and the
confirmation says so.

`C` cordons the node in hand — the one open in the inspector, or the row under
the cursor in a table of nodes — so the scheduler stops placing new pods on it.
The pods already running there keep running: this is not a drain. On a node that
is already cordoned the same key uncordons it, and the confirmation says which
of the two it is about to do.

### Asking the controller behind it

A Flux Kustomization is not restarted, it is reconciled; a Rollout is
promoted; a Certificate is renewed. `O` lists what the controller behind the
object in hand accepts **in the state the object is in**, and each entry ends
at the same confirmation as every other change.

```
Flux · Kustomization/apps
❯ Filter operations…
▸ Reconcile now              Asks Flux to apply the source's current revision now…
  Reconcile with its source  Asks Flux to fetch GitRepository/fleet again first…
  disruptive Suspend reconciliation  Flux stops applying changes for this object…
```

The key works on the open object and on the row under the cursor. On the
dashboard, in an application and in WHY it falls back to whatever delivers the
application, so "make Flux apply this again" is one key from the application
that is broken. A suspended object offers only resume; an operation the
controller would accept and ignore is not listed.

| Tool | Kinds | Operations |
|------|-------|------------|
| Flux | sources, Kustomization, HelmRelease, image automation, Receiver, Alert, Provider | Reconcile, reconcile with its source, suspend, resume; a HelmRelease also resets its retries or forces a release |
| Helm | release | Roll back, upgrade, run tests, uninstall |
| Argo CD | Application, ApplicationSet | Refresh, hard refresh, sync, sync and prune, terminate a running sync |
| Argo Rollouts | Rollout, AnalysisRun, Experiment | Promote, promote fully, abort, retry, pause, restart pods, terminate |
| Argo Workflows | Workflow, CronWorkflow | Stop, terminate; suspend and resume the schedule |
| cert-manager | Certificate | Renew now |
| External Secrets | ExternalSecret, ClusterExternalSecret, PushSecret | Refresh or push now |
| KEDA | ScaledObject, ScaledJob | Pause and resume autoscaling |
| Trivy Operator | vulnerability, secret, SBOM, config and RBAC reports | Scan again |
| Kubernetes | CronJob, Deployment | Run now, suspend and resume the schedule; pause and resume a rollout |

Three things are worth knowing before relying on it:

- **A request is not an outcome.** Correlux reports that the controller was
  asked. Whether it worked is in the object's conditions, which is why the
  screen reloads afterwards.
- **GitOps puts things back.** A Kustomization suspended by hand is resumed by
  the next reconciliation of whatever applies it from Git, and the
  confirmation says so.
- **An Argo CD sync from here goes to the Application, not through Argo CD's
  API server.** It uses the application's own sync options and retry policy.
  A sync window that denies manual syncs holds the operation rather than
  refusing it; terminate it from the same list.

None of this needs the tools' CLIs. Helm's release operations are the
exception and are described [below](#helm-flux-and-argo-cd). The contracts
and their limits are in [ADR 35](adr/0035-operations-are-controller-contracts.md).

### Looking without touching

`--read-only`, or `dangerousActions.readOnly: true`, makes the session unable to
change anything: scale, restart, roll back, edit, delete, cordon and every operation behind `O` are refused
with the reason, and so are shells, debug containers and port-forwards, since
each of those can do what a change can. `readOnlyProduction: true` does the
same for the contexts marked `PROD` and leaves the others alone;
`readOnlyContexts` names individual ones. The header says `read-only` next to
the cluster's name, and the palette keeps the entries, disabled, with the
reason beside them.

It is enforced twice. The UI refuses, so the refusal is legible; and every
client Correlux builds for such a context refuses writes at the transport,
before a request leaves the machine, so it is true even of a code path that
forgot to ask ([ADR 28](adr/0028-read-only-contexts.md)). It does not
replace RBAC — the same credentials still write from `kubectl`.

### kubectl, from here

Two things for the moment you want the command rather than the screen.

**The command behind a screen.** `Ctrl+P`, "Copy the equivalent kubectl
command". The dashboard and an application give a `get` of their workloads, a
resource table its list, an object its `get -o yaml`, and the log view one
`logs` per container with the switches you have on:

```
kubectl --context prod-eu logs payments-7d8f-0 -n payments -c app --previous
```

The context is always in it, so the command means the same thing in a
colleague's shell as it did on your screen.

**A prompt.** `:` opens one in the session's cluster and namespace:

```
kubectl · prod-eu
kubectl --context prod-eu get pods -n payments -l app=api

❯ get pods -l app=api
```

- `Tab` completes with kubectl's own candidates: verbs, kinds, flags, and the
  names in the namespace the command will run in. `Tab` again walks them.
- `↑` and `↓` recall what you ran in this session.
- The line above the input is the command exactly as it will run. Type `-n`
  or `-A` yourself and the session's namespace is not added.
- A command that reads runs at once. Its output opens as a report you can
  scroll, filter and copy; `Esc` returns to where you were.
- A command that may change the cluster asks first, on the same confirmation
  as every other change, and in production you type the cluster's name. A
  read-only context runs reads and refuses the rest.
- It is not a shell: no pipes, no `$VARIABLES`. `--context`, `--kubeconfig`
  and `kubectl config` are refused, because the session has chosen its cluster
  and Correlux never rewrites your kubeconfig. Commands that keep the terminal
  (`exec -it`, `edit`, `port-forward`, `logs -f`, `-w`) are declined; use `x`,
  `e`, the port-forward command and `l` then `f` instead.

The prompt needs `kubectl` on your `PATH`; nothing else in Correlux does
([ADR 36](adr/0036-kubectl-prompt-and-named-kubeconfig.md)).

### Several clusters at once

`F` opens the fleet: every cluster you chose, read in parallel, with what is
broken in each of them.

You choose them on screen. `e` in the fleet lists every context in your
kubeconfig with a box beside it — `Tab` picks one, `Ctrl+T` takes all of them
or gives them all back, `Enter` saves:

```
╭──────────────────────────────────────────────────────────────────────╮
│ Clusters in the fleet                                                │
│ ❯ Filter clusters…                                                   │
│   [x] PROD prod-eu  https://api.prod-eu.example.com                  │
│ ▸ [x] PROD prod-us  https://api.prod-us.example.com                  │
│   [ ] staging  https://api.staging.example.com                active │
│                                                                      │
│ Tab pick   Ctrl+T all   Enter save   Esc cancel   • 2 of 3 chosen    │
╰──────────────────────────────────────────────────────────────────────╯
```

Saving writes the choice to your configuration file so it is still there
tomorrow, and only the fleet keys in it are touched: everything else you wrote,
in the order you wrote it and with the comments explaining it, comes back
exactly as it was. Nothing is contacted until you open the fleet.

```
Fleet
3 clusters   1 unreachable   5 applications across 2 of 3   3 not healthy   1 of 7 nodes not ready, 1 cordoned

CLUSTERS
  CLUSTER        STATE        APPLICATIONS  DETAIL
  staging        connected    2             1 degraded, 1 cordoned
  prod-eu  PROD  connected    3             1 down, 1 of 4 nodes not ready
  sandbox        unreachable  —             connection refused

NODES
  CLUSTER        NODE     STATE      DETAIL
  prod-eu  PROD  node-2   not ready  Kubelet stopped posting node status.
  staging        node-7   cordoned   no new pods will be placed here

WHAT IS BROKEN
  APPLICATION  CLUSTER        NAMESPACE  HEALTH    PODS  DETAIL
  payments     prod-eu  PROD  shop       down      0/3   3 CrashLoopBackOff
  payments     staging        shop       degraded  2/3   1 ImagePullBackOff
```

When the same application runs different versions in different clusters, the
fleet says so — the question no single cluster can answer, which region the
rollout did not reach:

```
VERSION DRIFT
  APPLICATION  NAMESPACE  VERSIONS
  checkout     shop       1.9 in prod-ap, prod-eu · 1.8 in prod-us
```

The version is the application's version label, or the image tag its pods run.
An instance in the middle of a rollout is left out, because it is about to
stop being true. A broken piece of a cluster's platform leads its line with
what it is — `[ingress] 0 of 2 pods ready` — so it does not read like one
team's frontend.

Everything unusual is on that one screen, not only what has failed: a node that
is merely cordoned is named too, because it is the reason a rollout will not
land there, and a kind Correlux was not allowed to read is counted rather than
passed over in silence.

It covers the contexts of the selected fleet group and nothing else — Correlux
never discovers on its own that opening it authenticated against every
production cluster you hold credentials for. Adding all of them is a command you
run, for one session.

Groups are named sets of contexts, which is how production, staging, a region or
a team stay apart without authenticating against anything outside the one you
opened. `New fleet group…` in the command palette asks for a name and then for
its clusters; `Delete fleet group …` removes the grouping and leaves the
clusters alone. What that writes is plain enough to edit by hand if you would
rather:

```yaml
fleetGroups:
  - name: production
    contexts: [prod-eu, prod-us]
  - name: non-prod
    contexts: [staging, dev]
```

`Open fleet group …` in the command palette switches between them. Switching
cancels the reads in flight and never carries a session-only addition into the
next group, so a cluster you added by hand to one group cannot appear in
another.

`Ctrl+O` in the fleet scopes it to a few namespaces, **in every cluster at
once** — the same key that switches namespace inside one cluster, asked of many:

```
╭──────────────────────────────────────────────────────────────────────╮
│ Namespaces in production                                             │
│ ❯ Filter namespaces…                                                 │
│ ▸ [x] payments                                                       │
│   [x] checkout                                                       │
│   [ ] kube-system                                                    │
│                                                                      │
│ Tab pick   Ctrl+T clear   Enter save   Esc cancel   • 2 namespaces   │
╰──────────────────────────────────────────────────────────────────────╯
```

No ticks means every namespace, which is what the fleet does until you say
otherwise, and `Ctrl+T` is the way back to it. The list offers the namespaces
the fleet has already answered with and the ones your own cluster knows about —
nothing is listed behind your back — and a namespace nobody has mentioned yet
can be typed in.

Those namespaces are what each cluster is **asked** for, one request per
namespace, rather than a cluster-wide read filtered afterwards. It is less to
fetch, and it is the only version that works at all for an account that may not
read the whole cluster: a team scoped to two namespaces in twelve clusters gets
an overview instead of twelve refusals. A cluster that denies one of them says
so and still reports the others.

Every number then says what it covers — `3 clusters   in payments, checkout   5
applications` — and an empty screen reads `nothing is broken in payments,
checkout` rather than claiming nothing is broken anywhere. The scope belongs to
the group and is saved with it, so it is still there tomorrow:

```yaml
fleetNamespaces: [payments, checkout] # the plain `fleet:` list

fleetGroups:
  - name: production
    contexts: [prod-eu, prod-us]
    namespaces: [payments, checkout]
```

`Ctrl+B` honours it too: a kind browsed across the fleet is listed in those
namespaces, and a cluster-scoped kind — nodes, say — is still read whole,
because there is no namespace for it to be narrowed to.

A plain `fleet:` list still works, and is offered as the group named `default`:
a configuration written before groups existed opens on exactly the clusters it
always did, and stays reachable from the palette when named groups sit beside
it.

From the overview, `Ctrl+B` browses **one resource kind across every cluster** —
pods, deployments, or a custom resource — as one table:

```
Fleet → Deployment → 69 deployments   from 3 of 4 clusters   not listed in prod-ap: connection refused
CLUSTER             NAMESPACE          NAME     READY  UP-TO-DATE  AVAILABLE  AGE
kind-correlux-test  kube-system        coredns  2/2    2           2          3h59m
kind-correlux-test  correlux-load-000  app-00   0/3    3           0          3h18m
```

The columns are the API server's own, merged by name: a cluster running an older
version of a CRD contributes what it has and leaves the rest empty, and no cell
ever lands under the wrong heading. A cluster that does not serve the kind is
named with the reason. `Enter` opens that object, in its cluster.

The overview is **read-only**. Enter leaves it for the cluster the row is about,
which is what keeps every action unambiguous: either you are looking at the
fleet, or you are inside one cluster acting on it
([ADR 19](adr/0019-fleet-overview.md)). Totals never cover a cluster that
did not answer, and the timer does not refresh this screen — `Ctrl+R` does, when
you decide the cost is worth paying.

### Helm, Flux and Argo CD

Correlux recognises delivery ownership from workload labels and annotations.
Open the **Delivered by** row to inspect the Helm release, Flux object, or Argo
CD Application that manages the application.

**Helm:** `Ctrl+P` → `Helm: browse releases` lists releases in the active scope,
including failed and pending releases. Open a release for its status, chart,
revision history, supplied/computed values, manifests, hooks, notes, and links
to the live objects named in its stored manifest. History entries open the
selected revision; stored manifests describe that revision, not current state.
Lists are paged and history shows up to 256 retained revisions.

`O` on a release, or its palette entries, offers upgrade with a chart reference (reviewing current values in your
editor, then confirming the diff), rollback to a specified revision, chart tests, and uninstall. Every
operation previews its consequences and cluster through the existing action
gate. A Flux controller can restore its desired state after a direct Helm
operation; prefer changing the managing HelmRelease's source.

These Helm workflows require an installed Helm CLI. It receives an isolated
copy of Correlux's selected context and never changes your kubeconfig. Existing
Kubernetes functionality and Flux inspection do not require additional binaries.

**Flux:** palette commands browse the installed source, Kustomization,
HelmRelease, image automation, and notification resource kinds, including in
the fleet resource browser. Object details show reconciliation settings,
reported revisions, artifacts, Helm history and controller conditions. Related
links follow sources, dependencies, value references, credentials, health
checks and local managed inventories. Remote-cluster inventories are not
misrepresented as local resources.

`O` offers reconcile, reconcile with its source, suspend and resume for the
kinds whose controller supports them, and for a HelmRelease a retry-counter
reset and a forced install or upgrade
([above](#asking-the-controller-behind-it)). These use guarded,
conflict-detecting patches; controller conditions tell you whether the
requested reconciliation completed.

**Argo CD:** the Application that deploys an application is read like a Flux
object, and WHY reports what it says about the delivery — a sync that failed,
with the controller's message; a `ComparisonError`, meaning Git is not being
applied at all; resources it expects that do not exist; and `OutOfSync`, with
whether automated sync is on and so whether it will resolve by itself. Its
health roll-up is deliberately not repeated: Argo CD computes it from the same
pods the other rules already explain. Argo CD is recognised by its tracking-id
annotation, its instance label or annotation, including Applications outside
its own namespace — and, for the label tracking that was its default until
version 3, by the Application itself: one named like the workloads' instance
label and deploying to their namespace. **Argo Rollouts** are workloads like Deployments: replica
counts, a canary waiting for promotion shown as paused, an aborted one quoted
as the controller wrote it.

**Gateway API:** HTTPRoutes and GRPCRoutes belong to the application whose
Service they route to, next to its Ingresses. A route its Gateway did not
accept — no listener allows the namespace, a backend reference does not
resolve — is a finding with the Gateway's own reason, because such a route
serves nothing however healthy the pods behind it are. A cluster without the
Gateway API is asked once and not again.

Argo CD ownership navigation continues to use the generic object inspector;
`O` on an Application refreshes or syncs it, and on a Rollout promotes or
aborts it.
See [ADR 24](adr/0024-helm-and-flux-operations.md) and
[ADR 35](adr/0035-operations-are-controller-contracts.md) for boundaries and rationale.

### Troubleshooting sessions

From `Ctrl+P`, choose **Launch temporary toolbox**, **Check DNS resolution**,
**Check TCP connectivity**, **Check HTTP / TLS connectivity** or **Inspect a
TLS certificate** (subject, issuer, validity dates and whether verification
passes). Select a
namespace when the current view covers all namespaces, enter the destination,
and review the image and creation confirmation. Each probe runs in a new pod;
its policy selection and identity can differ from your application's.

The resulting Job shows progress and failures. Follow its pod to read output
with `l`, or open the toolbox shell with `x`. Completed probe pods remain
readable while retained. **Manage troubleshooting sessions** lists Correlux's
Jobs in the current scope, including failed and finished sessions. Delete a
session's Job with `D` to stop it and remove its dependent pod. Toolboxes have
a 15-minute deadline, probes a 60-second deadline, and finished Jobs/pods are
eligible for automatic cleanup after ten minutes.

On a pod, **Add debug container to this pod** asks for the target container and
image. It shares that pod's network. Refresh until the debug container is
running, then choose its named shell from the palette. The container exits
after 15 minutes, but Kubernetes retains its ephemeral-container entry until
the pod is deleted.

**Check DNS / TCP / HTTP from this pod** and **Inspect a TLS certificate from
this pod** answer the question an incident actually asks: can *this* pod reach
it? The check runs as a short-lived ephemeral container inside the pod, with
its IP, labels and therefore its NetworkPolicies, and its output opens in the
log view as soon as it starts. A check from a new pod cannot tell you that an
egress policy blocks the application; this one can.

With `debug.nodeShell: true`, a Node offers **Open a root shell on this node**:
a privileged pod pinned to that node, in the host's PID and network namespaces,
with the node's filesystem at `/host` (`chroot /host` to use its own tools —
`journalctl -u kubelet`, `crictl ps`, `df -h`). It tolerates every taint,
lives 30 minutes, needs a namespace whose Pod Security admission allows
privileged pods, and is off by default because it is root on that node.

**Port-forward from this pod** takes `local:remote` ports (`0:80` chooses an
available local port). It binds only to `127.0.0.1`. The palette lists each
forward's actual port, original cluster and pod, with a command to stop it.
Forwards end when Correlux exits; switching context never retargets them.

Images can be overridden with approved registry/digest references:

```yaml
debug:
  toolboxImage: busybox:1.37.0
  curlImage: curlimages/curl:8.21.0
  networkImage: nicolaka/netshoot:v0.16
  imagePullSecrets: []
  nodeShell: false # true offers a root shell on a node; off by default
```

For a shared registry mirror or proxy, use `debug.registryMirror` instead of
repeating full references for every default image:

```yaml
airGapped: true
debug:
  registryMirror: registry.internal/dockerhub
  imagePullPolicy: IfNotPresent # Never for images preloaded on every eligible node
  # toolboxImage: registry.internal/approved/toolbox:2 # overrides the mirror
  imagePullSecrets: []
```

Explicit image references take precedence over mirror defaults and remain
unchanged. The mirror preserves repository paths such as `library/busybox`.
The pull policy applies to Jobs and ephemeral containers; the latter retain
the existing pod's pull secrets. See the [air-gapped guide](air-gapped.md)
for exact mappings, offline installation and registry preparation.

Standalone sessions run as non-root Linux containers without a service-account
token or copied application labels/volumes. See [ADR 25](adr/0025-explicit-troubleshooting-sessions.md).

### Connected investigations

Open an object, then use the **Investigate** palette commands:

- **Service routing:** selectors, EndpointSlices, an optional source pod, and
  selecting source-egress/destination-ingress NetworkPolicies. This reads
  configuration; use troubleshooting probes to measure connectivity.
- **Referencing workloads:** find explicit Secret, ConfigMap, PVC and service
  account references in namespace-local Pods, Deployments, StatefulSets,
  DaemonSets, Jobs and CronJobs.
- **Rollout and constraints:** controller state, Deployment ReplicaSet revisions,
  resource quotas, limit ranges, matching disruption budgets/autoscalers and events.
- **Storage:** follow a PVC through its StorageClass, PV and node attachments.
- **Compare configuration:** explicitly select another context and map the target
  namespace/name. Status, identity metadata and known credential fields are excluded.
- **Observed changes and snapshots:** inspect changes read during this session,
  capture a baseline, compare it later, or preview/export a portable snapshot and
  load it in a later session. These are observations, not cluster audit history.

From the fleet view, **Compare loaded fleet applications** compares images,
runtime image IDs, requests/limits and replica counts using the stated
namespace/name matching rule. Missing and partial observations remain visible.
Object references also connect nodes, volume attachments, RBAC bindings, autoscalers
and Gateway API routes. TLS Secrets show public certificate names, issuer, validity
and fingerprint without decoding the private key; trust is not verified.

**Save current investigation** retains navigation, scope and filter in local config.
Reports offer **Export the visible investigation report**, creating a private JSON
file without overwriting existing files. Snapshot previews redact known credential
fields; review custom fields before exporting. Lists are bounded to 200 per kind
and disclose incomplete reads. Session history retains eight observations for each
of 32 objects, with a 64 KiB normalized document limit. See
[ADR 26](adr/0026-bounded-investigation-reports.md) for exact boundaries.

### Keeping up with a rollout

`Ctrl+F` reloads the current screen on a timer until you turn it off, and the
header says `auto 2s` while it does. It is off by default, refetches only what
is on screen, never stacks requests, idles while a menu is open and backs off
when the cluster is unreachable — because polling somebody's production API
server is the user's decision, not a default
([ADR 17](adr/0017-timed-refresh-not-watches.md)).

While a reload is actually in flight the header says `⟳ refreshing`, and stops
saying it the moment the answer lands. A reload the timer starts says nothing
at all unless it runs longer than a moment: an indicator that blinks on every
tick, or that stays up after the work is done, reports the wrong thing about
how long the cluster took.

### Custom resources are not second-class

Correlux asks the API server to render every resource table, using the same
`Table` content type `kubectl get` uses. A CustomResourceDefinition that
declares `additionalPrinterColumns` shows exactly those columns — with the same
`-o wide` behaviour — and Correlux contains no code for it
([ADR 13](adr/0013-server-side-tables.md)).

The same applies when a cluster is half broken: if an aggregated API server is
down, discovery degrades to "sixty kinds, one group unavailable" instead of
showing nothing.

### Correlux tells you when it is out of date

A new version announces itself once, where the version already is:

```
 prod-eu   •  scope payments  •  ✓ connected 1.31.4 12ms      v0.10.0 → v0.11.0
```

The session screen (`Show cluster problems and session details` in the palette)
says the rest — which version, where to get it, or why there is nothing to
report:

```
Environment
  Correlux    v0.10.0 — v0.11.0 is available
  github.com/aronk11/correlux/releases/tag/v0.11.0
```

That is the only thing Correlux ever asks anything but a Kubernetes API server.
Once a day, one unauthenticated GET to the public release feed, five second
timeout, the answer cached beside your config. It sends the version
`correlux version` already prints and nothing else: no identifier, no context
name, no cluster, no counter. A check that fails — a train, a proxy, an
air-gapped bastion — is not a banner; it is one line on the session screen
saying it did not happen, because a check that cannot run must never read as
"up to date".

One line switches it off, and the same screen then says so:

```yaml
update:
  check: false # disable automatic release checks
```

`Check for a newer Correlux` in the palette asks on the spot, whatever the
`update.check` setting says, unless air-gapped mode is enabled. `correlux version` prints what the last
check learned without ever performing one, so it cannot hang in a script.
([ADR 21](adr/0021-update-check.md))

When a newer release is known, the palette offers **Install Correlux vX**, and
`correlux update` does the same from a shell (`--check` only reports). Both
always ask first — there is deliberately no `--yes` — and then:

- leave a copy that Homebrew, krew or a system package installed to that tool,
  and print the command to run instead (`brew upgrade correlux`,
  `kubectl krew upgrade correlux`, your package manager);
- download the archive for this OS and architecture from the GitHub release and
  refuse it unless it matches `checksums.txt`;
- when `cosign` is on `PATH`, also verify the checksum list's signature against
  this repository's release workflow at exactly that tag, and refuse on failure;
- replace the binary in one rename next to it, so an interrupted update leaves
  the old one in place.

The running session is not restarted; the new version starts next time.
Air-gapped mode disables updates entirely.

### Switching context is session-local

Correlux **never writes to your kubeconfig**. Changing cluster or namespace
inside Correlux affects Correlux only; the `kubectl` in your other terminal
keeps pointing exactly where you left it
([ADR 7](adr/0007-session-local-context-switching.md)).

Because of that, the active context is always on screen, and production contexts
carry a `PROD` badge — in text, not only in colour.

## Configuration

Optional. Correlux runs correctly with no config file.

- Linux/macOS: `~/.config/correlux/config.yaml` (`$XDG_CONFIG_HOME` is honoured)
- Windows: `%APPDATA%\correlux\config.yaml`

```yaml
theme: auto # auto | dark | light — auto follows the terminal's background, and switches with the system's light/dark mode
airGapped: false # true blocks all release checks and public debug-image defaults

startup:
  context: ""
  namespace: ""

# The clusters the fleet overview (F) covers. Empty means no fleet.
fleet: []
# The namespaces it covers, in every one of them. Empty means all of them.
fleetNamespaces: []

refresh:
  auto: false # start with the timed reload running
  every: 500ms # floored at 200ms

update:
  check: true # ask the public release feed for a newer Correlux, once a day

# Your organisation's own label keys, read before the built-in spellings
# (team, owner, environment, env, app.kubernetes.io/part-of, …) on workloads
# and, where a workload has none, on its namespace.
labels:
  application: [] # which label names an application, before app.kubernetes.io/instance
  team: []        # e.g. [acme.io/team]
  environment: [] # e.g. [acme.io/stage]
  system: []

dependencies:
  fromConfigMaps: false # also follow addresses that reach a pod through a ConfigMap

dangerousActions:
  productionConfirmation: true
  # Matched case-insensitively against context name, cluster name and server URL.
  productionPatterns:
    - '(^|[^a-z])(prod|prd|production|live)\d*([^a-z]|$)'
  productionContexts: []
  readOnly: false           # refuse every change in every context (also --read-only)
  readOnlyProduction: false # refuse every change in production contexts
  readOnlyContexts: []      # refuse every change in these contexts

keybindings:
  palette: ctrl+p
  applications: ctrl+a
  fleet: F
  search: "/"
  table.sort: s
  table.wide: w
  why: ctrl+w
  object.yaml: "y"
  object.decode: b
  edit: e
  scale: S
  workload.rollback: U
  exec: x
  kubectl: ":"
  copy: c
  logs: l
  logs.follow: f
  logs.previous: p
  logs.timestamps: t
  context.picker: ctrl+k
  namespace.picker: ctrl+o
  resource.picker: ctrl+b
  refresh: ctrl+r
  refresh.auto: ctrl+f
  help: "?"
  quit: ctrl+c
```

## Accessibility

Information is never carried by colour alone: every state is a glyph *and* a
word (`✓ healthy`, `⚠ degraded`, `✖ down`). `NO_COLOR`, `CLICOLOR=0` and
`TERM=dumb` are honoured, the glyph set falls back to ASCII when the terminal
cannot do better (or when `CORRELUX_ASCII=1` is set), everything is keyboard
reachable, and key bindings are configurable.
See [ADR 9](adr/0009-accessibility-and-terminal-capabilities.md).

## Roadmap

| Phase | Scope | State |
|-------|-------|-------|
| 1 | TUI shell, kubeconfig, cluster/namespace switching, command palette | **done** |
| — | Resource browser for every kind, native and custom | **done** |
| — | kind-based integration and load testing harness | **done** |
| 2 | Application discovery and the application-first dashboard | **done** |
| — | Timed refresh, mouse-wheel scrolling | **done** |
| 3 | Deterministic WHY diagnosis engine | **done** |
| 4 | Object detail, describe and navigation between objects | **done** |
| — | Logs at pod, workload and application level | **done** |
| — | Fleet overview across several clusters, read-only | **done** |
| — | Helm, Flux and Argo CD recognised from what they write | **done** |
| — | Resource usage per namespace, application and node, metrics API optional | **done** |
| — | Exec and clipboard | **done** |
| 5 | Safe mutating actions: scale and edit | **done** |
| — | Further safe actions: delete, restart, cordon | **done** |
| — | What changed: rollout revisions in WHY, rollback, read-only contexts | **done** |
| — | Labels, platform roles and grouping; dependencies between applications | **done** |
| — | Zones and node pools, placement and sizing remarks, what the account may do | **done** |
| — | Argo CD sync state, Argo Rollouts and Gateway API routes | **done** |
| — | Panes that follow the selection, the incident layout and tabs | **done** |
| — | Operations for Flux, Argo, cert-manager, External Secrets, KEDA and Trivy behind one key | **done** |
| 6 | Large-cluster performance work, guided by the benchmarks | planned |
| 7 | Platform polish across macOS, Linux and Windows | planned |

The full product specification is in [SPEC.md](../SPEC.md).
