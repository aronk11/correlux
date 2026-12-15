package operations

import (
	"strings"
	"time"

	"github.com/aronk11/correlux/internal/domain/gitops"
)

// Flux takes two kinds of instruction: spec.suspend, and annotations whose
// value is a token the controller has not seen before. The token is a
// timestamp, as the flux CLI writes it.
const (
	fluxRequestedAt = "reconcile.fluxcd.io/requestedAt"
	fluxForceAt     = "reconcile.fluxcd.io/forceAt"
	fluxResetAt     = "reconcile.fluxcd.io/resetAt"
)

// fluxKind says what one kind's controller honours.
type fluxKind struct {
	// reconcile: the controller watches for the requestedAt annotation.
	reconcile bool
	// suspend: the kind has spec.suspend.
	suspend bool
}

// fluxKinds are the kinds the flux CLI can reconcile, suspend or resume.
// Alert and Provider are configuration the notification controller reads when
// an event arrives: they can be suspended, and there is nothing to reconcile.
var fluxKinds = map[string]fluxKind{
	"GitRepository":         {reconcile: true, suspend: true},
	"OCIRepository":         {reconcile: true, suspend: true},
	"Bucket":                {reconcile: true, suspend: true},
	"HelmRepository":        {reconcile: true, suspend: true},
	"HelmChart":             {reconcile: true, suspend: true},
	"Kustomization":         {reconcile: true, suspend: true},
	"HelmRelease":           {reconcile: true, suspend: true},
	"ImageRepository":       {reconcile: true, suspend: true},
	"ImagePolicy":           {reconcile: true, suspend: true},
	"ImageUpdateAutomation": {reconcile: true, suspend: true},
	"Receiver":              {reconcile: true, suspend: true},
	"Alert":                 {suspend: true},
	"Provider":              {suspend: true},
}

var flux = tool{
	name: "Flux",
	match: func(group, kind string) bool {
		_, known := fluxKinds[kind]
		return known && gitops.Identifies(group+"/", kind)
	},
	operations: fluxOperations,
}

func fluxOperations(doc *document, at time.Time) []Operation {
	kind := fluxKinds[doc.kind]
	// An OCI HelmRepository is a reference other objects read; the source
	// controller does not reconcile it and has nothing to suspend.
	if doc.kind == "HelmRepository" && text(doc.body, "spec", "type") == "oci" {
		return nil
	}
	subject := doc.kind + "/" + doc.name
	if flag(doc.body, "spec", "suspend") {
		return []Operation{{
			ID:        "resume",
			Title:     "Resume reconciliation",
			Effect:    "Flux reconciles this object again and may apply everything that changed in its source while it was suspended.",
			Notes:     []string{fluxParentNote},
			Requested: "Resumed " + subject + "; its conditions report the reconciliation",
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"suspend": false}})},
		}}
	}

	var ops []Operation
	token := stamp(at)
	if kind.reconcile {
		ops = append(ops, Operation{
			ID:        "reconcile",
			Title:     "Reconcile now",
			Effect:    fluxReconcileEffect(doc.kind),
			Requested: "Asked Flux to reconcile " + subject + "; its conditions report the outcome",
			Steps:     []Step{doc.annotate(map[string]any{fluxRequestedAt: token})},
		})
		if sources := fluxSources(doc); len(sources) > 0 {
			steps := make([]Step, 0, len(sources)+1)
			names := make([]string, 0, len(sources))
			for _, source := range sources {
				steps = append(steps, Step{
					Verb:   Patch,
					Target: source,
					Body:   encode(map[string]any{"metadata": map[string]any{"annotations": map[string]any{fluxRequestedAt: token}}}),
				})
				names = append(names, source.Kind+"/"+source.Name)
			}
			steps = append(steps, doc.annotate(map[string]any{fluxRequestedAt: token}))
			ops = append(ops, Operation{
				ID:     "reconcile-source",
				Title:  "Reconcile with its source",
				Effect: "Asks Flux to fetch " + strings.Join(names, " and ") + " again first, then to reconcile this object: the way to pick up a commit or chart version without waiting for the interval.",
				Notes: []string{
					"The requests are sent together rather than one after the other has finished: Flux applies the new revision as soon as the source has it.",
				},
				Requested: "Asked Flux to fetch the source and reconcile " + subject,
				Steps:     steps,
			})
		}
	}
	if doc.kind == "HelmRelease" {
		ops = append(ops,
			Operation{
				ID:        "reset",
				Title:     "Reset failure counters and retry",
				Effect:    "Clears the install and upgrade failure counts and asks for another attempt: for a release that stopped retrying after its retries ran out.",
				Requested: "Reset the retries of " + subject + " and asked Flux to try again",
				Steps:     []Step{doc.annotate(map[string]any{fluxRequestedAt: token, fluxResetAt: token})},
			},
			Operation{
				ID:        "force",
				Title:     "Force an install or upgrade",
				Effect:    "Runs a Helm install or upgrade even though nothing in the release changed. Chart hooks run and workloads may be replaced.",
				Requested: "Asked Flux to force a release of " + subject,
				Danger:    true,
				Steps:     []Step{doc.annotate(map[string]any{fluxRequestedAt: token, fluxForceAt: token})},
			},
		)
	}
	if kind.suspend {
		ops = append(ops, Operation{
			ID:        "suspend",
			Title:     "Suspend reconciliation",
			Effect:    fluxSuspendEffect(doc.kind),
			Notes:     []string{fluxParentNote},
			Requested: "Suspended " + subject + "; Flux leaves it alone until it is resumed",
			Danger:    true,
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"suspend": true}})},
		})
	}
	return ops
}

// fluxParentNote is the thing that surprises people about suspending by hand.
const fluxParentNote = "If another Kustomization applies this object from Git, its next reconciliation puts spec.suspend back to what Git says."

func fluxReconcileEffect(kind string) string {
	switch kind {
	case "Kustomization":
		return "Asks Flux to apply the source's current revision now instead of at the next interval. Managed objects that drifted are put back."
	case "HelmRelease":
		return "Asks Flux to compare the release with its chart and values now, and to install or upgrade if they differ."
	case "ImageRepository":
		return "Asks Flux to scan the registry for tags now."
	case "ImagePolicy":
		return "Asks Flux to evaluate the policy against the scanned tags now."
	case "ImageUpdateAutomation":
		return "Asks Flux to run the image update now; it may commit to Git."
	case "Receiver":
		return "Asks Flux to regenerate the webhook path and report it."
	}
	return "Asks Flux to fetch this source now instead of at the next interval. What depends on it reconciles when a new revision arrives."
}

func fluxSuspendEffect(kind string) string {
	switch kind {
	case "Kustomization", "HelmRelease":
		return "Flux stops applying changes for this object: nothing new from Git or the chart reaches the cluster, and drift is no longer corrected. What is running keeps running."
	case "Alert":
		return "Stops this alert from sending notifications."
	case "Provider":
		return "Stops notifications from being sent through this provider."
	case "Receiver":
		return "Stops this webhook from triggering reconciliations."
	case "ImageUpdateAutomation":
		return "Flux stops committing image updates to Git."
	case "ImageRepository":
		return "Flux stops scanning the registry; image policies keep their last result."
	case "ImagePolicy":
		return "Flux stops evaluating this policy; it keeps the image it selected last."
	}
	return "Flux stops fetching this source. What depends on it keeps the last revision it saw."
}

// fluxSources names what a Kustomization or HelmRelease reads from, in the
// order it has to be fetched: what `--with-source` reconciles first.
//
// Only what the object itself states is followed. A HelmRelease built from a
// chart template has a HelmChart Flux generated for it; its name is taken
// from status, where Flux reports it, never derived.
func fluxSources(doc *document) []Target {
	switch doc.kind {
	case "Kustomization":
		if source, ok := fluxSourceRef(doc, object(doc.body, "spec", "sourceRef"), "GitRepository", "OCIRepository", "Bucket"); ok {
			return []Target{source}
		}
	case "HelmRelease":
		if ref := object(doc.body, "spec", "chartRef"); ref != nil {
			if source, ok := fluxSourceRef(doc, ref, "OCIRepository", "HelmChart"); ok {
				return []Target{source}
			}
			return nil
		}
		var sources []Target
		if source, ok := fluxSourceRef(doc, object(doc.body, "spec", "chart", "spec", "sourceRef"), "HelmRepository", "GitRepository", "Bucket"); ok {
			sources = append(sources, source)
		}
		// "<namespace>/<name>" is the generated HelmChart. The three-part
		// form names an OCIRepository, which chartRef above already covers.
		if parts := strings.Split(text(doc.body, "status", "helmChart"), "/"); len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			sources = append(sources, Target{Resource: gitops.Resource("HelmChart"), Kind: "HelmChart", Namespace: parts[0], Name: parts[1]})
		}
		return sources
	}
	return nil
}

func fluxSourceRef(doc *document, ref map[string]any, kinds ...string) (Target, bool) {
	kind, name := text(ref, "kind"), text(ref, "name")
	allowed := false
	for _, k := range kinds {
		allowed = allowed || k == kind
	}
	if name == "" || !allowed {
		return Target{}, false
	}
	// A reference that names another API group is not one of Flux's sources.
	if api := text(ref, "apiVersion"); api != "" && !gitops.Identifies(api, kind) {
		return Target{}, false
	}
	namespace := text(ref, "namespace")
	if namespace == "" {
		namespace = doc.namespace
	}
	return Target{Resource: gitops.Resource(kind), Kind: kind, Namespace: namespace, Name: name}, true
}
