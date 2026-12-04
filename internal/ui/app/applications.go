package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/diagnosis"
	"github.com/aronk11/correlux/internal/domain/gitops"
	kubeclient "github.com/aronk11/correlux/internal/kube/client"
	"github.com/aronk11/correlux/internal/ui/async"
	"github.com/aronk11/correlux/internal/ui/screens"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// applicationList is one load of the dashboard: the grouped applications and
// the snapshot they were derived from, kept together so the UI can qualify what
// it shows with what the snapshot could not read.
type applicationList struct {
	Apps     []application.Application
	Snapshot application.Snapshot
}

// applications returns the loaded applications, or nothing while the first load
// is still in flight.
func (m *Model) applications() []application.Application { return m.apps.Get().Apps }

// currentApplication resolves the detail view's subject by key. Looking it up
// on every render rather than copying it means a refresh updates the open
// application in place, which is exactly what a user watching a rollout wants.
func (m *Model) currentApplication() (application.Application, bool) {
	apps := m.applications()
	for i := range apps {
		if apps[i].Key() == m.selectedApp {
			return apps[i], true
		}
	}
	return application.Application{}, false
}

// openApplication opens one application, addressed the way the user sees it:
// by name, optionally namespace-qualified.
func (m *Model) openApplication(name string) tea.Cmd {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	apps := m.applications()
	for i := range apps {
		a := &apps[i]
		if a.Key() == name || a.Name == name {
			// The scroll and selection only reset when the application itself
			// changes (ADR 23) — reopening the one already on screen, the way a
			// lateral return from Diagnosis or Events now does, must not
			// discard where the user was.
			changed := m.selectedApp != a.Key()
			m.saveViewportState(m.view)
			m.selectedApp = a.Key()
			m.view = viewApplication
			if changed {
				// A place saved inside one application means nothing inside
				// another: restoring it put the cursor on row five of an
				// application with three rows, selecting nothing.
				m.detailPort.Offset, m.detailPort.Cursor = 0, 0
			} else {
				m.restoreViewportState(viewApplication)
			}
			m.rebuildCommands()
			// Opening an application is the moment its evidence becomes worth
			// fetching: the events belong on this screen, and the explanation
			// behind Ctrl+W is then already there.
			if m.evidence.State() == async.Idle {
				return m.loadEvidence()
			}
			return nil
		}
	}
	m.notice("No application named "+name+" in "+m.scopeLabel(), theme.StatusWarning)
	return m.expireNotice()
}

// openSelectedApplication opens whatever the dashboard cursor is on.
func (m *Model) openSelectedApplication() tea.Cmd {
	apps := m.visibleApplications()
	if m.appPort.Cursor < 0 || m.appPort.Cursor >= len(apps) {
		return nil
	}
	return m.openApplication(apps[m.appPort.Cursor].Key())
}

// toggleGrouping shows or hides why each object in the application belongs to
// it: the signal the grouper used, and whether that signal is a fact or a
// guess (ADR 16 — correlation must be explainable).
//
// Pressed from the dashboard it opens the application under the cursor and
// turns the section on, the same two-context pattern explain uses for the WHY
// view; pressed inside an open application it just toggles the section.
func (m *Model) toggleGrouping() tea.Cmd {
	if m.view == viewApplications {
		cmd := m.openSelectedApplication()
		if m.view != viewApplication {
			return cmd
		}
		m.groupingShown = true
		m.rebuildCommands()
		return cmd
	}
	if m.view != viewApplication {
		return nil
	}
	m.groupingShown = !m.groupingShown
	m.rebuildCommands()
	return nil
}

// backToApplications returns to the dashboard from anywhere.
func (m *Model) backToApplications() tea.Cmd {
	if m.view == viewApplications {
		return nil
	}
	if m.view == viewTable && m.cancelTable != nil {
		m.cancelTable()
		m.table.Reset()
		m.tableLoading, m.loadingMore = false, false
	}
	m.stopLogs()
	m.leaveFleet()
	m.saveViewportState(m.view)
	m.view = viewApplications
	// A filter typed against a resource table's or the fleet's columns means
	// nothing against the dashboard's, and carrying it here would silently
	// hide applications on a comparison the operator never made for this
	// screen (see openResource). It is the screen the filter was typed on
	// that decides, not the one being left: a table's filter survives a
	// detour through usage or logs. A filter typed on the dashboard is its
	// own, and clearing it — after the place was restored — threw away both
	// the filter and the row.
	if m.filtering() && m.searchView != viewApplications {
		m.clearSearch()
	}
	m.restoreViewportState(viewApplications)
	m.detailPort.Offset = 0
	return nil
}

// applicationsVisible is how many application rows fit under the column header.
func (m *Model) applicationsVisible() int { return max(m.screen.Body.Height-1, 1) }

// moveAppCursor scrolls the dashboard.
func (m *Model) moveAppCursor(delta int) {
	m.appPort.MoveCursor(delta, len(m.visibleApplications()), m.applicationsVisible())
}

// keepCursorOnApplication restores the cursor after a reload.
//
// The list is sorted worst first, so a refresh can move every row: an
// application that just started failing jumps to the top and would drag the
// cursor onto a different application under the user's hands. The cursor
// follows the application it was on, not the position it was at.
func (m *Model) keepCursorOnApplication(previous string) {
	apps := m.visibleApplications()
	found := -1
	if previous != "" {
		for i := range apps {
			if apps[i].Key() == previous {
				found = i
				break
			}
		}
	}
	m.appPort.KeepCursor(found, len(apps), m.applicationsVisible())
}

// cursorApplicationKey is the application the cursor is on, for restoring it
// across a reload.
func (m *Model) cursorApplicationKey() string {
	apps := m.visibleApplications()
	if m.appPort.Cursor >= 0 && m.appPort.Cursor < len(apps) {
		return apps[m.appPort.Cursor].Key()
	}
	return ""
}

// healthStatus maps an application's health onto the theme's four states, so
// the glyph, the word and the colour always agree.
func healthStatus(h application.Health) theme.Status {
	switch h {
	case application.Healthy:
		return theme.StatusHealthy
	case application.Degraded:
		return theme.StatusWarning
	case application.Down:
		return theme.StatusCritical
	default:
		return theme.StatusUnknown
	}
}

// applicationsData renders the dashboard as a table, reusing the same component
// the resource browser uses: sorting, column fitting and cursor behaviour must
// not differ between two screens that look like tables (SPEC 14).
func (m *Model) applicationsData() screens.TableData {
	d := screens.TableData{Cursor: m.appPort.Cursor, Offset: m.appPort.Offset, Wide: m.wideMode(),
		Sort: m.appSort.column, SortDesc: m.appSort.desc}

	switch m.apps.State() {
	case async.Idle, async.Loading:
		d.Message = m.theme.Glyphs.Owl + " Looking for applications in " + m.scopeLabel() + "…"
		return d
	case async.Failed:
		d.Message = "Could not read " + m.scopeLabel() + ": " + shortError(m.apps.Err())
		d.MessageStatus = theme.StatusCritical
		return d
	}

	apps := m.visibleApplications()
	if len(apps) == 0 && m.filtering() {
		d.Message = m.emptyFilterMessage(len(m.applications()), "applications")
		return d
	}
	if len(apps) == 0 {
		d.Message = "No applications in " + m.scopeLabel() + "."
		if gaps := m.apps.Get().Snapshot.Gaps; len(gaps) > 0 {
			d.Message += " " + gapSummary(gaps)
			d.MessageStatus = theme.StatusWarning
		} else {
			d.Message += " An empty nest, " + m.theme.Glyphs.Owl + " Lux checked."
		}
		return d
	}

	// The label columns are drawn only where somebody set the label: a cluster
	// with no team labels gets no column of dashes, and the columns that are
	// there keep their room.
	all := m.applications()
	has := func(of func(*application.Application) string) bool {
		for i := range all {
			if of(&all[i]) != "" {
				return true
			}
		}
		return false
	}
	type column struct {
		screens.TableColumn
		cell func(a *application.Application, health application.Health, status theme.Status) string
		show bool
	}
	now := time.Now()
	trait := func(title string, of func(*application.Application) string) column {
		return column{
			TableColumn: screens.TableColumn{Title: title, Wide: true},
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string {
				return orDash(of(a))
			},
			show: has(of),
		}
	}
	columns := []column{
		{TableColumn: screens.TableColumn{Title: "Status"}, show: true,
			cell: func(_ *application.Application, health application.Health, status theme.Status) string {
				return m.theme.Glyph(status) + " " + health.String()
			}},
		{TableColumn: screens.TableColumn{Title: "Application"}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string { return a.Name }},
		{TableColumn: screens.TableColumn{Title: "Namespace", Wide: !m.allNamespaces}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string { return a.Namespace }},
		{TableColumn: screens.TableColumn{Title: "Pods"}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string {
				return itoa(int(a.ReadyPods)) + "/" + itoa(int(a.DesiredPods))
			}},
		{TableColumn: screens.TableColumn{Title: "Workloads", Wide: true}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string {
				return workloadSummary(a)
			}},
		// The role is drawn in the compact table too: it is one short word, and
		// it is the difference between "a deployment is down" and "the ingress
		// controller is down".
		func() column {
			c := trait("Role", func(a *application.Application) string { return a.Traits.Role.Name })
			c.Wide = false
			return c
		}(),
		trait("System", func(a *application.Application) string { return a.Traits.System }),
		trait("Version", func(a *application.Application) string { return a.Traits.Version }),
		trait("Team", func(a *application.Application) string { return a.Traits.Team }),
		trait("Env", func(a *application.Application) string { return a.Traits.Environment }),
		{TableColumn: screens.TableColumn{Title: "Managed by", Wide: true}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string {
				return managerCell(a.Manager)
			}},
		{TableColumn: screens.TableColumn{Title: "Restarts", Right: true}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string {
				return itoa(int(a.Restarts))
			}},
		{TableColumn: screens.TableColumn{Title: "Age"}, show: true,
			cell: func(a *application.Application, _ application.Health, _ theme.Status) string {
				return formatAge(a.CreatedAt, now)
			}},
		{TableColumn: screens.TableColumn{Title: "Detail"}, show: true,
			cell: func(a *application.Application, health application.Health, _ theme.Status) string {
				return applicationDetail(a, health, m.findingsFor(a.Key()))
			}},
	}

	// Grouped, the key the list is grouped by leads the row and is printed once
	// per group, with what is in it; its own column further right would only
	// repeat it.
	group := m.appGroup
	labels := groupLabels(m.theme, apps, group, func(a *application.Application) application.Health {
		return diagnosedHealth(a.Health, m.findingsFor(a.Key()))
	}, m.appPort.Offset)
	if group.active() {
		d.Columns = append(d.Columns, screens.TableColumn{Title: group.title()})
	}
	for _, c := range columns {
		if !c.show || (group.active() && c.Title == group.title()) {
			continue
		}
		d.Columns = append(d.Columns, c.TableColumn)
	}

	d.Rows = make([]screens.TableRow, 0, len(apps))
	for i := range apps {
		a := &apps[i]
		health := diagnosedHealth(a.Health, m.findingsFor(a.Key()))
		status := healthStatus(health)
		cells := make([]string, 0, len(d.Columns))
		if group.active() {
			cells = append(cells, labels[i])
		}
		for _, c := range columns {
			if !c.show || (group.active() && c.Title == group.title()) {
				continue
			}
			cells = append(cells, c.cell(a, health, status))
		}
		d.Rows = append(d.Rows, screens.TableRow{Status: status, Cells: cells})
	}
	return d
}

// traitNotes are what the application's labels say about it, in the order
// somebody in an incident needs them: what it is to the cluster and what
// leans on it, then who to ask and where it is written down.
func traitNotes(a *application.Application, health application.Health) []string {
	t := a.Traits
	var out []string
	if t.Role.Known() {
		line := "Role: " + t.Role.Name + " (" + t.Role.By + ")"
		// What depends on it is said only while it is unwell. On a healthy
		// row it is a sentence everybody already knows.
		if impact := t.Role.Impact(); impact != "" && health != application.Healthy {
			line += " — " + impact
		}
		out = append(out, line)
	}
	var labels []string
	add := func(name, value string) {
		if value != "" {
			labels = append(labels, name+" "+value)
		}
	}
	add("part of", t.System)
	add("components", strings.Join(t.Components, ", "))
	add("version", versionCell(t.Version, t.VersionLabel))
	add("team", inherited(t.Team, t.TeamFrom))
	add("env", inherited(t.Environment, t.EnvironmentFrom))
	if len(labels) > 0 {
		out = append(out, strings.Join(labels, " · "))
	}
	add = func(name, value string) {
		if value != "" {
			out = append(out, name+": "+value)
		}
	}
	add("Runbook", t.Runbook)
	add("Repository", t.Repository)
	add("Chat", t.Chat)
	return out
}

// inherited marks a label that was read off the namespace.
func inherited(value, from string) string {
	if value == "" || from == "" {
		return value
	}
	return value + " (" + from + ")"
}

// dependencyNotes say what the application points at and what points at it,
// each with its health: the two lines that turn one broken row into a guess
// at where the fault started and how far it reaches.
func (m *Model) dependencyNotes(a *application.Application) []string {
	var out []string
	if len(a.DependsOn) > 0 {
		health := map[string]application.Health{}
		apps := m.applications()
		for i := range apps {
			health[apps[i].Key()] = diagnosedHealth(apps[i].Health, m.findingsFor(apps[i].Key()))
		}
		parts := make([]string, 0, len(a.DependsOn))
		for _, dep := range a.DependsOn {
			h := health[dep.App]
			name := dep.Name
			if dep.Namespace != a.Namespace {
				name = dep.Namespace + "/" + dep.Name
			}
			parts = append(parts, m.theme.Glyph(healthStatus(h))+" "+name+" "+h.String()+" ("+dep.Via+")")
		}
		out = append(out, "Depends on: "+strings.Join(parts, " · "))
	}
	if len(a.UsedBy) > 0 {
		out = append(out, "Used by: "+strings.Join(a.UsedBy, ", "))
	}
	return out
}

// routeKindOf is "Ingress", or the Gateway API kind the route really is.
func routeKindOf(ing *application.Ingress) string {
	if ing.Kind == "" {
		return "Ingress"
	}
	return ing.Kind
}

// routeNote is the last cell of a route's row: the Gateway it hangs off, and
// whether that Gateway took it.
func routeNote(ing *application.Ingress) string {
	if len(ing.Gateways) == 0 {
		return "—"
	}
	note := "via " + strings.Join(ing.Gateways, ", ")
	switch {
	case len(ing.Rejected) > 0:
		note += " (not accepted)"
	case len(ing.Unresolved) > 0:
		note += " (backend unresolved)"
	}
	return note
}

// cronStatus is what a CronJob says about itself on one line: when it runs,
// when it last did, and when that last worked.
func cronStatus(w *application.Workload, now time.Time) string {
	parts := []string{}
	if w.Schedule != "" {
		parts = append(parts, w.Schedule)
	}
	switch {
	case w.Active > 0:
		parts = append(parts, "running now")
	case !w.LastSchedule.IsZero():
		parts = append(parts, "last run "+formatAge(w.LastSchedule, now)+" ago")
	default:
		parts = append(parts, "never run")
	}
	if !w.LastSuccess.IsZero() {
		parts = append(parts, "last success "+formatAge(w.LastSuccess, now)+" ago")
	}
	return strings.Join(parts, " · ")
}

// versionCell is what runs, with the version label beside it where the two
// differ. Neither is called wrong: the label may be stale, or may be a
// chart's own version on purpose, and the reader can tell which.
func versionCell(version, label string) string {
	if version == "" || label == "" {
		return version
	}
	return version + " (label: " + label + ")"
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// managerCell names who deployed an application, or says plainly that nothing
// claims it — which on a cluster run by Flux is itself worth noticing.
func managerCell(m application.Manager) string {
	if !m.Known() {
		return "—"
	}
	return m.Label()
}

// applicationDetail is the one thing worth reading about a row: what is wrong
// with it, or nothing at all when it is healthy.
//
// The pod states the cluster reported come first, in its own words. Without
// any, the leading finding says what is wrong — "Service/payments has no ready
// endpoints" — rather than "0 of 3 pods ready", which the Pods column beside
// it already says. A deliberate state such as a paused rollout is named on a
// healthy row too, because it is why a fix will not arrive.
func applicationDetail(a *application.Application, health application.Health, findings []diagnosis.Diagnosis) string {
	if problems := a.ProblemSummary(); problems != "" {
		return problems
	}
	if primary, ok := diagnosis.Primary(findings); ok && (health != application.Healthy || primary.Severity == diagnosis.Info) {
		return primary.Problem
	}
	if health != application.Healthy {
		return a.Summary
	}
	return ""
}

// workloadSummary names the workload when there is one, and counts them when
// there are several: "Deployment" says more than "1 workload".
func workloadSummary(a *application.Application) string {
	switch len(a.Workloads) {
	case 0:
		return "—"
	case 1:
		return a.Workloads[0].Kind
	default:
		kinds := map[string]int{}
		for i := range a.Workloads {
			w := &a.Workloads[i]
			kinds[w.Kind]++
		}
		if len(kinds) == 1 {
			return itoa(len(a.Workloads)) + " " + a.Workloads[0].Kind + "s"
		}
		return itoa(len(a.Workloads)) + " workloads"
	}
}

// applicationData assembles the detail view.
func (m *Model) applicationData() screens.ApplicationData {
	d, _ := m.applicationView()
	return d
}

// detailRow is one row of the detail view before its targets are numbered: it
// names the object the row opens, not an index into a list that does not exist
// until every section is in place.
type detailRow struct {
	Cells  []string
	Status theme.Status
	// Ref is what the row opens. An empty ref is a row to read rather than
	// somewhere to go.
	Ref objectRef
}

// detailSection is a section of those rows.
type detailSection struct {
	Title   string
	Columns []string
	Empty   string
	Rows    []detailRow
}

// numberTargets numbers the navigable rows in the order the sections are drawn,
// and returns the objects those numbers index.
//
// The numbering comes from the finished list of sections rather than from the
// code that fills them, because the two orders are not the same one: a number
// handed out while a section is being built follows the order the sections
// happen to be written in, and the cursor then moves down the list in an order
// nobody can see on screen.
func numberTargets(sections []detailSection) ([]screens.DetailSection, []objectRef) {
	rendered := make([]screens.DetailSection, 0, len(sections))
	var targets []objectRef
	for _, section := range sections {
		out := screens.DetailSection{Title: section.Title, Columns: section.Columns, Empty: section.Empty}
		for i := range section.Rows {
			row := &section.Rows[i]
			target := -1
			if !row.Ref.empty() {
				targets = append(targets, row.Ref)
				target = len(targets) - 1
			}
			out.Rows = append(out.Rows, screens.DetailRow{Cells: row.Cells, Status: row.Status, Target: target})
		}
		rendered = append(rendered, out)
	}
	return rendered, targets
}

// applicationView assembles the detail view and, in the same pass, the list of
// objects its rows point at. One function for both, because a cursor that
// indexes a list built somewhere else is a bug waiting for the first time the
// two disagree.
func (m *Model) applicationView() (screens.ApplicationData, []objectRef) {
	d := screens.ApplicationData{Offset: m.detailPort.Offset, Selected: m.detailPort.Cursor}

	switch m.apps.State() {
	case async.Idle, async.Loading:
		d.Message = "Loading…"
		return d, nil
	case async.Failed:
		d.Message = "Could not read " + m.scopeLabel() + ": " + shortError(m.apps.Err())
		d.MessageStatus = theme.StatusCritical
		return d, nil
	}

	a, ok := m.currentApplication()
	if !ok {
		// It was deleted, or the scope moved out from under it. Saying so beats
		// an empty screen that looks like a bug.
		d.Message = "Application " + m.selectedApp + " is no longer in " + m.scopeLabel() + "."
		d.MessageStatus = theme.StatusWarning
		return d, nil
	}

	health := diagnosedHealth(a.Health, m.findingsFor(a.Key()))
	status := healthStatus(health)
	d.Name = a.Name
	d.Namespace = a.Namespace
	d.Health = health.String()
	d.HealthGlyph = m.theme.Glyph(status)
	d.HealthStatus = status
	d.Summary = a.Summary
	now := time.Now()
	if a.CreatedAt != (time.Time{}) {
		d.Notes = append(d.Notes, "Created "+formatAge(a.CreatedAt, now)+" ago")
	}
	if a.Restarts > 0 {
		d.Notes = append(d.Notes, itoa(int(a.Restarts))+" total restarts")
	}
	if problemSummary := a.ProblemSummary(); problemSummary != "" {
		d.Notes = append(d.Notes, "Problems: "+problemSummary)
	}
	if incident := m.incidentLabel(&a); incident != "" {
		d.Notes = append(d.Notes, incident)
	}
	if a.Leftover > 0 {
		d.Notes = append(d.Notes, itoa(a.Leftover)+" failed "+plural(a.Leftover, "pod")+
			" left behind (evicted or shut down, already replaced)")
	}
	d.Notes = append(d.Notes, traitNotes(&a, health)...)
	d.Notes = append(d.Notes, m.dependencyNotes(&a)...)
	if gaps := m.apps.Get().Snapshot.Gaps; len(gaps) > 0 {
		d.Notes = append(d.Notes, gapSummary(gaps))
	}

	workloads := detailSection{
		Title:   "Workloads",
		Columns: []string{"Kind", "Name", "Ready", "Updated", "Status", "Age"},
		Empty:   "no workload owns these pods",
	}
	for i := range a.Workloads {
		w := &a.Workloads[i]
		ready := "—"
		updated := "—"
		status := ""
		if w.Replicated {
			ready = itoa(int(w.Ready)) + "/" + itoa(int(w.Desired))
			updated = itoa(int(w.Updated)) + "/" + itoa(int(w.Desired))
		}
		switch {
		case w.Paused:
			status = "⏸ Paused"
		case w.Suspended:
			status = "⏸ Suspended"
		case w.Stalled:
			status = "⛔ Stalled"
		case w.Failed:
			status = "✖ Failed"
			if w.FailedReason != "" {
				status += ": " + w.FailedReason
			}
		case w.Completed:
			status = "✓ Complete"
		}
		if w.Kind == "CronJob" {
			status = strings.TrimSpace(status + " " + cronStatus(w, now))
		}
		row := detailRow{
			Cells: []string{w.Kind, w.Name, ready, updated, status, formatAge(w.CreatedAt, now)},
			Ref:   objectRef{Kind: w.Kind, Name: w.Name, Namespace: w.Namespace},
		}
		switch {
		case w.Stalled, w.Failed:
			row.Status = theme.StatusCritical
		case w.Replicated && w.Desired > 0 && w.Ready == 0:
			row.Status = theme.StatusCritical
		case w.Replicated && w.Ready < w.Desired:
			row.Status = theme.StatusWarning
		}
		workloads.Rows = append(workloads.Rows, row)
	}
	// Each workload's own version, where any of them states one: in a release
	// of several images it is the only place the versions are told apart.
	versioned := false
	for i := range a.Workloads {
		versioned = versioned || a.Workloads[i].Version != ""
	}
	if versioned {
		const at = 4 // before Status
		workloads.Columns = append(workloads.Columns[:at], append([]string{"Version"}, workloads.Columns[at:]...)...)
		for i := range workloads.Rows {
			w := &a.Workloads[i]
			cells := workloads.Rows[i].Cells
			withVersion := make([]string, 0, len(cells)+1)
			withVersion = append(withVersion, cells[:at]...)
			withVersion = append(withVersion, orDash(versionCell(w.Version, w.VersionLabel)))
			withVersion = append(withVersion, cells[at:]...)
			workloads.Rows[i].Cells = withVersion
		}
	}

	pods := detailSection{
		Title:   "Pods",
		Columns: []string{"Name", "Phase", "Ready", "Restarts", "Node", "Image", "Age", "State"},
		Empty:   "no pods",
	}
	for i := range a.Pods {
		p := &a.Pods[i]
		state := orNone(p.Reason)
		if p.Reason == "Terminating" {
			state = "⏳ Replacing"
		}
		if !p.Scheduled {
			if p.ScheduledReason != "" {
				state = "📍 " + p.ScheduledReason
			} else {
				state = "📍 Unscheduled"
			}
		}
		images := "—"
		if len(p.Containers) > 0 {
			imageList := make([]string, 0, len(p.Containers))
			for j := range p.Containers {
				if c := &p.Containers[j]; !c.Init {
					img := c.Image
					if idx := strings.LastIndex(img, "/"); idx >= 0 {
						img = img[idx+1:]
					}
					imageList = append(imageList, img)
				}
			}
			if len(imageList) > 0 {
				images = strings.Join(imageList, ", ")
				if len(images) > 30 {
					images = images[:27] + "…"
				}
			}
		}
		row := detailRow{
			Cells: []string{
				p.Name, p.Phase, readyLabel(p.Ready), itoa(int(p.Restarts)), orNone(p.Node), images, formatAge(p.CreatedAt, now), state,
			},
			Ref: objectRef{Kind: "Pod", Name: p.Name, Namespace: p.Namespace},
		}
		switch {
		case !p.Scheduled:
			row.Status = theme.StatusWarning
		case p.Reason == "Terminating":
			row.Status = theme.StatusWarning
		case p.Reason != "" && !p.Terminal():
			row.Status = theme.StatusCritical
		case !p.Ready && !p.Terminal():
			row.Status = theme.StatusWarning
		}
		pods.Rows = append(pods.Rows, row)
	}

	delivery := detailSection{
		Title:   "Delivered by",
		Columns: []string{"Tool", "Object", "Namespace"},
		Empty:   "nothing claims this application: no Helm release, Flux object or Argo CD application",
	}
	if a.Manager.Known() {
		row := detailRow{
			Cells: []string{a.Manager.Tool, deliveryObject(a.Manager), orNone(a.Manager.Namespace)},
		}
		// The Flux and Argo objects are real resources: opening one shows its
		// reconciliation conditions like any other object.
		if a.Manager.Kind != "" {
			row.Ref = objectRef{Kind: a.Manager.Kind, Name: a.Manager.Name, Namespace: a.Manager.Namespace}
			if a.Manager.Tool == "Flux" {
				row.Ref.Resource = gitops.Resource(a.Manager.Kind)
			}
		}
		if a.Manager.Tool == "Helm" && a.Manager.Name != "" {
			row.Ref = helmRef(a.Manager.Name, a.Manager.Namespace, "status")
		}
		delivery.Rows = append(delivery.Rows, row)
	}

	network := detailSection{
		Title:   "Network",
		Columns: []string{"Kind", "Name", "Type/Host", "Ports/Backends", "ClusterIP/Selector"},
		Empty:   "no service or ingress belongs to this application",
	}
	for i := range a.Services {
		s := &a.Services[i]
		ports := strings.Join(s.Ports, ", ")
		if ports == "" {
			ports = "—"
		}
		selector := "—"
		if len(s.Selector) > 0 {
			selectorStrs := make([]string, 0, len(s.Selector))
			for k, v := range s.Selector {
				selectorStrs = append(selectorStrs, k+"="+v)
			}
			sort.Strings(selectorStrs)
			selector = strings.Join(selectorStrs, ", ")
		}
		network.Rows = append(network.Rows, detailRow{
			Cells: []string{"Service", s.Name, s.Type, ports, s.ClusterIP + " | " + selector},
			Ref:   objectRef{Kind: "Service", Name: s.Name, Namespace: s.Namespace},
		})
	}
	for i := range a.Ingresses {
		ing := &a.Ingresses[i]
		hosts := strings.Join(ing.Hosts, ", ")
		if hosts == "" {
			hosts = "—"
		}
		backends := strings.Join(ing.Backends, ", ")
		if backends == "" {
			backends = "—"
		}
		network.Rows = append(network.Rows, detailRow{
			Cells: []string{routeKindOf(ing), ing.Name, hosts, backends, routeNote(ing)},
			Ref:   objectRef{Kind: routeKindOf(ing), Name: ing.Name, Namespace: ing.Namespace},
		})
	}

	sectionList := []detailSection{workloads, pods, network, delivery}
	if m.groupingShown {
		sectionList = append(sectionList, m.groupingSection(&a))
	}
	sectionList = append(sectionList, m.eventsSection(&a, now))

	sections, targets := numberTargets(sectionList)
	d.Sections = sections
	return d, targets
}

// groupingSection lists every object in the application next to the reason
// the grouper attached it, so "why is this part of payments?" always has a
// real, specific answer (ADR 16).
//
// An owner reference is the only relationship Kubernetes itself guarantees;
// everything else — a label, a selector match, an ingress backend, or nothing
// at all — is a convention Correlux is reading, and is marked a guess rather
// than dressed up as a fact.
func (m *Model) groupingSection(a *application.Application) detailSection {
	section := detailSection{
		Title:   "Grouped by",
		Columns: []string{"Object", "Certainty", "Reason"},
		Empty:   "nothing belongs to this application yet",
	}
	add := func(kind, name, namespace string, reason application.Reason) {
		row := detailRow{
			Cells: []string{kind + "/" + name, m.certaintyCell(reason), reason.Describe()},
			Ref:   objectRef{Kind: kind, Name: name, Namespace: namespace},
		}
		if !reason.Certain() {
			row.Status = theme.StatusWarning
		}
		section.Rows = append(section.Rows, row)
	}
	for i := range a.Workloads {
		w := &a.Workloads[i]
		add(w.Kind, w.Name, w.Namespace, w.GroupedBy)
	}
	for i := range a.Pods {
		p := &a.Pods[i]
		add("Pod", p.Name, p.Namespace, p.GroupedBy)
	}
	for i := range a.Services {
		s := &a.Services[i]
		add("Service", s.Name, s.Namespace, s.GroupedBy)
	}
	for i := range a.Ingresses {
		ing := &a.Ingresses[i]
		add(routeKindOf(ing), ing.Name, ing.Namespace, ing.GroupedBy)
	}
	return section
}

// certaintyCell renders a reason's certainty as a glyph and a word together,
// never colour alone (SPEC 26): an owner reference earns "certain", anything
// else — a label, a selector match, a backend reference, or nothing at all —
// earns "guess".
func (m *Model) certaintyCell(r application.Reason) string {
	status := theme.StatusHealthy
	word := "certain"
	if !r.Certain() {
		status, word = theme.StatusWarning, "guess"
	}
	return m.theme.Glyph(status) + " " + word
}

// eventsSection shows what the cluster said about this application, which is
// the difference between "the pod is not ready" and "the probe is refused".
func (m *Model) eventsSection(a *application.Application, now time.Time) detailSection {
	section := detailSection{
		Title:   "Recent events",
		Columns: []string{"Age", "Type", "Object", "Reason", "Message"},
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
	events := make([]application.Event, 0, maxDetailEvents)
	for i := range a.Pods {
		events = append(events, evidence.EventsAbout(a.Pods[i].UID, a.Pods[i].Name)...)
	}
	for i := range a.Workloads {
		events = append(events, evidence.EventsAbout(a.Workloads[i].UID, a.Workloads[i].Name)...)
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].LastSeen.After(events[j].LastSeen) })
	if len(events) > maxDetailEvents {
		events = events[:maxDetailEvents]
	}
	if len(events) == 0 {
		section.Empty = "none in this namespace"
		return section
	}

	for i := range events {
		e := &events[i]
		// No ref: an event is something to read, not somewhere to go.
		row := detailRow{
			Cells: []string{
				formatAge(e.LastSeen, now), e.Type, e.About.Kind + "/" + e.About.Name, e.Reason, e.Message,
			},
		}
		if e.Type == "Warning" {
			row.Status = theme.StatusWarning
		}
		section.Rows = append(section.Rows, row)
	}
	return section
}

// maxDetailEvents bounds the events on the detail screen. The newest handful
// explain the current state; older ones are history.
const maxDetailEvents = 8

// deliveryObject names what to look at: the Flux or Argo object when there is
// one, the Helm release otherwise.
func deliveryObject(m application.Manager) string {
	if m.Kind != "" {
		return m.Kind + "/" + m.Name
	}
	if m.Name == "" {
		return "—"
	}
	return "release " + m.Name
}

func readyLabel(ready bool) string {
	if ready {
		return "yes"
	}
	return "no"
}

// gapSummary states what the snapshot could not read, so an application that
// looks thin is never mistaken for one that is thin.
func gapSummary(gaps []application.Gap) string {
	parts := make([]string, 0, len(gaps))
	for _, g := range gaps {
		part := g.Kind + "s " + g.Reason
		if g.Scope != "" {
			// Which namespace is the whole of the fact when several were read
			// at once, and noise when only one was — which is why it is only
			// ever set in the first case.
			part += " in " + g.Scope
		}
		parts = append(parts, part)
	}
	return "Not shown: " + strings.Join(parts, "; ") + "."
}

// applicationsNotice turns a failed load into one actionable line.
func applicationsNotice(err error) string {
	return "Could not list applications: " + kubeclient.FriendlyError(err)
}

// formatAge renders an object's age the way kubectl does: one or two units,
// largest first, so a column of ages is scannable.
func formatAge(created, now time.Time) string {
	if created.IsZero() {
		return "—"
	}
	d := now.Sub(created)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return itoa(int(d/time.Hour)) + "h" + itoa(int(d%time.Hour/time.Minute)) + "m"
	case d < 100*24*time.Hour:
		return itoa(int(d/(24*time.Hour))) + "d" + itoa(int(d%(24*time.Hour)/time.Hour)) + "h"
	default:
		return itoa(int(d/(24*time.Hour))) + "d"
	}
}

// detailTarget is the object selected inside the open application.
func (m *Model) detailTarget() (objectRef, bool) {
	if m.view != viewApplication {
		return objectRef{}, false
	}
	_, targets := m.applicationView()
	if m.detailPort.Cursor < 0 || m.detailPort.Cursor >= len(targets) {
		return objectRef{}, false
	}
	return targets[m.detailPort.Cursor], true
}

// keepDetailTarget puts the selection back on the object it was on after the
// rows under it changed. An object that is gone leaves the cursor where the
// viewport clamps it, which is the nearest thing to where it was.
func (m *Model) keepDetailTarget(ref objectRef) {
	if m.view != viewApplication {
		return
	}
	_, targets := m.applicationView()
	for i := range targets {
		if targets[i].Kind == ref.Kind && targets[i].Name == ref.Name && targets[i].Namespace == ref.Namespace {
			m.detailPort.Cursor = i
			return
		}
	}
}
