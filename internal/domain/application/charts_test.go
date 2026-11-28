package application

import (
	"fmt"
	"testing"
)

// The fixtures below are the labels and images well-known charts really
// ship. They exist because rules that read well on a hand-written Deployment
// went wrong on the real thing: a release of several components printed two
// unrelated tags as "the version", and a correct distribution version was
// called stale.

type fx struct {
	kind, name, ns string
	labels         map[string]string
	image          string
	owner          string // "Kind/name" of unresolved controller for pods
}

func buildFx(list []fx) Snapshot {
	var s Snapshot
	for _, f := range list {
		m := Meta{Kind: f.kind, Name: f.name, Namespace: f.ns, UID: f.kind + "/" + f.ns + "/" + f.name, Labels: f.labels}
		switch f.kind {
		case "Pod":
			if f.owner != "" {
				var k, n string
				fmt.Sscanf(f.owner, "%s %s", &k, &n)
				m.Owners = []OwnerRef{{Kind: k, Name: n, UID: k + "/" + f.ns + "/" + n, Controller: true}}
			}
			s.Pods = append(s.Pods, Pod{Meta: m, Phase: "Running", Ready: true, Containers: []Container{{Name: "c", Image: f.image}}})
		case "Service":
			s.Services = append(s.Services, Service{Meta: m, Selector: f.labels})
		default:
			s.Workloads = append(s.Workloads, Workload{Meta: m, Desired: 1, Ready: 1, Replicated: f.kind != "Job" && f.kind != "CronJob"})
			// one pod per workload
			pm := Meta{Kind: "Pod", Name: f.name + "-x", Namespace: f.ns, UID: "Pod/" + f.ns + "/" + f.name, Labels: f.labels,
				Owners: []OwnerRef{{Kind: f.kind, Name: f.name, UID: m.UID, Controller: true}}}
			s.Pods = append(s.Pods, Pod{Meta: pm, Phase: "Running", Ready: true, Containers: []Container{{Name: "c", Image: f.image}}})
		}
	}
	return s
}

func TestWellKnownChartsAreReadTheWayTheirOperatorsWouldSayIt(t *testing.T) {
	L := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	list := []fx{
		// ingress-nginx chart
		{"Deployment", "ingress-nginx-controller", "ingress-nginx", L("app.kubernetes.io/name", "ingress-nginx", "app.kubernetes.io/instance", "ingress-nginx", "app.kubernetes.io/component", "controller", "app.kubernetes.io/version", "1.11.2", "app.kubernetes.io/part-of", "ingress-nginx", "app.kubernetes.io/managed-by", "Helm", "helm.sh/chart", "ingress-nginx-4.11.2"), "registry.k8s.io/ingress-nginx/controller:v1.11.2@sha256:abc", ""},
		// cert-manager
		{"Deployment", "cert-manager", "cert-manager", L("app", "cert-manager", "app.kubernetes.io/name", "cert-manager", "app.kubernetes.io/instance", "cert-manager", "app.kubernetes.io/component", "controller", "app.kubernetes.io/version", "v1.15.3"), "quay.io/jetstack/cert-manager-controller:v1.15.3", ""},
		{"Deployment", "cert-manager-cainjector", "cert-manager", L("app", "cainjector", "app.kubernetes.io/name", "cainjector", "app.kubernetes.io/instance", "cert-manager", "app.kubernetes.io/component", "cainjector", "app.kubernetes.io/version", "v1.15.3"), "quay.io/jetstack/cert-manager-cainjector:v1.15.3", ""},
		{"Deployment", "cert-manager-webhook", "cert-manager", L("app", "webhook", "app.kubernetes.io/name", "webhook", "app.kubernetes.io/instance", "cert-manager", "app.kubernetes.io/component", "webhook", "app.kubernetes.io/version", "v1.15.3"), "quay.io/jetstack/cert-manager-webhook:v1.15.3", ""},
		// coredns (kubeadm)
		{"Deployment", "coredns", "kube-system", L("k8s-app", "kube-dns"), "registry.k8s.io/coredns/coredns:v1.11.3", ""},
		{"DaemonSet", "kube-proxy", "kube-system", L("k8s-app", "kube-proxy"), "registry.k8s.io/kube-proxy:v1.31.0", ""},
		// cilium
		{"DaemonSet", "cilium", "kube-system", L("k8s-app", "cilium", "app.kubernetes.io/name", "cilium-agent", "app.kubernetes.io/part-of", "cilium"), "quay.io/cilium/cilium:v1.16.1", ""},
		{"Deployment", "cilium-operator", "kube-system", L("io.cilium/app", "operator", "name", "cilium-operator", "app.kubernetes.io/name", "cilium-operator", "app.kubernetes.io/part-of", "cilium"), "quay.io/cilium/operator-generic:v1.16.1", ""},
		// argo cd
		{"StatefulSet", "argocd-application-controller", "argocd", L("app.kubernetes.io/name", "argocd-application-controller", "app.kubernetes.io/instance", "argocd", "app.kubernetes.io/component", "application-controller", "app.kubernetes.io/part-of", "argocd", "app.kubernetes.io/version", "v2.12.3"), "quay.io/argoproj/argocd:v2.12.3", ""},
		{"Deployment", "argocd-server", "argocd", L("app.kubernetes.io/name", "argocd-server", "app.kubernetes.io/instance", "argocd", "app.kubernetes.io/component", "server", "app.kubernetes.io/part-of", "argocd", "app.kubernetes.io/version", "v2.12.3"), "quay.io/argoproj/argocd:v2.12.3", ""},
		{"Deployment", "argocd-redis", "argocd", L("app.kubernetes.io/name", "argocd-redis", "app.kubernetes.io/instance", "argocd", "app.kubernetes.io/component", "redis", "app.kubernetes.io/part-of", "argocd", "app.kubernetes.io/version", "7.4.0"), "public.ecr.aws/docker/library/redis:7.4.0-alpine", ""},
		// kube-prometheus-stack
		{"Deployment", "kps-operator", "monitoring", L("app", "kube-prometheus-stack-operator", "app.kubernetes.io/name", "kube-prometheus-stack-prometheus-operator", "app.kubernetes.io/instance", "kps", "app.kubernetes.io/component", "prometheus-operator", "app.kubernetes.io/part-of", "kube-prometheus-stack", "app.kubernetes.io/version", "62.3.1", "release", "kps"), "quay.io/prometheus-operator/prometheus-operator:v0.76.0", ""},
		{"Deployment", "kps-grafana", "monitoring", L("app.kubernetes.io/name", "grafana", "app.kubernetes.io/instance", "kps", "app.kubernetes.io/version", "11.2.0"), "docker.io/grafana/grafana:11.2.0", ""},
		{"Deployment", "kps-kube-state-metrics", "monitoring", L("app.kubernetes.io/name", "kube-state-metrics", "app.kubernetes.io/instance", "kps", "app.kubernetes.io/component", "metrics", "app.kubernetes.io/part-of", "kube-state-metrics", "app.kubernetes.io/version", "2.13.0"), "registry.k8s.io/kube-state-metrics/kube-state-metrics:v2.13.0", ""},
		{"DaemonSet", "kps-prometheus-node-exporter", "monitoring", L("app.kubernetes.io/name", "prometheus-node-exporter", "app.kubernetes.io/instance", "kps", "app.kubernetes.io/version", "1.8.2"), "quay.io/prometheus/node-exporter:v1.8.2", ""},
		{"StatefulSet", "prometheus-kps-prometheus", "monitoring", L("app", "kube-prometheus-stack-prometheus", "app.kubernetes.io/instance", "kps-prometheus", "app.kubernetes.io/name", "kps-prometheus", "operator.prometheus.io/name", "kps-prometheus", "app.kubernetes.io/part-of", "kube-prometheus-stack", "app.kubernetes.io/version", "62.3.1", "release", "kps"), "quay.io/prometheus/prometheus:v2.54.1", ""},
		// user apps under argo label tracking
		{"Deployment", "checkout", "shop", L("app", "checkout", "app.kubernetes.io/instance", "shop-prod", "app.kubernetes.io/version", "1.0.0"), "ghcr.io/acme/checkout:2.7.1", ""},
		{"Deployment", "cart", "shop", L("app", "cart", "app.kubernetes.io/instance", "shop-prod"), "ghcr.io/acme/cart:sha-9f3c2ab", ""},
		{"StatefulSet", "postgres", "shop", L("app", "postgres"), "postgres:16.4", ""},
		// bitnami redis
		{"StatefulSet", "cache-redis-master", "shop", L("app.kubernetes.io/name", "redis", "app.kubernetes.io/instance", "cache", "app.kubernetes.io/component", "master", "app.kubernetes.io/version", "7.4.0", "helm.sh/chart", "redis-20.1.0"), "docker.io/bitnami/redis:7.4.0-debian-12-r2", ""},
		{"StatefulSet", "cache-redis-replicas", "shop", L("app.kubernetes.io/name", "redis", "app.kubernetes.io/instance", "cache", "app.kubernetes.io/component", "replica", "app.kubernetes.io/version", "7.4.0"), "docker.io/bitnami/redis:7.4.0-debian-12-r2", ""},
		// EKS addons
		{"DaemonSet", "aws-node", "kube-system", L("k8s-app", "aws-node", "app.kubernetes.io/name", "aws-node", "app.kubernetes.io/instance", "aws-vpc-cni", "app.kubernetes.io/version", "v1.18.3"), "602401143452.dkr.ecr.eu-central-1.amazonaws.com/amazon-k8s-cni:v1.18.3-eksbuild.2", ""},
		{"Deployment", "ebs-csi-controller", "kube-system", L("app", "ebs-csi-controller", "app.kubernetes.io/name", "aws-ebs-csi-driver", "app.kubernetes.io/component", "csi-driver", "app.kubernetes.io/version", "1.34.0"), "public.ecr.aws/ebs-csi-driver/aws-ebs-csi-driver:v1.34.0", ""},
		{"DaemonSet", "ebs-csi-node", "kube-system", L("app", "ebs-csi-node", "app.kubernetes.io/name", "aws-ebs-csi-driver", "app.kubernetes.io/component", "csi-driver", "app.kubernetes.io/version", "1.34.0"), "public.ecr.aws/ebs-csi-driver/aws-ebs-csi-driver:v1.34.0", ""},
		{"Deployment", "karpenter", "kube-system", L("app.kubernetes.io/name", "karpenter", "app.kubernetes.io/instance", "karpenter", "app.kubernetes.io/version", "1.0.1"), "public.ecr.aws/karpenter/controller:1.0.1@sha256:abc", ""},
		{"Deployment", "metrics-server", "kube-system", L("k8s-app", "metrics-server"), "registry.k8s.io/metrics-server/metrics-server:v0.7.2", ""},
		// istio
		{"Deployment", "istiod", "istio-system", L("app", "istiod", "istio", "pilot", "app.kubernetes.io/name", "istiod", "app.kubernetes.io/instance", "istiod", "app.kubernetes.io/version", "1.23.0", "istio.io/rev", "default"), "docker.io/istio/pilot:1.23.0", ""},
		{"Deployment", "istio-ingressgateway", "istio-system", L("app", "istio-ingressgateway", "istio", "ingressgateway", "app.kubernetes.io/name", "istio-ingressgateway", "app.kubernetes.io/instance", "istio-ingressgateway"), "docker.io/istio/proxyv2:1.23.0", ""},
		// flux
		{"Deployment", "source-controller", "flux-system", L("app", "source-controller", "app.kubernetes.io/instance", "flux-system", "app.kubernetes.io/part-of", "flux", "app.kubernetes.io/version", "v2.3.0", "control-plane", "controller"), "ghcr.io/fluxcd/source-controller:v1.3.0", ""},
		{"Deployment", "kustomize-controller", "flux-system", L("app", "kustomize-controller", "app.kubernetes.io/instance", "flux-system", "app.kubernetes.io/part-of", "flux", "app.kubernetes.io/version", "v2.3.0"), "ghcr.io/fluxcd/kustomize-controller:v1.3.0", ""},
	}
	apps := Group(buildFx(list))
	want := map[string]struct {
		workloads                    int
		role, version, label, system string
	}{
		"argocd/argocd":                     {3, RoleGitOps, "v2.12.3", "", "argocd"}, // not "7.4.0-alpine, v2.12.3"
		"cert-manager/cert-manager":         {3, RoleCertificates, "v1.15.3", "", ""},
		"flux-system/flux-system":           {2, RoleGitOps, "v2.3.0", "", "flux"}, // the distribution's version, not a stale label
		"ingress-nginx/ingress-nginx":       {1, RoleIngress, "v1.11.2", "", "ingress-nginx"},
		"istio-system/istiod":               {1, RoleMesh, "1.23.0", "", ""},
		"istio-system/istio-ingressgateway": {1, RoleIngress, "1.23.0", "", ""},
		"kube-system/aws-ebs-csi-driver":    {2, RoleStorage, "v1.34.0", "", ""},
		"kube-system/aws-vpc-cni":           {1, RoleNetworking, "v1.18.3-eksbuild.2", "", ""},
		"kube-system/cilium-agent":          {1, RoleNetworking, "v1.16.1", "", "cilium"},
		"kube-system/cilium-operator":       {1, RoleNetworking, "v1.16.1", "", "cilium"},
		"kube-system/karpenter":             {1, RoleAutoscaling, "1.0.1", "", ""},
		"kube-system/kube-dns":              {1, RoleDNS, "v1.11.3", "", ""},
		"kube-system/kube-proxy":            {1, RoleNetworking, "v1.31.0", "", ""},
		"kube-system/metrics-server":        {1, RoleMonitoring, "v0.7.2", "", ""},
		"monitoring/kps":                    {4, RoleMonitoring, "mixed", "", ""}, // part of two things: of neither
		"monitoring/kps-prometheus":         {1, RoleMonitoring, "v2.54.1", "62.3.1", "kube-prometheus-stack"},
		"shop/cache":                        {2, RoleCache, "7.4.0-debian-12-r2", "", ""},
		"shop/postgres":                     {1, RoleDatabase, "16.4", "", ""},
		"shop/shop-prod":                    {2, "", "mixed", "", ""}, // an umbrella has no one version
	}
	if len(apps) != len(want) {
		t.Errorf("got %d applications, want %d: %v", len(apps), len(want), names(apps))
	}
	for i := range apps {
		a := &apps[i]
		w, ok := want[a.Key()]
		if !ok {
			t.Errorf("unexpected application %s", a.Key())
			continue
		}
		got := fmt.Sprintf("workloads=%d role=%q version=%q label=%q system=%q",
			len(a.Workloads), a.Traits.Role.Name, a.Traits.Version, a.Traits.VersionLabel, a.Traits.System)
		exp := fmt.Sprintf("workloads=%d role=%q version=%q label=%q system=%q", w.workloads, w.role, w.version, w.label, w.system)
		if got != exp {
			t.Errorf("%s:\n  got  %s\n  want %s", a.Key(), got, exp)
		}
	}

	// Inside an umbrella each workload says what it runs, and where its own
	// label differs.
	shop := find(t, apps, "shop-prod")
	for i := range shop.Workloads {
		w := &shop.Workloads[i]
		if w.Name == "checkout" && (w.Version != "2.7.1" || w.VersionLabel != "1.0.0") {
			t.Errorf("checkout runs 2.7.1 under a label that says 1.0.0: got %q (label %q)", w.Version, w.VersionLabel)
		}
	}
	for _, w := range find(t, apps, "argocd").Workloads {
		if w.Name == "argocd-redis" && w.Version != "7.4.0-alpine" {
			t.Errorf("Argo CD's Redis has its own version: %q", w.Version)
		}
	}
}
