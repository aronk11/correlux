// Package operations knows what the controllers around Kubernetes can be
// asked to do, and how each of them is asked.
//
// A controller takes an instruction in one of three ways: a field in the
// object's spec, an annotation it watches for, or the object's absence. None
// of them is discoverable from the API server, so each entry here is a
// contract read from the controller's own source and written down once.
// Everything is identified by API group as well as kind: a HelmRelease in
// somebody else's group is not Flux, and annotating it would do nothing while
// reporting success.
//
// The package is pure. It reads a document and returns the requests that
// would carry an instruction out; sending them is the caller's business.
package operations

import (
	"encoding/json"
	"strings"
	"time"
)

// Verb is how a step reaches the API server.
type Verb int

// The three ways a step changes a cluster.
const (
	// Patch sends a JSON merge patch.
	Patch Verb = iota
	// Delete removes the object, for controllers that act on its absence.
	Delete
	// Create posts a new object.
	Create
)

// Target names an object other than the one in hand. The zero value is the
// object the operation was built from.
type Target struct {
	// Resource is the fully qualified plural, "gitrepositories.source.toolkit.fluxcd.io".
	Resource  string
	Kind      string
	Namespace string
	Name      string
}

// Self reports that the step is for the object in hand.
func (t Target) Self() bool { return t.Resource == "" }

// Step is one request.
type Step struct {
	Verb   Verb
	Target Target
	// Subresource is "status" where the controller reads its instruction from
	// there, and empty otherwise.
	Subresource string
	Body        []byte
	// UID guards a delete against landing on a replacement of the same name.
	UID string
}

// Operation is something a controller can be asked to do to one object, in
// the state that object is in now.
type Operation struct {
	// ID is stable per kind: "reconcile", "suspend", "sync".
	ID string
	// Tool is the project whose controller acts on it.
	Tool string
	// Title names the operation in a menu.
	Title string
	// Effect says what happens to what is running, for the confirmation.
	Effect string
	// Notes are further lines for the confirmation: what is not touched, what
	// may undo the change.
	Notes []string
	// Requested is the sentence that reports the request was accepted. It is
	// never "done": a controller finishes in its own time and says so in the
	// object's conditions.
	Requested string
	// Danger marks an operation that stops, replaces or removes something.
	Danger bool
	Steps  []Step
}

// document is the part of an object every tool reads.
type document struct {
	group     string
	kind      string
	name      string
	namespace string
	version   string
	uid       string
	body      map[string]any
}

// tool is one project's operations.
type tool struct {
	name string
	// match reports the kinds with at least one operation in some state. It
	// answers "is there anything to offer here?" before a document is read,
	// and it always asks for the API group: kind names are not unique.
	match func(group, kind string) bool
	// operations lists what the object can be asked to do in its current
	// state.
	operations func(doc *document, at time.Time) []Operation
}

var tools = []tool{flux, argoCD, argoRollouts, argoWorkflows, certManager, externalSecrets, keda, trivy, core}

// kindsIn matches the named kinds of one API group.
func kindsIn(group string, kinds ...string) func(string, string) bool {
	return func(g, kind string) bool {
		if g != group {
			return false
		}
		for _, k := range kinds {
			if k == kind {
				return true
			}
		}
		return false
	}
}

// Supports reports whether any operation exists for a kind, in any state. It
// is what a key hint asks before the document has been read.
func Supports(group, kind string) bool {
	_, ok := toolFor(group, kind)
	return ok
}

func toolFor(group, kind string) (tool, bool) {
	for _, t := range tools {
		if t.match(group, kind) {
			return t, true
		}
	}
	return tool{}, false
}

// For lists what the object can be asked to do right now. The time is the
// moment of asking: several controllers take a timestamp as the request.
func For(raw []byte, at time.Time) []Operation {
	doc, ok := parse(raw)
	if !ok {
		return nil
	}
	t, ok := toolFor(doc.group, doc.kind)
	if !ok {
		return nil
	}
	ops := t.operations(doc, at)
	for i := range ops {
		ops[i].Tool = t.name
	}
	return ops
}

// Find returns one operation by its ID, when the object still offers it.
func Find(raw []byte, id string, at time.Time) (Operation, bool) {
	for _, op := range For(raw, at) {
		if op.ID == id {
			return op, true
		}
	}
	return Operation{}, false
}

func parse(raw []byte) (*document, bool) {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil {
		return nil, false
	}
	doc := &document{body: body, kind: text(body, "kind")}
	apiVersion := text(body, "apiVersion")
	if group, _, ok := strings.Cut(apiVersion, "/"); ok {
		doc.group = group
	}
	doc.name = text(body, "metadata", "name")
	doc.namespace = text(body, "metadata", "namespace")
	doc.version = text(body, "metadata", "resourceVersion")
	doc.uid = text(body, "metadata", "uid")
	if doc.kind == "" || apiVersion == "" {
		return nil, false
	}
	return doc, true
}

// walk follows a path into a decoded document. A path that does not exist, or that passes
// through something other than an object, is simply absent: custom resources
// are shaped however their author liked.
func walk(body map[string]any, path ...string) (any, bool) {
	var current any = body
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func text(body map[string]any, path ...string) string {
	v, _ := walk(body, path...)
	s, _ := v.(string)
	return s
}

func flag(body map[string]any, path ...string) bool {
	v, _ := walk(body, path...)
	b, _ := v.(bool)
	return b
}

func list(body map[string]any, path ...string) []any {
	v, _ := walk(body, path...)
	l, _ := v.([]any)
	return l
}

func object(body map[string]any, path ...string) map[string]any {
	v, _ := walk(body, path...)
	o, _ := v.(map[string]any)
	return o
}

// number reads a JSON number that is a whole one.
func number(body map[string]any, path ...string) (int, bool) {
	v, _ := walk(body, path...)
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) {
		return 0, false
	}
	return int(f), true
}

// encode renders a patch. The inputs are maps of strings, numbers and
// booleans built in this package, which always encode.
func encode(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("operations: unencodable patch: " + err.Error())
	}
	return raw
}

// guarded is a patch on the object in hand that the server refuses when the
// object has changed since it was read: what was confirmed is a statement
// about the state on screen.
func (d *document) guarded(patch map[string]any) Step {
	return d.guardedAt("", patch)
}

func (d *document) guardedAt(subresource string, patch map[string]any) Step {
	meta, _ := patch["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		patch["metadata"] = meta
	}
	if d.version != "" {
		meta["resourceVersion"] = d.version
	}
	return Step{Verb: Patch, Subresource: subresource, Body: encode(patch)}
}

// annotate sets annotations on the object in hand; a nil value removes one.
func (d *document) annotate(annotations map[string]any) Step {
	return d.guarded(map[string]any{"metadata": map[string]any{"annotations": annotations}})
}

// stamp is the form every "do it now" annotation takes.
func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
