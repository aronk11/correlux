package operations

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)

func ids(ops []Operation) string {
	out := make([]string, 0, len(ops))
	for i := range ops {
		out = append(out, ops[i].ID)
	}
	return strings.Join(out, ",")
}

func doc(apiVersion, kind, rest string) []byte {
	if rest != "" {
		rest = "," + rest
	}
	return []byte(`{"apiVersion":"` + apiVersion + `","kind":"` + kind + `","metadata":{"name":"api","namespace":"team","uid":"u-1","resourceVersion":"42","generation":3}` + rest + `}`)
}

func find(t *testing.T, raw []byte, id string) Operation {
	t.Helper()
	op, ok := Find(raw, id, now)
	if !ok {
		t.Fatalf("no %q among %q", id, ids(For(raw, now)))
	}
	return op
}

func body(t *testing.T, step Step) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(step.Body, &out); err != nil {
		t.Fatalf("step body is not JSON: %v: %s", err, step.Body)
	}
	return out
}

func TestOperationsDependOnGroupKindAndState(t *testing.T) {
	tests := []struct {
		name, api, kind, rest, want string
	}{
		{"flux helmrelease", "helm.toolkit.fluxcd.io/v2", "HelmRelease", `"spec":{}`, "reconcile,reset,force,suspend"},
		{"flux suspended", "helm.toolkit.fluxcd.io/v2", "HelmRelease", `"spec":{"suspend":true}`, "resume"},
		{"somebody else's HelmRelease", "other.example/v1", "HelmRelease", `"spec":{}`, ""},
		{"flux source", "source.toolkit.fluxcd.io/v1", "GitRepository", `"spec":{}`, "reconcile,suspend"},
		{"flux oci helm repository", "source.toolkit.fluxcd.io/v1", "HelmRepository", `"spec":{"type":"oci"}`, ""},
		{"flux image policy", "image.toolkit.fluxcd.io/v1", "ImagePolicy", `"spec":{}`, "reconcile,suspend"},
		{"flux alert is static", "notification.toolkit.fluxcd.io/v1", "Alert", `"spec":{}`, "suspend"},
		{"flux receiver", "notification.toolkit.fluxcd.io/v1", "Receiver", `"spec":{}`, "reconcile,suspend"},
		{"flux kustomization with source", "kustomize.toolkit.fluxcd.io/v1", "Kustomization", `"spec":{"sourceRef":{"kind":"GitRepository","name":"repo"}}`, "reconcile,reconcile-source,suspend"},
		{"flux kustomization, unknown source kind", "kustomize.toolkit.fluxcd.io/v1", "Kustomization", `"spec":{"sourceRef":{"kind":"ExternalArtifact","name":"x"}}`, "reconcile,suspend"},
		{"argo cd idle", "argoproj.io/v1alpha1", "Application", `"spec":{}`, "refresh,hard-refresh,sync,sync-prune"},
		{"argo cd syncing", "argoproj.io/v1alpha1", "Application", `"operation":{"sync":{}},"status":{"operationState":{"phase":"Running"}}`, "refresh,hard-refresh,terminate"},
		{"argo cd applicationset", "argoproj.io/v1alpha1", "ApplicationSet", "", "refresh"},
		{"rollout idle", "argoproj.io/v1alpha1", "Rollout", `"status":{"currentPodHash":"a","stableRS":"a"}`, "pause,restart"},
		{"rollout waiting at a pause", "argoproj.io/v1alpha1", "Rollout", `"spec":{"strategy":{"canary":{"steps":[{"setWeight":20},{"pause":{}}]}}},"status":{"currentPodHash":"b","stableRS":"a","currentStepIndex":1,"pauseConditions":[{"reason":"CanaryPauseStep"}]}`, "promote,promote-full,abort,pause,restart"},
		{"rollout aborted", "argoproj.io/v1alpha1", "Rollout", `"status":{"abort":true,"currentPodHash":"b","stableRS":"a"}`, "retry,pause,restart"},
		{"rollout paused by hand", "argoproj.io/v1alpha1", "Rollout", `"spec":{"paused":true},"status":{"currentPodHash":"a","stableRS":"a"}`, "promote,restart"},
		{"analysis run finished", "argoproj.io/v1alpha1", "AnalysisRun", `"status":{"phase":"Successful"}`, ""},
		{"analysis run running", "argoproj.io/v1alpha1", "AnalysisRun", `"status":{"phase":"Running"}`, "terminate"},
		{"workflow running", "argoproj.io/v1alpha1", "Workflow", `"status":{"phase":"Running"}`, "stop,terminate"},
		{"workflow done", "argoproj.io/v1alpha1", "Workflow", `"status":{"phase":"Succeeded"}`, ""},
		{"cron workflow", "argoproj.io/v1alpha1", "CronWorkflow", `"spec":{"suspend":true}`, "resume"},
		{"certificate", "cert-manager.io/v1", "Certificate", `"status":{"conditions":[{"type":"Ready","status":"True"}]}`, "renew"},
		{"certificate already issuing", "cert-manager.io/v1", "Certificate", `"status":{"conditions":[{"type":"Issuing","status":"True"}]}`, ""},
		{"external secret", "external-secrets.io/v1", "ExternalSecret", `"spec":{"refreshInterval":"1h"}`, "refresh"},
		{"external secret created once", "external-secrets.io/v1", "ExternalSecret", `"spec":{"refreshPolicy":"CreatedOnce"}`, ""},
		{"external secret without interval, synced", "external-secrets.io/v1", "ExternalSecret", `"spec":{"refreshInterval":"0"},"status":{"syncedResourceVersion":"1-abc"}`, ""},
		{"external secret without interval, never synced", "external-secrets.io/v1", "ExternalSecret", `"spec":{"refreshInterval":"0s"}`, "refresh"},
		{"keda", "keda.sh/v1alpha1", "ScaledObject", "", "pause"},
		{"trivy", "aquasecurity.github.io/v1alpha1", "VulnerabilityReport", "", "rescan"},
		{"trivy infra report is not recreated", "aquasecurity.github.io/v1alpha1", "InfraAssessmentReport", "", ""},
		{"cronjob", "batch/v1", "CronJob", `"spec":{"jobTemplate":{"spec":{"template":{}}}}`, "trigger,suspend"},
		{"cronjob suspended", "batch/v1", "CronJob", `"spec":{"suspend":true,"jobTemplate":{"spec":{"template":{}}}}`, "trigger,resume"},
		{"deployment", "apps/v1", "Deployment", `"spec":{}`, "pause"},
		{"deployment in another group", "example.com/v1", "Deployment", `"spec":{}`, ""},
		{"pod", "v1", "Pod", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := doc(tt.api, tt.kind, tt.rest)
			if got := ids(For(raw, now)); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			group, _, _ := strings.Cut(tt.api, "/")
			if !strings.Contains(tt.api, "/") {
				group = ""
			}
			// Nothing is offered for a kind Supports says nothing about.
			if tt.want != "" && !Supports(group, tt.kind) {
				t.Fatal("operations exist for a kind Supports denies")
			}
		})
	}
}

func TestEveryOperationSaysWhatItDoesAndGuardsTheObjectInHand(t *testing.T) {
	documents := [][]byte{
		doc("helm.toolkit.fluxcd.io/v2", "HelmRelease", `"spec":{"chart":{"spec":{"sourceRef":{"kind":"HelmRepository","name":"charts"}}}},"status":{"helmChart":"flux-system/team-api"}`),
		doc("argoproj.io/v1alpha1", "Application", `"spec":{}`),
		doc("argoproj.io/v1alpha1", "Rollout", `"spec":{"paused":true},"status":{"currentPodHash":"b","stableRS":"a","pauseConditions":[{}]}`),
		doc("cert-manager.io/v1", "Certificate", ""),
		doc("keda.sh/v1alpha1", "ScaledJob", ""),
		doc("external-secrets.io/v1alpha1", "PushSecret", ""),
		doc("batch/v1", "CronJob", `"spec":{"jobTemplate":{"spec":{}}}`),
	}
	for _, raw := range documents {
		for _, op := range For(raw, now) {
			if op.Tool == "" || op.Title == "" || op.Effect == "" || op.Requested == "" || len(op.Steps) == 0 {
				t.Errorf("%s is incomplete: %+v", op.ID, op)
			}
			guarded := false
			for _, step := range op.Steps {
				if step.Verb != Patch || !step.Target.Self() {
					continue
				}
				if !guarded {
					meta, _ := body(t, step)["metadata"].(map[string]any)
					if meta["resourceVersion"] != "42" {
						t.Errorf("%s: the first patch to the object must carry the version it was read at: %s", op.ID, step.Body)
					}
				}
				guarded = true
			}
		}
	}
}

func TestFluxTokensMatchAndSourcesComeFirst(t *testing.T) {
	raw := doc("helm.toolkit.fluxcd.io/v2", "HelmRelease", `"spec":{"values":{"keep":true},"chart":{"spec":{"sourceRef":{"kind":"HelmRepository","name":"charts","namespace":"flux-system"}}}},"status":{"helmChart":"flux-system/team-api"}`)
	for _, id := range []string{"force", "reset"} {
		step := find(t, raw, id).Steps[0]
		annotations := body(t, step)["metadata"].(map[string]any)["annotations"].(map[string]any)
		if annotations[fluxRequestedAt] == "" || annotations[fluxRequestedAt] != annotations["reconcile.fluxcd.io/"+id+"At"] {
			t.Fatalf("%s: the token must equal the request's: %s", id, step.Body)
		}
		if strings.Contains(string(step.Body), "values") {
			t.Fatal("a patch must not carry unrelated spec")
		}
	}

	steps := find(t, raw, "reconcile-source").Steps
	if len(steps) != 3 {
		t.Fatalf("want repository, chart, release; got %d steps", len(steps))
	}
	if steps[0].Target.Resource != "helmrepositories.source.toolkit.fluxcd.io" || steps[0].Target.Namespace != "flux-system" || steps[0].Target.Name != "charts" {
		t.Errorf("first step: %+v", steps[0].Target)
	}
	if steps[1].Target.Kind != "HelmChart" || steps[1].Target.Name != "team-api" || steps[1].Target.Namespace != "flux-system" {
		t.Errorf("the chart is the one Flux reports, not a derived name: %+v", steps[1].Target)
	}
	if !steps[2].Target.Self() {
		t.Error("the release itself is reconciled last")
	}
	// A source in the object's own namespace need not say so.
	ks := doc("kustomize.toolkit.fluxcd.io/v1", "Kustomization", `"spec":{"sourceRef":{"kind":"OCIRepository","name":"manifests"}}`)
	if target := find(t, ks, "reconcile-source").Steps[0].Target; target.Namespace != "team" || target.Kind != "OCIRepository" {
		t.Errorf("source namespace must default to the object's: %+v", target)
	}
}

func TestArgoCDSyncCarriesTheApplicationsOwnPolicy(t *testing.T) {
	raw := doc("argoproj.io/v1alpha1", "Application", `"spec":{"syncPolicy":{"syncOptions":["ServerSideApply=true"],"retry":{"limit":2}}}`)
	operation := body(t, find(t, raw, "sync-prune").Steps[0])["operation"].(map[string]any)
	sync := operation["sync"].(map[string]any)
	if sync["prune"] != true || sync["syncOptions"].([]any)[0] != "ServerSideApply=true" {
		t.Errorf("sync: %v", sync)
	}
	if operation["retry"].(map[string]any)["limit"] != float64(2) {
		t.Errorf("retry policy lost: %v", operation)
	}
	if _, automated := operation["initiatedBy"].(map[string]any)["automated"]; automated {
		t.Error("a sync asked for by hand must not claim to be automated")
	}
	if sync := body(t, find(t, raw, "sync").Steps[0])["operation"].(map[string]any)["sync"].(map[string]any); sync["prune"] != false {
		t.Error("a plain sync must not prune")
	}
	deleting := []byte(strings.Replace(string(raw), `"uid"`, `"deletionTimestamp":"2026-12-15T10:00:00Z","uid"`, 1))
	if got := ids(For(deleting, now)); strings.Contains(got, "sync") {
		t.Errorf("an application being deleted cannot be synced: %s", got)
	}
}

func TestRolloutPromotionFollowsThePlugin(t *testing.T) {
	canary := `"spec":{%s"strategy":{"canary":{"steps":[{"setWeight":20},{"pause":{}},{"setWeight":100}]}}}`
	tests := []struct {
		name, rest, status string
		steps              int
	}{
		{"pause condition", strings.Replace(canary, "%s", "", 1) + `,"status":{"currentPodHash":"b","stableRS":"a","currentStepIndex":1,"pauseConditions":[{}]}`,
			`{"pauseConditions":null}`, 1},
		{"between steps", strings.Replace(canary, "%s", "", 1) + `,"status":{"currentPodHash":"b","stableRS":"a","currentStepIndex":1}`,
			`{"currentStepIndex":2,"pauseConditions":null}`, 1},
		{"inconclusive analysis", strings.Replace(canary, "%s", "", 1) + `,"status":{"currentPodHash":"b","stableRS":"a","currentStepIndex":1,"controllerPause":true,"pauseConditions":[{}],"canary":{"currentStepAnalysisRunStatus":{"status":"Inconclusive"}}}`,
			`{"controllerPause":false,"currentStepIndex":2,"pauseConditions":null}`, 1},
		{"also paused by hand", strings.Replace(canary, "%s", `"paused":true,`, 1) + `,"status":{"currentPodHash":"b","stableRS":"a","currentStepIndex":1,"pauseConditions":[{}]}`,
			`{"pauseConditions":null}`, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			op := find(t, doc("argoproj.io/v1alpha1", "Rollout", tt.rest), "promote")
			if len(op.Steps) != tt.steps || op.Steps[0].Subresource != "status" {
				t.Fatalf("steps: %+v", op.Steps)
			}
			status, _ := json.Marshal(body(t, op.Steps[0])["status"])
			if string(status) != tt.status {
				t.Errorf("status patch %s, want %s", status, tt.status)
			}
			if tt.steps == 2 && (op.Steps[1].Subresource != "" || string(op.Steps[1].Body) != `{"spec":{"paused":false}}`) {
				t.Errorf("the unpause goes to the object itself, unguarded: %+v", op.Steps[1])
			}
		})
	}
	abort := find(t, doc("argoproj.io/v1alpha1", "Rollout", `"status":{"currentPodHash":"b","stableRS":"a"}`), "abort")
	if abort.Steps[0].Subresource != "status" || !abort.Danger {
		t.Errorf("abort: %+v", abort)
	}
}

func TestCertificateRenewalKeepsTheOtherConditions(t *testing.T) {
	raw := doc("cert-manager.io/v1", "Certificate", `"status":{"conditions":[{"type":"Ready","status":"True","reason":"Ready"},{"type":"Issuing","status":"False","reason":"Failed"}]}`)
	step := find(t, raw, "renew").Steps[0]
	if step.Subresource != "status" {
		t.Fatal("cert-manager reads the request from status")
	}
	conditions := body(t, step)["status"].(map[string]any)["conditions"].([]any)
	if len(conditions) != 2 {
		t.Fatalf("want Ready kept and one Issuing, got %v", conditions)
	}
	issuing := conditions[1].(map[string]any)
	if conditions[0].(map[string]any)["type"] != "Ready" || issuing["status"] != "True" || issuing["reason"] != "ManuallyTriggered" ||
		issuing["observedGeneration"] != float64(3) || issuing["lastTransitionTime"] != "2026-12-15T10:30:00Z" {
		t.Errorf("conditions: %v", conditions)
	}
}

func TestKedaPauseAndResume(t *testing.T) {
	for _, tt := range []struct{ annotations, want string }{
		{`"autoscaling.keda.sh/paused":"true"`, "resume"},
		{`"autoscaling.keda.sh/paused":"yes please"`, "resume"},
		{`"autoscaling.keda.sh/paused":"false"`, "pause"},
		{`"autoscaling.keda.sh/paused-replicas":"0"`, "resume"},
	} {
		raw := []byte(`{"apiVersion":"keda.sh/v1alpha1","kind":"ScaledObject","metadata":{"name":"api","namespace":"team","resourceVersion":"42","annotations":{` + tt.annotations + `}}}`)
		if got := ids(For(raw, now)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.annotations, got, tt.want)
		}
		if tt.want == "resume" {
			annotations := body(t, find(t, raw, "resume").Steps[0])["metadata"].(map[string]any)["annotations"].(map[string]any)
			for _, key := range []string{kedaPaused, kedaPausedReplicas} {
				if value, present := annotations[key]; !present || value != nil {
					t.Errorf("resume must remove %s: %v", key, annotations)
				}
			}
		}
	}
}

func TestCronJobRunsNowTheWayKubectlDoes(t *testing.T) {
	long := strings.Repeat("n", 60)
	raw := []byte(`{"apiVersion":"batch/v1","kind":"CronJob","metadata":{"name":"` + long + `","namespace":"team","uid":"u-1","resourceVersion":"42"},"spec":{"jobTemplate":{"metadata":{"labels":{"app":"report"},"annotations":{"team":"data"}},"spec":{"backoffLimit":1}}}}`)
	step := find(t, raw, "trigger").Steps[0]
	if step.Verb != Create || step.Target.Resource != "jobs.batch" || step.Target.Namespace != "team" {
		t.Fatalf("step: %+v", step)
	}
	job := body(t, step)
	meta := job["metadata"].(map[string]any)
	name := meta["name"].(string)
	if len(name) > 63 || !strings.HasSuffix(name, "-manual-"+"1797330600") {
		t.Errorf("job name %q", name)
	}
	owner := meta["ownerReferences"].([]any)[0].(map[string]any)
	if owner["uid"] != "u-1" || owner["kind"] != "CronJob" || owner["controller"] != true {
		t.Errorf("owner: %v", owner)
	}
	annotations := meta["annotations"].(map[string]any)
	if annotations["cronjob.kubernetes.io/instantiate"] != "manual" || annotations["team"] != "data" {
		t.Errorf("annotations: %v", annotations)
	}
	if meta["labels"].(map[string]any)["app"] != "report" || job["spec"].(map[string]any)["backoffLimit"] != float64(1) {
		t.Errorf("job: %v", job)
	}
}

func TestTrivyRescanDeletesExactlyTheReportRead(t *testing.T) {
	step := find(t, doc("aquasecurity.github.io/v1alpha1", "ConfigAuditReport", ""), "rescan").Steps[0]
	if step.Verb != Delete || step.UID != "u-1" || !step.Target.Self() {
		t.Errorf("step: %+v", step)
	}
}

func TestOddDocumentsOfferNothingAndDoNotPanic(t *testing.T) {
	for _, raw := range []string{
		``, `[]`, `{"kind":"HelmRelease"}`,
		`{"apiVersion":"argoproj.io/v1alpha1","kind":"Rollout","spec":"nope","status":[1,2]}`,
		`{"apiVersion":"cert-manager.io/v1","kind":"Certificate","status":{"conditions":"x"}}`,
		`{"apiVersion":"batch/v1","kind":"CronJob","spec":{"jobTemplate":7}}`,
		`{"apiVersion":"helm.toolkit.fluxcd.io/v2","kind":"HelmRelease","spec":{"chart":[]},"status":{"helmChart":"a/b/c"}}`,
	} {
		_ = For([]byte(raw), now)
	}
}
