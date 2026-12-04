package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/diagnosis"
	"github.com/aronk11/correlux/internal/kube/logs"
	"github.com/aronk11/correlux/internal/ui/async"
)

// The tests here pin what a screen left open for hours has to keep getting
// right: one health everywhere, selections that stay on their object, and
// nothing remembered past the point where it stopped being true.

// downByFinding loads two applications whose pods are all ready and gives the
// first a critical finding, the way a Service with no endpoints does once the
// evidence has been read.
func downByFinding(t *testing.T) *Model {
	t.Helper()
	m := newTestModel(t)
	loadApplicationsInto(m,
		testApplication("web", application.Healthy, 1, 1),
		testApplication("api", application.Healthy, 1, 1),
	)
	m.findings = map[string][]diagnosis.Diagnosis{
		"default/api": {{Rule: "service.noendpoints", Severity: diagnosis.Critical, Problem: "Service/api has no ready endpoints"}},
	}
	return m
}

func TestTheHeaderTheFilterAndTheRowsAgreeAboutHealth(t *testing.T) {
	m := downByFinding(t)
	if got := m.applicationsLabel(); !strings.Contains(got, "1 down") {
		t.Errorf("header = %q above a row marked down", got)
	}
	m.search.SetValue("status=down")
	if got := m.visibleApplications(); len(got) != 1 || got[0].Name != "api" {
		t.Errorf("status=down matched %d applications, want the one the screen shows as down", len(got))
	}
	m.search.SetValue("status=healthy")
	if got := m.visibleApplications(); len(got) != 1 || got[0].Name != "web" {
		t.Errorf("status=healthy must not match a row drawn as down: %d matches", len(got))
	}
}

func TestWorstFirstCountsWhatTheFindingsSay(t *testing.T) {
	m := downByFinding(t)
	apps := m.applications()
	m.worstFirst(apps)
	if apps[0].Name != "api" {
		t.Errorf("order = %s, %s: the application shown as down belongs on top", apps[0].Name, apps[1].Name)
	}
}

func TestAnOpenObjectIsReloadedOnTheTimer(t *testing.T) {
	m := newTestModel(t)
	m.view = viewObject
	m.objectTarget = objectRef{Kind: "Deployment", Name: "api", Namespace: "default", Resource: "deployments.apps"}
	if cmds := m.autoReload(); len(cmds) != 1 {
		t.Fatalf("an object nobody has read yet is due: %d commands", len(cmds))
	}
	m.objectLoading = true
	if cmds := m.autoReload(); len(cmds) != 0 {
		t.Error("a read in flight is not stacked on")
	}
}

func TestAReadInFlightDoesNotStarveTheOtherReadsOfItsPane(t *testing.T) {
	m := newTestModel(t)
	loadApplicationsInto(m, testApplication("api", application.Healthy, 1, 1))
	m.view = viewWhy
	m.appsLoading = true // the dashboard in the pane beside it just asked
	if cmds := m.autoReload(); len(cmds) != 1 {
		t.Errorf("the explanation must still reload its evidence: %d commands", len(cmds))
	}
}

func TestLeavingAScreenClearsItsInFlightMarker(t *testing.T) {
	m := newTestModel(t)
	loadApplicationsInto(m, testApplication("api", application.Healthy, 1, 1))
	m.view = viewTable
	m.tableLoading = true
	m.cancelTable = func() {}
	m.backToApplications()
	if m.tableLoading {
		t.Error("a table that was reset is not loading: the header would say 'refreshing' for good")
	}
}

func TestEachLogStartsCleanOfTheLastOnesState(t *testing.T) {
	m := newTestModel(t)
	m.logPrevious = true
	m.logFailed = []string{"payments-7d8f-0"}
	m.openLogsFor([]logs.Source{{Namespace: "default", Pod: "web-0"}}, "Logs of web")
	if m.logPrevious || len(m.logFailed) != 0 {
		t.Errorf("previous=%v failed=%v carried onto another pod's log", m.logPrevious, m.logFailed)
	}
}

func TestTheSelectionInsideAnApplicationStaysOnItsObject(t *testing.T) {
	m := newTestModel(t)
	loadApplicationsInto(m, testApplication("api", application.Healthy, 3, 3))
	m.openApplication("api")
	_, targets := m.applicationView()
	want := -1
	for i := range targets {
		if targets[i].Kind == "Pod" && targets[i].Name == "api-7d8f-1" {
			want = i
		}
	}
	if want < 0 {
		t.Fatalf("no pod row to select in %+v", targets)
	}
	m.detailPort.Cursor = want

	// The pod above it goes away.
	next := testApplication("api", application.Healthy, 3, 3)
	next.Pods = next.Pods[1:]
	loadApplicationsInto(m, next)

	got, ok := m.detailTarget()
	if !ok || got.Name != "api-7d8f-1" {
		t.Errorf("selection is now on %+v: logs, Enter and delete would hit a pod nobody picked", got)
	}
}

func TestComingBackFromAnApplicationKeepsTheDashboardsFilter(t *testing.T) {
	m := newTestModel(t)
	loadApplicationsInto(m,
		testApplication("api", application.Healthy, 1, 1),
		testApplication("web", application.Healthy, 1, 1),
	)
	m.search.SetValue("web")
	m.openApplication("web")
	m.backToApplications()
	if m.query() != "web" {
		t.Errorf("filter = %q: it was the dashboard's own, and going back must not clear it", m.query())
	}
}

func TestAnotherApplicationDoesNotInheritAPlaceSavedInTheLast(t *testing.T) {
	m := newTestModel(t)
	loadApplicationsInto(m,
		testApplication("big", application.Healthy, 5, 5),
		testApplication("small", application.Healthy, 1, 1),
	)
	m.openApplication("big")
	m.detailPort.Cursor = 4
	m.backToApplications()
	m.openApplication("small")
	if m.detailPort.Cursor != 0 {
		t.Errorf("cursor = %d inside an application it was never moved in", m.detailPort.Cursor)
	}
}

func TestEvidenceThatCanNoLongerBeReadStopsBeingTrusted(t *testing.T) {
	m := newTestModel(t)
	a := testApplication("api", application.Healthy, 1, 1)
	a.Services[0].Selector = map[string]string{"app": "api"}
	for i := range a.Pods {
		a.Pods[i].Labels = map[string]string{"app": "api"}
	}
	loadApplicationsInto(m, a)
	m.Update(evidenceLoadedMsg{gen: m.evidence.Start(), context: application.Context{
		Endpoints: []application.EndpointSet{{Service: "api", Namespace: "default"}},
	}})
	if m.healthOf(&m.applications()[0]) != application.Down {
		t.Fatalf("a Service with no endpoints behind ready pods is down; findings %+v", m.findings)
	}

	// One failed read: the last good evidence is still believed.
	m.Update(evidenceLoadedMsg{gen: m.evidence.Start(), err: errors.New("timeout")})
	if m.healthOf(&m.applications()[0]) != application.Down {
		t.Error("one timeout must not flip every badge")
	}
	// Reads keep failing and the good evidence is old.
	m.evidenceGoodAt = time.Now().Add(-evidenceTrust - time.Second)
	m.Update(evidenceLoadedMsg{gen: m.evidence.Start(), err: errors.New("forbidden")})
	if m.evidence.State() != async.Failed || m.healthOf(&m.applications()[0]) == application.Down {
		t.Error("endpoints nobody has seen for minutes must not keep an application down")
	}
}

func TestDistrustedEvidenceStaysDistrustedWhileARetryRuns(t *testing.T) {
	m := newTestModel(t)
	a := testApplication("api", application.Healthy, 1, 1)
	a.Services[0].Selector = map[string]string{"app": "api"}
	for i := range a.Pods {
		a.Pods[i].Labels = map[string]string{"app": "api"}
	}
	loadApplicationsInto(m, a)
	m.Update(evidenceLoadedMsg{gen: m.evidence.Start(), context: application.Context{
		Endpoints: []application.EndpointSet{{Service: "api", Namespace: "default"}},
	}})
	loadApplicationsInto(m, a)
	m.evidenceGoodAt = time.Now().Add(-evidenceTrust - time.Second)
	m.Update(evidenceLoadedMsg{gen: m.evidence.Start(), err: errors.New("forbidden")})
	if len(m.recovered) != 0 {
		t.Errorf("evidence that stopped being believed fixed nothing; recovered %v", m.recovered)
	}

	// The next read is in flight: the old endpoints are still not believed.
	m.evidence.Start()
	loadApplicationsInto(m, a)
	if m.healthOf(&m.applications()[0]) == application.Down {
		t.Error("a retry in flight brought back endpoints nobody has seen for minutes")
	}
	m.Update(evidenceLoadedMsg{gen: m.evidence.Generation(), err: errors.New("forbidden")})
	if len(m.recovered) != 0 {
		t.Errorf("a failing retry announced a recovery: %v", m.recovered)
	}
}

func TestASortDoesNotFollowToAnotherKind(t *testing.T) {
	m := newTestModel(t)
	loadCatalogInto(m, testCatalog())
	m.openResource("pods")
	m.tableSort = tableSort{column: "Restarts", desc: true}
	m.openResource("deployments.apps")
	if m.tableSort.active() {
		t.Errorf("sort %+v was chosen on another kind's columns", m.tableSort)
	}
}

func TestEachWorkloadShowsItsOwnVersionWhereOneIsKnown(t *testing.T) {
	m := newTestModel(t)
	a := testApplication("stack", application.Healthy, 1, 1)
	loadApplicationsInto(m, a)
	m.openApplication("stack")
	if out := view(m); strings.Contains(out, "VERSION") {
		t.Errorf("no workload states a version, so there is no column of dashes:\n%s", out)
	}
	a.Workloads[0].Version, a.Workloads[0].VersionLabel = "2.7.1", "1.0.0"
	loadApplicationsInto(m, a)
	if out := view(m); !strings.Contains(out, "VERSION") || !strings.Contains(out, "2.7.1 (label: 1.0.0)") {
		t.Errorf("the workload's version and its differing label belong in its row:\n%s", out)
	}
}
