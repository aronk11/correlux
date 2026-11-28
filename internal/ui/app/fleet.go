package app

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/config"
	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/fleet"
	"github.com/aronk11/correlux/internal/kube/workloads"
	"github.com/aronk11/correlux/internal/ui/screens"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// fleetConcurrency bounds how many clusters are read at once.
//
// A fleet of thirty contexts must not open two hundred and seventy concurrent
// requests, and it must not wait for the slowest cluster before showing the
// first answer either. Four at a time does both (ADR 19).
const fleetConcurrency = 4

// defaultFleetGroup names the implicit group made of the top-level fleet list.
const defaultFleetGroup = "default"

// fleetMemberMsg carries one cluster's answer.
type fleetMemberMsg struct {
	gen    uint64
	member fleet.Member
}

// fleetStartedMsg hands the model the channel the answers arrive on.
type fleetStartedMsg struct {
	gen     uint64
	results <-chan fleet.Member
}

// openFleet shows the fleet overview.
func (m *Model) openFleet() tea.Cmd {
	// See openResource: a filter written against one screen's columns must not
	// silently carry into another's, whether that is a resource kind or, here,
	// the fleet overview arrived at from browsing one kind across it.
	m.clearSearch()

	contexts := m.fleetContexts()
	if len(contexts) == 0 {
		m.view = viewFleet
		m.fleetMembers = nil
		m.rebuildCommands()
		return nil
	}

	m.view = viewFleet
	m.fleetPort.Offset, m.fleetPort.Cursor = 0, 0
	m.rebuildCommands()
	return m.startFleet(contexts)
}

// fleetContexts are the clusters the overview covers: the ones named in the
// configuration, plus whatever the user added for this session. Never every
// context in the kubeconfig by default.
func (m *Model) fleetContexts() []string {
	named := append([]string(nil), m.configuredFleetContexts()...)
	named = append(named, m.fleetExtra...)

	seen := map[string]bool{}
	out := make([]string, 0, len(named))
	for _, name := range named {
		if seen[name] {
			continue
		}
		if _, ok := m.kubeconfig.Context(name); !ok {
			// A context that has since left the kubeconfig; saying nothing
			// about it beats reporting it as unreachable.
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// fleetGroups are the groups the user can switch between: the named ones,
// preceded by the top-level fleet list as an implicit "default".
//
// The implicit group is what keeps a configuration carrying both shapes
// usable. Without it the top-level list would be stranded the moment a named
// group was selected, because nothing in the palette could name it again.
// A group actually called "default" owns the word, and no implicit one is
// synthesised beside it.
func (m *Model) fleetGroups() []config.FleetGroup {
	if len(m.cfg.Fleet) == 0 {
		return m.cfg.FleetGroups
	}
	for _, group := range m.cfg.FleetGroups {
		if group.Name == defaultFleetGroup {
			return m.cfg.FleetGroups
		}
	}
	groups := make([]config.FleetGroup, 0, len(m.cfg.FleetGroups)+1)
	groups = append(groups, config.FleetGroup{Name: defaultFleetGroup, Contexts: m.cfg.Fleet})
	return append(groups, m.cfg.FleetGroups...)
}

// configuredFleetContexts returns only the selected group.
func (m *Model) configuredFleetContexts() []string {
	for _, group := range m.fleetGroups() {
		if group.Name == m.activeFleetGroup {
			return group.Contexts
		}
	}
	return m.cfg.Fleet
}

// fleetNamespaces are the namespaces the overview is scoped to, for every
// cluster in it. Empty means every namespace, which is what the fleet does
// until somebody says otherwise.
func (m *Model) fleetNamespaces() []string { return m.groupNamespaces(m.activeFleetGroup) }

// groupNamespaces is the saved scope of one group.
func (m *Model) groupNamespaces(group string) []string {
	if group == "" || group == defaultFleetGroup {
		if !m.hasNamedDefaultGroup() {
			return m.cfg.FleetNamespaces
		}
	}
	for _, g := range m.cfg.FleetGroups {
		if g.Name == group {
			return g.Namespaces
		}
	}
	return m.cfg.FleetNamespaces
}

// hasNamedDefaultGroup reports whether a group actually called "default" exists,
// in which case the word belongs to it rather than to the top-level list.
func (m *Model) hasNamedDefaultGroup() bool {
	for _, g := range m.cfg.FleetGroups {
		if g.Name == defaultFleetGroup {
			return true
		}
	}
	return false
}

// fleetScopeLabel names what the overview covers, in the same words the header
// uses for a single cluster.
func (m *Model) fleetScopeLabel() string {
	namespaces := m.fleetNamespaces()
	if len(namespaces) == 0 {
		return "all namespaces"
	}
	return strings.Join(namespaces, ", ")
}

func (m *Model) fleetGroupLabel() string {
	if m.activeFleetGroup != "" {
		return m.activeFleetGroup
	}
	return defaultFleetGroup
}

// switchFleetGroup cancels the old fan-out before starting the selected one.
// Session-only additions do not leak between groups.
func (m *Model) switchFleetGroup(name string) tea.Cmd {
	for _, group := range m.fleetGroups() {
		if group.Name != name {
			continue
		}
		m.stopFleet()
		m.activeFleetGroup = name
		m.fleetExtra = nil
		m.notice("Fleet group: "+name, theme.StatusHealthy)
		return tea.Batch(m.openFleet(), m.expireNotice())
	}
	return nil
}

// includeEveryContext adds every context in the kubeconfig to the fleet, for
// this session only. It is an action the user takes, never a default: it
// authenticates against every cluster they hold credentials for.
func (m *Model) includeEveryContext() tea.Cmd {
	for _, c := range m.kubeconfig.Contexts {
		m.fleetExtra = append(m.fleetExtra, c.Name)
	}
	m.notice("Fleet: every context in this kubeconfig, for this session", theme.StatusWarning)
	return tea.Batch(m.openFleet(), m.expireNotice())
}

// startFleet reads every member, four at a time, and reports each answer as it
// arrives rather than waiting for the slowest cluster.
func (m *Model) startFleet(contexts []string) tea.Cmd {
	if m.cancelFleet != nil {
		m.cancelFleet()
	}
	gen := m.fleetGeneration + 1
	m.fleetGeneration = gen
	m.fleetReadAt = time.Now()

	scope := m.fleetScopeLabel()
	namespaces := append([]string(nil), m.fleetNamespaces()...)

	m.fleetMembers = make([]fleet.Member, 0, len(contexts))
	for _, name := range contexts {
		kctx, _ := m.kubeconfig.Context(name)
		m.fleetMembers = append(m.fleetMembers, fleet.Member{
			Context:    name,
			Production: kctx.Production,
			Scope:      scope,
			State:      fleet.Loading,
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancelFleet = cancel

	factory := m.factory
	classifier := m.kubeconfig
	results := make(chan fleet.Member, len(contexts))

	labels := m.labels()
	return func() tea.Msg {
		go func() {
			defer close(results)

			work := make(chan string)
			var wg sync.WaitGroup
			for i := 0; i < min(fleetConcurrency, len(contexts)); i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for name := range work {
						kctx, _ := classifier.Context(name)
						member := fleet.Member{
							Context:    name,
							Production: kctx.Production,
							Scope:      scope,
						}

						// Each cluster gets its own timeout: one that hangs
						// must not hold up the rest of the fleet.
						readCtx, readCancel := context.WithTimeout(ctx, factory.Timeout())
						apps, snapshot, err := factory.ApplicationsIn(
							readCtx, name, namespaces, workloads.Options{Labels: labels})
						// The machines are read in the same breath: a broken
						// node belongs to no application, and a fleet that
						// counts only applications would never mention it.
						nodes, nodesErr := factory.Nodes(readCtx, name)
						readCancel()

						switch {
						case err != nil:
							member.State, member.Err = fleet.Failed, err
						default:
							member.State = fleet.Ready
							member.Applications = apps
							member.Gaps = snapshot.Gaps
							member.ReadAt = snapshot.FetchedAt
							member.Nodes, member.NodesErr = nodes, nodesErr
						}
						select {
						case results <- member:
						case <-ctx.Done():
							return
						}
					}
				}()
			}

			for _, name := range contexts {
				select {
				case work <- name:
				case <-ctx.Done():
					close(work)
					wg.Wait()
					return
				}
			}
			close(work)
			wg.Wait()
		}()

		return fleetStartedMsg{gen: gen, results: results}
	}
}

// waitForFleet delivers the next cluster's answer.
func waitForFleet(gen uint64, results <-chan fleet.Member) tea.Cmd {
	return func() tea.Msg {
		member, open := <-results
		if !open {
			return nil
		}
		return fleetMemberMsg{gen: gen, member: member}
	}
}

// applyFleetMember stores one cluster's answer and waits for the next.
func (m *Model) applyFleetMember(msg fleetMemberMsg) tea.Cmd {
	if msg.gen != m.fleetGeneration {
		return nil
	}
	for i := range m.fleetMembers {
		if m.fleetMembers[i].Context == msg.member.Context {
			m.fleetMembers[i] = msg.member
			break
		}
	}
	m.rebuildCommands()
	return waitForFleet(msg.gen, m.fleetResults)
}

// leaveFleet ends the reads unless another pane is still showing the fleet.
// A pane that merely navigates — opens an application, goes home — used to
// cancel the fan-out for everybody, and a fleet loading in the pane beside
// it stayed on "connecting" for good.
func (m *Model) leaveFleet() {
	for _, p := range m.panes {
		if p != m.pane && (p.view == viewFleet || p.view == viewFleetResource) {
			return
		}
	}
	m.stopFleet()
}

// fleetBusy reports whether some cluster has not answered the current read.
func (m *Model) fleetBusy() bool {
	for i := range m.fleetMembers {
		if s := m.fleetMembers[i].State; s == fleet.Loading || s == fleet.Pending {
			return true
		}
	}
	return false
}

// reloadFleet reads every cluster again and keeps what is on screen until
// each one answers, so a timed reload does not blank the fleet to
// "connecting" every half minute.
func (m *Model) reloadFleet() tea.Cmd {
	previous := append([]fleet.Member(nil), m.fleetMembers...)
	cmd := m.openFleetFresh()
	for i := range m.fleetMembers {
		for j := range previous {
			if previous[j].Context == m.fleetMembers[i].Context && previous[j].State == fleet.Ready {
				m.fleetMembers[i] = previous[j]
			}
		}
	}
	return cmd
}

// stopFleet ends the reads. Leaving the view must not leave nine requests per
// cluster in flight.
func (m *Model) stopFleet() {
	if m.cancelFleet != nil {
		m.cancelFleet()
		m.cancelFleet = nil
	}
	m.fleetGeneration++
	m.fleetResults = nil
	m.fleetPartsChan = nil
	m.fleetPending = 0
	m.fleetClusters = 0
}

// enterFleetRow acts on the row under the cursor, and there is only one thing
// it can do: leave the overview for the cluster the row is about.
//
// Nothing is ever changed from here (ADR 19). Either you are in the fleet view
// and looking, or you are in a cluster and acting — there is no keystroke whose
// target cluster is ambiguous.
func (m *Model) enterFleetRow() tea.Cmd {
	targets := m.fleetTargets()
	if m.fleetPort.Cursor < 0 || m.fleetPort.Cursor >= len(targets) {
		return nil
	}
	target := targets[m.fleetPort.Cursor]

	m.stopFleet()

	if target.context == m.contextName {
		// Already here: leaving the overview is still the point, and the
		// dashboard for this cluster is already loaded.
		m.view = viewApplications
		m.rebuildCommands()
		switch {
		case target.node != "":
			return m.openObject(objectRef{Kind: "Node", Name: target.node, Resource: "nodes"})
		case target.application != "":
			return m.openApplication(target.application)
		}
		return nil
	}

	cmd := m.switchContextScoped(target.context, target.namespace)
	if target.node != "" {
		m.pendingObject = objectRef{Kind: "Node", Name: target.node, Resource: "nodes"}
		return cmd
	}
	if target.application == "" {
		return cmd
	}

	// The application is opened once its cluster's dashboard has loaded; until
	// then the name is remembered.
	m.pendingApplication = target.application
	return cmd
}

// fleetTarget is what one selectable row leads to.
type fleetTarget struct {
	context     string
	application string
	namespace   string
	// node names a machine rather than an application; Enter opens it in its
	// cluster, like any other object.
	node string
}

// fleetTargets lists the rows in the order the screen renders them.
func (m *Model) fleetTargets() []fleetTarget {
	targets := make([]fleetTarget, 0, len(m.fleetMembers))
	for _, member := range m.fleetMembers {
		targets = append(targets, fleetTarget{context: member.Context})
	}
	for _, member := range m.fleetMembers {
		for _, node := range member.UnhealthyNodes() {
			targets = append(targets, fleetTarget{context: member.Context, node: node.Name})
		}
	}
	for _, row := range m.fleetRows() {
		for _, instance := range row.Instances {
			if instance.Health == application.Healthy {
				continue
			}
			targets = append(targets, fleetTarget{
				context: instance.Context, application: row.Name, namespace: instance.Namespace,
			})
		}
	}
	return targets
}

// fleetRows merges what the clusters answered.
func (m *Model) fleetRows() []fleet.Row { return fleet.Rows(m.fleetMembers) }

// fleetData assembles the overview.
func (m *Model) fleetData() screens.FleetData {
	d := screens.FleetData{Offset: m.fleetPort.Offset, Selected: m.fleetPort.Cursor}

	if len(m.fleetMembers) == 0 {
		// The old version of this line explained the shape of a YAML key and
		// where the file lived. It was accurate and it was a dead end: the one
		// screen that knows every context in the kubeconfig was telling people
		// to go and type their names somewhere else.
		d.Message = "No clusters in the fleet yet. Press " + m.keys.Key(ActionEdit) +
			" to choose them from your kubeconfig — Tab picks, Ctrl+T takes all of them, " +
			"Enter saves. Nothing is contacted until you do."
		return d
	}

	summary := fleet.Summarise(m.fleetMembers)
	d.Title = "Fleet / " + m.fleetGroupLabel()
	d.Subtitle = fleetSubtitle(summary, m.fleetNamespaces())

	clusters := screens.DetailSection{
		Title:   "Clusters",
		Columns: []string{"Cluster", "State", "Applications", "Detail"},
	}
	target := 0
	for _, member := range m.fleetMembers {
		row := screens.DetailRow{Cells: []string{
			memberName(member),
			member.State.String(),
			memberApplications(member),
			memberDetail(member),
		}, Target: target}
		row.Status = memberStatus(member)
		clusters.Rows = append(clusters.Rows, row)
		target++
	}

	nodes := screens.DetailSection{
		// Everything unusual about a machine belongs here, a cordon included:
		// it is not a fault, and it is the reason a rollout will not land.
		Title:   "Nodes",
		Columns: []string{"Cluster", "Node", "State", "Detail"},
		Empty:   nodesEmpty(m.fleetMembers),
	}
	for _, member := range m.fleetMembers {
		for _, node := range member.UnhealthyNodes() {
			nodes.Rows = append(nodes.Rows, screens.DetailRow{
				Cells: []string{
					memberLabel(member.Context, member.Production),
					node.Name,
					nodeState(node),
					nodeDetail(node),
				},
				Status: nodeStatus(node),
				Target: target,
			})
			target++
		}
	}

	applications := screens.DetailSection{
		Title: "What is broken",
		// The namespace is not decoration: the same application name in five
		// namespaces of one cluster is five different things, and without this
		// column they render as five identical lines.
		Columns: []string{"Application", "Cluster", "Namespace", "Health", "Pods", "Detail"},
		Empty:   fleetEmpty(summary, m.fleetNamespaces()),
	}
	for _, row := range m.fleetRows() {
		for _, instance := range row.Instances {
			if instance.Health == application.Healthy {
				continue
			}
			applications.Rows = append(applications.Rows, screens.DetailRow{
				Cells: []string{
					row.Name,
					memberLabel(instance.Context, instance.Production),
					orNone(instance.Namespace),
					instance.Health.String(),
					itoa(int(instance.ReadyPods)) + "/" + itoa(int(instance.DesiredPods)),
					fleetInstanceDetail(instance),
				},
				Status: healthStatus(instance.Health),
				Target: target,
			})
			target++
		}
	}

	d.Sections = []screens.DetailSection{clusters, nodes, applications}

	// Version drift is drawn only when there is some: it is the fleet's own
	// question — which cluster did the rollout not reach — and an empty table
	// saying "none" would sit on every healthy fleet's screen for nothing.
	if drifts := fleet.Drifts(m.fleetRows()); len(drifts) > 0 {
		drift := screens.DetailSection{
			Title:   "Version drift",
			Columns: []string{"Application", "Namespace", "Versions"},
		}
		for i, dr := range drifts {
			if i == maxFleetDrift {
				drift.Rows = append(drift.Rows, screens.DetailRow{Target: -1, Cells: []string{
					m.theme.Glyphs.Ellipsis + " " + itoa(len(drifts)-i) + " more"}})
				break
			}
			parts := make([]string, 0, len(dr.Versions))
			for _, v := range dr.Versions {
				parts = append(parts, v.Version+" in "+strings.Join(v.Contexts, ", "))
			}
			drift.Rows = append(drift.Rows, screens.DetailRow{Target: -1,
				Cells: []string{dr.Name, orNone(dr.Namespace), strings.Join(parts, " · ")}})
		}
		d.Sections = append(d.Sections, drift)
	}
	return d
}

// fleetSubtitle says what the numbers cover, and never implies they cover a
// cluster that did not answer — or a namespace nobody asked about.
func fleetSubtitle(s fleet.Summary, namespaces []string) string {
	parts := []string{itoa(s.Clusters) + " " + clusterWord(s.Clusters)}
	if len(namespaces) > 0 {
		// The scope belongs next to the cluster count, not at the end: every
		// number after it is a number about those namespaces only.
		parts = append(parts, "in "+strings.Join(namespaces, ", "))
	}
	if s.Pending > 0 {
		parts = append(parts, itoa(s.Pending)+" still connecting")
	}
	if s.Failed > 0 {
		parts = append(parts, itoa(s.Failed)+" unreachable")
	}
	if s.Answered > 0 {
		count := itoa(s.Counts.Total) + " applications"
		if !s.Complete() {
			count += " across " + itoa(s.Answered) + " of " + itoa(s.Clusters)
		}
		parts = append(parts, count)
		if s.Unhealthy > 0 {
			parts = append(parts, itoa(s.Unhealthy)+" not healthy")
		}
		if node := nodeSummary(s); node != "" {
			parts = append(parts, node)
		}
	}
	return strings.Join(parts, "   ")
}

// nodeSummary states everything odd about the fleet's machines in one phrase.
func nodeSummary(s fleet.Summary) string {
	var parts []string
	if s.NodesNotReady > 0 {
		parts = append(parts, itoa(s.NodesNotReady)+" of "+itoa(s.Nodes)+" nodes not ready")
	}
	if s.NodesPressure > 0 {
		parts = append(parts, itoa(s.NodesPressure)+" under pressure")
	}
	if s.NodesCordoned > 0 {
		parts = append(parts, itoa(s.NodesCordoned)+" cordoned")
	}
	return strings.Join(parts, ", ")
}

func fleetEmpty(s fleet.Summary, namespaces []string) string {
	// "nothing is broken anywhere" is a lie when the overview was told to look
	// at two namespaces out of forty.
	scope := ""
	if len(namespaces) > 0 {
		scope = " in " + strings.Join(namespaces, ", ")
	}
	switch {
	case s.Answered == 0:
		return "no cluster has answered yet"
	case !s.Complete():
		return "nothing broken" + scope + " among the clusters that answered"
	case scope != "":
		return "nothing is broken" + scope
	default:
		return "nothing is broken anywhere"
	}
}

func clusterWord(n int) string {
	if n == 1 {
		return "cluster"
	}
	return "clusters"
}

func memberName(m fleet.Member) string { return memberLabel(m.Context, m.Production) }

// memberLabel marks a production cluster in text, wherever it appears: in a
// list of eight clusters, which one is production is the fact that matters.
func memberLabel(context string, production bool) string {
	if production {
		return context + "  PROD"
	}
	return context
}

func memberApplications(m fleet.Member) string {
	if m.State != fleet.Ready {
		return "—"
	}
	counts := m.Counts()
	return itoa(counts.Total)
}

func memberDetail(m fleet.Member) string {
	switch m.State {
	case fleet.Failed:
		return shortError(m.Err)
	case fleet.Loading, fleet.Pending:
		return ""
	}
	counts := m.Counts()
	var parts []string
	if counts.Down > 0 {
		parts = append(parts, itoa(counts.Down)+" down")
	}
	if counts.Degraded > 0 {
		parts = append(parts, itoa(counts.Degraded)+" degraded")
	}

	// Everything odd about the machines, not only the worst of it: a cluster
	// with one node down and two cordoned has two facts worth knowing, and
	// showing only the first is how the second is discovered too late.
	trouble := m.NodeTrouble()
	if m.NodesErr != nil {
		parts = append(parts, "nodes not readable")
	}
	if trouble.NotReady > 0 {
		parts = append(parts, itoa(trouble.NotReady)+" of "+itoa(trouble.Total)+" nodes not ready")
	}
	if trouble.Pressure > 0 {
		parts = append(parts, itoa(trouble.Pressure)+" under pressure")
	}
	if trouble.Cordoned > 0 {
		parts = append(parts, itoa(trouble.Cordoned)+" cordoned")
	}

	// A whole namespace nobody may read is named; a kind is counted. Counting
	// the first as "1 kind(s) unreadable" would report a fraction of it.
	scopes, kinds := unreadable(m.Gaps)
	if len(scopes) > 0 {
		parts = append(parts, strings.Join(scopes, ", ")+" not readable")
	}
	if kinds > 0 {
		parts = append(parts, itoa(kinds)+" kind(s) unreadable")
	}
	if len(parts) == 0 {
		parts = append(parts, "nothing broken")
	}
	// Each cluster answers independently and on its own schedule (ADR 19: the
	// fleet has no timed refresh by default), so one cluster's row can be
	// fresh while its neighbour's is an hour old. The state column says
	// whether the last attempt succeeded; this says how long ago that was.
	if !m.ReadAt.IsZero() {
		parts = append(parts, "read "+formatAge(m.ReadAt, time.Now())+" ago")
	}
	return strings.Join(parts, ", ")
}

// unreadable splits a member's gaps into the namespaces nothing could be read
// in, and the number of kinds that were denied within the ones that could.
func unreadable(gaps []application.Gap) (scopes []string, kinds int) {
	for _, gap := range gaps {
		if gap.Kind == application.WholeScopeKind && gap.Scope != "" {
			scopes = append(scopes, gap.Scope)
			continue
		}
		kinds++
	}
	return scopes, kinds
}

// nodeState names what is wrong with a machine, in the order it matters.
func nodeState(n application.Node) string {
	switch {
	case !n.Ready:
		return "not ready"
	case len(n.Pressure) > 0:
		return "under pressure"
	case n.Unschedulable:
		return "cordoned"
	default:
		return "ready"
	}
}

func nodeDetail(n application.Node) string {
	var parts []string
	if n.Message != "" {
		parts = append(parts, n.Message)
	} else if n.Reason != "" {
		parts = append(parts, n.Reason)
	}
	if len(n.Pressure) > 0 {
		parts = append(parts, strings.Join(n.Pressure, ", "))
	}
	if n.Unschedulable {
		parts = append(parts, "no new pods will be placed here")
	}
	return strings.Join(parts, "; ")
}

func nodeStatus(n application.Node) theme.Status {
	switch {
	case !n.Ready:
		return theme.StatusCritical
	case len(n.Pressure) > 0:
		return theme.StatusWarning
	default:
		return theme.StatusUnknown
	}
}

// nodesEmpty says which nothing this is: no trouble, or nothing read yet.
func nodesEmpty(members []fleet.Member) string {
	answered, unreadable := 0, 0
	for _, member := range members {
		if member.State != fleet.Ready {
			continue
		}
		answered++
		if member.NodesErr != nil {
			unreadable++
		}
	}
	switch {
	case answered == 0:
		return "no cluster has answered yet"
	case unreadable == answered:
		return "the nodes could not be listed in any cluster"
	case unreadable > 0:
		return "nothing wrong with the nodes that could be read"
	default:
		return "every node is ready"
	}
}

func memberStatus(m fleet.Member) theme.Status {
	switch m.State {
	case fleet.Failed:
		return theme.StatusCritical
	case fleet.Ready:
		counts := m.Counts()
		trouble := m.NodeTrouble()
		switch {
		case counts.Down > 0 || trouble.NotReady > 0:
			return theme.StatusCritical
		case counts.Degraded > 0 || trouble.Pressure > 0:
			return theme.StatusWarning
		case trouble.Cordoned > 0 || m.NodesErr != nil || len(m.Gaps) > 0:
			// Nothing is failing, and something is not as it should be.
			return theme.StatusUnknown
		default:
			return theme.StatusHealthy
		}
	default:
		return theme.StatusUnknown
	}
}

// maxFleetDrift bounds the drift table: past a screenful it is a report, and
// the resource browser across the fleet answers that better.
const maxFleetDrift = 15

// fleetInstanceDetail leads with the role when the broken thing is a piece
// of a cluster's platform: across a fleet, "ingress is down in eu" and
// "one team's frontend is down in eu" must not read alike.
func fleetInstanceDetail(i fleet.Instance) string {
	detail := instanceDetail(i)
	if (application.Role{Name: i.Role}).Platform() {
		return "[" + i.Role + "] " + detail
	}
	return detail
}

func instanceDetail(i fleet.Instance) string {
	if len(i.Problems) > 0 {
		parts := make([]string, 0, len(i.Problems))
		for _, p := range i.Problems {
			parts = append(parts, itoa(p.Count)+" "+p.Reason)
		}
		sort.Strings(parts)
		return strings.Join(parts, ", ")
	}
	return i.Summary
}
