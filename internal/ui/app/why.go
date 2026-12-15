package app

import (
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/diagnosis"
	"github.com/aronk11/correlux/internal/ui/async"
	"github.com/aronk11/correlux/internal/ui/screens"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// rediagnose recomputes every application's findings.
//
// It runs when applications or evidence arrive, not while rendering: View is a
// pure function of the model and must stay cheap enough to run on every
// keystroke, and diagnosing a hundred applications is not.
func (m *Model) rediagnose() {
	apps := m.applications()
	if len(apps) == 0 {
		m.findings = nil
		return
	}
	list := m.apps.Get()
	evidence := m.evidence.Get()
	distrusted := m.evidenceDistrusted()
	if distrusted {
		// The evidence cannot be read any more and what is left of it is old.
		// Findings drawn from it would keep an application "down" on the
		// strength of endpoints nobody has seen for minutes; the pods are
		// current, and they are what is left to go on.
		evidence = application.Context{}
	}
	// What the ConfigMaps say is added to what the pods say, every time
	// either arrives: the applications are reloaded on a timer and the
	// evidence is not, so the join has to be redone here to survive a refresh.
	// Likewise who manages what: Argo CD's label tracking is only readable
	// next to the Applications themselves.
	application.AdoptArgoApplications(apps, evidence.GitOps)
	if len(evidence.ConfigReferences) > 0 {
		application.LinkConfigDependencies(apps, evidence.ConfigReferences)
	}

	findings := make(map[string][]diagnosis.Diagnosis, len(apps))
	for i := range apps {
		out := diagnosis.Diagnose(&diagnosis.Input{
			App:     apps[i],
			Context: evidence,
			Scope:   list.Snapshot,
			Apps:    apps,
			Now:     time.Now(),
		})
		if len(out) > 0 {
			findings[apps[i].Key()] = out
		}
	}
	m.findings = findings
	m.worstFirst(apps)
	m.trackRecoveries(apps, !distrusted)
}

// evidenceDistrusted reports whether the last good evidence is too old to
// believe while reads of it keep failing. It asks for the error rather than
// the state: a reload in flight turns Failed into Loading, and the old
// evidence must not come back for the length of every retry.
func (m *Model) evidenceDistrusted() bool {
	return m.evidence.Err() != nil && time.Since(m.evidenceGoodAt) > evidenceTrust
}

// evidenceTrust is how long the last good evidence is still believed while
// reads of it fail. Long enough that one timeout does not flip every badge,
// short enough that a revoked permission does not freeze them.
const evidenceTrust = 2 * time.Minute

// healthOf is an application's health as the screen states it: what the pods
// report, with the findings folded in. Everything that names, counts, filters
// or orders by health goes through it, so no two parts of one screen can
// disagree about whether something is down.
func (m *Model) healthOf(a *application.Application) application.Health {
	return diagnosedHealth(a.Health, m.findingsFor(a.Key()))
}

// worstFirst re-establishes the dashboard's default order once the findings
// are known. The applications arrive sorted by what their pods report; an
// application that is down only because its Service has no endpoints was
// therefore listed among the healthy ones, in red. The sort is stable and the
// cursor follows its application, as it does across a reload.
func (m *Model) worstFirst(apps []application.Application) {
	sorted := sort.SliceIsSorted(apps, func(i, j int) bool {
		return m.healthOf(&apps[i]).Severity() > m.healthOf(&apps[j]).Severity()
	})
	if sorted {
		return
	}
	selected := make(map[*pane]string, len(m.panes))
	m.eachPane(func() { selected[m.pane] = m.cursorApplicationKey() })
	sort.SliceStable(apps, func(i, j int) bool {
		return m.healthOf(&apps[i]).Severity() > m.healthOf(&apps[j]).Severity()
	})
	m.eachPane(func() { m.keepCursorOnApplication(selected[m.pane]) })
}

// trackRecoveries remembers every application's health and notes the ones
// that just recovered. The first reading of a cluster recovers nothing: an
// application that was healthy before Correlux looked has not been fixed.
// Neither does evidence that stops being believed: a finding that is dropped
// because nobody can read its endpoints any more was not fixed either, so the
// readings start over whenever the evidence goes from trusted to not.
func (m *Model) trackRecoveries(apps []application.Application, withEvidence bool) {
	dropped := m.lastHealthWithEvidence && !withEvidence
	m.lastHealthWithEvidence = withEvidence
	if m.lastHealthContext != m.contextName || m.lastHealth == nil || dropped {
		m.lastHealthContext = m.contextName
		m.lastHealth = make(map[string]application.Health, len(apps))
		for i := range apps {
			m.lastHealth[apps[i].Key()] = diagnosedHealth(apps[i].Health, m.findings[apps[i].Key()])
		}
		return
	}
	for i := range apps {
		key := apps[i].Key()
		now := diagnosedHealth(apps[i].Health, m.findings[key])
		before, seen := m.lastHealth[key]
		if seen && now == application.Healthy && (before == application.Down || before == application.Degraded) {
			m.recovered = append(m.recovered, apps[i].Name)
		}
		m.lastHealth[key] = now
	}
}

// cheerRecoveries turns the recoveries since the last refresh into one short
// notice, unless something more important is already on the status line.
func (m *Model) cheerRecoveries() tea.Cmd {
	names := m.recovered
	m.recovered = nil
	if len(names) == 0 || m.message != "" {
		return nil
	}
	owl := m.theme.Glyphs.OwlHappy
	cheer := pick(cheers, m.clock(), len(names))
	text := owl + " " + names[0] + " is healthy again. " + cheer
	if len(names) > 1 {
		text = owl + " " + strconv.Itoa(len(names)) + " applications are healthy again. " + cheer
	}
	m.notice(text, theme.StatusHealthy)
	m.cheerSeq = m.messageSeq
	return m.expireNotice()
}

func (m *Model) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// lateNight is the stretch of the day when whoever is looking at a quiet
// dashboard should probably be asleep.
func lateNight(t time.Time) bool { return t.Hour() >= 22 || t.Hour() < 6 }

// findingsFor returns the diagnoses of one application.
func (m *Model) findingsFor(key string) []diagnosis.Diagnosis { return m.findings[key] }

// diagnosedHealth folds failures that live outside replica status (for
// example, a Service with no endpoints) into the status shown after evidence
// has been loaded. Before then the dashboard keeps the workload's observed
// health rather than pretending it has already checked delivery.
func diagnosedHealth(base application.Health, findings []diagnosis.Diagnosis) application.Health {
	out := base
	for _, finding := range findings {
		switch finding.Severity {
		case diagnosis.Critical:
			return application.Down
		case diagnosis.Warning:
			if out == application.Healthy || out == application.Unknown {
				out = application.Degraded
			}
		}
	}
	return out
}

// explain opens the WHY view for the application in hand: the one that is open,
// or the one the dashboard cursor is on.
func (m *Model) explain() tea.Cmd {
	a, ok := m.explanationTarget()
	if !ok {
		m.notice("Select an application first", theme.StatusWarning)
		return m.expireNotice()
	}
	// Diagnosis is a detour from wherever it was opened, and Esc must return
	// there (ADR 23) — the dashboard when it was opened from there directly,
	// the application otherwise. A re-entry from within Diagnosis itself must
	// not overwrite a real origin with itself.
	if m.view != viewWhy {
		m.whyFrom = m.view
	}
	// The scroll only resets when the subject actually changes; returning to
	// the same application's diagnosis after a detour must not discard it.
	if m.whySubject != a.Key() {
		m.whyPort.Offset = 0
	}
	m.whySubject = a.Key()
	m.selectedApp = a.Key()
	m.view = viewWhy
	m.rebuildCommands()

	// The explanation is only as good as the evidence; fetch it if this scope
	// has not been read yet.
	if m.evidence.State() == async.Idle {
		return m.loadEvidence()
	}
	return nil
}

// explainApplication opens the WHY view for a named application.
func (m *Model) explainApplication(name string) tea.Cmd {
	cmd := m.openApplication(name)
	if m.view != viewApplication {
		return cmd
	}
	return tea.Batch(cmd, m.explain())
}

// whyVisible is the height available for the explanation.
func (m *Model) whyLines() int {
	return m.whyData().LineCount(m.screen.Body.Width)
}

func (m *Model) scrollWhy(delta int) {
	m.whyPort.ScrollLines(delta, m.whyLines(), m.bodyHeight())
}

// whyData assembles the explanation for the open application.
func (m *Model) whyData() screens.WhyData {
	d := screens.WhyData{Offset: m.whyPort.Offset}

	switch m.apps.State() {
	case async.Idle, async.Loading:
		d.Message = "Loading…"
		return d
	case async.Failed:
		d.Message = "Could not read " + m.scopeLabel() + ": " + shortError(m.apps.Err())
		d.MessageStatus = theme.StatusCritical
		return d
	}

	app, ok := m.currentApplication()
	if !ok {
		d.Message = "Application " + m.selectedApp + " is no longer in " + m.scopeLabel() + "."
		d.MessageStatus = theme.StatusWarning
		return d
	}

	findings := m.findingsFor(app.Key())
	health := diagnosedHealth(app.Health, findings)
	status := healthStatus(health)
	d.Name = app.Name
	d.Namespace = app.Namespace
	d.Health = health.String()
	d.HealthGlyph = m.theme.Glyph(status)
	d.HealthStatus = status
	d.Summary = app.Summary
	d.Notes = m.evidenceNotes()
	owl := m.theme.Glyphs.Owl
	d.Empty = "Nothing is wrong with " + app.Name + " that Correlux can see."
	if m.evidence.State() == async.Ready {
		d.Empty = owl + " Lux looked everywhere. " + d.Empty
	}
	d.Intro = owl + " Breathe. This is what the cluster itself said, and what it could not say."
	if health != application.Down {
		d.Intro = owl + " Nothing is down. Here is what is degraded, in the cluster's own words."
	}

	now := time.Now()
	for _, f := range findings {
		d.Findings = append(d.Findings, m.whyFinding(f, now))
	}
	if len(findings) > 0 {
		d.Next = m.whyNextActions(&app)
	}
	return d
}

// whyNextActions is what a person can actually do next, in the keys this build
// actually binds. A hint for a key that does nothing here would be a lie the
// screen tells about itself, so every entry is checked against what is really
// reachable before it is offered.
func (m *Model) whyNextActions(app *application.Application) []screens.WhyAction {
	var actions []screens.WhyAction
	if key := m.keys.Key(ActionLogs); key != "" && logsExist(app) {
		text := "read the pods' logs"
		if previousRunExists(app) {
			// Pressing the key opens exactly this: openLogs sets Previous once
			// it sees the same signal (logs.go), so the hint stays true.
			text = "read the previous run's logs"
		}
		actions = append(actions, screens.WhyAction{Key: key, Text: text})
	}
	// Enter is not part of the configurable key map — it is wired directly in
	// handleWhyKey — but it is always reachable from here, to the objects the
	// explanation is about.
	actions = append(actions, screens.WhyAction{Key: "enter", Text: "inspect the objects involved"})
	// A finding that blames a rollout offers the counter-move, where it is
	// allowed: the same key, the same gate, the Deployment it names.
	if key := m.keys.Key(ActionRollback); key != "" && !m.readOnly() {
		if f, ok := rolloutFinding(m.findingsFor(app.Key())); ok {
			actions = append(actions, screens.WhyAction{Key: key, Text: "roll " + f.Subject.Kind + "/" + f.Subject.Name + " back"})
		}
	}
	// What delivers the application can be asked to act from here: a
	// suspended Kustomization is resumed, a failed sync started again.
	if key := m.keys.Key(ActionOperations); key != "" && !m.readOnly() {
		if ref, ok := m.operableSubject(); ok {
			actions = append(actions, screens.WhyAction{Key: key, Text: "ask " + app.Manager.Tool + " to act on " + ref.label()})
		}
	}
	return actions
}

// rolloutFinding returns the finding that points at a Deployment's last
// rollout, when the explanation has one.
func rolloutFinding(findings []diagnosis.Diagnosis) (diagnosis.Diagnosis, bool) {
	for i := range findings {
		switch findings[i].Rule {
		case "workload.revisionfailing", "workload.changed":
			if findings[i].Subject.Kind == "Deployment" {
				return findings[i], true
			}
		}
	}
	return diagnosis.Diagnosis{}, false
}

func logsExist(app *application.Application) bool {
	for i := range app.Pods {
		for k := range app.Pods[i].Containers {
			c := &app.Pods[i].Containers[k]
			if c.State == "running" || c.State == "terminated" || c.LastReason != "" || c.LastExitCode != 0 {
				return true
			}
		}
	}
	return false
}

// previousRunExists reports whether any of the application's pods carries a
// previous container run worth reading — the exact signal the crash-loop and
// out-of-memory rules read to explain a failure (pods.go). It is what makes
// "read the previous run's logs" true rather than assumed.
func previousRunExists(app *application.Application) bool {
	for i := range app.Pods {
		for k := range app.Pods[i].Containers {
			c := &app.Pods[i].Containers[k]
			if c.OOMKilled || c.LastExitCode != 0 {
				return true
			}
		}
	}
	return false
}

// evidenceNotes says what the answer is missing, so a thin explanation is never
// mistaken for a healthy cluster.
func (m *Model) evidenceNotes() []string {
	var notes []string
	switch m.evidence.State() {
	case async.Idle:
		notes = append(notes, "Events, endpoints and node state have not been read yet.")
	case async.Loading:
		notes = append(notes, "Reading events, endpoints and node state…")
	case async.Failed:
		notes = append(notes, "Evidence unavailable: "+shortError(m.evidence.Err()))
	default:
		if gaps := m.evidence.Get().Gaps; len(gaps) > 0 {
			notes = append(notes, gapSummary(gaps))
		}
	}
	if gaps := m.apps.Get().Snapshot.Gaps; len(gaps) > 0 {
		notes = append(notes, gapSummary(gaps))
	}
	return notes
}

func (m *Model) whyFinding(f diagnosis.Diagnosis, now time.Time) screens.WhyFinding {
	status := severityStatus(f.Severity)
	out := screens.WhyFinding{
		Glyph:      m.theme.Glyph(status),
		Status:     status,
		Severity:   f.Severity.String(),
		Problem:    f.Problem,
		Cause:      f.Cause,
		Unknown:    f.Unknown,
		Chain:      f.Chain,
		Confidence: f.Confidence.String(),
	}
	for _, e := range f.Evidence {
		item := screens.WhyEvidence{Source: e.Kind + "/" + e.Name, Detail: e.Detail}
		if !e.At.IsZero() {
			item.At = formatAge(e.At, now) + " ago"
		}
		out.Evidence = append(out.Evidence, item)
	}
	for _, s := range f.Suggestions {
		out.Suggestions = append(out.Suggestions, screens.WhySuggestion{Text: s.Text, Command: s.Command})
	}
	return out
}

// diagnosisReport renders an explanation as plain text, for pasting into an
// incident channel or a ticket: the same findings, evidence and read-only
// commands the WHY view shows, without any styling.
func (m *Model) diagnosisReport(app *application.Application, findings []diagnosis.Diagnosis, now time.Time) string {
	var b strings.Builder
	health := diagnosedHealth(app.Health, findings)
	b.WriteString("Correlux diagnosis: " + copyRef(objectRef{Name: app.Name, Namespace: app.Namespace}) +
		" is " + health.String() + "\n")
	if m.contextName != "" {
		b.WriteString("Context: " + m.contextName + "\n")
	}
	b.WriteString("Observed: " + now.UTC().Format(time.RFC3339) + "\n")
	for i, f := range findings {
		b.WriteString("\n" + strconv.Itoa(i+1) + ". [" + f.Severity.String() + "] " + f.Problem + "\n")
		if f.Cause != "" {
			b.WriteString("   Cause: " + f.Cause + " (confidence " + f.Confidence.String() + ")\n")
		}
		if len(f.Chain) > 0 {
			b.WriteString("   Path: " + strings.Join(f.Chain, " → ") + "\n")
		}
		if f.Unknown != "" {
			b.WriteString("   Unknown: " + f.Unknown + "\n")
		}
		if len(f.Evidence) > 0 {
			b.WriteString("   Evidence:\n")
			for _, e := range f.Evidence {
				line := "     - " + e.Kind + "/" + e.Name + ": " + e.Detail
				if !e.At.IsZero() {
					line += " (" + formatAge(e.At, now) + " ago)"
				}
				b.WriteString(line + "\n")
			}
		}
		if len(f.Suggestions) > 0 {
			b.WriteString("   Next:\n")
			for _, s := range f.Suggestions {
				b.WriteString("     - " + s.Text + "\n")
				if s.Command != "" {
					b.WriteString("       $ " + s.Command + "\n")
				}
			}
		}
	}
	return b.String()
}

// severityStatus maps a finding's severity onto the theme's states.
func severityStatus(s diagnosis.Severity) theme.Status {
	switch s {
	case diagnosis.Critical:
		return theme.StatusCritical
	case diagnosis.Warning:
		return theme.StatusWarning
	default:
		return theme.StatusUnknown
	}
}

// incidentLabel is the one-line version of an application's worst finding, for
// the dashboard's detail column.
func (m *Model) incidentLabel(app *application.Application) string {
	primary, ok := diagnosis.Primary(m.findingsFor(app.Key()))
	if !ok {
		return ""
	}
	// When what it depends on is failing too, that is said on the same line:
	// it is the first place to look, whatever the pods report.
	upstream := ""
	if primary.Rule != diagnosis.DependencyRule {
		for _, f := range m.findingsFor(app.Key()) {
			if f.Rule == diagnosis.DependencyRule && f.Severity >= diagnosis.Warning {
				upstream = "; " + f.Problem
				break
			}
		}
	}
	if primary.Cause == "" {
		return primary.Problem + upstream
	}
	return primary.Problem + " — " + strings.TrimSuffix(primary.Cause, ".") + upstream
}
