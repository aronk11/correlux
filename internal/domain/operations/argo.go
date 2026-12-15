package operations

import (
	"time"
)

const argoGroup = "argoproj.io"

// Argo CD's API server does the checks a sync deserves and then writes the
// Application's top-level operation field, which is what its controller
// acts on. Writing that field directly is the same request without the
// server's checks, so the ones that can be read from the object are made
// here: no operation in progress, not being deleted.
var argoCD = tool{
	name:       "Argo CD",
	match:      kindsIn(argoGroup, "Application", "ApplicationSet"),
	operations: argoCDOperations,
}

const (
	argoRefresh       = "argocd.argoproj.io/refresh"
	argoAppSetRefresh = "argocd.argoproj.io/application-set-refresh"
)

func argoCDOperations(doc *document, _ time.Time) []Operation {
	subject := doc.kind + "/" + doc.name
	if doc.kind == "ApplicationSet" {
		return []Operation{{
			ID:        "refresh",
			Title:     "Refresh",
			Effect:    "Asks Argo CD to run the generators again now and update the Applications they produce.",
			Requested: "Asked Argo CD to refresh " + subject,
			Steps:     []Step{doc.annotate(map[string]any{argoAppSetRefresh: "true"})},
		}}
	}

	ops := []Operation{
		{
			ID:        "refresh",
			Title:     "Refresh",
			Effect:    "Asks Argo CD to compare the cluster with Git again now. Nothing is applied unless automated sync is on.",
			Requested: "Asked Argo CD to refresh " + subject,
			Steps:     []Step{doc.annotate(map[string]any{argoRefresh: "normal"})},
		},
		{
			ID:        "hard-refresh",
			Title:     "Hard refresh",
			Effect:    "Like a refresh, and the cached manifests are thrown away first: Helm, Kustomize or the plugin render again. Nothing is applied unless automated sync is on.",
			Requested: "Asked Argo CD to hard-refresh " + subject,
			Steps:     []Step{doc.annotate(map[string]any{argoRefresh: "hard"})},
		},
	}

	_, operating := walk(doc.body, "operation")
	_, deleting := walk(doc.body, "metadata", "deletionTimestamp")
	switch {
	case operating:
		if phase := text(doc.body, "status", "operationState", "phase"); phase == "Running" {
			ops = append(ops, Operation{
				ID:        "terminate",
				Title:     "Terminate the running operation",
				Effect:    "Stops the sync in progress. What it already applied stays applied; the rest is not.",
				Requested: "Asked Argo CD to terminate the operation on " + subject,
				Danger:    true,
				Steps:     []Step{doc.guarded(map[string]any{"status": map[string]any{"operationState": map[string]any{"phase": "Terminating"}}})},
			})
		}
	case !deleting:
		window := "A sync window that denies manual syncs does not refuse this: the operation waits, and can be terminated."
		ops = append(ops,
			Operation{
				ID:        "sync",
				Title:     "Sync",
				Effect:    "Applies what Git says at the target revision. Resources that are no longer in Git are left in place.",
				Notes:     []string{window},
				Requested: "Started a sync of " + subject + "; its operation state reports the outcome",
				Steps:     []Step{argoSync(doc, false)},
			},
			Operation{
				ID:        "sync-prune",
				Title:     "Sync and prune",
				Effect:    "Applies what Git says at the target revision and deletes the resources that are no longer in Git.",
				Notes:     []string{window},
				Requested: "Started a pruning sync of " + subject + "; its operation state reports the outcome",
				Danger:    true,
				Steps:     []Step{argoSync(doc, true)},
			},
		)
	}
	return ops
}

// argoSync is the operation Argo CD's own API writes for a manual sync of
// the whole application: the application's sync options and retry policy,
// the target revision left for the controller to resolve.
func argoSync(doc *document, prune bool) Step {
	sync := map[string]any{"prune": prune}
	if options := list(doc.body, "spec", "syncPolicy", "syncOptions"); len(options) > 0 {
		sync["syncOptions"] = options
	}
	operation := map[string]any{
		"initiatedBy": map[string]any{"username": "correlux"},
		"sync":        sync,
	}
	if retry := object(doc.body, "spec", "syncPolicy", "retry"); retry != nil {
		operation["retry"] = retry
	}
	return doc.guarded(map[string]any{"operation": operation})
}

// Argo Rollouts' kubectl plugin has no server side: it patches the Rollout,
// and what it patches is reproduced here. Promotion and abort are read from
// status, which the CRD serves as a subresource.
var argoRollouts = tool{
	name:       "Argo Rollouts",
	match:      kindsIn(argoGroup, "Rollout", "AnalysisRun", "Experiment"),
	operations: argoRolloutsOperations,
}

func argoRolloutsOperations(doc *document, at time.Time) []Operation {
	subject := doc.kind + "/" + doc.name
	if doc.kind != "Rollout" {
		switch text(doc.body, "status", "phase") {
		case "Successful", "Failed", "Error", "Inconclusive":
			return nil
		}
		if flag(doc.body, "spec", "terminate") {
			return nil
		}
		return []Operation{{
			ID:        "terminate",
			Title:     "Terminate",
			Effect:    "Stops this " + doc.kind + " before it has finished. A Rollout waiting on it treats it as ended.",
			Requested: "Asked Argo Rollouts to terminate " + subject,
			Danger:    true,
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"terminate": true}})},
		}}
	}

	paused := flag(doc.body, "spec", "paused")
	aborted := flag(doc.body, "status", "abort")
	updating := text(doc.body, "status", "currentPodHash") != text(doc.body, "status", "stableRS")
	unpause := Step{Verb: Patch, Body: encode(map[string]any{"spec": map[string]any{"paused": false}})}

	var ops []Operation
	if aborted {
		ops = append(ops, Operation{
			ID:        "retry",
			Title:     "Retry the aborted update",
			Effect:    "Starts the update again from its first step.",
			Requested: "Asked Argo Rollouts to retry " + subject,
			Steps:     []Step{doc.guardedAt("status", map[string]any{"status": map[string]any{"abort": false}})},
		})
	} else if steps := rolloutPromotion(doc); len(steps) > 0 {
		if paused {
			steps = append(steps, unpause)
		}
		ops = append(ops, Operation{
			ID:        "promote",
			Title:     "Promote",
			Effect:    "Lets the update continue past the pause or step it is waiting at. More traffic or more pods move to the new version.",
			Requested: "Promoted " + subject + "; its status reports the next step",
			Steps:     steps,
		})
	} else if paused {
		ops = append(ops, Operation{
			ID:        "promote",
			Title:     "Resume",
			Effect:    "Lets the Rollout act on changes again.",
			Requested: "Resumed " + subject,
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"paused": false}})},
		})
	}
	if updating && !aborted {
		full := []Step{doc.guardedAt("status", map[string]any{"status": map[string]any{"promoteFull": true}})}
		if paused {
			full = append(full, unpause)
		}
		ops = append(ops,
			Operation{
				ID:        "promote-full",
				Title:     "Promote fully",
				Effect:    "Skips every remaining step, pause and analysis: the new version takes all of the traffic.",
				Requested: "Fully promoted " + subject,
				Danger:    true,
				Steps:     full,
			},
			Operation{
				ID:        "abort",
				Title:     "Abort the update",
				Effect:    "Stops the update and returns all traffic and pods to the stable version. The Rollout stays degraded until it is retried or its spec changes.",
				Requested: "Aborted the update of " + subject,
				Danger:    true,
				Steps:     []Step{doc.guardedAt("status", map[string]any{"status": map[string]any{"abort": true}})},
			},
		)
	}
	if !paused {
		ops = append(ops, Operation{
			ID:        "pause",
			Title:     "Pause",
			Effect:    "Stops the Rollout acting on changes, an update in progress included, until it is promoted. Running pods keep running.",
			Requested: "Paused " + subject,
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"paused": true}})},
		})
	}
	ops = append(ops, Operation{
		ID:        "restart",
		Title:     "Restart its pods",
		Effect:    "Replaces every pod at the pace the Rollout's surge and availability settings allow, without starting a new update: no canary steps, no analysis.",
		Requested: "Restarting the pods of " + subject,
		Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"restartAt": at.UTC().Format(time.RFC3339)}})},
	})
	return ops
}

// rolloutPromotion is the status patch `kubectl argo rollouts promote` sends
// when there is something to promote past, and nothing otherwise.
func rolloutPromotion(doc *document) []Step {
	conditions := len(list(doc.body, "status", "pauseConditions")) > 0
	steps := list(doc.body, "spec", "strategy", "canary", "steps")
	index, _ := number(doc.body, "status", "currentStepIndex")
	next := index
	if next < len(steps) {
		next++
	}
	status := map[string]any{"pauseConditions": nil}
	switch {
	case conditions && flag(doc.body, "status", "controllerPause") &&
		text(doc.body, "status", "canary", "currentStepAnalysisRunStatus", "status") == "Inconclusive":
		// An inconclusive analysis paused it: clearing the pause alone would
		// leave it stuck on the same step.
		status["controllerPause"] = false
		status["currentStepIndex"] = next
	case conditions:
	case len(steps) > 0 && index < len(steps) &&
		text(doc.body, "status", "currentPodHash") != text(doc.body, "status", "stableRS"):
		status["currentStepIndex"] = next
	default:
		return nil
	}
	return []Step{doc.guardedAt("status", map[string]any{"status": status})}
}

var argoWorkflows = tool{
	name:       "Argo Workflows",
	match:      kindsIn(argoGroup, "CronWorkflow", "Workflow"),
	operations: argoWorkflowsOperations,
}

func argoWorkflowsOperations(doc *document, _ time.Time) []Operation {
	subject := doc.kind + "/" + doc.name
	if doc.kind == "CronWorkflow" {
		if flag(doc.body, "spec", "suspend") {
			return []Operation{{
				ID:        "resume",
				Title:     "Resume the schedule",
				Effect:    "Lets the CronWorkflow start Workflows on its schedule again.",
				Requested: "Resumed " + subject,
				Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"suspend": false}})},
			}}
		}
		return []Operation{{
			ID:        "suspend",
			Title:     "Suspend the schedule",
			Effect:    "Stops the CronWorkflow starting new Workflows. Workflows already running keep running.",
			Requested: "Suspended " + subject,
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"suspend": true}})},
		}}
	}

	switch text(doc.body, "status", "phase") {
	case "Succeeded", "Failed", "Error":
		return nil
	}
	if text(doc.body, "spec", "shutdown") != "" {
		return nil
	}
	shutdown := func(strategy string) []Step {
		return []Step{doc.guarded(map[string]any{"spec": map[string]any{"shutdown": strategy}})}
	}
	return []Operation{
		{
			ID:        "stop",
			Title:     "Stop",
			Effect:    "Stops the Workflow starting further steps. Steps that are running finish, and exit handlers run.",
			Requested: "Asked Argo Workflows to stop " + subject,
			Danger:    true,
			Steps:     shutdown("Stop"),
		},
		{
			ID:        "terminate",
			Title:     "Terminate",
			Effect:    "Stops the Workflow at once: running steps are killed and exit handlers do not run.",
			Requested: "Asked Argo Workflows to terminate " + subject,
			Danger:    true,
			Steps:     shutdown("Terminate"),
		},
	}
}
