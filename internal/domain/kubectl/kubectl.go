// Package kubectl knows enough about kubectl's command line to hand one to a
// colleague, and to decide what a typed one may do in this session.
//
// It is pure: it builds and reads argument lists and never starts a process.
// Whether a command runs, and against which cluster, is decided here from the
// arguments alone, so every rule can be tested by writing the command down.
package kubectl

import (
	"errors"
	"strings"
)

// Scope is where a session is looking: the context, and the namespace or all
// of them.
type Scope struct {
	Context       string
	Namespace     string
	AllNamespaces bool
}

// Class is what a command does to the cluster, as far as its verb says.
type Class int

const (
	// Reads only looks: get, describe, logs, top, explain.
	Reads Class = iota
	// Changes modifies the cluster, or might: every verb that is not known to
	// only read is treated as one that writes.
	Changes
	// Session opens something inside the cluster or towards it: exec, attach,
	// port-forward, debug, cp, proxy.
	Session
	// Interactive needs the terminal for as long as it runs, which a prompt
	// inside a full-screen UI cannot give it.
	Interactive
	// Local never reaches the cluster: completion, kustomize, help.
	Local
	// Refused is a command this prompt does not run at all.
	Refused
)

// Verdict is a command's class and, where it is not simply run, the reason in
// words for the user.
type Verdict struct {
	Class  Class
	Verb   string
	Reason string
}

// Split breaks a typed line into arguments the way a shell would for the
// quoting people actually use: single quotes, double quotes and a backslash.
// Nothing is expanded — no variables, no globs, no pipes — because nothing
// here is ever handed to a shell.
func Split(line string) ([]string, error) {
	args, _, err := split(line)
	return args, err
}

// SplitPartial is Split for a line still being typed: the last word is
// returned separately, empty when the line ends in a space, and an unclosed
// quote is not an error.
func SplitPartial(line string) (args []string, partial string) {
	all, open, _ := split(line)
	if len(all) == 0 {
		return nil, ""
	}
	if !open && (strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t")) {
		return all, ""
	}
	return all[:len(all)-1], all[len(all)-1]
}

func split(line string) (args []string, open bool, err error) {
	var cur strings.Builder
	inWord := false
	var quote rune
	escaped := false
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\\':
			escaped, inWord = true, true
		case quote == '"':
			if r == '"' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				args = append(args, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		args = append(args, cur.String())
	}
	if quote != 0 || escaped {
		return args, true, errors.New("the command ends inside a quote")
	}
	return args, false, nil
}

// Quote renders arguments as one line that a POSIX shell reads back as the
// same arguments.
func Quote(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = quoteArg(a)
	}
	return strings.Join(out, " ")
}

func quoteArg(a string) string {
	if a == "" {
		return "''"
	}
	safe := true
	for _, r := range a {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			strings.ContainsRune("-_./:=,@%+", r) {
			continue
		}
		safe = false
		break
	}
	if safe {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}

// Line renders a full command line: kubectl, the session's context, then the
// arguments.
func Line(s Scope, args []string) string {
	return Quote(append([]string{"kubectl", "--context", s.Context}, args...))
}

// StripProgram drops a leading "kubectl" (or "k"), which people type out of
// habit into a prompt that already says it.
func StripProgram(args []string) []string {
	if len(args) > 0 && (args[0] == "kubectl" || args[0] == "k") {
		return args[1:]
	}
	return args
}

// flagsWithValue are the flags before or around a verb that take their value
// as the next argument. It only has to be right about the ones that can
// precede the verb or carry a namespace.
var flagsWithValue = map[string]bool{
	"-n": true, "--namespace": true, "-l": true, "--selector": true, "-o": true, "--output": true,
	"-f": true, "--filename": true, "-c": true, "--container": true, "-v": true, "--v": true,
	"--request-timeout": true, "--field-selector": true, "--since": true, "--tail": true,
	"--context": true, "--cluster": true, "--user": true, "--kubeconfig": true, "-s": true,
	"--server": true, "--token": true, "--as": true, "--as-group": true, "--as-uid": true,
	"--cache-dir": true, "--certificate-authority": true, "--client-certificate": true,
	"--client-key": true, "--tls-server-name": true, "--password": true, "--username": true,
	"--profile": true, "--profile-output": true, "--log-flush-frequency": true, "-k": true,
	"--kustomize": true, "--sort-by": true, "--replicas": true, "--timeout": true, "--for": true,
}

// identityFlags are the flags that choose a cluster or an identity. The
// session has chosen both, and a prompt inside it that quietly talked to a
// different cluster is the mistake the confirmation dialogs exist to prevent.
var identityFlags = []string{
	"--context", "--cluster", "--user", "--kubeconfig", "--server", "-s", "--token", "--as",
	"--as-group", "--as-uid", "--certificate-authority", "--client-certificate", "--client-key",
	"--insecure-skip-tls-verify", "--tls-server-name", "--password", "--username",
}

// words returns the arguments that are neither flags nor flag values, up to a
// bare "--", after which everything belongs to a command run in a container.
func words(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			if flagsWithValue[a] {
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func hasFlag(args []string, names ...string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		for _, name := range names {
			if a == name || strings.HasPrefix(a, name+"=") {
				return true
			}
			// -n=x is not kubectl's spelling, but -nfoo and -itx are: a short
			// flag may be glued to others or to its value.
			if len(name) == 2 && len(a) > 2 && !strings.HasPrefix(a, "--") && strings.HasPrefix(a, "-") &&
				strings.ContainsRune(a[1:], rune(name[1])) && !flagsWithValue["-"+a[1:2]] {
				return true
			}
		}
	}
	return false
}

var (
	readVerbs    = set("get", "describe", "logs", "log", "top", "explain", "api-resources", "api-versions", "version", "events", "diff", "wait", "cluster-info")
	sessionVerbs = set("exec", "attach", "port-forward", "debug", "cp", "proxy")
	localVerbs   = set("completion", "kustomize", "help", "options")
	rolloutReads = set("status", "history")
	authReads    = set("can-i", "whoami")
)

func set(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// Classify reads what a command would do from its arguments, without the
// program name. It errs on the side of asking: a verb it does not know — a
// plugin, a new subcommand — is treated as one that changes the cluster.
func Classify(args []string) Verdict {
	for _, flag := range identityFlags {
		if hasFlag(args, flag) {
			return Verdict{Class: Refused, Reason: flag + " would leave this session's cluster or identity. " +
				"Switch the cluster in Correlux instead, or run the command in your own shell."}
		}
	}
	w := words(args)
	if len(w) == 0 {
		return Verdict{Class: Refused, Reason: "Type a kubectl command, for example: get pods"}
	}
	verb := w[0]
	v := Verdict{Verb: verb}
	switch {
	case verb == "config":
		v.Class = Refused
		v.Reason = "kubectl config reads and rewrites your kubeconfig, which Correlux never touches. Run it in your own shell."
	case verb == "edit":
		v.Class = Interactive
		v.Reason = "kubectl edit needs the terminal for an editor. Open the object and press the edit key instead."
	case sessionVerbs[verb]:
		v.Class = Session
		if verb == "proxy" || verb == "port-forward" || verb == "attach" || hasFlag(args, "-i", "--stdin", "-t", "--tty") {
			v.Class = Interactive
			v.Reason = "kubectl " + verb + " keeps the terminal until it is stopped. Use Correlux's own shell and port-forward, or copy the command into your shell."
		}
	case hasFlag(args, "-w", "--watch", "--watch-only"), (verb == "logs" || verb == "log") && hasFlag(args, "-f", "--follow"):
		v.Class = Interactive
		v.Reason = "A command that keeps printing until it is stopped has no end to show here. Leave the flag out, or open the logs with the logs key and follow them there."
	case localVerbs[verb]:
		v.Class = Local
	case readVerbs[verb]:
		v.Class = Reads
	case verb == "rollout" && len(w) > 1 && rolloutReads[w[1]]:
		v.Class = Reads
	case verb == "auth" && len(w) > 1 && authReads[w[1]]:
		v.Class = Reads
	default:
		v.Class = Changes
	}
	return v
}

// Scoped places a typed command in the session's scope: the namespace the
// session is in, unless the command names one itself or asks for all of them.
// The context is not an argument here; Line and the runner add it, so that it
// is always the first thing on the line and never something that was typed.
func Scoped(args []string, s Scope) []string {
	if hasFlag(args, "-n", "--namespace", "-A", "--all-namespaces") {
		return args
	}
	if v := Classify(args); v.Class == Local || v.Class == Refused {
		return args
	}
	out := make([]string, 0, len(args)+2)
	inserted := false
	for _, a := range args {
		if a == "--" && !inserted {
			out = append(out, scopeFlags(s)...)
			inserted = true
		}
		out = append(out, a)
	}
	if !inserted {
		out = append(out, scopeFlags(s)...)
	}
	return out
}

func scopeFlags(s Scope) []string {
	switch {
	case s.AllNamespaces:
		return []string{"-A"}
	case s.Namespace != "":
		return []string{"-n", s.Namespace}
	}
	return nil
}

// Get reads one object the way Correlux's object view does.
func Get(resource, name, namespace string) []string {
	return withNamespace([]string{"get", resource, name}, namespace, "-o", "yaml")
}

// List reads every object of a kind in the scope.
func List(resource string, s Scope, namespaced bool) []string {
	if !namespaced {
		return []string{"get", resource}
	}
	return append([]string{"get", resource}, scopeFlags(s)...)
}

// LogOptions are the switches of the log view that kubectl has too.
type LogOptions struct {
	Follow, Previous, Timestamps bool
}

// Logs reads one container's log.
func Logs(namespace, pod, container string, o LogOptions) []string {
	args := withNamespace([]string{"logs", pod}, namespace)
	if container != "" {
		args = append(args, "-c", container)
	}
	if o.Previous {
		args = append(args, "--previous")
	}
	if o.Timestamps {
		args = append(args, "--timestamps")
	}
	if o.Follow {
		args = append(args, "-f")
	}
	return args
}

func withNamespace(args []string, namespace string, rest ...string) []string {
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	return append(args, rest...)
}
