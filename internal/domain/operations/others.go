package operations

import (
	"strconv"
	"strings"
	"time"
)

// cert-manager issues again when a Certificate carries the condition
// Issuing=True. `cmctl renew` sets exactly that, in status.
var certManager = tool{
	name:       "cert-manager",
	match:      kindsIn("cert-manager.io", "Certificate"),
	operations: certManagerOperations,
}

func certManagerOperations(doc *document, at time.Time) []Operation {
	// A merge patch replaces a list whole, so the conditions that are there
	// go back with the one that is added.
	conditions := make([]any, 0, 3)
	for _, entry := range list(doc.body, "status", "conditions") {
		condition, ok := entry.(map[string]any)
		if ok && text(condition, "type") == "Issuing" {
			if text(condition, "status") == "True" {
				// Already issuing: asking again changes nothing.
				return nil
			}
			continue
		}
		conditions = append(conditions, entry)
	}
	issuing := map[string]any{
		"type":               "Issuing",
		"status":             "True",
		"reason":             "ManuallyTriggered",
		"message":            "Certificate re-issuance manually triggered",
		"lastTransitionTime": at.UTC().Format(time.RFC3339),
	}
	if generation, ok := number(doc.body, "metadata", "generation"); ok {
		issuing["observedGeneration"] = generation
	}
	conditions = append(conditions, issuing)

	subject := doc.kind + "/" + doc.name
	return []Operation{{
		ID:        "renew",
		Title:     "Renew now",
		Effect:    "Asks cert-manager to issue this certificate again now instead of at its renewal time. The Secret keeps the current certificate until the new one has been issued.",
		Notes:     []string{"A new private key is generated only if the Certificate's rotation policy says so."},
		Requested: "Asked cert-manager to re-issue " + subject + "; its conditions report the outcome",
		Steps:     []Step{doc.guardedAt("status", map[string]any{"status": map[string]any{"conditions": conditions}})},
	}}
}

// The External Secrets Operator refreshes when an object's labels or
// annotations change. The annotation its documentation uses is the one set
// here, and the cases in which the controller ignores it are not offered.
var externalSecrets = tool{
	name:       "External Secrets",
	match:      kindsIn("external-secrets.io", "ExternalSecret", "ClusterExternalSecret", "PushSecret"),
	operations: externalSecretsOperations,
}

func externalSecretsOperations(doc *document, at time.Time) []Operation {
	subject := doc.kind + "/" + doc.name
	token := strconv.FormatInt(at.Unix(), 10)
	switch doc.kind {
	case "ClusterExternalSecret":
		return []Operation{{
			ID:        "refresh",
			Title:     "Refresh now",
			Effect:    "Asks the operator to refresh every ExternalSecret this object created, in each namespace it covers.",
			Notes:     []string{"An ExternalSecret that is created once, or has refreshing switched off, is not refreshed by this."},
			Requested: "Asked External Secrets to refresh what " + subject + " created",
			Steps:     []Step{doc.annotate(map[string]any{"external-secrets.io/force-sync": token})},
		}}
	case "PushSecret":
		return []Operation{{
			ID:        "refresh",
			Title:     "Push now",
			Effect:    "Asks the operator to push the Secret to the external store again now instead of at the next interval.",
			Requested: "Asked External Secrets to push " + subject,
			Steps:     []Step{doc.annotate(map[string]any{"force-sync": token})},
		}}
	}
	// Created once: after the first sync the controller never refreshes.
	// Periodic with no interval: the same, once it has synced.
	policy := text(doc.body, "spec", "refreshPolicy")
	if policy == "CreatedOnce" {
		return nil
	}
	if policy != "OnChange" && text(doc.body, "status", "syncedResourceVersion") != "" && zeroDuration(doc.body, "spec", "refreshInterval") {
		return nil
	}
	return []Operation{{
		ID:        "refresh",
		Title:     "Refresh now",
		Effect:    "Asks the operator to read the external store again now and update the Secret, instead of at the next interval.",
		Notes:     []string{"Pods that read the Secret through environment variables keep the old value until they restart."},
		Requested: "Asked External Secrets to refresh " + subject + "; its conditions report the outcome",
		Steps:     []Step{doc.annotate(map[string]any{"force-sync": token})},
	}}
}

// zeroDuration reports an interval that is present and not positive.
func zeroDuration(body map[string]any, path ...string) bool {
	value := strings.TrimSpace(text(body, path...))
	if value == "" {
		return false
	}
	if value == "0" {
		return true
	}
	d, err := time.ParseDuration(value)
	return err == nil && d <= 0
}

// KEDA pauses on annotations. The plain "paused" one is read by KEDA 2.12
// and newer for a ScaledObject and 2.11 and newer for a ScaledJob; an older
// operator ignores it, which is why the confirmation names the version.
var keda = tool{
	name:       "KEDA",
	match:      kindsIn("keda.sh", "ScaledObject", "ScaledJob"),
	operations: kedaOperations,
}

const (
	kedaPaused         = "autoscaling.keda.sh/paused"
	kedaPausedReplicas = "autoscaling.keda.sh/paused-replicas"
)

func kedaOperations(doc *document, _ time.Time) []Operation {
	subject := doc.kind + "/" + doc.name
	annotations := object(doc.body, "metadata", "annotations")
	paused := false
	if value, ok := annotations[kedaPaused].(string); ok {
		// KEDA reads anything that is not a spelled-out false as paused.
		parsed, err := strconv.ParseBool(value)
		paused = err != nil || parsed
	}
	if _, ok := annotations[kedaPausedReplicas]; ok && doc.kind == "ScaledObject" {
		paused = true
	}
	if paused {
		effect := "KEDA scales the workload on its triggers again and recreates the HPA."
		if doc.kind == "ScaledJob" {
			effect = "KEDA starts Jobs for this ScaledJob's triggers again."
		}
		return []Operation{{
			ID:        "resume",
			Title:     "Resume autoscaling",
			Effect:    effect,
			Requested: "Resumed autoscaling for " + subject,
			Steps:     []Step{doc.annotate(map[string]any{kedaPaused: nil, kedaPausedReplicas: nil})},
		}}
	}
	effect := "KEDA stops scaling the workload and removes its HPA: the replica count stays where it is now, whatever the triggers say."
	version := "Needs KEDA 2.12 or newer; an older operator ignores the annotation."
	if doc.kind == "ScaledJob" {
		effect = "KEDA stops starting Jobs for this ScaledJob. Jobs already running keep running."
		version = "Needs KEDA 2.11 or newer; an older operator ignores the annotation."
	}
	return []Operation{{
		ID:        "pause",
		Title:     "Pause autoscaling",
		Effect:    effect,
		Notes:     []string{version},
		Requested: "Paused autoscaling for " + subject + "; its Paused condition confirms it",
		Danger:    true,
		Steps:     []Step{doc.annotate(map[string]any{kedaPaused: "true"})},
	}}
}

// The Trivy Operator scans again when a report is missing. Only the reports
// its controllers watch for are listed: an InfraAssessmentReport, for one, is
// not recreated on its own.
var trivy = tool{
	name: "Trivy Operator",
	match: kindsIn("aquasecurity.github.io",
		"VulnerabilityReport", "ExposedSecretReport", "SbomReport", "ConfigAuditReport",
		"RbacAssessmentReport", "ClusterRbacAssessmentReport", "ClusterConfigAuditReport"),
	operations: trivyOperations,
}

func trivyOperations(doc *document, _ time.Time) []Operation {
	subject := doc.kind + "/" + doc.name
	return []Operation{{
		ID:     "rescan",
		Title:  "Scan again",
		Effect: "Deletes this report. The operator notices it is missing and scans the resource it belongs to again; the new report appears when the scan has finished.",
		Notes: []string{
			"Until then there is no report. None comes back if the resource is gone or the scanner is switched off.",
		},
		Requested: "Deleted " + subject + "; the Trivy Operator scans again",
		Steps:     []Step{{Verb: Delete, UID: doc.uid}},
	}}
}
