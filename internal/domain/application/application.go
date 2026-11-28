// Package application infers applications from Kubernetes objects.
//
// Kubernetes has no concept of an application. It has Deployments, ReplicaSets,
// Pods, Services and Ingresses, and the relationship between them is expressed
// through owner references, label selectors and naming conventions. An operator
// reconstructs that relationship in their head every time they debug something.
// This package does it once, deterministically, so the first screen can be a
// list of applications rather than a list of resource types (SPEC 3.2).
//
// The package is pure: it takes a Snapshot of already-fetched objects and
// returns applications. It does not know about Kubernetes clients, contexts or
// the terminal, which is what makes every inference rule testable by writing
// down the objects and the expected grouping.
package application

import (
	"sort"
	"strings"
	"time"
)

// OwnerRef is the part of an owner reference that grouping needs.
type OwnerRef struct {
	Kind string
	Name string
	UID  string
	// Controller marks the reference that actually manages the object. An
	// object may have several owners but at most one controller.
	Controller bool
}

// Meta is what every object contributes to grouping, whatever its kind.
type Meta struct {
	Kind      string
	Name      string
	Namespace string
	UID       string
	Labels    map[string]string
	// Annotations carries only the handful of keys that say who manages an
	// object. Annotations routinely hold a full copy of the last applied
	// manifest, and keeping all of them for every object in a cluster would
	// cost more memory than the whole snapshot.
	Annotations map[string]string
	Owners      []OwnerRef
	CreatedAt   time.Time
}

// Controller returns the owner reference that manages this object.
func (m Meta) Controller() (OwnerRef, bool) {
	for _, o := range m.Owners {
		if o.Controller {
			return o, true
		}
	}
	return OwnerRef{}, false
}

// Workload is a controller that manages pods: Deployment, StatefulSet,
// DaemonSet, Job or CronJob.
//
// Desired and Ready come from the workload's own status, because that is the
// number the cluster is working towards — counting pods would report a rollout
// that has not created its pods yet as complete.
type Workload struct {
	Meta
	Desired  int32
	Ready    int32
	Updated  int32
	Selector map[string]string
	// Replicated is false for workloads that do not have a replica count at all
	// (a CronJob), so "0 of 0 ready" is never read as a broken application.
	Replicated bool
	// Paused (Deployment) and Suspended (CronJob, Job) mean the cluster is
	// deliberately not reconciling this workload. That is a state, not a fault.
	Paused    bool
	Suspended bool
	// Stalled is set when the controller itself has given up waiting for a
	// rollout (a Deployment past its progressDeadlineSeconds). StalledReason
	// and StalledMessage are its own words.
	Stalled        bool
	StalledReason  string
	StalledMessage string
	// Failed is a Job the controller has given up on, in its own words:
	// BackoffLimitExceeded, DeadlineExceeded.
	Failed        bool
	FailedReason  string
	FailedMessage string
	// Version is what this workload's pods run, and VersionLabel its version
	// label where that differs. See Traits for the same pair on the
	// application.
	Version      string
	VersionLabel string
	// Completed is a Job that finished successfully.
	Completed bool
	// The rest describes a CronJob: its schedule as written, when it last
	// started a run, when a run last succeeded, and how many are running.
	// The two times are the whole of what Kubernetes remembers about a
	// CronJob once its Jobs have been cleaned up.
	Schedule     string
	LastSchedule time.Time
	LastSuccess  time.Time
	Active       int
	// GroupedBy is why this workload belongs to its application, captured at
	// grouping time so it never has to be recomputed to answer for itself.
	GroupedBy Reason
}

// Superseded reports a Job that a later run of the same CronJob has made
// history: it failed, and a newer Job with the same owner did not.
//
// The comparison is only among runs of one CronJob. A CronJob keeps its last
// failed run for reference, and that is not the state of a job that has
// succeeded since. A Job nobody schedules has no later run to be superseded
// by — a failed migration stays failed, whatever else ran after it.
func (w *Workload) Superseded(siblings []Workload) bool {
	owner, ok := w.Controller()
	if !ok || owner.Kind != "CronJob" || w.CreatedAt.IsZero() {
		return false
	}
	for i := range siblings {
		s := &siblings[i]
		if s.Kind != "Job" || s.Failed || !s.CreatedAt.After(w.CreatedAt) {
			continue
		}
		if o, ok := s.Controller(); ok && o.Kind == "CronJob" && o.UID == owner.UID && o.Name == owner.Name {
			return true
		}
	}
	return false
}

// Pod is one pod, reduced to what health and grouping need.
type Pod struct {
	Meta
	// Phase is the pod phase: Running, Pending, Succeeded, Failed or Unknown.
	Phase string
	Ready bool
	// Reason names the observed state when it is not simply running:
	// CrashLoopBackOff, ImagePullBackOff, OOMKilled, Unschedulable, Evicted,
	// Terminating. It is what the cluster reports, never an interpretation of
	// it — explaining the cause is the diagnosis engine's job (SPEC 11).
	Reason string
	// Message is the pod-level status message, which a failed pod uses to
	// say what its Reason alone does not: why it was evicted.
	Message  string
	Restarts int32
	Node     string
	// Containers carry the detail a diagnosis reasons about: which container,
	// which exit code, what the kubelet said about it.
	Containers []Container
	// Scheduled is false while no node has accepted the pod; the reason and
	// message then carry the scheduler's own verdict.
	Scheduled        bool
	ScheduledReason  string
	ScheduledMessage string
	// Claims are the PersistentVolumeClaims the pod mounts, in the order the
	// spec lists them.
	Claims []string
	// References are the hosts the pod's environment points at, each with the
	// variable that names it. The values themselves are never kept: a
	// connection string is where passwords live.
	References []Reference
	// ConfigSources are the ConfigMaps the environment is filled from, which
	// is where a connection string lives as often as in the pod itself.
	ConfigSources []ConfigSource
	// Overhead is what the pod's RuntimeClass adds on top of its containers —
	// a sandbox such as Kata or gVisor — and the scheduler reserves it too.
	Overhead Amounts
	// Spread is true when the pod template asks the scheduler to keep its
	// replicas apart: a topology spread constraint or pod anti-affinity.
	Spread bool
	// DeletingSince is when the pod was asked to go away, zero while it is not
	// being deleted; Finalizers are what may be holding it.
	DeletingSince time.Time
	Grace         time.Duration
	Finalizers    []string
	// GroupedBy is why this pod belongs to its application, captured at
	// grouping time so it never has to be recomputed to answer for itself.
	GroupedBy Reason
}

// Container is one container's state inside a pod.
//
// Both the current and the previous state are kept: a container in
// CrashLoopBackOff is *waiting* right now, and the only thing that explains why
// is how its last run ended.
type Container struct {
	Name    string
	Image   string
	ImageID string // Runtime-reported image identity; empty when not observed.
	Ready   bool
	// Init marks an init container, which blocks everything after it.
	Init     bool
	Restarts int32
	// State is "running", "waiting" or "terminated".
	State   string
	Reason  string
	Message string
	// ExitCode is meaningful only for a terminated container.
	ExitCode int32
	// LastReason and LastExitCode describe the previous run of a container that
	// has restarted.
	LastReason   string
	LastExitCode int32
	// LastFinishedAt is when that previous run ended, zero when unknown. It
	// is what separates a container that was killed a minute ago from one
	// that was killed last week and has run cleanly since.
	LastFinishedAt time.Time
	// StartedAt is when the current run started, zero unless it is running.
	StartedAt time.Time
	// OOMKilled is true when this container, or its previous run, was killed
	// for exceeding its memory limit.
	OOMKilled bool
	// Requests is what the spec asked the scheduler to reserve and Limits what
	// the kubelet will not let the container exceed: CPU in millicores, memory
	// in bytes. The flags beside them separate "the spec set none" from "the
	// spec set zero" — an unsized container is placed anywhere and throttled by
	// nothing, which is a fact about the workload, not a zero.
	Requests Amounts
	Limits   Amounts
	// Sidecar marks an init container with restartPolicy Always. It runs
	// beside the regular containers rather than before them, so its request
	// adds to the pod's instead of being absorbed by the init-phase maximum.
	Sidecar bool
	// Ports are the ports the spec declares. Declaring a port is documentation
	// to Kubernetes — a process may listen on one it never declared — except
	// for a Service's named targetPort, which only resolves against these.
	Ports []ContainerPort
}

// ContainerPort is one declared container port.
type ContainerPort struct {
	Name     string
	Port     int32
	Protocol string
}

// Amounts is the CPU and memory of one container or one rollup: millicores and
// bytes, so the numbers add without carrying a unit around.
//
// HasCPU and HasMemory record whether anything was set at all. Without them a
// container with no request and a container asking for nothing are the same
// number, and the whole point of a usage view is telling those two apart.
type Amounts struct {
	CPUMilli    int64
	MemoryBytes int64
	HasCPU      bool
	HasMemory   bool
}

// Add sums two sets of amounts, keeping "something was set" if either had it.
func (a Amounts) Add(b Amounts) Amounts {
	return Amounts{
		CPUMilli:    a.CPUMilli + b.CPUMilli,
		MemoryBytes: a.MemoryBytes + b.MemoryBytes,
		HasCPU:      a.HasCPU || b.HasCPU,
		HasMemory:   a.HasMemory || b.HasMemory,
	}
}

// Max takes the larger of each amount, which is how the init phase of a pod
// contributes to what the scheduler reserves for it.
func (a Amounts) Max(b Amounts) Amounts {
	out := Amounts{HasCPU: a.HasCPU || b.HasCPU, HasMemory: a.HasMemory || b.HasMemory}
	out.CPUMilli = max64(a.CPUMilli, b.CPUMilli)
	out.MemoryBytes = max64(a.MemoryBytes, b.MemoryBytes)
	return out
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// Terminal reports whether the pod has finished and is not expected to run
// again, which is the normal end state for a Job's pods.
//
// The receiver is a pointer only because a Pod is several hundred bytes and
// this is called once per pod per render.
func (p *Pod) Terminal() bool { return p.Phase == "Succeeded" }

// Failed reports a pod whose phase is Failed: every container has stopped and
// the kubelet will not start them again. Under a controller that keeps a
// replica count this is a corpse, already replaced; on its own, or under a
// Job, it is the outcome.
func (p *Pod) Failed() bool { return p.Phase == "Failed" }

// Discarded reports a failed pod that its node gave up on rather than one
// that ran and failed: evicted, shut down with the machine, preempted. Under
// a controller with a replica count such a pod has been replaced. A Job's
// pod that exited with an error is not this — it is the Job's result — even
// when a Deployment happens to share its application.
func (p *Pod) Discarded() bool {
	if !p.Failed() {
		return false
	}
	if ref, ok := p.Controller(); ok && ref.Kind == "Job" {
		return false
	}
	switch p.Reason {
	case "Evicted", "Shutdown", "NodeShutdown", "Terminated", "NodeAffinity", "Preempting", "NodeLost":
		return true
	}
	return false
}

// Service is one service and the pods it selects.
type Service struct {
	Meta
	Type      string
	ClusterIP string
	Selector  map[string]string
	Ports     []string
	// Targets is each port with where it sends traffic, which is what a
	// "connection refused" behind a healthy service usually comes down to.
	Targets []ServicePort
	// GroupedBy is why this service belongs to its application, captured at
	// grouping time so it never has to be recomputed to answer for itself.
	GroupedBy Reason
}

// ServicePort is one port of a Service. TargetPort is either a number or the
// name of a container port, exactly as the spec wrote it.
type ServicePort struct {
	Name       string
	Port       int32
	TargetPort string
	Protocol   string
}

// Ingress is one ingress and the services it routes to.
type Ingress struct {
	Meta
	Hosts    []string
	Backends []string
	// TLSSecrets are the Secrets the ingress serves certificates from.
	TLSSecrets []string
	// Gateways are the Gateways a Gateway API route attaches to, and Rejected
	// what those Gateways said when they did not take it: one line each, in
	// the controller's words. Both are empty for an Ingress, which has no
	// such handshake. The Kind in Meta says which of the two this is.
	Gateways []string
	Rejected []string
	// Unresolved is the other thing a Gateway reports: it took the route, and
	// a backend the route names does not resolve.
	Unresolved []string
	// GroupedBy is why this ingress belongs to its application, captured at
	// grouping time so it never has to be recomputed to answer for itself.
	GroupedBy Reason
}

// Event is one Kubernetes event, reduced to what an explanation needs.
//
// Events are the cluster's own account of what happened, and Correlux shows
// them as such: quoted, attributed and never rewritten into something the
// cluster did not say (SPEC 13).
type Event struct {
	Meta
	// Type is "Normal" or "Warning".
	Type    string
	Reason  string
	Message string
	Count   int32
	// About identifies the object the event is about.
	About ObjectRef
	// LastSeen is when the event last occurred.
	LastSeen time.Time
}

// ObjectRef points at an object an event or a diagnosis is about.
type ObjectRef struct {
	Kind string
	Name string
	UID  string
}

// EndpointSet is how many addresses one service currently routes to. Zero ready
// endpoints is the most common reason a healthy-looking application serves
// nothing at all.
type EndpointSet struct {
	Service   string
	Namespace string
	Ready     int
	NotReady  int
}

// Node is the state of one node an application's pods run on.
type Node struct {
	Meta
	Ready         bool
	Unschedulable bool
	// Pressure names the pressure conditions that are currently true
	// (MemoryPressure, DiskPressure, PIDPressure).
	Pressure []string
	// Reason and Message come from the Ready condition when it is not true.
	Reason  string
	Message string
	// Capacity is what the machine has; Allocatable is what is left for pods
	// after the kubelet's own reservations. Allocatable is the denominator of
	// every "how full is this node" question, because it is the number the
	// scheduler works with.
	Capacity    Capacity
	Allocatable Capacity
}

// Capacity is a machine-sized amount of the three things a node runs out of.
// Pods is the kubelet's own limit on how many it will accept, which a node
// reaches long before it runs out of either of the other two.
type Capacity struct {
	CPUMilli    int64
	MemoryBytes int64
	Pods        int64
}

// Claim is a PersistentVolumeClaim's binding state.
type Claim struct {
	Meta
	// Phase is Pending, Bound or Lost.
	Phase        string
	StorageClass string
	Volume       string
}

// Context is the extra evidence a diagnosis needs.
//
// It is deliberately separate from Snapshot: the dashboard refreshes on a timer
// and must stay cheap, while events, endpoints, nodes and claims are fetched
// for one application at the moment someone asks why it is broken (ADR 6).
type Context struct {
	// Scope is the namespace the context covers.
	Scope     string
	Events    []Event
	Endpoints []EndpointSet
	Nodes     []Node
	Claims    []Claim
	// Revisions are the Deployments' ReplicaSets with their pod templates,
	// which is what answers "what changed?" (see Revision).
	Revisions []Revision
	// Policies are the NetworkPolicies in scope, Certificates the
	// cert-manager certificates, GitOps the Flux objects that manage the
	// applications, and Releases the latest revision of each Helm release.
	// Each is empty when its API is not installed, which is not a gap.
	Policies     []NetworkPolicy
	Autoscalers  []Autoscaler
	Budgets      []DisruptionBudget
	Certificates []Certificate
	GitOps       []GitOpsObject
	Releases     []HelmRelease
	// ConfigReferences are the hosts named in the ConfigMaps the pods take
	// their environment from, reduced to key and host at collection.
	ConfigReferences []ConfigReference
	Gaps             []Gap
	FetchedAt        time.Time
}

// NetworkPolicy is the part of a policy that decides whether traffic to a
// pod is allowed at all. A selector with match expressions is recorded as
// such rather than evaluated half-way.
type NetworkPolicy struct {
	Meta
	MatchLabels    map[string]string
	HasExpressions bool
	// Ingress and Egress say whether the policy restricts that direction;
	// the rule counts say how many allow rules it has. A restricted
	// direction with no rules denies everything.
	Ingress      bool
	IngressRules int
	Egress       bool
	EgressRules  int
}

// Selects reports whether the policy applies to a pod with these labels, and
// whether that answer is known at all.
func (n *NetworkPolicy) Selects(labels map[string]string) (selects, known bool) {
	if n.HasExpressions {
		return false, false
	}
	for k, v := range n.MatchLabels {
		if labels[k] != v {
			return false, true
		}
	}
	return true, true
}

// Autoscaler is a HorizontalPodAutoscaler and what it says about itself.
type Autoscaler struct {
	Meta
	TargetKind string
	TargetName string
	Min        int32
	Max        int32
	Current    int32
	Desired    int32
	// Conditions are the controller's own: AbleToScale, ScalingActive and
	// ScalingLimited, keyed by type.
	Conditions map[string]Condition
}

// Condition is one status condition, quoted.
type Condition struct {
	Status  string
	Reason  string
	Message string
}

// DisruptionBudget is a PodDisruptionBudget: how many of the pods it covers
// may be evicted right now.
type DisruptionBudget struct {
	Meta
	MatchLabels    map[string]string
	HasExpressions bool
	// NoSelector is a budget without a selector, which covers no pods at all
	// — unlike an empty selector, which covers every pod in the namespace.
	NoSelector         bool
	DisruptionsAllowed int32
	CurrentHealthy     int32
	DesiredHealthy     int32
	ExpectedPods       int32
}

// Selects reports whether the budget covers a pod with these labels, and
// whether that is known.
func (b *DisruptionBudget) Selects(labels map[string]string) (selects, known bool) {
	if b.HasExpressions {
		return false, false
	}
	if b.NoSelector {
		return false, true
	}
	if len(b.MatchLabels) == 0 {
		// An empty selector in policy/v1 selects every pod in the namespace.
		return true, true
	}
	for k, v := range b.MatchLabels {
		if labels[k] != v {
			return false, true
		}
	}
	return true, true
}

// Certificate is a cert-manager Certificate, reduced to its own verdict.
type Certificate struct {
	Meta
	SecretName string
	DNSNames   []string
	Issuer     string
	// Ready is the Ready condition; ReadyKnown is false when the controller
	// has not reported one yet.
	Ready      bool
	ReadyKnown bool
	Reason     string
	Message    string
	NotAfter   time.Time
	// RenewalTime is when cert-manager plans to renew, zero when it has not
	// said. A certificate is only late once this has passed.
	RenewalTime time.Time
}

// GitOpsObject is a Flux Kustomization or HelmRelease with its Ready
// condition, in the controller's own words.
type GitOpsObject struct {
	Meta
	Ready      bool
	ReadyKnown bool
	Reason     string
	Message    string
	Suspended  bool
	// Revision is the source revision last applied.
	Revision string
	// The rest is Argo CD's vocabulary, empty for a Flux object. Sync is
	// "Synced" or "OutOfSync" and Health its roll-up of the resources.
	// Operation is how the last sync ended ("Succeeded", "Failed", "Error",
	// "Running") with the controller's message. Automated says whether Argo
	// syncs by itself, and Errors are its *Error conditions, quoted.
	Sync string
	// TargetNamespace is where an Argo CD Application deploys to, empty when
	// it does not name one.
	TargetNamespace  string
	Health           string
	Operation        string
	OperationMessage string
	Automated        bool
	Errors           []string
}

// HelmRelease is the newest revision Helm recorded for one release, read
// from the labels on its storage Secret — never from the Secret's contents.
type HelmRelease struct {
	Name      string
	Namespace string
	Revision  int
	// Status is Helm's own word: deployed, failed, pending-install,
	// pending-upgrade, pending-rollback, superseded, uninstalling.
	Status    string
	UpdatedAt time.Time
}

// Node returns the node with the given name.
func (c *Context) Node(name string) (Node, bool) {
	for _, n := range c.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}

// EndpointsFor returns the endpoint counts of one service.
func (c *Context) EndpointsFor(namespace, service string) (EndpointSet, bool) {
	for _, e := range c.Endpoints {
		if e.Namespace == namespace && e.Service == service {
			return e, true
		}
	}
	return EndpointSet{}, false
}

// ClaimByName returns one PersistentVolumeClaim.
func (c *Context) ClaimByName(namespace, name string) (Claim, bool) {
	for _, claim := range c.Claims {
		if claim.Namespace == namespace && claim.Name == name {
			return claim, true
		}
	}
	return Claim{}, false
}

// EventsAbout returns the events about one object, newest first.
func (c *Context) EventsAbout(uid, name string) []Event {
	var out []Event
	for i := range c.Events {
		e := &c.Events[i]
		if (uid != "" && e.About.UID == uid) || (e.About.UID == "" && e.About.Name == name) {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

// Gap records something the snapshot could not read: a kind the user may not
// list, an API that is not served, a group whose aggregated API server is down.
// The UI shows gaps, because "no ingresses" and "you may not list ingresses"
// must never look the same (SPEC 20).
type Gap struct {
	Kind   string
	Reason string
	// Scope is the namespace the kind could not be read in. It is empty when
	// the read covered one scope the reader already knows about, and set when
	// several were read at once — a fleet scoped to a few namespaces — where
	// "Ingresses not permitted" without a namespace names no fact at all.
	Scope string
}

// WholeScopeKind is the Gap kind used when nothing at all could be read in a
// scope, rather than one kind of it. It is a word rather than a kind because
// that is what it is: not the Deployments, everything.
const WholeScopeKind = "object"

// Snapshot is one bounded, point-in-time read of a scope.
type Snapshot struct {
	// Scope is the namespace the snapshot covers, empty for all namespaces.
	Scope     string
	Workloads []Workload
	// Owners are objects that exist only to connect pods to their controller —
	// ReplicaSets, chiefly. They are never shown as workloads themselves,
	// because nobody thinks of "payments-7d8f" as an application.
	Owners    []Meta
	Pods      []Pod
	Services  []Service
	Ingresses []Ingress
	// Namespaces are the namespaces in scope with their labels, which is
	// where many teams write down who owns what. It is empty for an account
	// that may not read namespaces, and that is not a gap worth reporting:
	// nothing on screen is missing, only less of it is labelled.
	Namespaces []Meta
	Gaps       []Gap
	// Truncated is true when a list hit its page limit, so the applications
	// derived from it are a subset rather than the whole scope.
	Truncated bool
	FetchedAt time.Time
}

// MergeSnapshots joins several scoped reads into one.
//
// It exists because a scope can be a handful of namespaces rather than one:
// the API server is asked for each of them separately, and what comes back is
// one snapshot, because namespaces are disjoint and an application never
// straddles two of them.
//
// The result is only as fresh as its oldest part, and says so: FetchedAt is
// the earliest of them, never the most flattering.
func MergeSnapshots(snaps ...Snapshot) Snapshot {
	out := Snapshot{}
	scopes := make([]string, 0, len(snaps))
	seenGap := map[string]bool{}
	for _, s := range snaps {
		if s.Scope != "" {
			scopes = append(scopes, s.Scope)
		}
		out.Workloads = append(out.Workloads, s.Workloads...)
		out.Owners = append(out.Owners, s.Owners...)
		out.Pods = append(out.Pods, s.Pods...)
		out.Services = append(out.Services, s.Services...)
		out.Ingresses = append(out.Ingresses, s.Ingresses...)
		out.Namespaces = append(out.Namespaces, s.Namespaces...)
		for _, gap := range s.Gaps {
			// The same kind denied in three namespaces is one fact about the
			// cluster, not three.
			key := gap.Kind + "\x00" + gap.Reason + "\x00" + gap.Scope
			if seenGap[key] {
				continue
			}
			seenGap[key] = true
			out.Gaps = append(out.Gaps, gap)
		}
		out.Truncated = out.Truncated || s.Truncated
		if out.FetchedAt.IsZero() || (!s.FetchedAt.IsZero() && s.FetchedAt.Before(out.FetchedAt)) {
			out.FetchedAt = s.FetchedAt
		}
	}
	out.Scope = strings.Join(scopes, ", ")
	return out
}

// Manager is what put an application in the cluster: a Helm release, a Flux
// Kustomization or HelmRelease, an Argo CD application.
//
// It is read from the labels and annotations those tools write on what they
// create, so Correlux supports them by recognising their handwriting rather
// than by talking to them. Nothing has to be installed for Correlux to work,
// and when one of them is installed its objects are reachable like any other
// (SPEC 2).
type Manager struct {
	// Tool is "Helm", "Flux" or "Argo CD".
	Tool string
	// Kind is the object to look at: "HelmRelease", "Kustomization",
	// "Application", or empty for a plain Helm release with no operator.
	Kind string
	Name string
	// Namespace is where that object lives, which for Flux is often not the
	// namespace of the workloads it manages.
	Namespace string
}

// Known reports whether an application has a manager at all.
func (m Manager) Known() bool { return m.Tool != "" }

// Label renders the manager for one line of screen.
func (m Manager) Label() string {
	if !m.Known() {
		return ""
	}
	if m.Name == "" {
		return m.Tool
	}
	return m.Tool + " " + m.Name
}

// Problem is a pod state worth naming on the dashboard, with how many pods are
// in it.
type Problem struct {
	Reason string
	Count  int
}

// Application is one inferred application: everything that belongs together,
// with the health that follows from it.
type Application struct {
	Name      string
	Namespace string
	Health    Health
	// Summary states the observed facts behind Health — "0 of 3 pods ready" —
	// and never a cause.
	Summary string

	Workloads []Workload
	Pods      []Pod
	Services  []Service
	Ingresses []Ingress

	DesiredPods int32
	ReadyPods   int32
	Restarts    int32
	// Manager is what deployed this, when it left a trace saying so.
	Manager  Manager
	Problems []Problem
	// Traits are what its labels say about it: system, version, team, role.
	Traits Traits
	// DependsOn are the applications this one names as something it talks
	// to, and UsedBy the ones that name it. See linkDependencies.
	DependsOn []Dependency
	UsedBy    []string
	// Leftover counts pods that failed for good and were replaced — evicted,
	// shut down with their node — and are still listed. They are not part of
	// the application any more, and they are not nothing either.
	Leftover int
	// CreatedAt is the age of the oldest object in the application.
	CreatedAt time.Time
}

// Key identifies an application within a cluster.
func (a *Application) Key() string { return a.Namespace + "/" + a.Name }

// ProblemSummary renders the pod problems as one line, worst first.
func (a *Application) ProblemSummary() string {
	out := ""
	for _, p := range a.Problems {
		if out != "" {
			out += ", "
		}
		out += itoa(p.Count) + " " + p.Reason
	}
	return out
}

// Counts summarises a set of applications by health, for a one-line status.
type Counts struct {
	Total    int
	Healthy  int
	Degraded int
	Down     int
	Unknown  int
}

// Summarise counts applications by health.
func Summarise(apps []Application) Counts {
	return SummariseBy(apps, func(a *Application) Health { return a.Health })
}

// SummariseBy counts applications by a health the caller derives — the one
// with the diagnosis folded in, where that is what the rows beside the count
// are showing.
func SummariseBy(apps []Application, health func(*Application) Health) Counts {
	c := Counts{Total: len(apps)}
	for i := range apps {
		switch health(&apps[i]) {
		case Healthy:
			c.Healthy++
		case Degraded:
			c.Degraded++
		case Down:
			c.Down++
		default:
			c.Unknown++
		}
	}
	return c
}

// itoa avoids pulling strconv into a file that formats exactly one number.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
