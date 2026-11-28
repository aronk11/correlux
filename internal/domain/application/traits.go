package application

import (
	"sort"
	"strings"
)

// Traits are what an application's own labels say about it beyond its name:
// the larger system it is a part of, the version it runs, who owns it, which
// environment it is, and where somebody wrote down how to fix it.
//
// None of it is inferred. Every field is a label or annotation somebody put
// on the workloads, read in the order the conventions rank them, and a field
// nobody set stays empty — a column of guesses is worse than a missing one.
// They are what the dashboard groups and filters by, because "everything of
// the checkout system" and "everything team payments owns" are the questions
// a namespace list does not answer.
type Traits struct {
	// System is app.kubernetes.io/part-of: the larger application this one is
	// a piece of.
	System string
	// Components are the distinct app.kubernetes.io/component values of the
	// workloads, sorted: "controller, webhook".
	Components []string
	// Version is what is running: the image tag of the pods' main container,
	// or the version label where the tag says nothing ("latest", a digest, a
	// commit hash) or there are no pods to ask. Two values mean two versions
	// are running at once, which is what a rollout in progress looks like.
	Version string
	// VersionLabel is the version label when it differs from what the pods
	// run. Usually the label was written once and the image has been bumped
	// since; sometimes the label is a chart's or a distribution's version on
	// purpose. Both are shown and neither is called wrong.
	VersionLabel string
	// Team is who owns it, Environment where it sits in the path to
	// production. Both come from labels organisations name differently, so a
	// handful of common spellings are read.
	Team        string
	Environment string
	// TeamFrom and EnvironmentFrom are "namespace" when the label was read
	// off the namespace because no workload carried one. Inherited is still
	// read, never guessed, and it is still worth saying which it was.
	TeamFrom        string
	EnvironmentFrom string
	// Runbook, Repository and Chat are the a8r.io annotations: where to read
	// what to do, where the code lives and where to ask.
	Runbook    string
	Repository string
	Chat       string
	// Role is what the application is to the cluster, when it is one of the
	// well-known pieces of a platform.
	Role Role
}

// The label spellings read for each trait, most specific convention first.
var (
	systemLabels  = []string{"app.kubernetes.io/part-of"}
	versionLabels = []string{"app.kubernetes.io/version", "version", "tags.datadoghq.com/version"}
	teamLabels    = []string{"app.kubernetes.io/team", "team", "owner", "squad", "tribe",
		"tags.datadoghq.com/team", "backstage.io/owner"}
	environmentLabels = []string{"app.kubernetes.io/environment", "environment", "env", "stage",
		"tags.datadoghq.com/env"}
	componentLabels = []string{"app.kubernetes.io/component", "component", "tier"}
)

// The annotations kept for traits. They are few on purpose: see Meta.
const (
	annotationOwner      = "a8r.io/owner"
	annotationRunbook    = "a8r.io/runbook"
	annotationRepository = "a8r.io/repository"
	annotationChat       = "a8r.io/chat"
)

// TraitAnnotations are the annotation keys a collector must keep for traits
// to be readable. Everything else in an object's annotations is dropped.
var TraitAnnotations = []string{annotationOwner, annotationRunbook, annotationRepository, annotationChat,
	annotationDependencies}

// Labels are an organisation's own spellings of the labels no standard
// names. They are read before the built-in ones, so a cluster that carries
// both acme.io/team and a stray "owner" label shows the one its people use.
type Labels struct {
	// Application are the keys that name the application an object belongs
	// to, read before app.kubernetes.io/instance and the rest. It is the
	// answer for a cluster where the instance label does not mean "one
	// application" — Argo CD's label tracking writes the name of a whole
	// app-of-apps there — and app.kubernetes.io/name, or a company label,
	// does.
	Application []string
	Team        []string
	Environment []string
	System      []string
}

func withCustom(custom, builtin []string) []string {
	if len(custom) == 0 {
		return builtin
	}
	out := make([]string, 0, len(custom)+len(builtin))
	out = append(out, custom...)
	return append(out, builtin...)
}

// readTraits derives the traits from the application's members. Workloads
// speak first, because their labels are what somebody wrote; pods are asked
// only where no workload answered, which is every application an operator
// runs without a Deployment in between.
func (a *Application) readTraits(custom Labels, namespace Meta) {
	teams := withCustom(custom.Team, teamLabels)
	environments := withCustom(custom.Environment, environmentLabels)
	systems := withCustom(custom.System, systemLabels)

	metas := make([]Meta, 0, len(a.Workloads)+len(a.Pods))
	for i := range a.Workloads {
		metas = append(metas, a.Workloads[i].Meta)
	}
	for i := range a.Pods {
		metas = append(metas, a.Pods[i].Meta)
	}

	t := Traits{
		System:      a.agreedLabel(systems),
		Team:        a.agreedLabel(teams),
		Environment: a.agreedLabel(environments),
		Runbook:     firstAnnotation(metas, annotationRunbook),
		Repository:  firstAnnotation(metas, annotationRepository),
		Chat:        firstAnnotation(metas, annotationChat),
	}
	if t.Team == "" {
		t.Team = firstAnnotation(metas, annotationOwner)
	}
	// The namespace speaks where no workload did. Teams label the namespace
	// they were given far more often than every Deployment in it.
	inherit := []Meta{namespace}
	if t.Team == "" {
		if t.Team = firstLabel(inherit, teams); t.Team == "" {
			t.Team = firstAnnotation(inherit, annotationOwner)
		}
		if t.Team != "" {
			t.TeamFrom = "namespace"
		}
	}
	if t.Environment == "" {
		if t.Environment = firstLabel(inherit, environments); t.Environment != "" {
			t.EnvironmentFrom = "namespace"
		}
	}
	if t.System == "" {
		t.System = firstLabel(inherit, systems)
	}
	t.Version, t.VersionLabel = a.readVersions()

	seen := map[string]bool{}
	for i := range a.Workloads {
		for _, key := range componentLabels {
			if v := strings.TrimSpace(a.Workloads[i].Labels[key]); v != "" {
				if !seen[v] {
					seen[v] = true
					t.Components = append(t.Components, v)
				}
				break
			}
		}
	}
	sort.Strings(t.Components)

	t.Role = roleOf(a)
	a.Traits = t
}

func firstLabel(metas []Meta, keys []string) string {
	for _, key := range keys {
		for i := range metas {
			if v := strings.TrimSpace(metas[i].Labels[key]); v != "" {
				return v
			}
		}
	}
	return ""
}

func firstAnnotation(metas []Meta, key string) string {
	for i := range metas {
		if v := strings.TrimSpace(metas[i].Annotations[key]); v != "" {
			return v
		}
	}
	return ""
}

// agreedLabel reads a label the workloads agree on.
//
// One application is often several workloads, and each can carry its own
// value: a release bundles a subchart that is "part of" something else, an
// umbrella holds services of two teams. The first workload's value is then
// not the application's — it is whichever name sorts first. The value shown
// is the one most workloads carry; where none leads, nothing is shown, which
// is the truth about an application that is part of two things. Pods are
// asked only when no workload says anything.
func (a *Application) agreedLabel(keys []string) string {
	value := func(m Meta) string {
		for _, key := range keys {
			if v := strings.TrimSpace(m.Labels[key]); v != "" {
				return v
			}
		}
		return ""
	}
	var values []string
	for i := range a.Workloads {
		if v := value(a.Workloads[i].Meta); v != "" {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		for i := range a.Pods {
			if v := value(a.Pods[i].Meta); v != "" {
				values = append(values, v)
			}
		}
	}
	best, _ := leading(values)
	return best
}

// leading returns the value that occurs strictly more often than any other,
// and how often. A tie leads nowhere.
func leading(values []string) (string, int) {
	counts := map[string]int{}
	for _, v := range values {
		counts[v]++
	}
	best, bestN, tied := "", 0, false
	for v, n := range counts {
		switch {
		case n > bestN:
			best, bestN, tied = v, n, false
		case n == bestN:
			tied = true
			if v < best {
				best = v
			}
		}
	}
	if tied {
		return "", 0
	}
	return best, bestN
}

// podsOf returns the application's pods that one of its workloads owns, read
// off the ownership path recorded when they were grouped. An application of a
// single workload owns all of its pods by construction.
func (a *Application) podsOf(w *Workload) []Pod {
	if len(a.Workloads) == 1 {
		return a.Pods
	}
	link := w.Kind + "/" + w.Name
	var out []Pod
	for i := range a.Pods {
		for _, step := range a.Pods[i].GroupedBy.Chain {
			if step == link {
				out = append(out, a.Pods[i])
				break
			}
		}
	}
	return out
}

// readVersions gives every workload its version and the application one of
// its own.
//
// "Two versions at once means a rollout" only holds for one image. An
// application made of several — Argo CD with its Redis, a monitoring stack
// with Grafana and four exporters — runs several versions by design, and
// joining their tags printed "7.4.0-alpine, v2.12.3" as the version of Argo
// CD. So: one image, its tag, with the label beside it where they differ.
// Several images, the version label most of the workloads agree on, because
// that is how a chart says what the release is; without one, "mixed", and the
// workloads carry their own.
func (a *Application) readVersions() (shown, label string) {
	counted := 0
	var labels []string
	for i := range a.Workloads {
		w := &a.Workloads[i]
		own := ""
		for _, key := range versionLabels {
			if v := strings.TrimSpace(w.Labels[key]); v != "" {
				own = v
				break
			}
		}
		w.Version, w.VersionLabel = version(own, imageVersion(a.podsOf(w)))
		if w.Kind == "Job" {
			if owner, ok := w.Controller(); ok && owner.Kind == "CronJob" {
				continue // last night's run carries last night's version
			}
		}
		counted++
		if own != "" {
			labels = append(labels, own)
		}
	}

	repositories := map[string]bool{}
	for i := range a.Pods {
		p := &a.Pods[i]
		if p.Terminal() || p.Failed() {
			continue
		}
		if c := mainContainer(p); c != nil && c.Image != "" {
			repositories[ImageRepository(c.Image)] = true
		}
	}
	if len(repositories) <= 1 {
		return version(labelVersion(a.Workloads, a.Pods), imageVersion(a.Pods))
	}
	if best, n := leading(labels); best != "" && n*2 > counted {
		return best, ""
	}
	if image := imageVersion(a.Pods); image != "mixed" && !strings.Contains(image, ", ") {
		return image, "" // different images, one tag: a distribution versioned as one
	}
	return "mixed", ""
}

// labelVersion reads the version label. Workloads are asked first, and all of
// them: a release of several components can carry several versions, and
// printing whichever sorts first as "the" version was a coin toss. A
// CronJob's old Jobs are not asked — they carry the version of the night
// they ran.
func labelVersion(workloads []Workload, pods []Pod) string {
	var values []string
	seen := map[string]bool{}
	add := func(m Meta) {
		for _, key := range versionLabels {
			if v := strings.TrimSpace(m.Labels[key]); v != "" {
				if !seen[v] {
					seen[v] = true
					values = append(values, v)
				}
				return
			}
		}
	}
	for i := range workloads {
		if workloads[i].Kind == "Job" {
			if owner, ok := workloads[i].Controller(); ok && owner.Kind == "CronJob" {
				continue
			}
		}
		add(workloads[i].Meta)
	}
	if len(values) == 0 {
		for i := range pods {
			if !pods[i].Terminal() && !pods[i].Failed() {
				add(pods[i].Meta)
			}
		}
	}
	return joinVersions(values)
}

func joinVersions(values []string) string {
	sort.Strings(values)
	switch len(values) {
	case 0:
		return ""
	case 1:
		return values[0]
	case 2:
		return values[0] + ", " + values[1]
	default:
		return "mixed"
	}
}

// version decides between what the label says and what the pods run, and
// returns the label as well when the two disagree.
//
// The image wins when its tag is a version. The label wins when the tag is
// not one — "latest", a digest or a commit hash name a build, and "2.4.1" is
// what a person wants to read — or when nothing is running.
func version(label, image string) (shown, disagreeing string) {
	switch {
	case image == "":
		return label, ""
	case label == "":
		return image, ""
	case !meaningfulTag(image):
		return label, ""
	case sameVersion(label, image):
		return image, ""
	default:
		return image, label
	}
}

// meaningfulTag reports whether an image version reads as a version. Every
// tag in it must: "1.9, latest" is not one.
func meaningfulTag(image string) bool {
	if image == "mixed" {
		return true
	}
	for _, tag := range strings.Split(image, ", ") {
		lower := strings.ToLower(tag)
		if lower == "latest" || lower == "main" || lower == "master" || lower == "stable" ||
			strings.HasPrefix(tag, "@") || commitLike(strings.TrimPrefix(lower, "sha-")) {
			return false
		}
	}
	return true
}

// commitLike reports a string of seven or more hex digits with at least one
// letter in it: a commit hash, not "20240101".
func commitLike(s string) bool {
	if len(s) < 7 {
		return false
	}
	letter := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
			letter = true
		default:
			return false
		}
	}
	return letter
}

// sameVersion reports whether a label and an image tag name the same
// version: equal without a leading "v", or the tag is the label with a
// build suffix ("1.9.0-alpine", "1.9.0_build7").
func sameVersion(label, image string) bool {
	norm := func(s string) string { return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "v") }
	l := norm(label)
	for _, tag := range strings.Split(image, ", ") {
		t := norm(tag)
		if t == l {
			return true
		}
		if rest, ok := strings.CutPrefix(t, l); ok && l != "" && (rest[0] == '-' || rest[0] == '_' || rest[0] == '+') {
			return true
		}
	}
	return false
}

// imageVersion reads the version off the images the pods run, for the many
// applications nobody labelled with one.
//
// Only the first regular container of each pod is asked: it is the
// application by every chart's convention, and a mesh sidecar's tag says
// nothing about what was deployed. Pods that have finished are left out, or a
// CronJob would report every version it ever ran. More than two distinct
// tags is not a version, it is a list, and reads as "mixed".
func imageVersion(pods []Pod) string {
	var tags []string
	seen := map[string]bool{}
	for i := range pods {
		p := &pods[i]
		if p.Terminal() || p.Phase == "Failed" {
			continue
		}
		if c := mainContainer(p); c != nil {
			if tag := ImageTag(c.Image); tag != "" && !seen[tag] {
				seen[tag] = true
				tags = append(tags, tag)
			}
		}
	}
	sort.Strings(tags)
	switch len(tags) {
	case 0:
		return ""
	case 1:
		return tags[0]
	case 2:
		return tags[0] + ", " + tags[1]
	default:
		return "mixed"
	}
}

// meshProxies are the containers a service mesh puts into a pod. With
// holdApplicationUntilProxyStarts Istio lists its proxy first, and the proxy
// is never the application.
var meshProxies = map[string]bool{"istio-proxy": true, "linkerd-proxy": true}

// mainContainer is the container that is the application: the first regular
// one, by every chart's convention, that is not a mesh proxy.
func mainContainer(p *Pod) *Container {
	var first *Container
	for i := range p.Containers {
		c := &p.Containers[i]
		if c.Init {
			continue
		}
		if !meshProxies[c.Name] {
			return c
		}
		if first == nil {
			first = c
		}
	}
	return first
}

// ImageTag is the tag of an image reference, or a shortened digest for an
// image pinned by one. An image with neither runs "latest", and saying so is
// the point: it is the tag that explains why two pods of one ReplicaSet run
// different code.
func ImageTag(image string) string {
	image = strings.TrimSpace(image)
	if image == "" {
		return ""
	}
	name, digest, pinned := strings.Cut(image, "@")
	// The tag separator is the last colon after the last slash; a colon before
	// that is a registry port.
	tag := ""
	if slash := strings.LastIndex(name, "/"); strings.LastIndex(name, ":") > slash {
		tag = name[strings.LastIndex(name, ":")+1:]
	}
	switch {
	case tag != "":
		return tag
	case pinned:
		_, hex, ok := strings.Cut(digest, ":")
		if !ok {
			hex = digest
		}
		if len(hex) > 12 {
			hex = hex[:12]
		}
		return "@" + hex
	default:
		return "latest"
	}
}

// ImageRepository is an image reference without its registry host, tag and
// digest: "ingress-nginx/controller" for
// "registry.k8s.io/ingress-nginx/controller:v1.11.2@sha256:…".
func ImageRepository(image string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(image), "@")
	if slash := strings.LastIndex(name, "/"); strings.LastIndex(name, ":") > slash {
		name = name[:strings.LastIndex(name, ":")]
	}
	// The first segment is a registry host when it could not be anything
	// else: it has a dot or a port, or it is localhost.
	if first, rest, ok := strings.Cut(name, "/"); ok &&
		(strings.ContainsAny(first, ".:") || first == "localhost") {
		name = rest
	}
	return name
}
