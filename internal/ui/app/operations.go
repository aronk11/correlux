package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sahilm/fuzzy"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/gitops"
	"github.com/aronk11/correlux/internal/domain/operations"
	kubediscovery "github.com/aronk11/correlux/internal/kube/discovery"
	"github.com/aronk11/correlux/internal/kube/resources"
	"github.com/aronk11/correlux/internal/ui/async"
	"github.com/aronk11/correlux/internal/ui/components"
	"github.com/aronk11/correlux/internal/ui/palette"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// paletteOperation runs one operation of the tool behind the object in hand,
// or opens the list of them when no operation is named.
const paletteOperation palette.ActionID = "operation"

// operationsMenu is the list the operations key opens: what the controller
// behind one object can be asked to do, in the state the object was read in.
type operationsMenu struct {
	ref objectRef
	// raw is the document the list was built from. A confirmation is built
	// from the same bytes, so what is offered and what is sent cannot drift.
	raw   []byte
	items []operationItem
}

type operationItem struct {
	id     string
	title  string
	effect string
	tool   string
	danger bool
}

// operationProbedMsg carries the document an operation has to see before it
// can be offered: what a controller accepts depends on the object's state.
type operationProbedMsg struct {
	gen    uint64
	ref    objectRef
	object *resources.Object
	err    error
}

// operatedMsg reports the outcome of an operation's requests.
type operatedMsg struct {
	cluster string
	ref     objectRef
	op      operations.Operation
	// object is the object in hand as the server returned it after the last
	// patch to it, when there was one.
	object *resources.Object
	// deleted reports that the object in hand was removed.
	deleted bool
	// created names an object the operation made.
	created string
	// accepted counts the requests that went through before err.
	accepted int
	// failedOn names the object the failing request was for.
	failedOn string
	err      error
}

// plannedStep is a step with its target resolved against this cluster.
type plannedStep struct {
	step      operations.Step
	res       kubediscovery.Resource
	namespace string
	name      string
	self      bool
	label     string
}

// operationsTarget opens the operations of whatever the screen points at.
func (m *Model) operationsTarget() tea.Cmd {
	ref, ok := m.operationsSubject()
	if !ok {
		m.notice("Select an object first: operations belong to what a tool manages", theme.StatusWarning)
		return m.expireNotice()
	}
	if ref.Resource == helmResource {
		return m.showHelmOperations(ref)
	}
	res, ok := m.resourceFor(ref)
	if !ok {
		m.notice("This cluster does not serve "+ref.Kind, theme.StatusWarning)
		return m.expireNotice()
	}
	if !operations.Supports(res.Group(), res.Kind()) {
		m.notice(ref.Kind+" has no operations of its own; "+m.keys.Key(ActionPalette)+" lists what applies to it", theme.StatusWarning)
		return m.expireNotice()
	}
	if obj := m.loadedObject(ref); obj != nil {
		return m.showOperations(ref, obj.Raw)
	}
	return m.readForOperations(ref, res)
}

// operationsSubject is the object the operations key acts on.
//
// It is the object in hand where that object has operations. Where it has
// none — a pod, a Deployment's row — and the screen is about an application,
// it is whatever delivers that application: during an incident the question
// is "can I make Flux apply this again?", and the cursor is rarely on the
// Kustomization when it is asked. An open object is never passed over this
// way: there the key means the object on screen or nothing.
func (m *Model) operationsSubject() (objectRef, bool) {
	ref, inHand := m.targetRef()
	if inHand && m.operable(ref) {
		return ref, true
	}
	if a, ok := m.explanationTarget(); ok && m.view != viewObject {
		if delivery, ok := deliveryRef(a.Manager); ok && m.operable(delivery) {
			return delivery, true
		}
	}
	return ref, inHand
}

// operable reports that Correlux knows an operation for the kind, before
// reading the object.
func (m *Model) operable(ref objectRef) bool {
	if ref.Resource == helmResource {
		return ref.HelmMode != "list"
	}
	if ref.Resource == debugResource || ref.Resource == inspectionResource || localReport(ref) {
		return false
	}
	res, ok := m.resourceFor(ref)
	return ok && operations.Supports(res.Group(), res.Kind())
}

// operableSubject is what the key hint asks: would the key open a list here?
func (m *Model) operableSubject() (objectRef, bool) {
	ref, ok := m.operationsSubject()
	return ref, ok && m.operable(ref)
}

// deliveryRef names the object that delivers an application, when it is one
// that can be opened.
func deliveryRef(manager application.Manager) (objectRef, bool) {
	if !manager.Known() {
		return objectRef{}, false
	}
	if manager.Kind != "" {
		ref := objectRef{Kind: manager.Kind, Name: manager.Name, Namespace: manager.Namespace}
		if manager.Tool == "Flux" {
			ref.Resource = gitops.Resource(manager.Kind)
		}
		return ref, !ref.empty()
	}
	if manager.Tool == "Helm" && manager.Name != "" {
		return helmRef(manager.Name, manager.Namespace, "status"), true
	}
	return objectRef{}, false
}

// readForOperations fetches the document behind a row before listing what it
// can be asked to do.
func (m *Model) readForOperations(ref objectRef, res kubediscovery.Resource) tea.Cmd {
	// A newer request retires this one: a list that opens for an object
	// nobody is pointing at any more is a list for the wrong object.
	m.operationsGen++
	gen := m.operationsGen

	factory, cluster := m.factory, m.contextName
	namespace := ref.Namespace
	if !res.Namespaced {
		namespace = ""
	}
	m.notice("Reading "+ref.label()+"…", theme.StatusUnknown)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), factory.Timeout())
		defer cancel()
		obj, err := factory.GetObject(ctx, cluster, res, namespace, ref.Name)
		return operationProbedMsg{gen: gen, ref: ref, object: obj, err: err}
	}
}

func (m *Model) applyOperationProbe(msg *operationProbedMsg) tea.Cmd {
	if msg.gen != m.operationsGen {
		return nil
	}
	if msg.err != nil {
		m.notice("Could not read "+msg.ref.label()+": "+shortError(msg.err), theme.StatusCritical)
		return m.expireNotice()
	}
	m.message = ""
	return m.showOperations(msg.ref, msg.object.Raw)
}

// showOperations lists what the object accepts in the state it was read in.
func (m *Model) showOperations(ref objectRef, raw []byte) tea.Cmd {
	ops := operations.For(raw, time.Now())
	if len(ops) == 0 {
		m.notice(ref.label()+" accepts no operation in its current state", theme.StatusWarning)
		return m.expireNotice()
	}
	menu := &operationsMenu{ref: ref, raw: raw}
	for i := range ops {
		menu.items = append(menu.items, operationItem{id: ops[i].ID, title: ops[i].Title, effect: ops[i].Effect, tool: ops[i].Tool, danger: ops[i].Danger})
	}
	return m.openOperationsMenu(menu, ops[0].Tool)
}

// helmOperations are the changes Helm makes to a release. They are the ones
// the palette has always listed; here they are where the other tools' are.
var helmOperations = []operationItem{
	{id: "rollback", title: "Roll back to a revision", effect: "Helm creates a new revision from an earlier one; workloads and hooks may change.", danger: true},
	{id: "upgrade", title: "Upgrade with a chart", effect: "Your values open in the editor first; hooks may run and workloads may be replaced.", danger: true},
	{id: "test", title: "Run chart tests", effect: "Runs the chart's test hooks, which can create workloads."},
	{id: "uninstall", title: "Uninstall", effect: "Removes the release's resources and its history; workloads stop.", danger: true},
}

func (m *Model) showHelmOperations(ref objectRef) tea.Cmd {
	ref.HelmMode, ref.HelmRevision = "status", 0
	menu := &operationsMenu{ref: ref}
	for _, item := range helmOperations {
		item.tool = "Helm"
		menu.items = append(menu.items, item)
	}
	return m.openOperationsMenu(menu, "Helm")
}

func (m *Model) openOperationsMenu(menu *operationsMenu, tool string) tea.Cmd {
	if cmd, refused := m.refuseReadOnly(); refused {
		return cmd
	}
	m.operations = menu
	m.operationsPicker.Title = tool + " · " + menu.ref.label()
	m.operationsPicker.Footer = "Enter continue to the confirmation   Esc cancel"
	m.operationsPicker.Reset()
	m.overlay = overlayOperations
	return nil
}

// filterOperations feeds the list. Nothing in it runs on Enter: every row
// leads to the confirmation that says what it does and to which cluster.
func (m *Model) filterOperations(q string) []components.Item {
	menu := m.operations
	if menu == nil {
		return nil
	}
	rows := make([]components.Item, 0, len(menu.items))
	for _, item := range menu.items {
		row := components.Item{ID: item.id, Title: item.title, Subtitle: item.effect}
		if item.danger {
			row.Badge, row.BadgeStatus = "disruptive", theme.StatusWarning
		}
		rows = append(rows, row)
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return rows
	}
	titles := make([]string, len(rows))
	for i := range rows {
		titles[i] = rows[i].Title
	}
	out := make([]components.Item, 0, len(rows))
	for _, match := range fuzzy.Find(q, titles) {
		row := rows[match.Index]
		row.Highlight = match.MatchedIndexes
		out = append(out, row)
	}
	return out
}

// chooseOperation turns the chosen row into its confirmation.
func (m *Model) chooseOperation(id string) tea.Cmd {
	menu := m.operations
	m.operations = nil
	if menu == nil {
		return nil
	}
	if menu.ref.Resource == helmResource {
		return m.runHelmOperation(menu.ref, id)
	}
	return m.confirmOperation(menu.ref, menu.raw, id)
}

// runHelmOperation hands a release to the Helm flow. That flow reviews values
// against the release on screen, so the release is opened first when the list
// was reached from somewhere else.
func (m *Model) runHelmOperation(ref objectRef, mode string) tea.Cmd {
	var open tea.Cmd
	if m.view != viewObject || m.objectTarget.Resource != helmResource || m.objectTarget.Name != ref.Name || m.objectTarget.Namespace != ref.Namespace {
		open = m.openObject(ref)
	}
	return tea.Batch(open, m.openHelm(mode))
}

// confirmOperation states what an operation does and opens the gate.
func (m *Model) confirmOperation(ref objectRef, raw []byte, id string) tea.Cmd {
	// Built again at the moment of asking: the request several controllers
	// take is a timestamp, and it should be this one.
	op, ok := operations.Find(raw, id, time.Now())
	if !ok {
		m.notice(ref.label()+" no longer accepts that operation; refresh and look again", theme.StatusWarning)
		return m.expireNotice()
	}
	plan, err := m.planOperation(ref, &op)
	if err != nil {
		m.notice(err.Error(), theme.StatusWarning)
		return m.expireNotice()
	}

	lines := append([]string{op.Effect}, op.Notes...)
	lines = append(lines, ref.label()+" in "+orNone(ref.Namespace))
	for i := range plan {
		if !plan[i].self {
			lines = append(lines, stepVerb(plan[i].step.Verb)+" "+plan[i].label+" in "+orNone(plan[i].namespace)+" as well.")
		}
	}

	cluster := m.contextName
	return m.confirm(pendingAction{
		Title:     op.Tool + ": " + lowerFirst(op.Title) + " — " + ref.label(),
		Lines:     lines,
		Challenge: m.productionChallenge(),
		Danger:    op.Danger,
		Run: func(m *Model) tea.Cmd {
			if m.contextName != cluster {
				return nil
			}
			return m.operate(ref, &op, plan)
		},
	})
}

// planOperation resolves every step against what this cluster serves, before
// anything is confirmed: an operation whose second request has nowhere to go
// should not send its first.
func (m *Model) planOperation(ref objectRef, op *operations.Operation) ([]plannedStep, error) {
	self, ok := m.resourceFor(ref)
	if !ok {
		return nil, errNotServed(ref.Kind)
	}
	plan := make([]plannedStep, 0, len(op.Steps))
	for _, step := range op.Steps {
		planned := plannedStep{step: step, res: self, namespace: ref.Namespace, name: ref.Name, self: true, label: ref.label()}
		if !step.Target.Self() {
			res, ok := m.resourceFor(objectRef{Kind: step.Target.Kind, Name: step.Target.Name, Resource: step.Target.Resource})
			if !ok {
				return nil, errNotServed(step.Target.Kind)
			}
			planned.res, planned.self = res, false
			planned.namespace, planned.name = step.Target.Namespace, step.Target.Name
			planned.label = step.Target.Kind
			if planned.name != "" {
				planned.label += "/" + planned.name
			}
		}
		if !planned.res.Namespaced {
			planned.namespace = ""
		}
		plan = append(plan, planned)
	}
	return plan, nil
}

type errNotServed string

func (e errNotServed) Error() string { return "This cluster does not serve " + string(e) }

func stepVerb(verb operations.Verb) string {
	switch verb {
	case operations.Delete:
		return "Deletes"
	case operations.Create:
		return "Creates a"
	}
	return "Asks"
}

// operate sends the requests, in order, and stops at the first refusal.
func (m *Model) operate(ref objectRef, op *operations.Operation, plan []plannedStep) tea.Cmd {
	factory, cluster := m.factory, m.contextName
	m.notice(op.Tool+": "+lowerFirst(op.Title)+"…", theme.StatusUnknown)
	operation := *op
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), factory.Timeout())
		defer cancel()
		msg := operatedMsg{cluster: cluster, ref: ref, op: operation}
		for i := range plan {
			p := &plan[i]
			var (
				obj *resources.Object
				err error
			)
			switch p.step.Verb {
			case operations.Patch:
				obj, err = factory.PatchSubresource(ctx, cluster, p.res, p.namespace, p.name, p.step.Subresource, p.step.Body)
				if err == nil && p.self {
					msg.object = obj
				}
			case operations.Delete:
				err = factory.DeleteObject(ctx, cluster, p.res, p.namespace, p.name, resources.DeleteOptions{UID: p.step.UID})
				msg.deleted = msg.deleted || (err == nil && p.self)
			case operations.Create:
				obj, err = factory.CreateObject(ctx, cluster, p.res, p.namespace, p.step.Body)
				if err == nil && obj != nil {
					msg.created = obj.Kind + "/" + obj.Name
				}
			}
			if err != nil {
				msg.err, msg.failedOn = err, p.label
				return msg
			}
			msg.accepted++
		}
		return msg
	}
}

// applyOperated reports what was accepted and reloads what is on screen. An
// accepted request is not a finished one: the controller reports that in the
// object's conditions, and the reload is how they come into view.
func (m *Model) applyOperated(msg *operatedMsg) tea.Cmd {
	if msg.cluster != m.contextName {
		return nil
	}
	if msg.err != nil {
		text := "Could not " + lowerFirst(msg.op.Title) + " for " + msg.ref.label() + ": " + operationError(msg.err, msg.failedOn)
		if msg.accepted > 0 {
			text += " (" + itoa(msg.accepted) + " earlier accepted)"
		}
		m.notice(text, theme.StatusCritical)
		return m.expireNotice()
	}

	text := msg.op.Requested
	if msg.created != "" {
		text += ": " + msg.created
	}
	m.notice(text, theme.StatusHealthy)

	cmds := []tea.Cmd{m.loadApplications(), m.expireNotice()}
	onScreen := m.view == viewObject && m.objectTarget == msg.ref
	switch {
	case onScreen && msg.deleted:
		cmds = append(cmds, m.backFromObject())
	case onScreen && msg.object != nil:
		m.object.Succeed(m.object.Generation(), msg.object)
		m.rebuildCommands()
	case onScreen:
		cmds = append(cmds, m.loadObject())
	}
	if m.view == viewTable {
		cmds = append(cmds, m.loadTable())
	}
	if m.evidence.State() == async.Ready {
		// The delivery objects an explanation reads are part of the evidence,
		// and a suspended Kustomization that was just resumed should stop
		// being the finding.
		cmds = append(cmds, m.loadEvidence())
	}
	return tea.Batch(cmds...)
}

// operationError says what a refusal means for somebody who has just asked a
// controller for something.
func operationError(err error, on string) string {
	switch {
	case apierrors.IsConflict(err):
		return on + " changed since it was read; refresh and ask again"
	case apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err):
		return "you are not permitted to change " + on
	case apierrors.IsNotFound(err):
		return on + " does not exist"
	}
	return on + ": " + shortError(err)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// operationCommands lists the operations in the palette: each by name when
// the object has been read, one entry that opens the list when it has not.
func (m *Model) operationCommands() []palette.Command {
	ref, ok := m.operableSubject()
	if !ok || ref.Resource == helmResource {
		return nil
	}
	keywords := []string{"operation", "operate", "reconcile", "sync", "suspend", "resume", "pause", "refresh", "gitops", "controller"}
	obj := m.loadedObject(ref)
	if obj == nil {
		return []palette.Command{{
			ID: "cmd.operations", Action: paletteOperation, Title: "Operations for " + ref.label(),
			Subtitle: "what the tool behind it can be asked to do", Category: "Delivery",
			Keywords: keywords, Shortcut: m.keys.Key(ActionOperations), Weight: 78, Enabled: true,
		}}
	}
	var commands []palette.Command
	for _, op := range operations.For(obj.Raw, time.Now()) {
		commands = append(commands, palette.Command{
			ID: "op." + op.ID, Action: paletteOperation, Arg: op.ID, Title: op.Tool + ": " + lowerFirst(op.Title),
			Subtitle: ref.label(), Category: "Delivery",
			Keywords: append([]string{strings.ToLower(op.Tool)}, keywords...), Weight: 78, Enabled: true,
		})
	}
	return commands
}

// runOperationCommand runs a palette entry.
func (m *Model) runOperationCommand(id string) tea.Cmd {
	if id == "" {
		return m.operationsTarget()
	}
	ref, ok := m.operableSubject()
	if !ok {
		return nil
	}
	obj := m.loadedObject(ref)
	if obj == nil {
		return m.operationsTarget()
	}
	return m.confirmOperation(ref, obj.Raw, id)
}
