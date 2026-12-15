package operations

import (
	"strconv"
	"time"
)

// core is what Kubernetes' own controllers take beyond scale, restart and
// roll back, which have keys of their own.
var core = tool{
	name: "Kubernetes",
	match: func(group, kind string) bool {
		return kindsIn("batch", "CronJob")(group, kind) || kindsIn("apps", "Deployment")(group, kind)
	},
	operations: coreOperations,
}

func coreOperations(doc *document, at time.Time) []Operation {
	switch {
	case doc.group == "batch" && doc.kind == "CronJob":
		return cronJobOperations(doc, at)
	case doc.group == "apps" && doc.kind == "Deployment":
		return deploymentOperations(doc)
	}
	return nil
}

func cronJobOperations(doc *document, at time.Time) []Operation {
	var ops []Operation
	if job, ok := manualJob(doc, at); ok {
		ops = append(ops, Operation{
			ID:        "trigger",
			Title:     "Run now",
			Effect:    "Creates a Job from this CronJob's template, outside its schedule. The schedule itself is not touched.",
			Notes:     []string{"The Job runs even while the CronJob is suspended, and beside one that is already running."},
			Requested: "Created a Job from " + doc.name,
			Steps: []Step{{
				Verb:   Create,
				Target: Target{Resource: "jobs.batch", Kind: "Job", Namespace: doc.namespace},
				Body:   job,
			}},
		})
	}
	if flag(doc.body, "spec", "suspend") {
		return append(ops, Operation{
			ID:        "resume",
			Title:     "Resume the schedule",
			Effect:    "Lets the CronJob start Jobs on its schedule again. Runs missed while it was suspended may start at once, within its starting deadline.",
			Requested: "Resumed " + doc.name + "; its schedule applies again",
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"suspend": false}})},
		})
	}
	return append(ops, Operation{
		ID:        "suspend",
		Title:     "Suspend the schedule",
		Effect:    "Stops the CronJob starting new Jobs. Jobs already running keep running.",
		Requested: "Suspended " + doc.name + "; it starts no new Jobs",
		Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"suspend": true}})},
	})
}

// manualJob builds what `kubectl create job --from=cronjob/…` builds: the
// template's Job, owned by the CronJob and marked as started by hand.
func manualJob(doc *document, at time.Time) ([]byte, bool) {
	template := object(doc.body, "spec", "jobTemplate")
	spec, ok := template["spec"].(map[string]any)
	if !ok || doc.name == "" || doc.uid == "" {
		return nil, false
	}
	annotations := map[string]any{}
	for key, value := range object(template, "metadata", "annotations") {
		annotations[key] = value
	}
	annotations["cronjob.kubernetes.io/instantiate"] = "manual"

	// A Job's name is a label value on its pods: 63 characters at most.
	suffix := "-manual-" + strconv.FormatInt(at.Unix(), 10)
	name := doc.name
	if len(name)+len(suffix) > 63 {
		name = name[:63-len(suffix)]
	}
	meta := map[string]any{
		"name":        name + suffix,
		"namespace":   doc.namespace,
		"annotations": annotations,
		"ownerReferences": []any{map[string]any{
			"apiVersion": text(doc.body, "apiVersion"),
			"kind":       "CronJob",
			"name":       doc.name,
			"uid":        doc.uid,
			"controller": true,
		}},
	}
	if labels := object(template, "metadata", "labels"); len(labels) > 0 {
		meta["labels"] = labels
	}
	return encode(map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": meta, "spec": spec}), true
}

func deploymentOperations(doc *document) []Operation {
	if flag(doc.body, "spec", "paused") {
		return []Operation{{
			ID:        "resume",
			Title:     "Resume the rollout",
			Effect:    "Lets the Deployment roll out again. Template changes made while it was paused start replacing pods now.",
			Requested: "Resumed the rollout of " + doc.name,
			Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"paused": false}})},
		}}
	}
	return []Operation{{
		ID:        "pause",
		Title:     "Pause the rollout",
		Effect:    "Stops the Deployment replacing pods for template changes, including one in progress. Running pods keep running and scaling still works.",
		Requested: "Paused the rollout of " + doc.name,
		Steps:     []Step{doc.guarded(map[string]any{"spec": map[string]any{"paused": true}})},
	}}
}
