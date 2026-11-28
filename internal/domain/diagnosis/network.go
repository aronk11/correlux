package diagnosis

import (
	"sort"
	"strconv"
	"strings"

	"github.com/aronk11/correlux/internal/domain/application"
)

// serviceWithoutEndpoints reports a service that routes to nothing.
//
// This is the failure the SPEC's example is built around, and it is worth
// separating into three different sentences, because the fix differs:
//
//   - the selector matches no pods at all: a label typo, or the workload was
//     renamed and the service was not;
//   - it matches pods, but none of them are ready: the application's own
//     problem, already explained by a pod rule;
//   - the pods are ready and the endpoints are still empty: rarer, and worth
//     saying plainly rather than guessing about.
//
// scaledToZero reports an application whose workloads all want no pods.
func scaledToZero(app *application.Application) bool {
	replicated := false
	for i := range app.Workloads {
		w := &app.Workloads[i]
		if !w.Replicated {
			continue
		}
		replicated = true
		if w.Desired > 0 {
			return false
		}
	}
	return replicated
}

func serviceWithoutEndpoints(in *Input) []Diagnosis {
	if len(in.Context.Endpoints) == 0 && len(in.Context.Gaps) > 0 {
		// Endpoints could not be read at all; saying "no endpoints" would be a
		// statement about Correlux's permissions, not about the cluster.
		return nil
	}

	out := make([]Diagnosis, 0, len(in.App.Services))
	for i := range in.App.Services {
		svc := &in.App.Services[i]
		if len(svc.Selector) == 0 {
			// ExternalName services and manually managed endpoints have no
			// selector, and nothing here applies to them.
			continue
		}
		set, known := in.Context.EndpointsFor(svc.Namespace, svc.Name)
		if !known {
			// Kubernetes keeps a slice for every Service with a selector,
			// empty when nothing is ready. No slice at all therefore means
			// it was not read — the Service is seconds old, or the listing
			// ran into its page budget — and "no ready endpoints" would be a
			// critical finding about what Correlux did not see.
			continue
		}
		if set.Ready > 0 {
			continue
		}

		selected, ready := selectedPods(&in.App, svc.Selector)
		if len(selected) == 0 && scaledToZero(&in.App) {
			// Nothing is meant to be running: a workload at zero replicas has
			// no endpoints by design, and calling that a selector typo would
			// raise a critical on every service KEDA parks overnight.
			continue
		}
		var (
			cause      string
			confidence Confidence
			unknown    string
			chainTail  = "0 ready endpoints"
		)
		switch {
		case len(selected) == 0:
			cause = "the service selector " + renderSelector(svc.Selector) + " matches no pods in this namespace"
			confidence = High
			chainTail = "selector matches nothing"
		case ready == 0:
			cause = "every pod the selector matches is not ready, so none of them are published"
			confidence = High
			// Pod readiness is the root cause; the empty service is its impact.
			// Keep the cause before the consequence in the WHY view.
			chainTail = "0 ready endpoints"
		default:
			cause = "pods are ready but no address is published for this service"
			confidence = Low
			unknown = "Kubernetes does not explain why a ready pod has no published endpoint."
		}

		d := Diagnosis{
			Rule:        "service.noendpoints",
			Severity:    Critical,
			Subject:     application.ObjectRef{Kind: "Service", Name: svc.Name, UID: svc.UID},
			Problem:     "Service/" + svc.Name + " has no ready endpoints, so nothing it fronts can be reached",
			Cause:       cause,
			Unknown:     unknown,
			Confidence:  confidence,
			Consequence: len(selected) > 0 && ready == 0,
			Chain:       chain(&in.App, "Service/"+svc.Name, chainTail),
			Suggestions: []Suggestion{
				{Text: "Compare the service selector with the labels on the pods",
					Command: describeCommand("service", svc.Namespace, svc.Name)},
				{Text: "Look at the endpoints the cluster publishes for it",
					Command: "kubectl get endpointslices -n " + svc.Namespace +
						" -l kubernetes.io/service-name=" + svc.Name},
			},
			Evidence: []Evidence{{
				Kind:   "Service",
				Name:   svc.Name,
				Detail: "selector " + renderSelector(svc.Selector) + "; " + strconv.Itoa(set.Ready) + " ready, " + strconv.Itoa(set.NotReady) + " not ready",
			}},
		}
		for _, p := range limitPods(selected) {
			d.Evidence = append(d.Evidence, Evidence{
				Kind: "Pod", Name: p.Name, Detail: "matched, ready=" + boolWord(p.Ready),
			})
		}
		out = append(out, d)
	}
	return out
}

// ingressWithoutBackend reports an ingress rule pointing at a service that is
// not in the scope at all. A request to that host returns 503 and nothing in
// the application looks wrong.
// routeKind is "Ingress", or the Gateway API kind the route really is.
func routeKind(ing *application.Ingress) string {
	if ing.Kind == "" {
		return "Ingress"
	}
	return ing.Kind
}

// routeRejected reports a Gateway API route its Gateway did not take.
//
// An Ingress is picked up or silently ignored. A route is answered: the
// Gateway writes Accepted and ResolvedRefs conditions back onto it, and a
// route that was refused serves nothing however healthy the pods behind it
// are — which makes those two conditions the first thing worth reading.
func routeRejected(in *Input) []Diagnosis {
	var out []Diagnosis
	for i := range in.App.Ingresses {
		r := &in.App.Ingresses[i]
		name := routeKind(r) + "/" + r.Name
		if len(r.Rejected) == 0 && len(r.Unresolved) > 0 {
			// Taken by its Gateway, and pointing at something that is not
			// there: a different fault with a different fix.
			d := Diagnosis{
				Rule:       "route.rejected",
				Severity:   Warning,
				Confidence: High,
				Subject:    application.ObjectRef{Kind: routeKind(r), Name: r.Name, UID: r.UID},
				Problem:    name + " was accepted by its Gateway, but a backend it names does not resolve",
				Cause:      r.Unresolved[0],
				Chain:      chain(&in.App, name, "backend unresolved"),
				Suggestions: []Suggestion{
					{Text: "Check that the backend Service exists and the port is one it serves",
						Command: describeCommand(strings.ToLower(routeKind(r)), r.Namespace, r.Name)},
					{Text: "A backend in another namespace needs a ReferenceGrant there",
						Command: "kubectl get referencegrants -A"},
				},
			}
			for _, line := range r.Unresolved {
				d.Evidence = append(d.Evidence, Evidence{Kind: routeKind(r), Name: r.Name, Detail: line})
			}
			out = append(out, d)
			continue
		}
		if len(r.Rejected) == 0 {
			continue
		}
		d := Diagnosis{
			Rule:       "route.rejected",
			Severity:   Warning,
			Confidence: High,
			Subject:    application.ObjectRef{Kind: routeKind(r), Name: r.Name, UID: r.UID},
			Problem:    name + " is not being served: its Gateway did not accept it",
			Cause:      r.Rejected[0],
			Chain:      chain(&in.App, name, "not accepted"),
			Suggestions: []Suggestion{
				{Text: "Read the conditions each parent Gateway wrote on the route",
					Command: describeCommand(strings.ToLower(routeKind(r)), r.Namespace, r.Name)},
				{Text: "Check that the Gateway allows routes from this namespace (allowedRoutes) and has a matching listener",
					Command: "kubectl get gateways -A"},
			},
		}
		for _, line := range r.Rejected {
			d.Evidence = append(d.Evidence, Evidence{Kind: routeKind(r), Name: r.Name, Detail: line})
		}
		out = append(out, d)
	}
	return out
}

func ingressWithoutBackend(in *Input) []Diagnosis {
	if len(in.App.Ingresses) == 0 {
		return nil
	}
	known := map[string]bool{}
	for i := range in.Scope.Services {
		known[in.Scope.Services[i].Namespace+"/"+in.Scope.Services[i].Name] = true
	}
	if len(known) == 0 {
		// Without the scope's services this rule cannot tell "missing" from
		// "not loaded", and guessing would accuse a working ingress.
		return nil
	}

	out := make([]Diagnosis, 0, len(in.App.Ingresses))
	for i := range in.App.Ingresses {
		ing := &in.App.Ingresses[i]
		var missing []string
		for _, backend := range ing.Backends {
			if !known[ing.Namespace+"/"+backend] {
				missing = append(missing, backend)
			}
		}
		if len(missing) == 0 {
			continue
		}
		sort.Strings(missing)

		out = append(out, Diagnosis{
			Rule:       "ingress.nobackend",
			Severity:   Critical,
			Subject:    application.ObjectRef{Kind: routeKind(ing), Name: ing.Name, UID: ing.UID},
			Problem:    routeKind(ing) + "/" + ing.Name + " routes to " + strings.Join(missing, ", ") + ", which does not exist here",
			Cause:      "the backend service it names is not in this namespace, so the router has nothing to send requests to",
			Confidence: High,
			Chain:      chain(&in.App, routeKind(ing)+"/"+ing.Name, "missing backend"),
			Suggestions: []Suggestion{
				{Text: "Check the service name in its rules",
					Command: describeCommand(strings.ToLower(routeKind(ing)), ing.Namespace, ing.Name)},
			},
			Evidence: []Evidence{{
				Kind:   routeKind(ing),
				Name:   ing.Name,
				Detail: "hosts " + orUnknown(strings.Join(ing.Hosts, ", ")) + " → " + strings.Join(missing, ", "),
			}},
		})
	}
	return out
}

// selectedPods returns the application's pods a selector matches, and how many
// of them are ready.
func selectedPods(app *application.Application, selector map[string]string) ([]*application.Pod, int) {
	out := make([]*application.Pod, 0, len(app.Pods))
	ready := 0
	for _, p := range sortedNames(livePods(app)) {
		if !matches(selector, p.Labels) {
			continue
		}
		out = append(out, p)
		if p.Ready {
			ready++
		}
	}
	return out, ready
}

// renderSelector prints a selector the way kubectl does, sorted so the same
// selector always reads the same.
func renderSelector(selector map[string]string) string {
	parts := make([]string, 0, len(selector))
	for k, v := range selector {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}
