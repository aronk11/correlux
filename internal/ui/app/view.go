package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/aronk11/correlux/internal/config"
	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/diagnosis"
	"github.com/aronk11/correlux/internal/domain/fleet"
	kubeclient "github.com/aronk11/correlux/internal/kube/client"
	"github.com/aronk11/correlux/internal/kube/resources"
	"github.com/aronk11/correlux/internal/ui/async"
	"github.com/aronk11/correlux/internal/ui/components"
	"github.com/aronk11/correlux/internal/ui/layout"
	"github.com/aronk11/correlux/internal/ui/screens"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// View renders the frame. It is a pure function of the model: nothing is
// fetched, computed lazily or mutated here.
func (m *Model) View() tea.View {
	var v tea.View
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	// Coming back to the window is when a terminal that cannot announce a
	// switch between light and dark is asked for its background again.
	v.ReportFocus = true
	v.WindowTitle = "Correlux — " + m.contextName

	if m.quitting {
		v.SetContent("")
		return v
	}
	if !m.ready {
		v.SetContent("Starting Correlux…")
		return v
	}
	if m.screen.TooSmall {
		v.SetContent(m.renderTooSmall())
		return v
	}
	defer m.beginFrame()()

	base := strings.Join([]string{
		components.RenderHeader(m.theme, m.headerData(), m.screen.Header.Width),
		m.renderNavigation(),
		m.renderRule(),
		m.renderPanes(),
		components.RenderStatus(m.theme, m.statusData(), m.screen.Status.Width),
	}, "\n")

	if m.overlay == overlayNone {
		v.SetContent(base)
		return v
	}

	rect := m.overlayRect()
	overlay := m.renderOverlay(rect)
	canvas := lipgloss.NewCanvas(m.screen.Width, m.screen.Height)
	canvas.Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(base),
		lipgloss.NewLayer(overlay).X(rect.X).Y(rect.Y).Z(1),
	))
	v.SetContent(canvas.Render())
	return v
}

// renderRule closes the header block. It is the only horizontal line Correlux
// draws outside a panel: one line, at the one place where chrome stops and the
// cluster's own data starts.
func (m *Model) renderRule() string {
	return m.theme.Muted.Render(strings.Repeat(m.theme.Glyphs.Rule, max(m.screen.Width, 0)))
}

func (m *Model) renderTooSmall() string {
	msg := "Correlux needs at least " +
		itoa(layout.MinWidth) + "x" + itoa(layout.MinHeight) + " — this terminal is " +
		itoa(m.screen.Width) + "x" + itoa(m.screen.Height)
	return m.theme.Warning.Render(msg)
}

func (m *Model) headerData() components.HeaderData {
	kctx := m.currentContext()
	d := components.HeaderData{
		Context:    m.contextName,
		Production: kctx.Production,
		ReadOnly:   m.readOnly(),
		Scope:      m.scopeLabel(),
		Version:    m.version(),
		Update:     m.updateHeaderLabel(),
		Breadcrumb: m.breadcrumb(),
		Note:       m.headerNote(),
		Auto:       m.autoRefreshLabel(),
		Busy:       m.busyLabel(),
		Freshness:  m.freshnessLabel(),
		Mascot:     m.luxFace(),
	}

	info := m.cluster.Get()
	switch m.cluster.State() {
	case async.Idle, async.Loading:
		d.ConnStatus = theme.StatusUnknown
		d.ConnGlyph = m.theme.Glyphs.Pending
		d.ConnLabel = "connecting"
	case async.Failed:
		d.ConnStatus = theme.StatusCritical
		d.ConnLabel = "unreachable"
	case async.Ready:
		switch info.State {
		case kubeclient.ConnOK:
			d.ConnStatus = theme.StatusHealthy
			d.ConnLabel = "connected"
			detail := info.ServerVersion
			if info.Latency > 0 {
				detail += " " + formatLatency(info.Latency)
			}
			d.ConnDetail = strings.TrimSpace(detail)
		case kubeclient.ConnForbidden:
			d.ConnStatus = theme.StatusWarning
			d.ConnLabel = info.State.String()
		default:
			d.ConnStatus = theme.StatusCritical
			d.ConnLabel = info.State.String()
		}
	}
	return d
}

// autoRefreshHint says what Ctrl+F will do, not what is currently happening —
// the header already shows that.
func autoRefreshHint(on bool) string {
	if on {
		return "Stop auto"
	}
	return "Auto"
}

// autoRefreshLabel names the timed reload for the header, empty when it is off.
func (m *Model) autoRefreshLabel() string {
	if !m.autoRefresh {
		return ""
	}
	return "auto " + m.refreshEvery.String()
}

// freshnessLabel says how old the data behind the current view is. It is
// shown only while auto-refresh is off: with auto-refresh running, the header
// already bounds the staleness by naming the interval, and showing both would
// say the same thing twice. Without it, a screen that only ever polls (ADR
// 17 — there is no watch behind any of this) has nothing on it to stop it
// from quietly reading as one that pushes updates.
func (m *Model) freshnessLabel() string {
	if m.autoRefresh {
		return ""
	}
	var at time.Time
	switch m.view {
	case viewApplications, viewApplication:
		at = m.apps.UpdatedAt()
	case viewWhy, viewActivity:
		at = m.evidence.UpdatedAt()
	case viewTable:
		at = m.table.UpdatedAt()
	case viewObject:
		at = m.object.UpdatedAt()
	default:
		return ""
	}
	if at.IsZero() {
		return ""
	}
	return "as of " + formatAge(at, time.Now()) + " ago"
}

// breadcrumb shows where the user is in the navigation model:
// cluster, scope, application, object (SPEC 5).
func (m *Model) breadcrumb() []string {
	switch m.view {
	case viewFleet:
		// The fleet sits above the cluster: these are the two screens that are
		// not about the context in the header.
		return []string{"Fleet"}
	case viewFleetResource:
		return []string{"Fleet", m.fleetResource.Kind(), m.fleetResourceLabel()}
	}

	crumbs := []string{"Cluster", m.scopeLabel()}
	switch m.view {
	case viewTable:
		return append(crumbs, m.resource.Kind())
	case viewApplication, viewWhy:
		crumbs = append(crumbs, "Applications")
		name := m.selectedApp
		if a, ok := m.currentApplication(); ok {
			name = a.Name
		}
		crumbs = append(crumbs, name)
		if m.view == viewWhy {
			return append(crumbs, "Why")
		}
		return crumbs
	case viewObject:
		// The trail says where the object was reached from, and the breadcrumb
		// has to agree with it: an object opened from the resource browser did
		// not come through an application.
		switch m.objectFrom {
		case viewTable:
			crumbs = append(crumbs, m.resource.Kind())
		case viewActivity:
			crumbs = append(crumbs, "Recent activity")
		default:
			crumbs = append(crumbs, "Applications")
			if a, ok := m.currentApplication(); ok {
				crumbs = append(crumbs, a.Name)
			}
		}
		for _, ref := range m.objectTrail {
			crumbs = append(crumbs, ref.label())
		}
		return append(crumbs, m.objectTarget.label())
	case viewLogs:
		// The body already carries the full title; the breadcrumb only has to
		// say where in the navigation you are.
		return append(crumbs, "Logs")
	case viewUsage:
		return append(crumbs, "Resource usage")
	case viewActivity:
		return append(crumbs, "Recent activity")
	case viewOverview:
		return append(crumbs, "Session")
	default:
		return append(crumbs, "Applications")
	}
}

// headerNote counts whatever the breadcrumb points at, for the right-hand end
// of that line. Only the screens whose subject is a list have one: a count
// beside a single application would be counting the thing you are looking at.
func (m *Model) headerNote() string {
	switch m.view {
	case viewApplications:
		return m.applicationsLabel()
	case viewFleet:
		return fleetCrumb(m.fleetMembers)
	case viewTable:
		if table := m.table.Get(); table != nil {
			note := m.rowCountLabel(table) + " " + plural(len(table.Rows), "row")
			if sortedAmongLoaded(m.tableSort.active(), table.HasMore()) != "" {
				note += ", " + sortedAmongLoaded(m.tableSort.active(), table.HasMore())
			}
			return note
		}
	}
	return ""
}

// sortedAmongLoaded qualifies the order of a table that has not been read
// whole.
//
// Sorting reorders the rows Correlux has, and on a paged table those are not
// all the rows there are: the first row of a table sorted by restarts is the
// worst of what is loaded, which is a different claim from the worst in the
// cluster, and the difference is exactly the one somebody acts on. The same
// rule the filter already follows when it says "of 4213 loaded rows".
func sortedAmongLoaded(sorted, more bool) string {
	if !sorted || !more {
		return ""
	}
	return "sorted among those loaded"
}

// applicationsLabel counts the dashboard the way an operator triages it: how
// many are broken first, and never a bare number while the list is still
// loading.
func (m *Model) applicationsLabel() string {
	switch m.apps.State() {
	case async.Idle, async.Loading:
		return "loading…"
	case async.Failed:
		return "unavailable"
	}
	// Counted with the health the rows show. Counting the pods-only health
	// under a table that folds the findings in printed "2 healthy" above a
	// row marked down.
	counts := application.SummariseBy(m.applications(), m.healthOf)
	if counts.Total == 0 {
		return "none"
	}
	parts := []string{itoa(counts.Total) + " total"}
	if counts.Down > 0 {
		parts = append(parts, itoa(counts.Down)+" down")
	}
	if counts.Degraded > 0 {
		parts = append(parts, itoa(counts.Degraded)+" degraded")
	}
	if counts.Healthy > 0 {
		parts = append(parts, itoa(counts.Healthy)+" healthy")
	}
	if counts.Unknown > 0 {
		parts = append(parts, itoa(counts.Unknown)+" unknown")
	}
	return strings.Join(parts, ", ")
}

// rowCountLabel is honest about paging: "500 of 4213" beats a bare "500" that
// looks like the whole truth.
func (m *Model) rowCountLabel(table *resources.Table) string {
	loaded := len(table.Rows)
	switch {
	case table.Remaining > 0:
		return itoa(loaded) + " of " + itoa(loaded+int(table.Remaining))
	case table.HasMore():
		return itoa(loaded) + "+"
	default:
		return itoa(loaded)
	}
}

func (m *Model) statusData() components.StatusData {
	if m.message != "" {
		return components.StatusData{Message: m.message, MessageStatus: m.messageStatus}
	}
	filter, note := m.filterStatus()

	// Priorities decide what survives a narrow terminal: the palette is the way
	// to reach everything else, and help is the way to learn it, so those two
	// go last.
	// Groups decide the reading order, priorities decide what survives a narrow
	// terminal. Keeping them apart is what lets a view append its own keys to
	// this list without having to interleave them: the bar sorts itself.
	hints := []components.KeyHint{
		{Group: components.HintScope, Key: m.keys.Key(ActionContextPicker), Desc: "Cluster", Priority: 80},
		{Group: components.HintScope, Key: m.keys.Key(ActionNamespacePicker), Desc: "Scope", Priority: 78},
		{Group: components.HintScope, Key: m.keys.Key(ActionResourcePicker), Desc: "Resources", Priority: 70},
		{Group: components.HintSession, Key: m.keys.Key(ActionRefresh), Desc: "Refresh", Priority: 60},
		{Group: components.HintSession, Key: m.keys.Key(ActionAutoRefresh), Desc: autoRefreshHint(m.autoRefresh), Priority: 76},
		{Group: components.HintSession, Key: m.keys.Key(ActionPalette), Desc: "Commands", Priority: 100},
		{Group: components.HintSession, Key: m.keys.Key(ActionHelp), Desc: "Help", Priority: 95},
		{Group: components.HintSession, Key: m.keys.Key(ActionQuit), Desc: "Quit", Priority: 40},
	}
	// The key is advertised only while it is not in use: with a filter on
	// screen, a hint telling you how to filter is a line of noise. It reads
	// with the other ways of narrowing what is shown, not after "Quit", which
	// is where appending it to the end used to put it.
	if m.searchable() && m.listRows() > 0 && !m.searching && !m.filtering() {
		hints = append(hints, components.KeyHint{
			Group: components.HintScope, Key: m.keys.Key(ActionSearch), Desc: "Filter", Priority: 83,
		})
	}

	hints = append(hints, m.paneHints()...)

	switch m.view {
	case viewTable:
		var table []components.KeyHint
		if m.listRows() > 0 {
			table = []components.KeyHint{
				{Key: "↑↓", Desc: "Rows", Priority: 70},
				{Key: "Enter", Desc: "Open", Priority: 72},
				{Group: components.HintView, Key: m.keys.Key(ActionSort), Desc: m.sortHint(), Priority: 60},
				{Group: components.HintView, Key: m.keys.Key(ActionToggleWide), Desc: wideHint(m.showingWide()), Priority: 50},
			}
		}
		if _, _, ok := m.execTarget(); ok {
			table = append(table, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionExec), Desc: "Shell", Priority: 78,
			})
		}
		if ref, ok := m.nodeTarget(); ok {
			table = append(table, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionCordon), Desc: m.cordonHint(ref), Priority: 77,
			})
		}
		table = append(table, m.changeHints()...)
		hints = append(table, hints...)
	case viewApplications:
		app := []components.KeyHint{
			{Group: components.HintView, Key: m.keys.Key(ActionUsage), Desc: "Usage", Priority: 79},
		}
		// A key that acts on a row is offered only while there is a row. An
		// unreachable cluster or an empty scope otherwise advertises half a
		// dozen keys that do nothing, and the one key that would help — the
		// cluster switcher — reads as just another of them.
		if m.listRows() > 0 {
			app = append([]components.KeyHint{
				{Key: "↑↓", Desc: "Move", Priority: 70},
				{Key: "Enter", Desc: "Open", Priority: 72},
				{Group: components.HintView, Key: m.keys.Key(ActionWhy), Desc: "Why", Priority: 88},
				{Group: components.HintView, Key: m.keys.Key(ActionGrouping), Desc: "Grouping", Priority: 45},
				{Group: components.HintView, Key: m.keys.Key(ActionSort), Desc: m.sortHint(), Priority: 60},
				{Group: components.HintView, Key: m.keys.Key(ActionToggleWide), Desc: wideHint(m.showingWide()), Priority: 50},
			}, app...)
			// Offered only where it does something (SPEC 17).
			if m.groupable() {
				app = append(app, components.KeyHint{Group: components.HintView,
					Key: m.keys.Key(ActionGroupBy), Desc: m.groupHint(), Priority: 74})
			}
		}
		hints = append(app, hints...)
	case viewUsage:
		// The hints name what the keys do here and now: cluster-wide the rows
		// are namespaces, and in one namespace they are its applications.
		move, enter := "Applications", "Open application"
		if m.allNamespaces {
			move, enter = "Namespaces", "Open namespace"
		}
		hints = append([]components.KeyHint{
			{Key: "↑↓", Desc: move, Priority: 70},
			{Key: "Enter", Desc: enter, Priority: 72},
			{Group: components.HintSession, Key: m.keys.Key(ActionRefresh), Desc: "Measure again", Priority: 84},
		}, hints...)
	case viewActivity:
		hints = append([]components.KeyHint{
			{Key: "↑↓", Desc: "Events", Priority: 70},
			{Key: "Enter", Desc: "Open object", Priority: 72},
			{Group: components.HintSession, Key: m.keys.Key(ActionRefresh), Desc: "Reload", Priority: 84},
		}, hints...)
	case viewApplication:
		app := []components.KeyHint{
			{Key: "↑↓", Desc: "Objects", Priority: 70},
			{Key: "Enter", Desc: "Open", Priority: 72},
			{Group: components.HintView, Key: m.keys.Key(ActionWhy), Desc: "Why", Priority: 88},
			{Group: components.HintView, Key: m.keys.Key(ActionGrouping), Desc: groupingHint(m.groupingShown), Priority: 45},
			{Group: components.HintView, Key: m.keys.Key(ActionLogs), Desc: "Logs", Priority: 87},
			{Group: components.HintView, Key: m.keys.Key(ActionUsage), Desc: "Usage", Priority: 79},
		}
		if _, _, ok := m.execTarget(); ok {
			app = append(app, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionExec), Desc: "Shell", Priority: 78,
			})
		}
		app = append(app, m.changeHints()...)
		hints = append(app, hints...)
	case viewWhy:
		why := []components.KeyHint{
			{Key: "↑↓", Desc: "Scroll", Priority: 70},
			{Key: "Enter", Desc: "Objects", Priority: 72},
			{Group: components.HintView, Key: m.keys.Key(ActionLogs), Desc: "Logs", Priority: 87},
		}
		if _, _, ok := m.copyTarget(); ok {
			why = append(why, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionCopy), Desc: "Copy report", Priority: 85,
			})
		}
		hints = append(why, hints...)
	case viewFleet:
		hints = append([]components.KeyHint{
			{Key: "↑↓", Desc: "Clusters", Priority: 70},
			{Key: "Enter", Desc: "Go there", Priority: 72},
			{Group: components.HintView, Key: m.keys.Key(ActionEdit), Desc: "Choose clusters", Priority: 87},
			{Group: components.HintView, Key: m.keys.Key(ActionNamespacePicker), Desc: "Namespaces", Priority: 86},
			{Group: components.HintView, Key: m.keys.Key(ActionResourcePicker), Desc: "Across the fleet", Priority: 85},
			{Group: components.HintSession, Key: m.keys.Key(ActionRefresh), Desc: "Reload", Priority: 84},
		}, hints...)
	case viewFleetResource:
		hints = append([]components.KeyHint{
			{Key: "↑↓", Desc: "Rows", Priority: 70},
			{Key: "Enter", Desc: "Open there", Priority: 72},
			{Group: components.HintView, Key: m.keys.Key(ActionNamespacePicker), Desc: "Namespaces", Priority: 83},
			{Group: components.HintView, Key: m.keys.Key(ActionSort), Desc: m.sortHint(), Priority: 60},
			{Group: components.HintView, Key: m.keys.Key(ActionToggleWide), Desc: wideHint(m.showingWide()), Priority: 82},
		}, hints...)
	case viewLogs:
		logHints := []components.KeyHint{
			{Key: "↑↓", Desc: "Scroll", Priority: 70},
			{Group: components.HintView, Key: m.keys.Key(ActionFollow), Desc: followHint(m.logFollow && !m.logClosed), Priority: 89},
			{Group: components.HintView, Key: m.keys.Key(ActionTimestamps), Desc: "Times", Priority: 82},
			{Group: components.HintView, Key: m.keys.Key(ActionPrevious), Desc: previousHint(m.logPrevious), Priority: 81},
			{Group: components.HintView, Key: m.keys.Key(ActionToggleWide), Desc: wrapHint(m.logWrap), Priority: 80},
		}
		if len(m.logLines) > 0 {
			logHints = append(logHints, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionCopy), Desc: "Copy", Priority: 55,
			})
		}
		hints = append(logHints, hints...)
	case viewObject:
		object := []components.KeyHint{
			{Key: "↑↓", Desc: "Related", Priority: 70},
			{Key: "Enter", Desc: "Follow", Priority: 72},
			{Group: components.HintView, Key: m.keys.Key(ActionYAML), Desc: yamlHint(m.objectYAML), Priority: 87},
		}
		if m.treeActive() {
			object = []components.KeyHint{
				{Key: "←→", Desc: "Fold", Priority: 92},
				{Key: "+/-", Desc: "Fold all", Priority: 91},
				{Group: components.HintView, Key: m.keys.Key(ActionYAML), Desc: yamlHint(m.objectYAML), Priority: 87},
			}
		}
		if m.objectDecodable() {
			object = append(object, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionDecode), Desc: decodeHint(m.objectDecode), Priority: 83,
			})
		}
		object = append(object, components.KeyHint{
			Group: components.HintView, Key: m.keys.Key(ActionEdit), Desc: "Edit", Priority: 86,
		}, components.KeyHint{
			Group: components.HintView, Key: m.keys.Key(ActionLogs), Desc: "Logs", Priority: 87,
		})
		if _, ok := m.scalableTarget(); ok {
			object = append(object, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionScale), Desc: "Scale", Priority: 84,
			})
		}
		if _, _, ok := m.execTarget(); ok {
			object = append(object, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionExec), Desc: "Shell", Priority: 81,
			})
		}
		if ref, ok := m.nodeTarget(); ok {
			object = append(object, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionCordon), Desc: m.cordonHint(ref), Priority: 80,
			})
		}
		if _, _, ok := m.copyTarget(); ok {
			object = append(object, components.KeyHint{
				Group: components.HintView, Key: m.keys.Key(ActionCopy), Desc: "Copy", Priority: 55,
			})
		}
		object = append(object, m.changeHints()...)
		hints = append(object, hints...)
	}

	// One back key, named once, in the same place on every screen. It reads
	// with the other two navigation keys — move, open, leave — rather than
	// among the keys that change what is on screen.
	if dest := m.backDestination(); dest != "" {
		hints = append(hints, components.KeyHint{
			Key: m.keys.Key(ActionClose), Desc: dest, Priority: 85,
		})
	}
	hints = m.withoutNavigationDuplicates(hints)
	hints = m.withoutWritingHints(hints)

	switch m.overlay {
	case overlayNone:
	case overlayConfirm:
		hints = []components.KeyHint{
			{Key: "Enter", Desc: "Apply", Priority: 90},
			{Key: "Esc", Desc: "Cancel", Priority: 90},
		}
	case overlayPrompt:
		hints = []components.KeyHint{
			{Key: "Enter", Desc: "Continue", Priority: 90},
			{Key: "Esc", Desc: "Cancel", Priority: 90},
		}
		if m.promptKubectl {
			hints = []components.KeyHint{
				{Key: "Enter", Desc: "Run", Priority: 90},
				{Key: "Tab", Desc: "Complete", Priority: 85},
				{Key: "Esc", Desc: "Cancel", Priority: 90},
			}
		}
	case overlayFleetPicker:
		hints = []components.KeyHint{
			{Key: "↑↓", Desc: "Clusters", Priority: 90},
			{Key: "Tab", Desc: "Pick", Priority: 92},
			{Key: "Ctrl+T", Desc: "All", Priority: 88},
			{Key: "Enter", Desc: "Save", Priority: 92},
			{Key: "Esc", Desc: "Cancel", Priority: 90},
		}
	case overlayFleetNamespaces:
		hints = []components.KeyHint{
			{Key: "↑↓", Desc: "Namespaces", Priority: 90},
			{Key: "Tab", Desc: "Pick", Priority: 92},
			{Key: "Ctrl+T", Desc: "Every namespace", Priority: 88},
			{Key: "Enter", Desc: "Save", Priority: 92},
			{Key: "Esc", Desc: "Cancel", Priority: 90},
		}
	case overlayHelp:
		hints = []components.KeyHint{
			{Key: "↑↓", Desc: "Scroll", Priority: 90},
			{Key: "PgUp/PgDn", Desc: "Page", Priority: 88},
			{Key: "Esc", Desc: "Close", Priority: 90},
		}
	default:
		hints = []components.KeyHint{
			{Key: "↑↓", Desc: "Navigate", Priority: 90},
			{Key: "Enter", Desc: "Select", Priority: 90},
			{Key: "Esc", Desc: "Cancel", Priority: 90},
		}
	}
	return components.StatusData{
		Hints:         hints,
		Filter:        filter,
		FilterNote:    note,
		FilterFocused: m.searching,
	}
}

// filterStatus renders the filter and how much of the list it is showing.
func (m *Model) filterStatus() (filter, note string) {
	if !m.searching && !m.filtering() {
		return "", ""
	}
	filter = m.search.Value()
	if !m.filtering() {
		return filter, ""
	}

	// A comparison against a column this screen does not have matches nothing,
	// and an empty list looks exactly like a cluster with nothing in it. Say
	// which word could not be answered instead.
	if problems := m.parsedQuery().Problems(m.searchColumns()); len(problems) > 0 {
		return filter, strings.Join(problems, "; ")
	}

	switch m.view {
	case viewTable:
		table := m.table.Get()
		complete := table != nil && !table.HasMore()
		return filter, searchNote(len(m.visibleRows()), len(m.tableRows()), complete)
	case viewApplications:
		return filter, searchNote(len(m.visibleApplications()), len(m.applications()), true)
	case viewFleetResource:
		return filter, searchNote(len(m.visibleFleetRows()), len(m.fleetTable.Rows),
			m.fleetPending == 0 && !m.fleetTable.Truncated)
	default:
		return filter, ""
	}
}

func (m *Model) renderBody() string {
	body := m.screen.Body
	if m.follow != followNone && m.blank != "" && m.atFollowRoot() {
		return padBlock(m.renderBlank(body.Width), body.Width, body.Height)
	}
	var content string
	switch m.view {
	case viewTable:
		content = screens.RenderTable(m.theme, m.frameTableFor(), body.Width, body.Height)
	case viewApplications:
		content = m.renderDashboard(body.Width, body.Height)
	case viewApplication:
		content = screens.RenderApplication(m.theme, m.applicationData(), body.Width, body.Height)
	case viewWhy:
		content = screens.RenderWhy(m.theme, m.whyData(), body.Width, body.Height)
	case viewObject:
		content = screens.RenderObject(m.theme, m.objectData(), body.Width, body.Height)
	case viewLogs:
		content = screens.RenderLogs(m.theme, m.logsData(), body.Width, body.Height)
	case viewUsage:
		content = screens.RenderUsage(m.theme, m.usageData(), body.Width, body.Height)
	case viewActivity:
		content = screens.RenderApplication(m.theme, m.activityData(), body.Width, body.Height)
	case viewFleet:
		content = screens.RenderFleet(m.theme, m.fleetData(), body.Width, body.Height)
	case viewFleetResource:
		content = screens.RenderTable(m.theme, m.frameTableFor(), body.Width, body.Height)
	default:
		content = screens.RenderOverview(m.theme, m.overviewData(), body.Width, body.Height)
	}
	return padBlock(content, body.Width, body.Height)
}

// tableData turns the loaded page into rendering data. The four remote states
// become four different sentences: a spinner-free "Loading…", an explicit
// "none", a permission error and a transport error do not look alike.
func (m *Model) tableData() screens.TableData {
	d := screens.TableData{
		Cursor:   m.tablePort.Cursor,
		Offset:   m.tablePort.Offset,
		Wide:     m.wideMode(),
		Sort:     m.tableSort.column,
		SortDesc: m.tableSort.desc,
	}

	switch m.table.State() {
	case async.Idle, async.Loading:
		d.Message = "Loading " + m.resource.Plural() + "…"
		return d
	case async.Failed:
		d.Message = "Could not list " + m.resource.Plural() + ": " + shortError(m.table.Err())
		d.MessageStatus = theme.StatusCritical
		return d
	}

	table := m.table.Get()
	if table == nil {
		d.Message = "No data."
		return d
	}
	if rows := m.visibleRows(); len(rows) == 0 && m.filtering() {
		d.Message = m.emptyFilterMessage(len(table.Rows), "loaded "+m.resource.Plural())
		return d
	}
	if len(table.Rows) == 0 {
		d.Message = "No " + m.resource.Plural() + " in " + m.scopeLabel() + "."
		d.MessageStatus = theme.StatusUnknown
		return d
	}

	d.Columns = make([]screens.TableColumn, 0, len(table.Columns))
	for _, c := range table.Columns {
		d.Columns = append(d.Columns, screens.TableColumn{
			Title: c.Name,
			Wide:  c.Wide(),
			Right: c.Type == "integer" || c.Type == "number",
		})
	}
	rows := m.visibleRows()
	d.Rows = make([]screens.TableRow, 0, len(rows))
	for i := range rows {
		d.Rows = append(d.Rows, screens.TableRow{
			Cells:  rows[i].Cells,
			Status: rowStatus(rows[i].Cells),
		})
	}
	return d
}

// unhealthyCells are the status words that make a row worth noticing. The
// colour is a hint on top of the text the server already printed, never the
// only signal.
var unhealthyCells = map[string]theme.Status{
	"CrashLoopBackOff":     theme.StatusCritical,
	"ImagePullBackOff":     theme.StatusCritical,
	"ErrImagePull":         theme.StatusCritical,
	"CreateContainerError": theme.StatusCritical,
	"Failed":               theme.StatusCritical,
	"Evicted":              theme.StatusCritical,
	"OOMKilled":            theme.StatusCritical,
	"NotReady":             theme.StatusCritical,
	"Pending":              theme.StatusWarning,
	"ContainerCreating":    theme.StatusWarning,
	"PodInitializing":      theme.StatusWarning,
	"Terminating":          theme.StatusWarning,
	"Unknown":              theme.StatusWarning,
}

func rowStatus(cells []string) theme.Status {
	for _, cell := range cells {
		if status, ok := unhealthyCells[cell]; ok {
			return status
		}
	}
	return theme.StatusUnknown
}

// overviewData assembles the session view: what Correlux knows for certain
// about this connection. It is no longer the first screen — applications are —
// but it remains the place that answers "what am I actually connected to?".
func (m *Model) overviewData() screens.OverviewData {
	kctx := m.currentContext()
	info := m.cluster.Get()

	connection := screens.Panel{Title: "Connection"}
	switch m.cluster.State() {
	case async.Idle, async.Loading:
		connection.Fields = append(connection.Fields, screens.Field{
			Label: "Status", Value: "Connecting…", Status: theme.StatusUnknown, Glyph: true,
		})
	case async.Ready, async.Failed:
		status := theme.StatusCritical
		switch info.State {
		case kubeclient.ConnOK:
			status = theme.StatusHealthy
		case kubeclient.ConnForbidden:
			status = theme.StatusWarning
		}
		connection.Fields = append(connection.Fields, screens.Field{
			Label: "Status", Value: info.State.String(), Status: status, Glyph: true,
		})
		if info.ServerVersion != "" {
			connection.Fields = append(connection.Fields, screens.Field{
				Label: "Version", Value: info.ServerVersion,
			})
		}
		if info.Latency > 0 {
			connection.Fields = append(connection.Fields, screens.Field{
				Label: "Latency", Value: formatLatency(info.Latency),
			})
		}
		if info.Err != nil {
			connection.Fields = append(connection.Fields, screens.Field{
				Label: "Error", Value: kubeclient.FriendlyError(info.Err), Status: theme.StatusCritical,
			})
		}
		if info.Hint != "" {
			connection.Note = info.Hint
		}
	}
	connection.Fields = append(connection.Fields, screens.Field{Label: "Server", Value: orNone(kctx.Server)})

	session := screens.Panel{Title: "Session"}
	contextValue := m.contextName
	contextStatus := theme.StatusUnknown
	if kctx.Production {
		contextValue += "  (production)"
		contextStatus = theme.StatusCritical
	}
	session.Fields = []screens.Field{
		{Label: "Context", Value: contextValue, Status: contextStatus},
		{Label: "Scope", Value: m.scopeLabel()},
		{Label: "User", Value: orNone(kctx.User)},
		{Label: "Namespaces", Value: m.namespacesSummary()},
		{Label: "API kinds", Value: m.catalogSummary(), Status: m.catalogStatus()},
	}
	changes := screens.Field{Label: "Changes", Value: "allowed, each behind a confirmation"}
	if reason, readOnly := m.readOnlyReason(); readOnly {
		changes = screens.Field{Label: "Changes", Value: "refused: " + reason, Status: theme.StatusWarning}
	}
	session.Fields = append(session.Fields, changes)
	session.Note = "Switching context here does not change your kubectl context."

	environment := screens.Panel{Title: "Environment"}
	correlux, correluxStatus := m.updateSummary()
	environment.Fields = []screens.Field{
		{Label: "Correlux", Value: correlux, Status: correluxStatus},
		{Label: "Kubeconfig", Value: orNone(strings.Join(m.kubeconfig.Sources, ", "))},
		{Label: "Config", Value: configLabel(m.cfg.SourcePath, m.configPath)},
		{Label: "Theme", Value: themeLabel(m.cfg.Theme, m.caps)},
		{Label: "Terminal", Value: terminalLabel(m.caps, m.screen)},
	}
	environment.Note = m.updateNote()

	session.Fields = append(session.Fields, screens.Field{
		Label: "Applications", Value: m.applicationsLabel(),
	})

	return screens.OverviewData{
		Panels: []screens.Panel{connection, m.problemsPanel(), session, m.permissionsPanel(), environment},
	}
}

// permissionsPanel says what this account may do in the active scope, asked
// of the API server rather than found out by trying. The list is the actions
// Correlux offers; what the cluster refuses is named, so a key that will be
// turned down is known before it is pressed in the middle of an incident.
func (m *Model) permissionsPanel() screens.Panel {
	panel := screens.Panel{Title: "What you may do in " + m.scopeLabel()}
	switch m.permissions.State() {
	case async.Idle, async.Loading:
		panel.Fields = []screens.Field{{Label: "Status", Value: "Asking the API server…"}}
		return panel
	case async.Failed:
		panel.Fields = []screens.Field{{Label: "Status", Value: "Could not ask: " + shortError(m.permissions.Err()),
			Status: theme.StatusWarning, Glyph: true}}
		return panel
	}
	var allowed, denied, unknown []string
	for _, p := range m.permissions.Get() {
		switch {
		case !p.Known:
			unknown = append(unknown, p.Label)
		case p.Allowed:
			allowed = append(allowed, p.Label)
		default:
			denied = append(denied, p.Label)
		}
	}
	if len(allowed) > 0 {
		panel.Fields = append(panel.Fields, screens.Field{Label: "Allowed", Value: strings.Join(allowed, ", "),
			Status: theme.StatusHealthy, Glyph: true})
	}
	if len(denied) > 0 {
		panel.Fields = append(panel.Fields, screens.Field{Label: "Refused", Value: strings.Join(denied, ", "),
			Status: theme.StatusWarning, Glyph: true})
	}
	if len(unknown) > 0 {
		panel.Fields = append(panel.Fields, screens.Field{Label: "No answer", Value: strings.Join(unknown, ", ")})
	}
	if reason, readOnly := m.readOnlyReason(); readOnly {
		panel.Note = "Whatever the cluster allows, Correlux refuses every change here: " + reason + "."
	} else {
		panel.Note = "Asked with SelfSubjectAccessReview for Deployments and Pods; other kinds may differ, and admission webhooks can still refuse."
	}
	return panel
}

// problemsPanel is the bounded cluster triage pass. It combines application
// findings with node state and warning events about resources that do not
// belong to an inferred application (Certificates and Issuers, for example).
// It deliberately does not list arbitrary CRDs: doing so would turn one screen
// refresh into an unbounded discovery-wide scan.
func (m *Model) problemsPanel() screens.Panel {
	panel := screens.Panel{Title: "Cluster problems"}
	if m.apps.State() == async.Loading || m.evidence.State() == async.Loading ||
		m.apps.State() == async.Idle || m.evidence.State() == async.Idle {
		panel.Fields = []screens.Field{{Label: "Status", Value: "Scanning…", Glyph: true}}
		panel.Note = "Reading applications, nodes, endpoints and recent events in this scope."
		return panel
	}

	var problems []screens.Field
	add := func(field screens.Field) {
		field.Emphasize = true
		problems = append(problems, field)
	}

	if m.apps.State() == async.Failed {
		add(screens.Field{
			Label: "Applications", Value: "unavailable — " + shortError(m.apps.Err()),
			Status: theme.StatusCritical, Glyph: true,
		})
	}
	if m.evidence.State() == async.Failed {
		add(screens.Field{
			Label: "Evidence", Value: "unavailable — " + shortError(m.evidence.Err()),
			Status: theme.StatusWarning, Glyph: true,
		})
		return finishProblemsPanel(panel, problems)
	}

	evidence := m.evidence.Get()
	for i := range evidence.Nodes {
		n := &evidence.Nodes[i]
		status, detail := theme.StatusUnknown, ""
		switch {
		case !n.Ready:
			status, detail = theme.StatusCritical, "not ready"
		case len(n.Pressure) > 0:
			status, detail = theme.StatusWarning, strings.Join(n.Pressure, ", ")
		case n.Unschedulable:
			status, detail = theme.StatusWarning, "cordoned"
		}
		if detail != "" {
			add(screens.Field{
				Label: "Node/" + n.Name, Value: detail, Status: status, Glyph: true,
			})
		}
	}

	apps := m.applications()
	for i := range apps {
		a := &apps[i]
		primary, ok := diagnosis.Primary(m.findingsFor(a.Key()))
		if !ok || primary.Severity == diagnosis.Info {
			continue
		}
		status := severityStatus(primary.Severity)
		add(screens.Field{
			Label: a.Namespace + "/" + a.Name, Value: primary.Problem, Status: status, Glyph: true,
		})
	}

	// Problem events about objects outside the application graph are the generic
	// extension point for operators and CRDs. Some controllers (cert-manager in
	// particular) report an IssuerNotFound event as Normal, so the reason is as
	// important as the type here. Application-owned events are already
	// represented by their higher-quality deterministic finding.
	events := append([]application.Event(nil), evidence.Events...)
	sort.SliceStable(events, func(i, j int) bool { return events[i].LastSeen.After(events[j].LastSeen) })
	seen := map[string]bool{}
	for i := range events {
		e := &events[i]
		status, problem := problemEventStatus(e)
		if !problem || applicationEventKind(e.About.Kind) {
			continue
		}
		key := e.About.Kind + "/" + e.About.Name + "/" + e.Reason + "/" + e.Message
		if seen[key] {
			continue
		}
		seen[key] = true
		add(screens.Field{
			Label: e.About.Kind + "/" + e.About.Name,
			Value: e.Reason + ": " + e.Message, Status: status, Glyph: true,
		})
		if len(seen) >= 5 {
			break
		}
	}

	return finishProblemsPanel(panel, problems)
}

func finishProblemsPanel(panel screens.Panel, problems []screens.Field) screens.Panel {
	if len(problems) == 0 {
		panel.Status = theme.StatusHealthy
		panel.Fields = []screens.Field{{
			Label: "Status", Value: "no known problems", Status: theme.StatusHealthy, Glyph: true, Emphasize: true,
		}}
		panel.Note = "Bounded scan of application state, nodes, endpoints and recent problem events; respects the active scope and RBAC."
		return panel
	}

	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].Status != problems[j].Status {
			return problems[i].Status > problems[j].Status
		}
		return problems[i].Label < problems[j].Label
	})
	panel.Status = problems[0].Status
	critical, warnings := 0, 0
	for _, problem := range problems {
		switch problem.Status {
		case theme.StatusCritical:
			critical++
		case theme.StatusWarning:
			warnings++
		}
	}
	parts := make([]string, 0, 2)
	if critical > 0 {
		parts = append(parts, itoa(critical)+" critical")
	}
	if warnings > 0 {
		parts = append(parts, itoa(warnings)+" warning")
	}
	panel.Fields = append(panel.Fields, screens.Field{
		Label: "Status", Value: strings.Join(parts, ", "), Status: panel.Status, Glyph: true, Emphasize: true,
	})
	const problemLimit = 7 // plus the summary row above
	shown := min(len(problems), problemLimit)
	panel.Fields = append(panel.Fields, problems[:shown]...)
	panel.Note = "Bounded scan of application state, nodes, endpoints and recent problem events; respects the active scope and RBAC."
	if len(problems) > shown {
		panel.Note = itoa(len(problems)-shown) + " more problem(s). " + panel.Note
	}
	return panel
}

func problemEventStatus(e *application.Event) (theme.Status, bool) {
	reason := strings.ToLower(e.Reason)
	for _, signal := range []string{"failed", "error", "unhealthy", "backoff", "notfound"} {
		if strings.Contains(reason, signal) {
			return theme.StatusCritical, true
		}
	}
	if e.Type == "Warning" {
		return theme.StatusWarning, true
	}
	return theme.StatusUnknown, false
}

func applicationEventKind(kind string) bool {
	switch kind {
	case "Pod", "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet", "Job", "CronJob", "Service":
		return true
	default:
		return false
	}
}

// catalogSummary reports what the cluster serves, custom resources called out
// separately: on most real clusters they are half of what an operator works
// with, and they are what other tools hide behind a submenu.
func (m *Model) catalogSummary() string {
	switch m.catalog.State() {
	case async.Idle:
		return "not discovered"
	case async.Loading:
		return "discovering…"
	case async.Failed:
		return "unavailable — " + kubeclient.FriendlyError(m.catalog.Err())
	}
	catalog := m.catalog.Get()
	if catalog == nil || catalog.Len() == 0 {
		return "none"
	}
	summary := itoa(catalog.Len()) + " listable, " + itoa(len(catalog.CustomResources())) + " custom"
	if catalog.Partial() {
		summary += "  (" + itoa(len(catalog.Failures)) + " group(s) unavailable)"
	}
	return summary
}

func (m *Model) catalogStatus() theme.Status {
	if m.catalog.State() == async.Failed {
		return theme.StatusCritical
	}
	if catalog := m.catalog.Get(); catalog != nil && catalog.Partial() {
		return theme.StatusWarning
	}
	return theme.StatusUnknown
}

// namespacesSummary states the namespace count without ever implying that a
// pending request means an empty cluster.
func (m *Model) namespacesSummary() string {
	switch m.namespaces.State() {
	case async.Idle:
		return "not loaded"
	case async.Loading:
		return "loading…"
	case async.Failed:
		return "unavailable — " + kubeclient.FriendlyError(m.namespaces.Err())
	}
	list := m.namespaces.Get()
	switch {
	case list.Restricted:
		return "listing not permitted for this user"
	case len(list.Names) == 0:
		return "none visible"
	case list.Truncated:
		return itoa(len(list.Names)) + "+ visible"
	default:
		return itoa(len(list.Names)) + " visible"
	}
}

func (m *Model) renderOverlay(rect layout.Rect) string {
	inner, innerH := m.overlayInnerSize()

	var content string
	switch m.overlay {
	case overlayHelp:
		content = m.renderHelp(inner, innerH)
	case overlayConfirm:
		content = m.renderConfirm(inner, innerH)
	case overlayPrompt:
		content = m.renderPrompt(inner, innerH)
	default:
		if sel := m.activeSelector(); sel != nil {
			content = sel.Render(m.theme, inner, innerH)
		}
	}
	return m.theme.Overlay.Width(rect.Width).Render(content)
}

// changeHints are the keys that change the object in hand, advertised only
// where they would do something to it.
func (m *Model) changeHints() []components.KeyHint {
	var out []components.KeyHint
	if m.knownRestartable() {
		out = append(out, components.KeyHint{
			Group: components.HintView, Key: m.keys.Key(ActionRestart), Desc: "Restart", Priority: 80,
		})
	}
	if _, ok := m.rollbackableTarget(); ok {
		out = append(out, components.KeyHint{
			Group: components.HintView, Key: m.keys.Key(ActionRollback), Desc: "Roll back", Priority: 79,
		})
	}
	if _, ok := m.operableSubject(); ok {
		out = append(out, components.KeyHint{
			Group: components.HintView, Key: m.keys.Key(ActionOperations), Desc: "Operations", Priority: 83,
		})
	}
	if _, ok := m.deletableTarget(); ok {
		out = append(out, components.KeyHint{
			Group: components.HintView, Key: m.keys.Key(ActionDelete), Desc: "Delete", Priority: 52,
		})
	}
	return out
}

// helpText is the full, unclipped body of the help overlay. It is built once
// and shared by renderHelp (which windows it to the visible height) and
// helpLines (which bounds how far that window may scroll) so the two can
// never disagree about how long the page is.
func (m *Model) helpText() string {
	width, _ := m.overlayInnerSize()
	return m.helpTextAt(width)
}

// helpTextAt lays the help out for a given width. A description that does not
// fit wraps under itself instead of being cut off mid-word: help that loses
// the end of its sentences is help that has to be guessed at.
func (m *Model) helpTextAt(width int) string {
	sections := []struct {
		title string
		rows  [][2]string
	}{
		{"Navigate", [][2]string{
			{m.keys.Key(ActionPalette), "Command palette — every action, by name"},
			{m.keys.Key(ActionApplications), "Home: the application dashboard, from anywhere"},
			{"Esc", "Back one step, or close what is open"},
			{m.keys.Key(ActionContextPicker), "Switch cluster"},
			{m.keys.Key(ActionNamespacePicker), "Switch namespace"},
			{m.keys.Key(ActionResourcePicker), "Browse resource kinds, including custom resources"},
			{m.keys.Key(ActionUsage), "Where the pods are, and what CPU and memory they use"},
			{m.keys.Key(ActionActivity), "Recent Kubernetes Events in the active scope"},
			{m.keys.Key(ActionFleet), "The fleet: every chosen cluster at once, read-only"},
			{m.keys.Key(ActionRefresh), "Refresh"},
			{m.keys.Key(ActionAutoRefresh), "Refresh on a timer, until you turn it off"},
		}},
		{"In the application dashboard", [][2]string{
			{"↑ ↓ / j k", "Move between applications"},
			{"Enter", "Open the application: its workloads, pods and network"},
			{m.keys.Key(ActionWhy), "Explain why it is unhealthy, from the cluster's own evidence"},
			{m.keys.Key(ActionGrouping), "Show which signal grouped each object, and how sure it is"},
			{m.keys.Key(ActionGroupBy), "Group the dashboard: by namespace, role, system, team, or what manages them"},
			{"role=ingress", "Filter by a label column: role, system, version, team, env"},
		}},
		{"Inspect an application or an object", [][2]string{
			{"↑ ↓ / j k", "Move between the objects; the page follows"},
			{"Enter", "Open the object under the cursor, or follow the relation"},
			{m.keys.Key(ActionYAML), "Show the document the server holds as a tree, and back"},
			{"→ ← / Space", "In the tree: unfold or step in, fold or step out, toggle"},
			{"+ / -", "In the tree: unfold everything, fold everything"},
			{m.keys.Key(ActionDecode), "Decode the base64 values in it — a Secret's, above all"},
			{m.keys.Key(ActionLogs), "Read the logs of the pod, workload or application in hand"},
			{m.keys.Key(ActionCopy), "Copy its namespace/name to the clipboard"},
		}},
		{m.changeSectionTitle(), [][2]string{
			{m.keys.Key(ActionScale), "Scale the selected workload, after confirming the blast radius"},
			{m.keys.Key(ActionRestart), "Roll the selected workload: every pod replaced as the rollout allows"},
			{m.keys.Key(ActionRollback), "Roll a Deployment back to an earlier revision, after showing what changes back"},
			{m.keys.Key(ActionOperations), "Ask the tool behind it: reconcile, suspend or resume Flux, sync Argo CD, promote a Rollout, renew a certificate, roll back a Helm release"},
			{m.keys.Key(ActionEdit), "Edit the open object in $EDITOR, then review what changed"},
			{m.keys.Key(ActionDelete), "Delete the selected object, and what Kubernetes deletes with it"},
			{m.keys.Key(ActionCordon), "Stop the node in hand taking new pods, or let it take them again"},
			{m.keys.Key(ActionExec), "Open an interactive shell in the pod, or a running pod of the workload"},
			{m.keys.Key(ActionKubectl), "Run a kubectl command here, with completion on Tab; the palette also copies the kubectl command behind the current screen"},
		}},
		{"Logs", [][2]string{
			{m.keys.Key(ActionFollow), "Follow new output, or pause to read what is there"},
			{m.keys.Key(ActionPrevious), "Read the previous run of a container that restarted"},
			{m.keys.Key(ActionTimestamps), "Show the time each line was written"},
			{m.keys.Key(ActionToggleWide), "Wrap long lines instead of cutting them"},
		}},
		{"In the fleet", [][2]string{
			{m.keys.Key(ActionEdit), "Choose which clusters are in it, and save"},
			{m.keys.Key(ActionNamespacePicker), "Scope every cluster to a few namespaces"},
			{m.keys.Key(ActionResourcePicker), "Browse one kind across every cluster"},
			{"Enter", "Leave the fleet for the cluster the row is about"},
		}},
		{"Filtering", [][2]string{
			{m.keys.Key(ActionSearch), "Narrow the list on screen; type to filter, Esc to clear"},
			{"↑ ↓ / Enter", "Leave the filter and act on what is left"},
			{"payments", "Fuzzy, over the whole row"},
			{"!kube-system", "Everything the word is not in"},
			{"restarts>5", "Compare a column: > >= < <= = != =="},
			{"age<1h", "An age column is a duration; every other one is a number"},
			{"ns=shop age<1h", "Terms are and-ed; the columns are the ones on screen"},
		}},
		{"In a table", [][2]string{
			{"↑ ↓ / j k", "Move; the next page loads as you reach the end"},
			{"Enter", "Open the object under the cursor, custom resources included"},
			{m.keys.Key(ActionSort), "Sort by a column; the same column again reverses it"},
			{"Click a heading", "Sorts by it, the way clicking a row selects it"},
			{m.keys.Key(ActionToggleWide), "Show or hide the wide columns; they appear on their own where they fit"},
		}},
		{"Panes", [][2]string{
			{m.keys.Key(ActionSplitRight) + " / " + m.keys.Key(ActionSplitBelow), "Split the screen: open logs, the diagnosis, details, YAML or events beside what is selected, or below it"},
			{m.keys.Key(ActionIncident), "Incident layout: why, logs and events of the application in hand, at once"},
			{m.keys.Key(ActionPaneNext), "Move to the next pane; a click does the same"},
			{m.keys.Key(ActionPanePin), "Pin a pane to what it shows, or let it follow the selection again"},
			{m.keys.Key(ActionPaneZoom), "Give the pane the whole screen, and back"},
			{m.keys.Key(ActionPaneClose), "Close the pane; Esc does the same in a pane that follows"},
			{m.keys.Key(ActionTabNew), "Open a new tab: a second investigation with panes of its own"},
			{m.keys.Key(ActionTabPrevious) + " / " + m.keys.Key(ActionTabNext), "Previous and next tab; Alt+1 to Alt+9 go straight to one"},
		}},
		{"General", [][2]string{
			{m.keys.Key(ActionHelp), "This help"},
			{m.keys.Key(ActionQuit), "Quit"},
		}},
		{"In lists", [][2]string{
			{"↑ ↓", "Move"},
			{"PgUp PgDn", "Page"},
			{"Enter", "Select"},
			{"Type", "Fuzzy filter"},
		}},
	}

	var b strings.Builder
	for _, line := range luxArt(m.theme.Glyphs.Owl) {
		b.WriteString(m.theme.Key.Render(line) + "\n")
	}
	b.WriteString("\n" + m.theme.OverlayTitle.Render("Keyboard shortcuts"))
	for _, s := range sections {
		b.WriteString("\n\n" + m.theme.Muted.Render(s.title))
		for _, row := range s.rows {
			if row[0] == "" {
				continue
			}
			lines := screens.Wrap(row[1], max(width-helpIndent, 16))
			for i, line := range lines {
				key := strings.Repeat(" ", helpKeyWidth)
				if i == 0 {
					key = padTo(row[0], helpKeyWidth)
				}
				b.WriteString("\n  " + m.theme.Key.Render(key) + m.theme.KeyDesc.Render(line))
			}
		}
	}
	b.WriteString("\n\n" + m.theme.Muted.Render("Keys are configurable in "+orNone(m.configPath)))
	return b.String()
}

// changeSectionTitle heads the keys that change a cluster, and says so when
// the context refuses them: the help is where somebody looks to learn why a
// key did nothing.
func (m *Model) changeSectionTitle() string {
	if reason, readOnly := m.readOnlyReason(); readOnly {
		return "Change the cluster — refused here: " + reason
	}
	return "Change the cluster — each behind a confirmation"
}

// The help's columns: two spaces, the key, then its description.
const (
	helpKeyWidth = 12
	helpIndent   = 2 + helpKeyWidth
)

// helpLines is the height of the help overlay's full content, so a scroll
// key knows how far down it may still go.
func (m *Model) helpLines() int {
	return strings.Count(m.helpText(), "\n") + 1
}

// renderHelp windows helpText to the visible height at the overlay's current
// scroll offset — the page a lone "?" used to render was always the same
// prefix of this, silently clipped rather than scrolled.
func (m *Model) renderHelp(width, height int) string {
	lines := strings.Split(m.helpText(), "\n")
	if m.helpPort.Offset < len(lines) {
		lines = lines[m.helpPort.Offset:]
	} else {
		lines = nil
	}
	return clipTo(strings.Join(lines, "\n"), width, height)
}

func padBlock(s string, width, height int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i, l := range lines {
		if lipgloss.Width(l) < width {
			lines[i] = l + strings.Repeat(" ", width-lipgloss.Width(l))
		}
	}
	return strings.Join(lines, "\n")
}

func clipTo(s string, width, height int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, l := range lines {
		if lipgloss.Width(l) > width {
			lines[i] = lipgloss.NewStyle().MaxWidth(width).Render(l)
		}
	}
	return strings.Join(lines, "\n")
}

func padTo(s string, width int) string {
	if gap := width - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

// fleetCrumb summarises the fleet for the breadcrumb: how many clusters, and
// how many of them have answered.
func fleetCrumb(members []fleet.Member) string {
	if len(members) == 0 {
		return "not configured"
	}
	summary := fleet.Summarise(members)
	if summary.Complete() {
		return itoa(summary.Clusters) + " " + clusterWord(summary.Clusters)
	}
	return itoa(summary.Answered) + " of " + itoa(summary.Clusters) + " " +
		clusterWord(summary.Clusters) + " answered"
}

// followHint, previousHint and wrapHint all name what the key will do next,
// not what is on screen.
func followHint(following bool) string {
	if following {
		return "Pause"
	}
	return "Follow"
}

func previousHint(previous bool) string {
	if previous {
		return "Current run"
	}
	return "Previous run"
}

func wrapHint(wrapped bool) string {
	if wrapped {
		return "Clip"
	}
	return "Wrap"
}

// yamlHint names what the key will show next, not what is on screen.
func yamlHint(showing bool) string {
	if showing {
		return "Details"
	}
	return "YAML"
}

// decodeHint names what the key will show next, not what is on screen.
func decodeHint(decoding bool) string {
	if decoding {
		return "Encoded"
	}
	return "Decode"
}

func wideHint(wide bool) string {
	if wide {
		return "Compact"
	}
	return "Wide"
}

// groupingHint names what the key will show next, not what is on screen.
func groupingHint(shown bool) string {
	if shown {
		return "Hide grouping"
	}
	return "Grouping"
}

func formatLatency(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	return itoa(int(d.Round(time.Millisecond)/time.Millisecond)) + "ms"
}

// configLabel names the config file, saying plainly when none exists rather
// than showing an empty value.
func configLabel(source, path string) string {
	if source != "" {
		return source
	}
	if path == "" {
		return "—"
	}
	return path + " (not created)"
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// themeLabel reports the effective theme, naming the preference only when it
// differs from what was detected.
func themeLabel(pref config.Theme, caps theme.Capabilities) string {
	if !caps.Color {
		return "no colour"
	}
	mode := "light"
	if caps.Dark {
		mode = "dark"
	}
	if pref == config.ThemeAuto || pref == "" {
		return mode + " (auto)"
	}
	return mode
}

func terminalLabel(caps theme.Capabilities, screen layout.Screen) string {
	label := itoa(screen.Width) + "x" + itoa(screen.Height)
	if caps.Unicode {
		return label + ", unicode"
	}
	return label + ", ascii"
}

// luxArt is the owl at the top of the help: four lines, each under thirty
// columns so it fits the narrowest overlay, drawn with the face the terminal
// can render.
func luxArt(face string) []string {
	return []string{
		"   ,_,",
		"  " + face + "   Lux keeps watch.",
		"  /)__)   You read the evidence.",
		` --"-"--  Nobody guesses.`,
	}
}
