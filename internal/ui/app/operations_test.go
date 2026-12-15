package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/operations"
	kubediscovery "github.com/aronk11/correlux/internal/kube/discovery"
	"github.com/aronk11/correlux/internal/kube/resources"
)

// deliveryCatalog is a cluster with Flux, Argo and a CronJob in it.
func deliveryCatalog() *kubediscovery.Catalog {
	catalog := testCatalog()
	catalog.Resources = append(catalog.Resources,
		resource("kustomize.toolkit.fluxcd.io", "v1", "kustomizations", "Kustomization", true, false, "ks"),
		resource("source.toolkit.fluxcd.io", "v1", "gitrepositories", "GitRepository", true, false),
		resource("helm.toolkit.fluxcd.io", "v2", "helmreleases", "HelmRelease", true, false, "hr"),
		resource("argoproj.io", "v1alpha1", "rollouts", "Rollout", true, false),
		resource("batch", "v1", "cronjobs", "CronJob", true, true, "cj"),
		resource("batch", "v1", "jobs", "Job", true, true),
	)
	return catalog
}

const kustomizationJSON = `{"apiVersion":"kustomize.toolkit.fluxcd.io/v1","kind":"Kustomization","metadata":{"name":"apps","namespace":"flux-system","resourceVersion":"42"},"spec":{"sourceRef":{"kind":"GitRepository","name":"fleet"}}}`

func kustomization() *resources.Object {
	return &resources.Object{Kind: "Kustomization", Name: "apps", Namespace: "flux-system", Raw: []byte(kustomizationJSON)}
}

var kustomizationRef = objectRef{Kind: "Kustomization", Name: "apps", Namespace: "flux-system", Resource: "kustomizations.kustomize.toolkit.fluxcd.io"}

func openKustomization(t *testing.T, m *Model) {
	t.Helper()
	loadCatalogInto(m, deliveryCatalog())
	m.openObject(kustomizationRef)
	loadObjectInto(m, kustomization())
}

func TestTheOperationsKeyListsWhatTheControllerAcceptsAndEndsAtTheGate(t *testing.T) {
	m := newTestModel(t)
	openKustomization(t, m)

	if out := plainView(m); !strings.Contains(out, "Operations") {
		t.Errorf("the key must be advertised where it does something:\n%s", out)
	}
	if cmd := press(t, m, "O"); cmd != nil {
		t.Fatal("listing operations must not send anything")
	}
	if m.overlay != overlayOperations {
		t.Fatalf("overlay = %v, want the operations list", m.overlay)
	}
	out := plainView(m)
	for _, want := range []string{"Flux · Kustomization/apps", "Reconcile now", "Reconcile with its source", "Suspend reconciliation"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list is missing %q:\n%s", want, out)
		}
	}

	typeInto(t, m, "source")
	if cmd := press(t, m, "enter"); cmd != nil {
		t.Fatal("choosing an operation must not run it")
	}
	if m.overlay != overlayConfirm || m.pending == nil {
		t.Fatal("an operation must end at the confirmation")
	}
	lines := strings.Join(m.pending.Lines, "\n")
	for _, want := range []string{"fetch GitRepository/fleet again first", "Kustomization/apps in flux-system", "Asks GitRepository/fleet in flux-system as well."} {
		if !strings.Contains(lines, want) {
			t.Errorf("the confirmation is missing %q:\n%s", want, lines)
		}
	}
	if !strings.Contains(plainView(m), "staging") {
		t.Error("the confirmation must name the cluster")
	}

	m.cancelPending()
	if m.pending != nil {
		t.Fatal("cancelling must drop the operation")
	}
}

func TestOperationsAreInThePaletteByNameOnceTheObjectIsRead(t *testing.T) {
	m := newTestModel(t)
	loadCatalogInto(m, deliveryCatalog())
	m.openObject(kustomizationRef)
	m.rebuildCommands()
	if _, ok := paletteEntry(m, "op.suspend"); ok {
		t.Fatal("an operation was offered before the object's state was read")
	}
	if entry, ok := paletteEntry(m, "cmd.operations"); !ok || !entry.Enabled {
		t.Fatal("the unread object must still lead to its operations")
	}
	loadObjectInto(m, kustomization())

	entry, ok := paletteEntry(m, "op.suspend")
	if !ok || entry.Title != "Flux: suspend reconciliation" {
		t.Fatalf("palette entry: %+v", entry)
	}
	if m.runCommand("op.suspend") != nil {
		t.Fatal("the change ran before consent")
	}
	if m.pending == nil || !m.pending.Danger || !strings.Contains(strings.Join(m.pending.Lines, " "), "drift is no longer corrected") {
		t.Fatalf("missing or wrong confirmation: %+v", m.pending)
	}
}

func TestOperationsOnATableRowReadTheObjectFirst(t *testing.T) {
	m := newTestModel(t)
	loadCatalogInto(m, deliveryCatalog())
	m.openResource("cronjobs.batch")
	m.Update(tableLoadedMsg{gen: m.table.Generation(), table: &resources.Table{
		Columns: []resources.Column{{Name: "Name", Type: "string"}}, Remaining: -1,
		Rows: []resources.Row{{Name: "report", Namespace: "default", Cells: []string{"report"}}},
	}})

	if cmd := press(t, m, "O"); cmd == nil {
		t.Fatal("the document must be read before anything is offered")
	}
	if m.overlay != overlayNone {
		t.Fatal("nothing can be listed before the object's state is known")
	}
	ref, _ := m.targetRef()
	cronJob := &resources.Object{Kind: "CronJob", Name: "report", Raw: []byte(`{"apiVersion":"batch/v1","kind":"CronJob","metadata":{"name":"report","namespace":"default","uid":"u-1","resourceVersion":"7"},"spec":{"suspend":true,"jobTemplate":{"spec":{"template":{}}}}}`)}

	// An answer to an earlier question opens nothing.
	m.Update(operationProbedMsg{gen: m.operationsGen - 1, ref: ref, object: cronJob})
	if m.overlay != overlayNone {
		t.Fatal("a stale document opened the list")
	}
	m.Update(operationProbedMsg{gen: m.operationsGen, ref: ref, object: cronJob})
	out := plainView(m)
	for _, want := range []string{"Kubernetes · CronJob/report", "Run now", "Resume the schedule"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Suspend the schedule") {
		t.Error("a suspended CronJob cannot be suspended")
	}

	press(t, m, "enter")
	if m.pending == nil || !strings.Contains(strings.Join(m.pending.Lines, "\n"), "Creates a Job in default as well.") {
		t.Fatalf("the confirmation must say a Job is created: %+v", m.pending)
	}
}

func TestOperationsFallBackToWhatDeliversTheApplication(t *testing.T) {
	m := newTestModel(t)
	loadCatalogInto(m, deliveryCatalog())
	app := brokenApplication()
	app.Manager = application.Manager{Tool: "Flux", Kind: "Kustomization", Name: "apps", Namespace: "flux-system"}
	loadApplicationsInto(m, app)

	ref, ok := m.operableSubject()
	if !ok || ref != kustomizationRef {
		t.Fatalf("on the dashboard the subject is the application's Kustomization, got %+v", ref)
	}
	if cmd := press(t, m, "O"); cmd == nil {
		t.Fatal("the Kustomization must be read")
	}

	// A kind with nothing to ask says so instead of opening an empty list.
	m2 := newTestModel(t)
	loadCatalogInto(m2, deliveryCatalog())
	loadApplicationsInto(m2, brokenApplication())
	if _, ok := m2.operableSubject(); ok {
		t.Fatal("an application nothing delivers has no operations")
	}
	if out := plainView(m2); strings.Contains(out, "Operations") {
		t.Errorf("the key must not be advertised where it does nothing:\n%s", out)
	}
}

func TestOperationsAreRefusedInAReadOnlySession(t *testing.T) {
	m := newTestModel(t, func(o *Options) { o.Config.Safety.ReadOnly = true })
	openKustomization(t, m)
	press(t, m, "O")
	if m.overlay != overlayNone || m.pending != nil {
		t.Fatal("a read-only session must not list changes")
	}
	if out := plainView(m); !strings.Contains(out, "Read-only") {
		t.Errorf("the refusal must say why:\n%s", out)
	}
	if entry, ok := paletteEntry(m, "op.reconcile"); !ok || entry.Enabled {
		t.Errorf("the palette keeps the entry, disabled: %+v", entry)
	}
}

func TestAnOperationIsNotStartedWhenItsOtherObjectIsNotServed(t *testing.T) {
	m := newTestModel(t)
	catalog := deliveryCatalog()
	kept := catalog.Resources[:0]
	for _, res := range catalog.Resources {
		if res.Kind() != "GitRepository" {
			kept = append(kept, res)
		}
	}
	catalog.Resources = kept
	loadCatalogInto(m, catalog)
	m.openObject(kustomizationRef)
	loadObjectInto(m, kustomization())

	m.confirmOperation(kustomizationRef, []byte(kustomizationJSON), "reconcile-source")
	if m.pending != nil {
		t.Fatal("a confirmation was offered for a request that has nowhere to go")
	}
	if !strings.Contains(plainView(m), "does not serve GitRepository") {
		t.Error("the reason must be given")
	}
}

func TestTheOutcomeOfAnOperationIsReportedAsARequest(t *testing.T) {
	m := newTestModel(t)
	openKustomization(t, m)
	op, _ := operations.Find([]byte(kustomizationJSON), "suspend", time.Now())

	suspended := kustomization()
	suspended.Raw = []byte(strings.Replace(kustomizationJSON, `"spec":{`, `"spec":{"suspend":true,`, 1))
	m.Update(operatedMsg{cluster: m.contextName, ref: kustomizationRef, op: op, object: suspended, accepted: 1})
	if out := plainView(m); !strings.Contains(out, "Suspended Kustomization/apps") {
		t.Errorf("missing outcome:\n%s", out)
	}
	// What is offered follows the object the server returned.
	if _, ok := paletteEntry(m, "op.resume"); !ok {
		t.Error("the suspended object must offer resume without a reload")
	}

	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "kustomizations"}, "apps", errors.New("changed"))
	m.Update(operatedMsg{cluster: m.contextName, ref: kustomizationRef, op: op, err: conflict, failedOn: "Kustomization/apps"})
	if out := plainView(m); !strings.Contains(out, "changed since it was read") {
		t.Errorf("a conflict must be explained:\n%s", out)
	}

	// An answer from a cluster the session has left changes nothing here.
	m.message = ""
	m.Update(operatedMsg{cluster: "somewhere-else", ref: kustomizationRef, op: op})
	if m.message != "" {
		t.Error("an outcome from another cluster was reported")
	}
}

func TestHelmReleaseOperationsAreInTheSameList(t *testing.T) {
	m := newTestModel(t)
	m.view = viewObject
	m.objectTarget = helmRef("api", "team", "history")
	press(t, m, "O")
	if m.overlay != overlayOperations {
		t.Fatalf("overlay = %v", m.overlay)
	}
	out := plainView(m)
	for _, want := range []string{"Helm · Helm release/api", "Roll back to a revision", "Uninstall"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list is missing %q:\n%s", want, out)
		}
	}
	typeInto(t, m, "uninstall")
	press(t, m, "enter")
	if m.pending == nil || !m.pending.Danger || !strings.Contains(strings.Join(m.pending.Lines, " "), "workloads will stop") {
		t.Fatalf("uninstall must reach its confirmation: %+v", m.pending)
	}
}
