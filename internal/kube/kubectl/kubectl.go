// Package kubectl runs the installed kubectl on the session's behalf: once to
// ask it what could come next on a command line, and once to run the line.
//
// Completion is kubectl's own. Every kubectl carries the hidden `__complete`
// command its shell completion scripts call, so the candidates offered here
// are exactly the ones a shell would offer — resource kinds, names read from
// the cluster, flags and their values — without a second copy of that logic to
// keep in step with kubectl.
//
// kubectl is pointed at the kubeconfig files the session was loaded from and
// at the session's context. No credential is copied, written to a temporary
// file or placed in an argument.
package kubectl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// maxOutput bounds what one command may print before it is cut off: a
// `get pods -A -o yaml` against a large cluster is hundreds of megabytes, and
// none of it would be read on one screen.
const maxOutput = 4 << 20

// ErrNotInstalled is returned when there is no kubectl on PATH.
var ErrNotInstalled = errors.New("kubectl is not installed or not on PATH")

// Available reports whether there is a kubectl to run.
func Available() bool {
	_, err := exec.LookPath("kubectl")
	return err == nil
}

// Runner starts kubectl for one session.
type Runner struct {
	// Files are the kubeconfig files of the session, in precedence order.
	Files []string
	// Context is the session's context; it is always passed explicitly, so
	// the kubeconfig's own current-context never decides anything.
	Context string
}

// Candidate is one completion kubectl offers.
type Candidate struct {
	Value       string
	Description string
}

// Result is what a command printed and how it ended.
type Result struct {
	Stdout, Stderr string
	// Truncated is set when the output was cut at the bound.
	Truncated bool
	ExitCode  int
	Took      time.Duration
}

func (r Runner) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	binary, err := exec.LookPath("kubectl")
	if err != nil {
		return nil, ErrNotInstalled
	}
	full := append([]string{"--context", r.Context}, args...)
	cmd := exec.CommandContext(ctx, binary, full...) //nolint:gosec // the resolved kubectl, an argument vector, no shell
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); key != "KUBECONFIG" {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	if len(r.Files) > 0 {
		cmd.Env = append(cmd.Env, "KUBECONFIG="+strings.Join(r.Files, string(os.PathListSeparator)))
	}
	cmd.WaitDelay = time.Second
	return cmd, nil
}

// Complete asks kubectl what could follow args, given the word being typed.
func (r Runner) Complete(ctx context.Context, args []string, partial string) ([]Candidate, error) {
	cmd, err := r.command(ctx, append(append([]string{"__complete"}, args...), partial))
	if err != nil {
		return nil, err
	}
	// The directive kubectl explains on stderr is of no use here, and the
	// stdin of a full-screen program is not kubectl's to read.
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("kubectl offered no completion: %w", err)
	}
	return parseCompletion(stdout.String(), partial), nil
}

// parseCompletion reads the answer of `kubectl __complete`: one candidate per
// line, optionally followed by a tab and a description, and a last line
// holding a colon and a directive number.
func parseCompletion(out, partial string) []Candidate {
	var candidates []Candidate
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		value, description, _ := strings.Cut(line, "\t")
		value = strings.TrimSpace(value)
		// kubectl filters most lists itself and leaves some to the shell.
		if value == "" || !strings.HasPrefix(value, partial) {
			continue
		}
		candidates = append(candidates, Candidate{Value: value, Description: strings.TrimSpace(description)})
	}
	return candidates
}

// Run runs one command to its end and returns what it printed. A command that
// exits non-zero is a result, not an error: what kubectl said about it is the
// thing to show. An error means kubectl could not be run or was cancelled.
func (r Runner) Run(ctx context.Context, args []string) (Result, error) {
	cmd, err := r.command(ctx, args)
	if err != nil {
		return Result{}, err
	}
	stdout, stderr := &bounded{}, &bounded{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	started := time.Now()
	err = cmd.Run()
	res := Result{
		Stdout:    stdout.buf.String(),
		Stderr:    stderr.buf.String(),
		Truncated: stdout.cut || stderr.cut,
		Took:      time.Since(started),
	}
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return res, err
		}
		res.ExitCode = exit.ExitCode()
	}
	return res, nil
}

// bounded keeps the first maxOutput bytes and counts the rest as cut. It
// never fails the write: a command that printed too much should still finish.
type bounded struct {
	buf bytes.Buffer
	cut bool
}

func (b *bounded) Write(p []byte) (int, error) {
	if room := maxOutput - b.buf.Len(); room < len(p) {
		if room > 0 {
			b.buf.Write(p[:room])
		}
		b.cut = true
		return len(p), nil
	}
	return b.buf.Write(p)
}
