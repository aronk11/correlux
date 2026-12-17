package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/config"
	"github.com/aronk11/correlux/internal/kube/logs"
)

// fakeKubectl puts a kubectl on PATH that runs script.
func fakeKubectl(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
}

// deliver runs a command and feeds its answer back, as the runtime would.
func deliver(t *testing.T, m *Model, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	_, next := m.Update(cmd())
	return next
}

func openKubectlPrompt(t *testing.T, m *Model) {
	t.Helper()
	press(t, m, ":")
	if m.overlay != overlayPrompt || !m.promptKubectl {
		t.Fatalf("the kubectl key must open its prompt, overlay = %v\n%s", m.overlay, plainView(m))
	}
}

func TestTheKubectlPromptShowsTheCommandAsItWillRun(t *testing.T) {
	fakeKubectl(t, "exit 0")
	m := newTestModel(t)
	m.namespace = "payments"
	openKubectlPrompt(t, m)
	typeInto(t, m, "get pods")

	if out := plainView(m); !strings.Contains(out, "kubectl --context staging get pods -n payments") {
		t.Errorf("the prompt must show the context and namespace it adds:\n%s", out)
	}
}

func TestAReadRunsAtOnceAndItsOutputOpensAsAReport(t *testing.T) {
	fakeKubectl(t, `echo "NAME   READY"; echo "api-0  1/1"; echo "ARGS $*"`)
	m := newTestModel(t)
	m.namespace = "payments"
	openKubectlPrompt(t, m)
	typeInto(t, m, "get pods")
	run := press(t, m, "enter")
	if m.pending != nil {
		t.Fatal("a read must not ask for confirmation")
	}
	deliver(t, m, run)

	out := plainView(m)
	for _, want := range []string{"api-0  1/1", "ARGS --context staging get pods -n payments", "exit 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report must contain %q:\n%s", want, out)
		}
	}
}

func TestAChangeAsksFirstAndNamesTheCommand(t *testing.T) {
	fakeKubectl(t, `echo "RAN $*"`)
	m := newTestModel(t)
	openKubectlPrompt(t, m)
	typeInto(t, m, "delete pod api-0")
	if cmd := press(t, m, "enter"); cmd != nil {
		t.Fatal("nothing may run before the confirmation")
	}
	if m.overlay != overlayConfirm || m.pending == nil {
		t.Fatalf("a delete must go through the confirmation, overlay = %v", m.overlay)
	}
	if out := plainView(m); !strings.Contains(out, "kubectl --context staging delete pod api-0") {
		t.Errorf("the confirmation must show the exact command:\n%s", out)
	}
	deliver(t, m, firstCommand(t, press(t, m, "enter")))
	if out := plainView(m); !strings.Contains(out, "RAN --context staging delete pod api-0") {
		t.Errorf("after consent the command runs:\n%s", out)
	}
}

// firstCommand unwraps the command that produces a kubectl result from a batch.
func firstCommand(t *testing.T, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	return func() tea.Msg {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				if c == nil {
					continue
				}
				if inner, ok := c().(kubectlFinishedMsg); ok {
					return inner
				}
			}
		}
		return msg
	}
}

func TestAReadOnlySessionRunsReadsAndRefusesChanges(t *testing.T) {
	fakeKubectl(t, `echo "RAN $*"`)
	m := newTestModel(t, func(o *Options) { o.Config.Safety = config.Safety{ReadOnly: true} })
	openKubectlPrompt(t, m)
	typeInto(t, m, "delete pod api-0")
	if cmd := press(t, m, "enter"); cmd != nil || m.pending != nil {
		t.Fatal("a read-only session must not run or offer a delete")
	}
	if out := plainView(m); !strings.Contains(out, "Read-only: this session is read-only") {
		t.Errorf("the refusal must say why:\n%s", out)
	}
	press(t, m, "esc")

	openKubectlPrompt(t, m)
	typeInto(t, m, "get pods")
	deliver(t, m, press(t, m, "enter"))
	if out := plainView(m); !strings.Contains(out, "RAN --context staging get pods") {
		t.Errorf("reading stays possible:\n%s", out)
	}
}

func TestACommandThatWouldLeaveTheSessionIsDeclinedInPlace(t *testing.T) {
	fakeKubectl(t, "exit 0")
	m := newTestModel(t)
	for _, line := range []string{"get pods --context prod", "config use-context prod", "exec -it api-0 -- sh", "logs -f api-0"} {
		openKubectlPrompt(t, m)
		typeInto(t, m, line)
		if cmd := press(t, m, "enter"); cmd != nil || m.overlay != overlayPrompt || m.promptError == "" {
			t.Errorf("%q must stay in the prompt with a reason (overlay %v, error %q)", line, m.overlay, m.promptError)
		}
		press(t, m, "esc")
	}
}

func TestTabCompletesWithKubectlsOwnCandidates(t *testing.T) {
	fakeKubectl(t, `[ "$3" = "__complete" ] || exit 9
case "$*" in
  *"get -n payments po") printf 'pods\tPod\npodtemplates\n:4\n' ;;
  *"get pods -n payments ") printf 'api-0\napi-1\nworker-0\n:4\n' ;;
  *"get pods -n payments w") printf 'worker-0\n:4\n' ;;
  *) printf ':4\n' ;;
esac`)
	m := newTestModel(t)
	m.namespace = "payments"
	openKubectlPrompt(t, m)
	typeInto(t, m, "get po")

	// Two candidates: the common prefix is applied and both are listed.
	deliver(t, m, press(t, m, "tab"))
	if got := m.promptInput.Value(); got != "get pod" {
		t.Fatalf("the common prefix must be applied, got %q", got)
	}
	if out := plainView(m); !strings.Contains(out, "podtemplates") || !strings.Contains(out, "pods  Pod") {
		t.Errorf("both candidates must be listed:\n%s", out)
	}
	// Tab again walks them.
	press(t, m, "tab")
	if got := m.promptInput.Value(); got != "get pods" {
		t.Fatalf("Tab must apply the first candidate, got %q", got)
	}
	press(t, m, "tab")
	if got := m.promptInput.Value(); got != "get podtemplates" {
		t.Fatalf("Tab must move to the next, got %q", got)
	}
	press(t, m, "tab")
	typeInto(t, m, " ")
	if len(m.kubectl.choices) != 0 {
		t.Error("typing must dismiss the list")
	}

	// Names are completed in the session's namespace; one match is taken whole.
	press(t, m, "w")
	deliver(t, m, press(t, m, "tab"))
	if got := m.promptInput.Value(); got != "get pods worker-0 " {
		t.Errorf("a single candidate is completed with a space, got %q", got)
	}
}

func TestACompletionThatArrivesAfterMoreTypingIsDropped(t *testing.T) {
	fakeKubectl(t, `printf 'pods\n:4\n'`)
	m := newTestModel(t)
	openKubectlPrompt(t, m)
	typeInto(t, m, "get po")
	answer := press(t, m, "tab")
	press(t, m, "d")
	deliver(t, m, answer)
	if got := m.promptInput.Value(); got != "get pod" {
		t.Errorf("a late answer must not overwrite what was typed since, got %q", got)
	}
}

func TestTheArrowsRecallWhatWasRun(t *testing.T) {
	fakeKubectl(t, "exit 0")
	m := newTestModel(t)
	for _, line := range []string{"get pods", "get nodes"} {
		openKubectlPrompt(t, m)
		typeInto(t, m, line)
		deliver(t, m, press(t, m, "enter"))
	}
	openKubectlPrompt(t, m)
	press(t, m, "up")
	if got := m.promptInput.Value(); got != "get nodes" {
		t.Fatalf("up must recall the last command, got %q", got)
	}
	press(t, m, "up")
	if got := m.promptInput.Value(); got != "get pods" {
		t.Fatalf("got %q", got)
	}
	press(t, m, "down")
	press(t, m, "down")
	if got := m.promptInput.Value(); got != "" {
		t.Errorf("down past the newest returns to an empty line, got %q", got)
	}
}

func TestWithoutKubectlThePromptSaysSoInsteadOfOpening(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := newTestModel(t)
	press(t, m, ":")
	if m.overlay != overlayNone {
		t.Fatal("there is nothing to run")
	}
	if out := plainView(m); !strings.Contains(out, "kubectl is not installed") {
		t.Errorf("the reason must be on screen:\n%s", out)
	}
}

func TestEveryScreenWithACommandBehindItExportsIt(t *testing.T) {
	m := newTestModel(t)
	loadCatalogInto(m, testCatalog())
	m.namespace = "shop"

	m.view = viewLogs
	m.logTargets = []logs.Source{{Namespace: "shop", Pod: "api-0", Container: "app"}, {Namespace: "shop", Pod: "api-1"}}
	m.logFollow = true
	got := m.kubectlEquivalent()
	want := []string{
		"kubectl --context staging logs api-0 -n shop -c app -f",
		"kubectl --context staging logs api-1 -n shop -f",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("logs: got %q, want %q", got, want)
	}

	m.view = viewOverview
	if got := m.kubectlEquivalent(); got != nil {
		t.Errorf("the session screen has no kubectl command behind it, got %q", got)
	}
}
