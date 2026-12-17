package application

import (
	"testing"
	"time"
)

func app(workloads []Workload, pods ...Pod) Application {
	a := Application{Name: "api", Namespace: "payments", Workloads: workloads, Pods: pods}
	a.evaluate(time.Time{})
	return a
}

func replicaSet(desired, ready int32) []Workload {
	return []Workload{{
		Meta:       Meta{Kind: "Deployment", Name: "api"},
		Desired:    desired,
		Ready:      ready,
		Replicated: true,
	}}
}

func pod(ready bool, phase, reason string, restarts int32) Pod {
	return Pod{Meta: Meta{Kind: "Pod", Name: "api-0"}, Phase: phase, Ready: ready, Reason: reason, Restarts: restarts}
}

func TestHealthFollowsTheReplicaCounts(t *testing.T) {
	cases := []struct {
		name    string
		app     Application
		want    Health
		summary string
	}{
		{
			name:    "every replica ready",
			app:     app(replicaSet(3, 3), pod(true, "Running", "", 0), pod(true, "Running", "", 0), pod(true, "Running", "", 0)),
			want:    Healthy,
			summary: "3 of 3 pods ready",
		},
		{
			name:    "one replica missing",
			app:     app(replicaSet(3, 2), pod(true, "Running", "", 0), pod(true, "Running", "", 0), pod(false, "Pending", "CrashLoopBackOff", 7)),
			want:    Degraded,
			summary: "2 of 3 pods ready",
		},
		{
			name:    "nothing ready",
			app:     app(replicaSet(3, 0), pod(false, "Pending", "ImagePullBackOff", 0)),
			want:    Down,
			summary: "0 of 3 pods ready",
		},
		{
			name:    "scaled to zero on purpose",
			app:     app(replicaSet(0, 0)),
			want:    Unknown,
			summary: "scaled to zero",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.app.Health != tc.want {
				t.Errorf("health = %v, want %v", tc.app.Health, tc.want)
			}
			if tc.app.Summary != tc.summary {
				t.Errorf("summary = %q, want %q", tc.app.Summary, tc.summary)
			}
		})
	}
}

func TestAWorkloadThatLooksCompleteButHasAnUnreadyPodSaysSo(t *testing.T) {
	// The Deployment's status claims both replicas are ready; one pod says
	// otherwise. Reporting "2 of 2 pods ready" next to a degraded badge would
	// look like Correlux contradicting itself.
	a := app(replicaSet(2, 2), pod(true, "Running", "", 0), pod(false, "Running", "", 0))

	if a.Health != Degraded {
		t.Errorf("a pod that is not ready is a degraded application, got %v", a.Health)
	}
	if a.Summary != "2 of 2 desired replicas ready; 1 rollout pod not ready" {
		t.Errorf("summary = %q, want the contradiction stated", a.Summary)
	}
}

func TestAPausedRolloutIsNotedButNotAFault(t *testing.T) {
	workloads := replicaSet(2, 2)
	workloads[0].Paused = true
	a := app(workloads, pod(true, "Running", "", 0), pod(true, "Running", "", 0))

	if a.Health != Healthy {
		t.Errorf("a paused rollout whose replicas are all ready is still healthy, got %v", a.Health)
	}
	if a.Summary != "2 of 2 pods ready, rollout paused" {
		t.Errorf("the pause must be stated, got %q", a.Summary)
	}
}

func TestCompletedJobPodsAreNotCountedAsUnready(t *testing.T) {
	a := app([]Workload{{Meta: Meta{Kind: "CronJob", Name: "billing"}}},
		pod(false, "Succeeded", "", 0))

	if a.Health == Degraded || a.Health == Down {
		t.Errorf("a finished job is not a broken application, got %v", a.Health)
	}
}

func TestACronJobBetweenRunsIsNotScaledToZero(t *testing.T) {
	a := app([]Workload{{Meta: Meta{Kind: "CronJob", Name: "billing"}}})

	if a.Summary != "no pods running" {
		t.Errorf("a CronJob has no replicas to be scaled away, got %q", a.Summary)
	}
}

func TestProblemsAreRankedByHowManyPodsAreInThem(t *testing.T) {
	a := app(replicaSet(4, 1),
		pod(true, "Running", "", 0),
		pod(false, "Pending", "CrashLoopBackOff", 12),
		pod(false, "Pending", "CrashLoopBackOff", 9),
		pod(false, "Pending", "Unschedulable", 0),
	)

	if got := a.ProblemSummary(); got != "2 CrashLoopBackOff, 1 Unschedulable" {
		t.Errorf("problems must be ranked, got %q", got)
	}
	if a.Restarts != 21 {
		t.Errorf("restarts are summed across the application, got %d", a.Restarts)
	}
}

func TestAnEmptyApplicationSaysSoRatherThanClaimingHealth(t *testing.T) {
	a := app(nil)
	if a.Health != Unknown || a.Summary != "nothing running" {
		t.Errorf("an application with no workloads and no pods is unknown, got %v/%q", a.Health, a.Summary)
	}
}

func TestSummariseCountsByHealth(t *testing.T) {
	counts := Summarise([]Application{
		{Health: Healthy}, {Health: Healthy}, {Health: Degraded}, {Health: Down}, {Health: Unknown},
	})
	if counts != (Counts{Total: 5, Healthy: 2, Degraded: 1, Down: 1, Unknown: 1}) {
		t.Errorf("unexpected counts: %+v", counts)
	}
}

var readAt = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

func appAt(workloads []Workload, pods ...Pod) Application {
	a := Application{Name: "shop", Namespace: "shop", Workloads: workloads, Pods: pods}
	a.evaluate(readAt)
	return a
}

func agedDeployment(name string, desired, ready int32, age time.Duration) Workload {
	return Workload{
		Meta:       Meta{Kind: "Deployment", Name: name, Namespace: "shop", CreatedAt: readAt.Add(-age)},
		Desired:    desired,
		Ready:      ready,
		Replicated: true,
		Selector:   map[string]string{"app": name},
	}
}

func podOf(workload string, ready bool, reason string, age time.Duration) Pod {
	return Pod{
		Meta:  Meta{Kind: "Pod", Name: workload + "-x", Namespace: "shop", Labels: map[string]string{"app": workload}, CreatedAt: readAt.Add(-age)},
		Phase: "Running", Ready: ready, Reason: reason,
	}
}

func TestASurgePodOfARolloutDoesNotTurnTheApplicationYellow(t *testing.T) {
	a := appAt([]Workload{agedDeployment("api", 2, 2, 24*time.Hour)},
		podOf("api", true, "", time.Hour), podOf("api", true, "", time.Hour),
		podOf("api", false, "ContainerCreating", 5*time.Second))

	if a.Health != Healthy {
		t.Errorf("every wanted replica is ready and the third pod is five seconds old: %v", a.Health)
	}
	if a.Summary != "2 of 2 pods ready, 1 starting" {
		t.Errorf("the starting pod must still be stated, got %q", a.Summary)
	}
	if got := a.ProblemSummary(); got != "" {
		t.Errorf("creating a container is not a problem, got %q", got)
	}
}

func TestAStartingPodStopsBeingExcusedAfterTheGrace(t *testing.T) {
	a := appAt([]Workload{agedDeployment("api", 2, 2, 24*time.Hour)},
		podOf("api", true, "", time.Hour), podOf("api", true, "", time.Hour),
		podOf("api", false, "ContainerCreating", 5*time.Minute))

	if a.Health != Degraded || a.ProblemSummary() != "1 ContainerCreating" {
		t.Errorf("five minutes of creating a container is worth naming, got %v/%q", a.Health, a.ProblemSummary())
	}
}

func TestAPodThatRestartedIsNotStarting(t *testing.T) {
	crashed := podOf("api", false, "", 10*time.Second)
	crashed.Restarts = 1
	a := appAt([]Workload{agedDeployment("api", 1, 0, 24*time.Hour)}, crashed)

	if a.Health != Down {
		t.Errorf("a pod on its second attempt gets no start-up grace, got %v", a.Health)
	}
}

func TestADeploymentAppliedSecondsAgoIsStartingNotDown(t *testing.T) {
	fresh := appAt([]Workload{agedDeployment("api", 3, 0, 10*time.Second)},
		podOf("api", false, "ContainerCreating", 8*time.Second))
	if fresh.Health != Degraded || fresh.Summary != "starting, 0 of 3 pods ready" {
		t.Errorf("ten seconds old is not an outage, got %v/%q", fresh.Health, fresh.Summary)
	}

	// Recreate strategy: an old Deployment whose pods were all just replaced.
	recreated := appAt([]Workload{agedDeployment("api", 1, 0, 24*time.Hour)},
		podOf("api", false, "PodInitializing", 20*time.Second))
	if recreated.Health != Degraded {
		t.Errorf("pods that were all just created are starting, got %v/%q", recreated.Health, recreated.Summary)
	}

	stuck := appAt([]Workload{agedDeployment("api", 3, 0, 10*time.Minute)},
		podOf("api", false, "", 10*time.Minute))
	if stuck.Health != Down || stuck.Summary != "0 of 3 pods ready" {
		t.Errorf("still at zero after the grace is down, got %v/%q", stuck.Health, stuck.Summary)
	}
}

func TestAWorkloadWithNothingReadyTakesTheApplicationDown(t *testing.T) {
	a := appAt([]Workload{
		agedDeployment("db", 1, 0, 24*time.Hour),
		agedDeployment("web", 3, 3, 24*time.Hour),
	},
		podOf("db", false, "CrashLoopBackOff", time.Hour),
		podOf("web", true, "", time.Hour), podOf("web", true, "", time.Hour), podOf("web", true, "", time.Hour))

	if a.Health != Down {
		t.Errorf("three ready frontends do not make a missing database degraded, got %v", a.Health)
	}
	if a.Summary != "Deployment db has no ready pods; 3 of 4 pods ready overall" {
		t.Errorf("the summary must name the workload, got %q", a.Summary)
	}
}

func TestAWorkloadAtZeroWithNoPodsAtAllIsAnOutage(t *testing.T) {
	// A quota or an admission webhook refusing every pod: the Deployment
	// wants one and there is nothing to call starting.
	a := appAt([]Workload{agedDeployment("db", 1, 0, time.Hour), agedDeployment("web", 1, 1, time.Hour)},
		podOf("web", true, "", time.Hour))
	if a.Health != Down {
		t.Errorf("got %v/%q", a.Health, a.Summary)
	}
}

func TestAJobWithoutAReadyPodIsNotAnOutageOfTheApplication(t *testing.T) {
	migrate := Workload{Meta: Meta{Kind: "Job", Name: "migrate", Namespace: "shop", CreatedAt: readAt.Add(-time.Hour)}}
	a := appAt([]Workload{migrate, agedDeployment("web", 2, 2, time.Hour)},
		podOf("web", true, "", time.Hour), podOf("web", true, "", time.Hour))
	if a.Health != Healthy {
		t.Errorf("got %v/%q", a.Health, a.Summary)
	}
}

func TestAStalledRolloutIsDegradedWhileTheOldPodsStillServe(t *testing.T) {
	w := agedDeployment("api", 2, 2, 24*time.Hour)
	w.Stalled = true
	a := appAt([]Workload{w}, podOf("api", true, "", time.Hour), podOf("api", true, "", time.Hour))

	if a.Health != Degraded || a.Summary != "2 of 2 pods ready, rollout stalled" {
		t.Errorf("the controller gave up on the rollout; that is not healthy, got %v/%q", a.Health, a.Summary)
	}
}

func TestWithoutAReadTimeNothingIsExcusedAsNew(t *testing.T) {
	a := app(replicaSet(1, 0), Pod{Meta: Meta{Kind: "Pod", Name: "api-0"}, Phase: "Pending", Reason: "ContainerCreating"})
	if a.Health != Down {
		t.Errorf("an age that cannot be told is not a young one, got %v", a.Health)
	}
}
