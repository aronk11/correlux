# 37. Health gives a starting pod its minute, and a workload with nothing ready is down

- Status: accepted
- Date: 2026-12-17
- Amends: [16](0016-application-inference.md)

## Context

The four health states were derived from replica counts alone, and the result
was wrong in both directions.

Too loud: a rolling update creates a surge pod, and for the seconds it spends
in `ContainerCreating` the application was degraded. Every deploy turned its
row yellow, and a Deployment applied ten seconds ago was `down`. The diagnosis
rules already knew better (a pod gets a minute to become ready before it is a
finding), so the badge said "degraded" and WHY said nothing was wrong.

Too quiet: an application of three frontends and one database with no ready
pod was "3 of 4 pods ready", degraded, in the same yellow as a single slow
replica. A rollout the Deployment controller had given up on stayed healthy
for as long as the old pods served.

## Decision

Health is still read from what the API server reports and nothing else. Three
rules are added.

1. **A starting pod is neither ready nor a fault.** A pod that has never
   restarted, is in no state beyond `ContainerCreating` or `PodInitializing`,
   and was created or started less than a minute before the snapshot was read
   is counted as starting. It is not an unready pod and its state is not a
   problem. The grace is the diagnosis engine's `startupGrace`, on purpose.
   With every wanted replica ready the application stays healthy and the
   summary says "1 starting". After the minute the pod counts as before.
2. **Nothing ready yet is "starting", once.** An application at zero ready
   pods whose workload is younger than the grace, or whose pods are all
   starting, is degraded with the summary "starting, 0 of 3 pods ready". It is
   down when the grace has passed.
3. **A serving workload at zero takes the application down, by name.** A
   Deployment, StatefulSet, DaemonSet or Rollout that wants pods, has none
   ready and is past starting makes the application down, and the summary
   names it: "Deployment db has no ready pods; 3 of 4 pods ready overall".
   Jobs and CronJobs are excluded: zero ready pods is their resting state.

A workload whose controller reports the rollout as stalled makes the
application at least degraded, with "rollout stalled" in the summary.

The reference time is the snapshot's `FetchedAt`. Without one, nothing is
excused as new: an age that cannot be told is not a young one.

## Consequences

- A dashboard watched during a deploy stays green unless capacity is actually
  missing, and then says how many pods are still starting.
- An image that takes longer than a minute to pull turns the row yellow, as
  before. The grace is a constant, not a setting, until somebody shows a case
  it is wrong for.
- "Down" now also means "part of it is gone". Sorting worst first puts such an
  application above one with a single unready replica, which is the order an
  on-call engineer wants; an application with an optional component that is
  legitimately broken for long reads as down until that component is scaled
  to zero or removed.
- Health now depends on when the snapshot was read. The rules stay pure: the
  time is an argument, and every case is a test that writes down the objects
  and the clock.
