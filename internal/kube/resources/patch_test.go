package resources

import (
	"context"
	"net/http"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestFluxMergePatchPreservesScopeAndConflicts(t *testing.T) {
	target := Target{GVR: schema.GroupVersionResource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}, Namespaced: true}
	s := newStub(t, `{"apiVersion":"helm.toolkit.fluxcd.io/v2","kind":"HelmRelease","metadata":{"name":"api","namespace":"team","resourceVersion":"43"}}`)
	patch := []byte(`{"metadata":{"resourceVersion":"42","annotations":{"reconcile.fluxcd.io/requestedAt":"token"}}}`)
	obj, err := MergePatch(context.Background(), s.client, target, "team", "api", patch)
	if err != nil {
		t.Fatal(err)
	}
	if s.lastURL != "/apis/helm.toolkit.fluxcd.io/v2/namespaces/team/helmreleases/api" || s.method != "PATCH" || !strings.Contains(s.contentType, "merge-patch") || s.lastBody != string(patch) || obj.ResourceVersion != "43" {
		t.Fatalf("incorrect patch request: %+v", s)
	}
	s.status = http.StatusConflict
	s.body = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Conflict","code":409,"message":"object changed"}`
	if _, err = MergePatch(context.Background(), s.client, target, "team", "api", patch); !apierrors.IsConflict(err) {
		t.Fatalf("conflict was not preserved: %v", err)
	}
}

func TestSubresourcePatchAndCreateAddressTheRightPath(t *testing.T) {
	rollouts := Target{GVR: schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "rollouts"}, Namespaced: true}
	s := newStub(t, `{"apiVersion":"argoproj.io/v1alpha1","kind":"Rollout","metadata":{"name":"api","namespace":"team","resourceVersion":"8"}}`)
	if _, err := MergePatchSubresource(context.Background(), s.client, rollouts, "team", "api", "status", []byte(`{"status":{"abort":true}}`)); err != nil {
		t.Fatal(err)
	}
	if s.lastURL != "/apis/argoproj.io/v1alpha1/namespaces/team/rollouts/api/status" || s.method != "PATCH" {
		t.Fatalf("status patch went to %s %s", s.method, s.lastURL)
	}

	jobs := Target{GVR: schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}, Namespaced: true}
	s = newStub(t, `{"apiVersion":"batch/v1","kind":"Job","metadata":{"name":"report-manual-1","namespace":"team"}}`)
	body := `{"apiVersion":"batch/v1","kind":"Job","metadata":{"name":"report-manual-1"}}`
	obj, err := Create(context.Background(), s.client, jobs, "team", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if s.lastURL != "/apis/batch/v1/namespaces/team/jobs" || s.method != "POST" || s.lastBody != body || obj.Name != "report-manual-1" {
		t.Fatalf("incorrect create request: %+v", s)
	}
}
