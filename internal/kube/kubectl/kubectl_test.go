package kubectl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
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

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestRunPinsTheContextAndNamesTheSessionsFiles(t *testing.T) {
	fakeKubectl(t, `printf '%s\n' "$@"; printf 'KUBECONFIG=%s\n' "$KUBECONFIG"`)
	t.Setenv("KUBECONFIG", "/inherited/and/ignored")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	res, err := Runner{Files: []string{"/home/me/.kube/config"}, Context: "dev"}.Run(ctx(t), []string{"get", "pods", "-n", "x"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--context", "dev", "get", "pods", "-n", "x", "KUBECONFIG=/home/me/.kube/config"}
	if got := strings.Split(strings.TrimSpace(res.Stdout), "\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("kubectl was started with %q, want %q", got, want)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("nothing may be written to the temp directory, found %d entries", len(left))
	}
}

func TestAFailingCommandIsAResultWithWhatKubectlSaid(t *testing.T) {
	fakeKubectl(t, `echo 'Error from server (NotFound): pods "x" not found' >&2; exit 1`)
	res, err := Runner{Context: "dev"}.Run(ctx(t), []string{"get", "pod", "x"})
	if err != nil {
		t.Fatalf("a non-zero exit is not a failure to run: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Stderr, "NotFound") {
		t.Errorf("got %+v", res)
	}
}

func TestOutputIsCutAtTheBoundAndSaysSo(t *testing.T) {
	fakeKubectl(t, `head -c 5000000 /dev/zero | tr '\0' 'x'`)
	res, err := Runner{Context: "dev"}.Run(ctx(t), []string{"get", "pods"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Stdout) != maxOutput {
		t.Errorf("truncated=%v, %d bytes kept", res.Truncated, len(res.Stdout))
	}
}

func TestACancelledCommandStops(t *testing.T) {
	fakeKubectl(t, `sleep 30`)
	c, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := (Runner{Context: "dev"}).Run(c, []string{"get", "pods"}); err == nil {
		t.Error("a cancelled command must say so")
	}
	if time.Since(started) > 5*time.Second {
		t.Error("cancelling must not wait for the command")
	}
}

func TestCompleteAsksKubectlItself(t *testing.T) {
	fakeKubectl(t, `[ "$3" = "__complete" ] || exit 9
printf 'pods\tlist pods\npodtemplates\nnodes\n:4\n'
echo 'Completion ended with directive: ShellCompDirectiveNoFileComp' >&2`)
	got, err := Runner{Context: "dev"}.Complete(ctx(t), []string{"get"}, "po")
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{Value: "pods", Description: "list pods"}, {Value: "podtemplates"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestWithoutKubectlTheErrorSaysSo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (Runner{Context: "dev"}).Run(ctx(t), []string{"get", "pods"}); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("got %v", err)
	}
	if Available() {
		t.Error("there is no kubectl on this PATH")
	}
}
