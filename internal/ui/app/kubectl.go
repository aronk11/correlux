package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/inspection"
	"github.com/aronk11/correlux/internal/domain/kubectl"
	runner "github.com/aronk11/correlux/internal/kube/kubectl"
	"github.com/aronk11/correlux/internal/ui/theme"
)

// Two ways out of Correlux and into kubectl, for the moment somebody wants
// the command rather than the screen.
//
// The first is the export: whatever is on screen has a kubectl command that
// shows the same thing, and it can be copied — to hand to a colleague, to put
// in a runbook, or to carry on in a shell.
//
// The second is a prompt that runs kubectl here, in the session's cluster and
// namespace, with kubectl's own completion on Tab. It is not a shell. A
// command that reads runs at once and its output opens as a report; one that
// changes the cluster goes through the same confirmation as every other
// change (ADR 20), and a read-only context refuses it; one that needs the
// terminal for itself is declined with what to use instead.

const (
	kubectlMode = "kubectl"
	// kubectlTimeout bounds a command typed into the prompt. A read that has
	// not answered in a minute is not going to be read on one screen either.
	kubectlTimeout = time.Minute
	// kubectlCompleteTimeout bounds one press of Tab: completion that reads
	// names from a slow cluster must not hold the prompt.
	kubectlCompleteTimeout = 5 * time.Second
	kubectlHistorySize     = 50
	kubectlChoiceRows      = 6
	// kubectlMaxLines bounds what a report keeps of one command's output.
	kubectlMaxLines = 5000
)

// kubectlPrompt is the state of the prompt beyond its input line.
type kubectlPrompt struct {
	// choices are the completions on offer; index is the one applied, -1
	// while only their common prefix is.
	choices []runner.Candidate
	index   int
	// base is the line up to the word being completed and shown the line as
	// completion last left it: Tab cycles only while nobody has typed since.
	base, shown string
	gen         uint64
	// history holds the commands that were run, oldest first; at is the
	// position while walking it, len(history) when not.
	history []string
	at      int
}

type kubectlCompletedMsg struct {
	gen        uint64
	line       string
	candidates []runner.Candidate
	err        error
}

type kubectlFinishedMsg struct {
	line   string
	args   []string
	result runner.Result
	err    error
	// changed is set when the command may have changed the cluster, so what
	// is on screen is reloaded behind the report.
	changed bool
}

func (m *Model) kubectlScope() kubectl.Scope {
	return kubectl.Scope{Context: m.contextName, Namespace: m.namespace, AllNamespaces: m.allNamespaces}
}

func (m *Model) kubectlRunner() runner.Runner {
	r := runner.Runner{Context: m.contextName}
	if m.factory != nil {
		r.Files = m.factory.KubeconfigFiles()
	}
	return r
}

// kubectlEquivalent is the kubectl command, or the few of them, that show
// what the current screen shows.
func (m *Model) kubectlEquivalent() []string {
	scope := m.kubectlScope()
	line := func(args []string) string { return kubectl.Line(scope, args) }
	switch m.view {
	case viewLogs:
		opts := kubectl.LogOptions{Follow: m.logFollow, Previous: m.logPrevious, Timestamps: m.logTimestamps}
		var out []string
		for i, s := range m.logTargets {
			if i == 5 {
				break
			}
			out = append(out, line(kubectl.Logs(s.Namespace, s.Pod, s.Container, opts)))
		}
		return out
	case viewTable:
		if m.resource.Plural() == "" {
			return nil
		}
		return []string{line(kubectl.List(m.resource.Plural(), scope, m.resource.Namespaced))}
	case viewObject:
		if m.objectTarget.empty() || m.internalObject(m.objectTarget) {
			return nil
		}
		return []string{kubectlGet(m, m.objectTarget)}
	case viewApplications, viewApplication, viewWhy:
		s := m.currentSubject()
		if s.hasRef && m.view == viewApplication {
			return []string{kubectlGet(m, s.ref)}
		}
		app, ok := m.applicationByKey(s.app)
		if !ok || len(app.Workloads) == 0 {
			return nil
		}
		args := []string{"get"}
		for i := range app.Workloads {
			if i == 8 {
				break
			}
			args = append(args, strings.ToLower(app.Workloads[i].Kind)+"/"+app.Workloads[i].Name)
		}
		if app.Namespace != "" {
			args = append(args, "-n", app.Namespace)
		}
		return []string{line(append(args, "-o", "wide"))}
	}
	return nil
}

func (m *Model) applicationByKey(key string) (application.Application, bool) {
	apps := m.applications()
	for i := range apps {
		if apps[i].Key() == key {
			return apps[i], true
		}
	}
	return application.Application{}, false
}

// internalObject reports a screen that looks like an object and is not one
// the cluster holds: a Helm release view, a report, a debug session list.
func (m *Model) internalObject(ref objectRef) bool {
	return ref.Resource == helmResource || ref.Resource == debugResource || ref.Resource == inspectionResource
}

// openKubectl opens the prompt.
func (m *Model) openKubectl() tea.Cmd {
	if !runner.Available() {
		m.notice("kubectl is not installed or not on PATH; Correlux itself does not need it, this prompt does", theme.StatusWarning)
		return m.expireNotice()
	}
	m.promptTitle = "kubectl · " + m.contextName
	m.promptError = ""
	m.promptRef = objectRef{}
	m.promptInput.Placeholder = "get pods"
	m.promptInput.SetValue("")
	m.kubectl.choices, m.kubectl.index, m.kubectl.at = nil, -1, len(m.kubectl.history)
	m.promptKubectl = true
	m.promptAccept = func(m *Model, value string) tea.Cmd { return m.acceptKubectl(value) }
	m.promptRefresh = func(m *Model) { m.refreshKubectl() }
	m.overlay = overlayPrompt
	m.refreshKubectl()
	return nil
}

// refreshKubectl keeps the line under the input true: the command exactly as
// it would run, and what would happen on Enter.
func (m *Model) refreshKubectl() {
	value := m.promptInput.Value()
	if value != m.kubectl.shown {
		m.kubectl.choices, m.kubectl.index = nil, -1
	}
	args, _ := kubectl.Split(value)
	args = kubectl.StripProgram(args)
	if len(args) == 0 {
		m.promptNote = "Runs in " + m.contextName + ", " + m.scopeLabel() + ". Tab completes, ↑ recalls. A command that changes the cluster asks first."
		return
	}
	scope := m.kubectlScope()
	verdict := kubectl.Classify(args)
	note := kubectl.Line(scope, kubectl.Scoped(args, scope))
	switch verdict.Class {
	case kubectl.Refused, kubectl.Interactive:
		note = verdict.Reason
	case kubectl.Changes, kubectl.Session:
		if reason, readOnly := m.readOnlyReason(); readOnly {
			note += "\nRead-only: " + reason + ". This command is not run here."
		} else {
			note += "\nThis may change the cluster. Enter asks for confirmation first."
		}
	}
	m.promptNote = note
}

// kubectlHistoryKey walks the commands already run. It reports whether the
// key was one of its own.
func (m *Model) kubectlHistoryKey(keystroke string) bool {
	k := &m.kubectl
	switch keystroke {
	case "up":
		if k.at > 0 {
			k.at--
			m.promptInput.SetValue(k.history[k.at])
		}
	case "down":
		switch {
		case k.at < len(k.history)-1:
			k.at++
			m.promptInput.SetValue(k.history[k.at])
		case k.at == len(k.history)-1:
			k.at = len(k.history)
			m.promptInput.SetValue("")
		}
	default:
		return false
	}
	m.promptError = ""
	m.refreshKubectl()
	return true
}

// completeKubectl is Tab: the next candidate while a list is on offer and
// nothing was typed since, a question to kubectl otherwise.
func (m *Model) completeKubectl() tea.Cmd {
	k := &m.kubectl
	value := m.promptInput.Value()
	if len(k.choices) > 0 && value == k.shown {
		k.index = (k.index + 1) % len(k.choices)
		k.shown = k.base + k.choices[k.index].Value
		m.promptInput.SetValue(k.shown)
		m.refreshKubectl()
		return nil
	}
	args, partial := kubectl.SplitPartial(value)
	if len(args) > 0 && (args[0] == "kubectl" || args[0] == "k") {
		args = args[1:]
	} else if len(args) == 0 && (partial == "kubectl" || partial == "k") {
		return nil
	}
	// Names are completed in the namespace the command would run in.
	scope := m.kubectlScope()
	args = kubectl.Scoped(args, scope)

	k.gen++
	gen, run := k.gen, m.kubectlRunner()
	m.promptError = ""
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), kubectlCompleteTimeout)
		defer cancel()
		candidates, err := run.Complete(ctx, args, partial)
		return kubectlCompletedMsg{gen: gen, line: value, candidates: candidates, err: err}
	}
}

// applyKubectlCompleted puts kubectl's answer into the prompt, unless the
// line has moved on since the question was asked.
func (m *Model) applyKubectlCompleted(msg kubectlCompletedMsg) tea.Cmd {
	k := &m.kubectl
	if msg.gen != k.gen || !m.promptKubectl || m.overlay != overlayPrompt || m.promptInput.Value() != msg.line {
		return nil
	}
	switch {
	case errors.Is(msg.err, context.DeadlineExceeded):
		m.promptError = "kubectl did not answer in time; the cluster may be slow to list names"
		return nil
	case msg.err != nil:
		m.promptError = msg.err.Error()
		return nil
	case len(msg.candidates) == 0:
		m.promptError = "kubectl has nothing to complete here"
		return nil
	}
	_, partial := kubectl.SplitPartial(msg.line)
	k.base = strings.TrimSuffix(msg.line, partial)
	if len(msg.candidates) == 1 {
		k.choices, k.index = nil, -1
		k.shown = k.base + msg.candidates[0].Value + " "
		m.promptInput.SetValue(k.shown)
		m.refreshKubectl()
		return nil
	}
	k.choices, k.index = msg.candidates, -1
	k.shown = k.base + commonPrefix(msg.candidates)
	m.promptInput.SetValue(k.shown)
	m.refreshKubectl()
	return nil
}

func commonPrefix(candidates []runner.Candidate) string {
	prefix := candidates[0].Value
	for _, c := range candidates[1:] {
		for !strings.HasPrefix(c.Value, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	return prefix
}

// renderKubectlChoices draws the completions on offer under the input: a
// window of them around the one applied, and how many there are beyond it.
func (m *Model) renderKubectlChoices(width int) string {
	k := &m.kubectl
	if !m.promptKubectl || len(k.choices) == 0 {
		return ""
	}
	first := 0
	if k.index >= kubectlChoiceRows {
		first = k.index - kubectlChoiceRows + 1
	}
	last := min(first+kubectlChoiceRows, len(k.choices))
	var b strings.Builder
	for i := first; i < last; i++ {
		c := k.choices[i]
		marker, style := "  ", m.theme.Base
		if i == k.index {
			marker, style = m.theme.Glyphs.Selected+" ", m.theme.SelectedRow
		}
		text := marker + c.Value
		if c.Description != "" {
			text += "  " + c.Description
		}
		b.WriteString("\n" + style.Render(clipTo(text, width, 1)))
	}
	if rest := len(k.choices) - last; rest > 0 {
		b.WriteString("\n" + m.theme.Muted.Render(fmt.Sprintf("  … %d more; keep typing to narrow", rest)))
	}
	return b.String()
}

// acceptKubectl is Enter: decide what the command may do here, then do it.
func (m *Model) acceptKubectl(value string) tea.Cmd {
	args, err := kubectl.Split(value)
	if err != nil {
		m.promptError = err.Error()
		return nil
	}
	args = kubectl.StripProgram(args)
	verdict := kubectl.Classify(args)
	if verdict.Class == kubectl.Refused || verdict.Class == kubectl.Interactive {
		m.promptError = verdict.Reason
		return nil
	}
	scope := m.kubectlScope()
	args = kubectl.Scoped(args, scope)
	line := kubectl.Line(scope, args)
	m.rememberKubectl(strings.TrimSpace(value))

	if verdict.Class == kubectl.Reads || verdict.Class == kubectl.Local {
		m.cancelPrompt()
		return m.runKubectl(line, args, false)
	}
	if reason, readOnly := m.readOnlyReason(); readOnly {
		m.promptError = "Read-only: " + reason + ". kubectl " + verdict.Verb + " could change the cluster, so it is not run here."
		return nil
	}
	m.cancelPrompt()
	consequence := "kubectl decides what this changes; Correlux cannot say in advance how far it reaches."
	if verdict.Class == kubectl.Session {
		consequence = "This runs a command inside the cluster, or copies files to or from it."
	}
	return m.confirm(pendingAction{
		Title:     "Run kubectl " + verdict.Verb,
		Lines:     []string{line, "", consequence},
		Challenge: m.productionChallenge(),
		Danger:    true,
		Run:       func(m *Model) tea.Cmd { return m.runKubectl(line, args, true) },
	})
}

func (m *Model) rememberKubectl(line string) {
	k := &m.kubectl
	if line == "" || (len(k.history) > 0 && k.history[len(k.history)-1] == line) {
		return
	}
	k.history = append(k.history, line)
	if len(k.history) > kubectlHistorySize {
		k.history = k.history[len(k.history)-kubectlHistorySize:]
	}
}

func (m *Model) runKubectl(line string, args []string, changed bool) tea.Cmd {
	run := m.kubectlRunner()
	m.notice("Running "+clipTo(line, 80, 1), theme.StatusUnknown)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), kubectlTimeout)
		defer cancel()
		result, err := run.Run(ctx, args)
		return kubectlFinishedMsg{line: line, args: args, result: result, err: err, changed: changed}
	}
}

// applyKubectlFinished opens what the command printed as a report, so it is
// scrolled, searched and copied like everything else on screen.
func (m *Model) applyKubectlFinished(msg kubectlFinishedMsg) tea.Cmd {
	switch {
	case errors.Is(msg.err, context.DeadlineExceeded):
		m.notice("kubectl did not finish within "+kubectlTimeout.String()+" and was stopped", theme.StatusCritical)
		return m.expireNotice()
	case msg.err != nil:
		m.notice("kubectl could not be run: "+msg.err.Error(), theme.StatusCritical)
		return m.expireNotice()
	}
	m.notice("", theme.StatusUnknown)

	summary := fmt.Sprintf("exit %d after %s", msg.result.ExitCode, msg.result.Took.Round(time.Millisecond))
	report := inspection.Report{Title: msg.line, Summary: summary, At: m.clock()}
	if out := outputSection("Output", msg.result.Stdout, &report); out != nil {
		report.Sections = append(report.Sections, *out)
	}
	if errs := outputSection("Errors", msg.result.Stderr, &report); errs != nil {
		report.Sections = append(report.Sections, *errs)
	}
	if len(report.Sections) == 0 {
		report.Sections = []inspection.Section{{Title: "Output", Columns: []string{"kubectl"}, Empty: "The command printed nothing."}}
	}
	if msg.result.Truncated {
		report.Gaps = append(report.Gaps, "The output was cut off at 4 MiB. Narrow the command with a selector, a namespace or --tail.")
	}
	ref := objectRef{Kind: "kubectl", Name: kubectl.Quote(msg.args), Resource: inspectionResource, InspectionMode: kubectlMode}
	show := m.showReport(ref, report)
	if msg.changed {
		return tea.Batch(show, m.refreshPanes())
	}
	return show
}

// outputSection turns one stream into rows, one per line, and records in the
// report when it kept only the first of them.
func outputSection(title, text string, report *inspection.Report) *inspection.Section {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > kubectlMaxLines {
		report.Gaps = append(report.Gaps, fmt.Sprintf("%s: the first %d of %d lines are shown.", title, kubectlMaxLines, len(lines)))
		lines = lines[:kubectlMaxLines]
	}
	section := &inspection.Section{Title: title, Columns: []string{"kubectl"}}
	for _, l := range lines {
		section.Add(strings.ReplaceAll(strings.TrimRight(l, "\r"), "\t", "    "))
	}
	return section
}
