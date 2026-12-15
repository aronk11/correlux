// Package gitops identifies Flux's APIs. What their controllers can be asked
// to do is in package operations.
package gitops

import "strings"

// Resource resolves a supported Flux kind to its fully qualified resource name.
func Resource(kind string) string {
	switch kind {
	case "GitRepository":
		return "gitrepositories.source.toolkit.fluxcd.io"
	case "OCIRepository":
		return "ocirepositories.source.toolkit.fluxcd.io"
	case "Bucket":
		return "buckets.source.toolkit.fluxcd.io"
	case "HelmRepository":
		return "helmrepositories.source.toolkit.fluxcd.io"
	case "HelmChart":
		return "helmcharts.source.toolkit.fluxcd.io"
	case "Kustomization":
		return "kustomizations.kustomize.toolkit.fluxcd.io"
	case "HelmRelease":
		return "helmreleases.helm.toolkit.fluxcd.io"
	case "ImageRepository":
		return "imagerepositories.image.toolkit.fluxcd.io"
	case "ImagePolicy":
		return "imagepolicies.image.toolkit.fluxcd.io"
	case "ImageUpdateAutomation":
		return "imageupdateautomations.image.toolkit.fluxcd.io"
	case "Alert":
		return "alerts.notification.toolkit.fluxcd.io"
	case "Provider":
		return "providers.notification.toolkit.fluxcd.io"
	case "Receiver":
		return "receivers.notification.toolkit.fluxcd.io"
	}
	return ""
}

// Identifies checks the API group as well as the kind; kind names are not unique.
func Identifies(apiVersion, kind string) bool {
	resource := Resource(kind)
	_, group, ok := strings.Cut(resource, ".")
	return ok && strings.HasPrefix(apiVersion, group+"/")
}
