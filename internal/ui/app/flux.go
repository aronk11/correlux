package app

import (
	"encoding/json"

	"github.com/aronk11/correlux/internal/domain/gitops"
	"github.com/aronk11/correlux/internal/ui/palette"
)

// fluxCommands lists the Flux kinds this cluster serves, so "flux" typed into
// the palette leads somewhere. What a Flux object can be asked to do is with
// every other tool's operations (operations.go).
func (m *Model) fluxCommands() []palette.Command {
	var commands []palette.Command
	if cat := m.catalog.Get(); cat != nil {
		for _, res := range cat.Resources {
			if !gitops.Identifies(res.GroupVersion(), res.Kind()) {
				continue
			}
			commands = append(commands, palette.Command{ID: "flux.browse." + res.FullName(), Action: paletteOpenResource, Arg: res.FullName(), Title: "Flux: browse " + res.Kind(), Category: "Delivery", Keywords: []string{"gitops", "flux", "source", "reconciliation"}, Enabled: true})
		}
	}
	return commands
}

// Only link release identity reported by Flux; default release-name generation
// and remote kubeConfig targets must never be guessed.
func fluxHelmReleaseRef(raw []byte) (objectRef, bool) {
	var doc struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Spec struct {
			StorageNamespace string          `json:"storageNamespace"`
			KubeConfig       json.RawMessage `json:"kubeConfig"`
		} `json:"spec"`
		Status struct {
			StorageNamespace string `json:"storageNamespace"`
			History          []struct {
				Name string `json:"name"`
			} `json:"history"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Kind != "HelmRelease" || !gitops.Identifies(doc.APIVersion, doc.Kind) || len(doc.Spec.KubeConfig) > 0 || len(doc.Status.History) == 0 || doc.Status.History[0].Name == "" {
		return objectRef{}, false
	}
	ns := doc.Status.StorageNamespace
	if ns == "" {
		ns = doc.Spec.StorageNamespace
	}
	if ns == "" {
		ns = doc.Metadata.Namespace
	}
	return helmRef(doc.Status.History[0].Name, ns, "status"), true
}
