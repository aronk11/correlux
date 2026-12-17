package application

import (
	"sort"
	"strings"
	"time"
)

// Health is how an application is doing, as far as the cluster's own status
// fields say. It is deliberately coarse: four states an operator can scan a
// screen for, not a score.
type Health int

const (
	// Unknown means Correlux cannot tell — nothing is running and nothing is
	// meant to be, or the objects that would say were not readable.
	Unknown Health = iota
	// Healthy means every replica the cluster wants is ready and no pod is in
	// a state worth naming.
	Healthy
	// Degraded means it is serving, but not fully: missing replicas, restarting
	// containers, pods that are not ready.
	Degraded
	// Down means nothing is ready although something is meant to be.
	Down
)

// String renders the health as the word shown next to the glyph, so meaning
// never rides on colour alone (SPEC 26).
func (h Health) String() string {
	switch h {
	case Healthy:
		return "healthy"
	case Degraded:
		return "degraded"
	case Down:
		return "down"
	default:
		return "unknown"
	}
}

// severity orders health for "worst first" sorting. Unknown sits above healthy:
// something Correlux cannot vouch for deserves a look before something it can.
// Severity is the same order for callers outside the package: higher is
// worse.
func (h Health) Severity() int { return h.severity() }

func (h Health) severity() int {
	switch h {
	case Down:
		return 3
	case Degraded:
		return 2
	case Unknown:
		return 1
	default:
		return 0
	}
}

// startupGrace is how long a pod may take to become ready before its not being
// ready counts against the application. It is the grace the diagnosis rules
// give the same pod, so the badge and the explanation cannot disagree about
// whether a rollout is a fault.
const startupGrace = time.Minute

// starting reports a pod that is on its way up and has not failed at
// anything: created or started within the grace, never restarted, and in no
// state beyond the ones every pod passes through. Without a reference time
// nothing is starting, because its age cannot be told.
func (p *Pod) starting(now time.Time) bool {
	if now.IsZero() || p.Ready || p.Restarts > 0 {
		return false
	}
	switch p.Reason {
	case "", "ContainerCreating", "PodInitializing":
	default:
		return false
	}
	since := p.CreatedAt
	for i := range p.Containers {
		if p.Containers[i].StartedAt.After(since) {
			since = p.Containers[i].StartedAt
		}
	}
	return !since.IsZero() && now.Sub(since) < startupGrace
}

// serves reports a workload kind that is meant to keep running. A Job at zero
// ready pods is between two states of its work; a Deployment at zero is an
// outage of whatever it serves.
func (w *Workload) serves() bool {
	return w.Replicated && w.Kind != "Job" && w.Kind != "CronJob"
}

// outage reports a serving workload that wants pods and has none ready, and
// is not merely on its way up: it was created longer ago than the grace, and
// its pods are not all still starting.
func (a *Application) outage(w *Workload, now time.Time) bool {
	if !w.serves() || w.Desired <= 0 || w.Ready > 0 || w.Paused {
		return false
	}
	if now.IsZero() {
		return true
	}
	if !w.CreatedAt.IsZero() && now.Sub(w.CreatedAt) < startupGrace {
		return false
	}
	if len(w.Selector) == 0 {
		return true
	}
	own, starting := 0, 0
	for i := range a.Pods {
		p := &a.Pods[i]
		if p.Namespace != w.Namespace || !selects(w.Selector, p.Labels) || p.Terminal() || !p.DeletingSince.IsZero() {
			continue
		}
		own++
		if p.starting(now) {
			starting++
		}
	}
	return own == 0 || starting < own
}

// evaluate derives health, replica counts and pod problems from the objects
// that were grouped into the application. now is when they were read; zero
// means unknown, and then no pod is given the benefit of being new.
//
// The rules are deliberately mechanical. Every one of them is a fact the API
// server reported, never an inference about causes: an application whose pods
// are in CrashLoopBackOff is *degraded because two pods are not ready*, and why
// they crash is a question for the diagnosis engine (SPEC 10).
func (a *Application) evaluate(now time.Time) {
	var desired, ready int32
	replicated := false
	paused, suspended, stalled := 0, 0, 0
	var outages []string

	for i := range a.Workloads {
		w := &a.Workloads[i]
		if w.Paused {
			paused++
		}
		if w.Suspended {
			suspended++
		}
		if w.Stalled {
			stalled++
		}
		if !w.Replicated {
			continue
		}
		replicated = true
		desired += w.Desired
		ready += min32(w.Ready, w.Desired)
		if a.outage(w, now) {
			outages = append(outages, w.Kind+" "+w.Name)
		}
	}

	problems := map[string]int{}
	// Counted as int32 because that is what a replica count is: converting a
	// pod tally into one would be a conversion the compiler cannot vouch for.
	var running, notReady, starting int32
	for i := range a.Pods {
		p := &a.Pods[i]
		a.Restarts += p.Restarts
		if p.Terminal() {
			// A completed Job pod is the successful end of its work, not a pod
			// that failed to become ready.
			continue
		}
		if p.Discarded() && replicated {
			// Evicted, or shut down with its node: the pod is dead for good and
			// its controller has already been asked for another. The replica
			// counts above say whether that one arrived. Counting the corpse as
			// an unready pod kept an application degraded for as long as the
			// garbage collector left it lying there, which can be days.
			a.Leftover++
			continue
		}
		if !p.DeletingSince.IsZero() && replicated {
			// On its way out because something asked it to go: a rollout, a
			// scale-down, a drain. Whether its replacement arrived is what
			// the replica counts say. Counting the leaving pod as an unready
			// one turned every application yellow for the grace period of
			// every rollout. One that never finishes leaving is a finding
			// (stuckTerminating), not a health state.
			continue
		}
		running++
		if p.starting(now) {
			// On its way up, and nothing has gone wrong with it yet. A surge
			// pod creating its container is what every rollout looks like;
			// calling it a problem turned every deploy yellow. Whether
			// capacity is actually missing meanwhile is what the replica
			// counts say.
			starting++
			continue
		}
		if !p.Ready {
			notReady++
		}
		if p.Reason != "" {
			problems[p.Reason]++
		}
	}

	// A workload without a replica count (a CronJob) still has pods, and they
	// are the only thing that can be counted for it.
	if !replicated {
		desired = running
		ready = running - notReady - starting
	}

	a.DesiredPods, a.ReadyPods = desired, ready
	a.Problems = rankProblems(problems)
	failedJob := a.latestJobFailed()
	a.Health, a.Summary = classify(state{
		failedJob:  failedJob,
		desired:    desired,
		ready:      ready,
		replicated: replicated,
		pods:       running,
		notReady:   notReady,
		starting:   starting,
		outages:    outages,
		problems:   len(problems) > 0,
		paused:     paused,
		suspended:  suspended,
		stalled:    stalled,
		workloads:  len(a.Workloads),
	})
}

// state is the evidence classify decides on, named so the rules read as rules.
type state struct {
	desired, ready    int32
	pods, notReady    int32
	problems          bool
	paused, suspended int
	workloads         int
	// starting counts pods on their way up within the grace, which are
	// neither ready nor a fault.
	starting int32
	// outages names the serving workloads that want pods, have none ready
	// and are past starting.
	outages []string
	// stalled counts workloads whose controller gave up on a rollout.
	stalled int
	// failedJob names the most recent Job when the controller gave up on it.
	failedJob string
	// replicated is false when no workload in the application declares a
	// replica count, so "0 of 0" describes a CronJob between runs rather than
	// something that was scaled away.
	replicated bool
}

func classify(s state) (Health, string) {
	// A paused or suspended workload is a deliberate state, not a fault: it
	// changes what the summary says, never what the health says. Colouring
	// every paused-but-fully-ready Deployment as degraded would train users to
	// ignore the colour.
	note := ""
	if s.starting > 0 {
		note = ", " + itoa(int(s.starting)) + " starting"
	}
	if s.stalled > 0 {
		note += ", rollout stalled"
	}
	if s.paused > 0 {
		note += ", rollout paused"
	}
	if s.suspended > 0 {
		note += ", suspended"
	}
	counts := replicaSummary(s.ready, s.desired)

	switch {
	case s.workloads == 0 && s.pods == 0:
		return Unknown, "nothing running"
	case s.failedJob != "" && !s.replicated:
		// The controller's own verdict, and it outlives the pods: a Job past
		// its backoff limit has usually had them cleaned up, and "no pods
		// running" is then the least informative true thing to say about it.
		return Degraded, s.failedJob + note
	case !s.replicated && s.pods == 0:
		return Unknown, "no pods running" + note
	case s.desired == 0 && s.pods == 0:
		// Scaled to zero on purpose. Calling that "down" would cry wolf on
		// every deliberately idle workload in the cluster.
		return Unknown, "scaled to zero"
	case s.desired > 0 && s.ready == 0 && s.startingUp():
		// Nothing is ready, and nothing has had the time to be. A deployment
		// applied ten seconds ago is not an outage; one that is still at zero
		// after the grace is, and the next read says so.
		return Degraded, "starting, " + counts + strings.TrimPrefix(note, ", "+itoa(int(s.starting))+" starting")
	case s.desired > 0 && s.ready == 0:
		return Down, counts + note
	case len(s.outages) > 0:
		// Part of the application is gone although the rest answers. Three
		// ready frontends do not make a shop whose database has no pod
		// degraded: whatever that workload serves is down, and the row has to
		// say which one rather than hide it in "3 of 4".
		return Down, outageSummary(s.outages) + "; " + counts + " overall" + note
	case s.ready < s.desired, s.notReady > 0, s.problems, s.stalled > 0:
		// A workload can report every replica ready while a pod underneath it
		// is not — the controller's status lags, or a node stopped reporting.
		// Saying "3 of 3 pods ready" next to a degraded badge would read as a
		// bug in Correlux rather than a state of the cluster.
		summary := counts
		if s.ready >= s.desired && s.notReady > 0 {
			summary = itoa(int(s.ready)) + " of " + itoa(int(s.desired)) + " desired replicas ready; " +
				itoa(int(s.notReady)) + " rollout" + notReadyPhrase(s.notReady)
		}
		return Degraded, summary + note
	default:
		return Healthy, counts + note
	}
}

// startingUp reports that the only reason nothing is ready is that nothing
// has had time to be: no workload is past its grace at zero, no pod is unready
// beyond it, and none is in a state worth naming.
func (s state) startingUp() bool {
	if len(s.outages) > 0 || s.notReady > 0 || s.problems {
		return false
	}
	// With a replica count, a workload past its grace with no starting pod is
	// in outages already. Without one, something has to actually be starting.
	return s.replicated || s.starting > 0
}

// outageSummary names the workloads with nothing ready: one by name, more by
// the first and a count, because the row has one line.
func outageSummary(names []string) string {
	if len(names) == 1 {
		return names[0] + " has no ready pods"
	}
	return names[0] + " and " + itoa(len(names)-1) + " more have no ready pods"
}

// latestJobFailed reports the newest Job of the application when its
// controller has given up on it, as a sentence.
//
// Only the newest counts. A CronJob keeps its last failed run around for
// reference (failedJobsHistoryLimit), and one bad night three days ago is not
// the state of a job that has succeeded every night since.
func (a *Application) latestJobFailed() string {
	var latest *Workload
	for i := range a.Workloads {
		w := &a.Workloads[i]
		if w.Kind != "Job" || !w.Failed || w.Superseded(a.Workloads) {
			continue
		}
		if latest == nil || w.CreatedAt.After(latest.CreatedAt) {
			latest = w
		}
	}
	if latest == nil {
		return ""
	}
	out := "Job " + latest.Name + " failed"
	if latest.FailedReason != "" {
		out += ": " + latest.FailedReason
	}
	return out
}

// notReadyPhrase completes "…, 2 pods not ready" without a plural slip.
func notReadyPhrase(n int32) string {
	if n == 1 {
		return " pod not ready"
	}
	return " pods not ready"
}

func replicaSummary(ready, desired int32) string {
	return itoa(int(ready)) + " of " + itoa(int(desired)) + " pods ready"
}

// rankProblems orders pod states by how many pods are in them, then by name so
// the dashboard does not reshuffle between two equally common problems.
func rankProblems(counts map[string]int) []Problem {
	if len(counts) == 0 {
		return nil
	}
	out := make([]Problem, 0, len(counts))
	for reason, n := range counts {
		out = append(out, Problem{Reason: reason, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}
