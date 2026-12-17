package client

import (
	"context"
	"os"

	"github.com/aronk11/correlux/internal/kube/helm"
)

// Helm runs a bounded Helm request against the same merged config as the TUI.
func (f *Factory) Helm(ctx context.Context, cluster, namespace string, args []string) ([]byte, error) {
	return helm.Run(ctx, f.raw, f.KubeconfigFiles(), cluster, namespace, args)
}

// HelmWithValues applies explicitly reviewed values without putting them in arguments.
func (f *Factory) HelmWithValues(ctx context.Context, cluster, namespace string, args []string, values []byte) ([]byte, error) {
	return helm.RunWithValues(ctx, f.raw, f.KubeconfigFiles(), cluster, namespace, args, values)
}

// KubeconfigFiles lists the kubeconfig files this session was loaded from, in
// precedence order, leaving out the ones that do not exist. A tool started on
// the session's behalf is pointed at these files instead of being handed a
// copy of the credentials in them.
func (f *Factory) KubeconfigFiles() []string {
	if f.rules == nil {
		return nil
	}
	candidates := f.rules.Precedence
	if f.rules.ExplicitPath != "" {
		candidates = []string{f.rules.ExplicitPath}
	}
	var out []string
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			out = append(out, path)
		}
	}
	return out
}
