package cli

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// startupError is a failure before the first frame, with the part of start-up
// it belongs to and what to do about it. Without the stage, a mistyped config
// option was reported as a broken kubeconfig; without the hint, the message
// ended where the user's work began.
type startupError struct {
	stage string
	err   error
	hint  string
}

func (e *startupError) Error() string { return e.err.Error() }
func (e *startupError) Unwrap() error { return e.err }

// Stages of start-up, as doctor names its checks.
const (
	stageConfig     = "config"
	stageKubeconfig = "kubeconfig"
	stageContext    = "context"
)

func configError(err error, path string) error {
	hint := "Correct the option, or run without the file: every option is optional. They are listed in docs/guide.md#configuration."
	if path != "" {
		hint = "Correct " + path + ", or start without it. Every option is listed in docs/guide.md#configuration."
	}
	if blocked(err) {
		hint = blockedHint("the configuration file")
	}
	return &startupError{stage: stageConfig, err: err, hint: hint}
}

func kubeconfigError(err error) error {
	hint := "Pass --kubeconfig <file> or set $KUBECONFIG. `kubectl config get-contexts` shows what kubectl itself finds."
	if blocked(err) {
		hint = blockedHint("the kubeconfig")
	}
	return &startupError{stage: stageKubeconfig, err: err, hint: hint}
}

func contextError(err error) error {
	hint := "Pass --context <name>, or set one with `kubectl config use-context <name>`."
	if strings.Contains(err.Error(), "no contexts found") {
		hint = "The kubeconfig is empty or missing. Pass --kubeconfig <file> or set $KUBECONFIG; your cluster provider's CLI writes one (for example `az aks get-credentials`, `aws eks update-kubeconfig`, `kind export kubeconfig`)."
	}
	return &startupError{stage: stageContext, err: err, hint: hint}
}

// blocked reports a read or write the operating system refused. client-go
// flattens the underlying error into text when it loads a kubeconfig, so the
// wording of the three platforms is matched as well as the error itself.
func blocked(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "operation not permitted") ||
		strings.Contains(msg, "access is denied")
}

// blockedHint says what to do when a file cannot be opened. The file's own
// mode is the usual cause, and endpoint protection is the one nobody
// suspects: a scanner that guards credential files refuses the read with the
// same error, and nothing in the message says so.
func blockedHint(what string) string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = "correlux"
	}
	return "Correlux may not read " + what + ". Check the file's owner and mode first. If those are right, " +
		"security software is refusing the read: allow " + exe + " to open that file " +
		"(docs/security-software.md lists every file Correlux touches)."
}

// usageHint points at the help when the command line itself was wrong.
func usageHint(err error) string {
	msg := err.Error()
	if strings.HasPrefix(msg, "unknown command") || strings.HasPrefix(msg, "unknown flag") ||
		strings.HasPrefix(msg, "unknown shorthand flag") || strings.Contains(msg, "flag needs an argument") {
		return "Run `correlux --help` for the commands and flags."
	}
	return ""
}
