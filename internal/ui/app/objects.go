package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/decode"
	"github.com/aronk11/correlux/internal/domain/describe"
	"github.com/aronk11/correlux/internal/kube/resources"
	"github.com/aronk11/correlux/internal/ui/async"
	"github.com/aronk11/correlux/internal/ui/screens"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// objectRef addresses one object the way the user sees it: a kind, a name and
// a namespace. The API group is resolved from the discovery catalog when the
// object is fetched, so nothing above this layer has to know about GVRs.
type objectRef struct {
	InspectionMode   string
	SubjectResource  string
	SourceNamespace  string
	SourcePod        string
	CompareContext   string
	CompareNamespace string
	CompareName      string
	Continuation     string
	HelmMode         string
	HelmRevision     int
	HelmOffset       int
	Kind             string
	Name             string
	Namespace        string
	// Resource is the fully qualified name ("widgets.load.Correlux.dev") when the
	// caller knows it. Two groups may serve the same kind, and a browser that
	// listed one of them must open that one.
	Resource string
}

func (r objectRef) empty() bool { return r.Kind == "" || r.Name == "" }

func (r objectRef) label() string { return r.Kind + "/" + r.Name }

// lookup is the name the discovery catalog is asked for: the exact resource
// when it is known, the kind otherwise.
func (r objectRef) lookup() string {
	if r.Resource != "" {
		return r.Resource
	}
	return r.Kind
}

// openObject opens an object, remembering where it was opened from so Esc can
// walk back out the way it came in.
func (m *Model) openObject(ref objectRef) tea.Cmd {
	if ref.empty() {
		return nil
	}
	if m.view == viewObject {
		m.objectTrail = append(m.objectTrail, m.objectRef())
	} else {
		m.objectTrail = nil
		m.objectFrom = m.view
	}
	return m.showObject(ref)
}

// openSelectedRow opens the object under the cursor in a resource table. It is
// the same inspector the application view opens, reached from the other side:
// a custom resource is opened by exactly the code that opens a Pod.
func (m *Model) openSelectedRow() tea.Cmd {
	ref, ok := m.selectedRowRef()
	if !ok {
		return nil
	}
	return m.openObject(ref)
}

// selectedRowRef addresses the row under the cursor in a resource table. It is
// what any action reached from a table acts on, so opening a row and changing
// it can never disagree about which object that is.
func (m *Model) selectedRowRef() (objectRef, bool) {
	rows := m.visibleRows()
	if m.tablePort.Cursor < 0 || m.tablePort.Cursor >= len(rows) {
		return objectRef{}, false
	}
	row := rows[m.tablePort.Cursor]
	if row.Name == "" {
		return objectRef{}, false
	}
	namespace := row.Namespace
	if namespace == "" && m.resource.Namespaced && !m.allNamespaces {
		// A table scoped to one namespace need not repeat it in every row.
		namespace = m.namespace
	}
	return objectRef{
		Kind:      m.resource.Kind(),
		Name:      row.Name,
		Namespace: namespace,
		Resource:  m.resource.FullName(),
	}, true
}

// showObject switches to an object without touching the trail.
func (m *Model) showObject(ref objectRef) tea.Cmd {
	m.object.Reset()
	m.objectLoading = false
	m.objectTarget = ref
	m.view = viewObject
	m.objectPort.Offset = 0
	m.objectPort.Cursor = 0
	m.objectYAML = false
	m.objectDecode = false
	m.resetTree()
	m.rebuildCommands()
	return m.loadObject()
}

// objectRef reports what the object view is showing.
func (m *Model) objectRef() objectRef { return m.objectTarget }

// backFromObject walks one step back: to the object it was opened from, or out
// to the application it belongs to.
func (m *Model) backFromObject() tea.Cmd {
	if len(m.objectTrail) > 0 {
		previous := m.objectTrail[len(m.objectTrail)-1]
		m.objectTrail = m.objectTrail[:len(m.objectTrail)-1]
		return m.showObject(previous)
	}
	if m.atFollowRoot() {
		return nil
	}
	if m.cancelObject != nil {
		m.cancelObject()
	}
	m.object.Reset()
	m.objectLoading = false

	// Back the way it came in: to the table that listed it, or to the
	// application it belongs to.
	switch {
	case m.objectFrom == viewTable && m.table.HasValue():
		m.view = viewTable
		m.rebuildCommands()
		return nil
	case m.objectFrom == viewFleet:
		m.view = viewFleet
		m.rebuildCommands()
		return nil
	case m.objectFrom == viewActivity:
		m.view = viewActivity
		m.rebuildCommands()
		return nil
	case m.selectedApp != "":
		m.view = viewApplication
		m.rebuildCommands()
		return nil
	}
	return m.backToApplications()
}

// toggleObjectYAML switches between what Correlux knows about an object and
// what the server actually holds.
func (m *Model) toggleObjectYAML() {
	m.objectYAML = !m.objectYAML
	m.objectPort.Offset = 0
	m.rebuildCommands()
}

// toggleObjectDecode switches between the values the server stores and what
// they decode to, in whichever view is on screen: a Secret's Data section in
// the details, and the document in the YAML view. Pressing the key on
// an object with nothing to decode still toggles — objectView says so inline —
// because a key that sometimes does nothing at all, silently, is worse than one
// that explains itself; objectDecodable is what keeps the key from being
// advertised there in the first place (SPEC 17: never a confusing keystroke).
func (m *Model) toggleObjectDecode() {
	m.objectDecode = !m.objectDecode
	m.objectPort.Offset = 0
	m.rebuildCommands()
}

// objectDecodable reports whether the loaded object has anything base64 in it
// worth offering to decode — a Secret's values, above all. Offering the key on
// every object, including ones with no `data` or `binaryData` field at all, is
// a hint pointing at a key that does nothing.
func (m *Model) objectDecodable() bool {
	obj := m.object.Get()
	return obj != nil && decode.Decodable(obj.Raw)
}

// objectData assembles the object view.
func (m *Model) objectData() screens.ObjectData {
	d, _ := m.objectView()
	return d
}

// objectView assembles the object view and the objects its rows point at.
func (m *Model) objectView() (screens.ObjectData, []objectRef) {
	ref := m.objectTarget
	d := screens.ObjectData{
		Kind:      ref.Kind,
		Name:      ref.Name,
		Namespace: ref.Namespace,
		Offset:    m.objectPort.Offset,
		Selected:  m.objectPort.Cursor,
		ShowYAML:  m.objectYAML,
	}

	switch m.object.State() {
	case async.Idle, async.Loading:
		d.Message = "Loading " + ref.label() + "…"
		return d, nil
	case async.Failed:
		d.Message = "Could not read " + ref.label() + ": " + shortError(m.object.Err())
		d.MessageStatus = theme.StatusCritical
		return d, nil
	}

	obj := m.object.Get()
	if obj == nil {
		d.Message = "No data."
		return d, nil
	}

	if ref.Resource == inspectionResource {
		return m.inspectionView(d, obj)
	}
	if ref.Resource == debugResource {
		return m.debugSessionsView(d, obj)
	}
	if ref.Resource == helmResource {
		return m.helmView(d, obj)
	}

	now := time.Now()
	d.Kind = orNone(obj.Kind)
	d.Name = obj.Name
	d.Namespace = obj.Namespace
	d.Subtitle = strings.TrimSpace(groupVersionOf(obj) + "   age " + formatAge(obj.CreatedAt, now))
	document := obj.YAML
	if m.objectDecode {
		decoded, values := decode.Document(obj.Raw)
		if values > 0 {
			document = decoded
		}
		d.Subtitle += "   " + decodeNote(values)
	}
	d.YAML = splitDocument(document)
	if m.objectYAML {
		d.Tree, d.TreeCursor = m.treeLines(document)
	}

	if pod, ok := m.podFor(obj); ok {
		d.Status = podStatus(pod)
		d.Glyph = m.theme.Glyph(d.Status)
		d.Headline = podHeadline(pod)
	}

	var targets []objectRef
	target := func(r objectRef) int {
		targets = append(targets, r)
		return len(targets) - 1
	}

	sections := []screens.DetailSection{m.identitySection(obj)}
	if ref, ok := fluxHelmReleaseRef(obj.Raw); ok {
		sections = append(sections, screens.DetailSection{Title: "Helm release", Columns: []string{"Release", "Storage namespace"}, Rows: []screens.DetailRow{{Cells: []string{ref.Name, ref.Namespace}, Target: target(ref)}}})
	}
	// What the object itself reports, read out of the document rather than out
	// of a type Correlux was compiled with.
	for _, section := range describe.ObjectWith(obj.Kind, obj.Raw, describe.Options{Reveal: m.objectDecode}) {
		sections = append(sections, screens.DetailSection{
			Title:   section.Title,
			Columns: section.Columns,
			Rows:    describeRows(section.Rows),
			Empty:   section.Empty,
		})
	}
	sections = append(sections, m.relationsSection(obj, target), m.objectEventsSection(obj, now))

	d.Sections = sections
	return d, targets
}

// decodeNote marks the document as decoded, so nobody has to wonder whether a
// value on screen is the one the server stores. A document with nothing to
// decode says that too: silence would read as a key that did not work.
func decodeNote(values int) string {
	switch values {
	case 0:
		return "nothing here is base64"
	case 1:
		return "1 value decoded from base64"
	default:
		return itoa(values) + " values decoded from base64"
	}
}

// describeRows turns described facts into rows nobody can navigate into: a
// description is something to read, and only the relations are somewhere to go.
func describeRows(rows [][]string) []screens.DetailRow {
	out := make([]screens.DetailRow, 0, len(rows))
	for _, cells := range rows {
		out = append(out, screens.DetailRow{Cells: cells, Target: -1})
	}
	return out
}

// identitySection is what identifies the object, without repeating the YAML
// underneath it.
func (m *Model) identitySection(obj *resources.Object) screens.DetailSection {
	section := screens.DetailSection{Title: "Identity", Columns: []string{"Field", "Value"}}
	rows := [][2]string{
		{"Namespace", orNone(obj.Namespace)},
		{"API", groupVersionOf(obj)},
		{"Created", createdLabel(obj.CreatedAt)},
	}
	for _, r := range rows {
		section.Rows = append(section.Rows, screens.DetailRow{Cells: []string{r[0], r[1]}, Target: -1})
	}
	for _, key := range sortedLabelKeys(obj.Labels) {
		section.Rows = append(section.Rows, screens.DetailRow{
			Cells: []string{"Label " + key, obj.Labels[key]}, Target: -1,
		})
	}
	for _, key := range sortedLabelKeys(obj.Annotations) {
		// kubectl's copy of the whole last-applied manifest is the YAML view
		// again, one line long; it says nothing a row can show.
		if key == "kubectl.kubernetes.io/last-applied-configuration" {
			continue
		}
		section.Rows = append(section.Rows, screens.DetailRow{
			Cells: []string{"Annotation " + key, clipTo(strings.ReplaceAll(obj.Annotations[key], "\n", " "), 120, 1)}, Target: -1,
		})
	}
	return section
}

// relationsSection is the point of the whole screen: where to go from here.
// Up to the controller that made this object, down to the objects it made.
func (m *Model) relationsSection(obj *resources.Object, target func(objectRef) int) screens.DetailSection {
	section := screens.DetailSection{
		Title:   "Related",
		Columns: []string{"Direction", "Kind", "Name", "Detail"},
		Empty:   "nothing in this scope points at it",
	}

	for _, owner := range obj.Owners {
		direction := "owner"
		if owner.Controller {
			direction = "controller"
		}
		ref := objectRef{Kind: owner.Kind, Name: owner.Name, Namespace: obj.Namespace}
		section.Rows = append(section.Rows, screens.DetailRow{
			Cells:  []string{direction, owner.Kind, owner.Name, "made this object"},
			Target: target(ref),
		})
	}

	for _, link := range describe.Links(obj.Kind, obj.Raw) {
		ref := objectRef{Kind: link.Kind, Name: link.Name, Namespace: link.Namespace, Resource: link.Resource}
		section.Rows = append(section.Rows, screens.DetailRow{
			Cells:  []string{"uses", link.Kind, link.Name, link.Detail},
			Target: target(ref),
		})
	}

	for _, child := range m.childrenOf(obj) {
		section.Rows = append(section.Rows, screens.DetailRow{
			Cells:  []string{"owns", child.ref.Kind, child.ref.Name, child.detail},
			Status: child.status,
			Target: target(child.ref),
		})
	}
	return section
}

// child is one object owned by the object on screen.
type child struct {
	ref    objectRef
	detail string
	status theme.Status
}

// childrenOf finds what this object owns, from the snapshot the dashboard
// already holds. It is deliberately limited to the loaded scope: Correlux does
// not go looking through the cluster to answer a question nobody asked.
func (m *Model) childrenOf(obj *resources.Object) []child {
	if obj.UID == "" {
		return nil
	}
	snapshot := m.apps.Get().Snapshot
	out := make([]child, 0, len(snapshot.Pods))

	for i := range snapshot.Owners {
		if controlledBy(snapshot.Owners[i].Owners, obj.UID) {
			out = append(out, child{
				ref:    objectRef{Kind: snapshot.Owners[i].Kind, Name: snapshot.Owners[i].Name, Namespace: snapshot.Owners[i].Namespace},
				detail: "intermediate controller",
			})
		}
	}
	for i := range snapshot.Workloads {
		w := &snapshot.Workloads[i]
		if !controlledBy(w.Owners, obj.UID) {
			continue
		}
		out = append(out, child{
			ref:    objectRef{Kind: w.Kind, Name: w.Name, Namespace: w.Namespace},
			detail: itoa(int(w.Ready)) + "/" + itoa(int(w.Desired)) + " ready",
		})
	}
	for i := range snapshot.Pods {
		p := &snapshot.Pods[i]
		if !controlledBy(p.Owners, obj.UID) {
			continue
		}
		c := child{
			ref:    objectRef{Kind: "Pod", Name: p.Name, Namespace: p.Namespace},
			detail: p.Phase,
			status: podStatus(p),
		}
		if p.Reason != "" {
			c.detail += ", " + p.Reason
		}
		out = append(out, c)
	}
	return out
}

func controlledBy(owners []application.OwnerRef, uid string) bool {
	for _, o := range owners {
		if o.UID == uid {
			return true
		}
	}
	return false
}

// objectEventsSection shows what the cluster said about this object.
func (m *Model) objectEventsSection(obj *resources.Object, now time.Time) screens.DetailSection {
	section := screens.DetailSection{
		Title:   "Recent events",
		Columns: []string{"Age", "Type", "Reason", "Message"},
	}
	switch m.evidence.State() {
	case async.Idle:
		section.Empty = "not read yet"
		return section
	case async.Loading:
		section.Empty = "loading…"
		return section
	case async.Failed:
		section.Empty = "unavailable — " + shortError(m.evidence.Err())
		return section
	}

	evidence := m.evidence.Get()
	events := evidence.EventsAbout(obj.UID, obj.Name)
	if len(events) == 0 {
		section.Empty = "none"
		return section
	}
	if len(events) > maxDetailEvents {
		events = events[:maxDetailEvents]
	}
	for i := range events {
		e := &events[i]
		row := screens.DetailRow{
			Cells:  []string{formatAge(e.LastSeen, now), e.Type, e.Reason, e.Message},
			Target: -1,
		}
		if e.Type == "Warning" {
			row.Status = theme.StatusWarning
		}
		section.Rows = append(section.Rows, row)
	}
	return section
}

// podFor finds the pod an object refers to in the loaded snapshot, so the
// object view can lead with its state.
func (m *Model) podFor(obj *resources.Object) (*application.Pod, bool) {
	if obj.Kind != "Pod" {
		return nil, false
	}
	pods := m.apps.Get().Snapshot.Pods
	for i := range pods {
		if pods[i].Name == obj.Name && pods[i].Namespace == obj.Namespace {
			return &pods[i], true
		}
	}
	return nil, false
}

func podHeadline(p *application.Pod) string {
	headline := p.Phase
	if p.Reason != "" {
		headline += ", " + p.Reason
	}
	if p.Ready {
		return headline + ", ready"
	}
	return headline + ", not ready"
}

func podStatus(p *application.Pod) theme.Status {
	switch {
	case p.Terminal():
		return theme.StatusUnknown
	case p.Reason != "":
		return theme.StatusCritical
	case !p.Ready:
		return theme.StatusWarning
	default:
		return theme.StatusHealthy
	}
}

// groupVersionOf renders the API version an object came from.
func groupVersionOf(obj *resources.Object) string {
	gvr := obj.Target.GVR
	if gvr.Group == "" {
		return gvr.Version
	}
	return gvr.Group + "/" + gvr.Version
}

func sortedLabelKeys(labels map[string]string) []string {
	out := make([]string, 0, len(labels))
	for k := range labels {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// createdLabel renders a creation time, or says it is unknown: the zero time
// formatted as a date reads like a fact about the year 1.
func createdLabel(at time.Time) string {
	if at.IsZero() {
		return "unknown"
	}
	return at.Format(time.RFC3339)
}
