// Package config loads Correlux's user configuration.
//
// Configuration is optional: Correlux must run correctly with no config file at
// all. A missing file is never an error; a malformed file is reported to the
// caller so startup can stop instead of silently ignoring user intent.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Theme selects the colour scheme.
type Theme string

const (
	ThemeAuto  Theme = "auto"
	ThemeDark  Theme = "dark"
	ThemeLight Theme = "light"
)

// Config is the whole of Correlux's user configuration. Every field has a
// usable zero value after Defaults() has been applied.
type Config struct {
	// AirGapped disables all release checks and public debug image defaults.
	AirGapped           bool                 `json:"airGapped"`
	SavedInvestigations []SavedInvestigation `json:"savedInvestigations"`
	// Debug selects troubleshooting images and optional registry credentials.
	Debug Debug `json:"debug"`
	// Theme is "auto", "dark" or "light".
	Theme Theme `json:"theme"`

	// Startup pins the context/namespace Correlux opens with. Empty means "use
	// whatever the kubeconfig says".
	Startup Startup `json:"startup"`

	// Safety controls how aggressively Correlux guards mutating actions.
	Safety Safety `json:"dangerousActions"`

	// Refresh controls the timed reload of whatever is on screen.
	Refresh Refresh `json:"refresh"`

	// Update controls the check for a newer Correlux.
	Update Update `json:"update"`

	// Fleet lists the contexts the fleet overview covers, by name.
	//
	// It is empty by default and stays that way until somebody fills it in:
	// Correlux must never discover, on its own, that opening it authenticated
	// against every production cluster the user has credentials for.
	Fleet []string `json:"fleet"`

	// FleetNamespaces scopes the top-level fleet list to a few namespaces.
	//
	// Empty means every namespace, which is what the fleet has always done. A
	// team that owns two namespaces in twelve clusters names them here and the
	// overview stops being mostly somebody else's software — and stops asking
	// for cluster-wide reads a namespace-scoped account is not allowed to make.
	FleetNamespaces []string `json:"fleetNamespaces"`

	// FleetGroups are named, independent views over kubeconfig contexts. They
	// let operators keep production, staging, regions or teams separate without
	// authenticating against clusters outside the selected group. The legacy
	// Fleet field remains supported as the implicit "default" group.
	FleetGroups []FleetGroup `json:"fleetGroups"`

	// Labels names the labels this organisation uses where Kubernetes has no
	// standard: who owns an application, which environment it is, which
	// larger system it belongs to.
	Labels Labels `json:"labels"`

	// Dependencies controls how far Correlux goes to learn what an
	// application talks to.
	Dependencies Dependencies `json:"dependencies"`

	// Keybindings maps an action name to a keystroke, overriding the defaults.
	Keybindings map[string]string `json:"keybindings"`

	// SourcePath records where this config was read from ("" if defaults).
	SourcePath string `json:"-"`

	// Warnings are values the file set that were not honoured, in words for
	// the user. A value that is replaced by a default without a word is a
	// setting somebody believes they have.
	Warnings []string `json:"-"`
}

// Labels are an organisation's own label keys, read before the built-in
// spellings (team, owner, environment, env, app.kubernetes.io/part-of, …) on
// workloads and, where a workload has none, on its namespace.
//
//	labels:
//	  application: [app.kubernetes.io/name]
//	  team: [acme.io/team]
//	  environment: [acme.io/stage]
type Labels struct {
	// Application names the application an object belongs to, before
	// app.kubernetes.io/instance and the other built-in keys.
	Application []string `json:"application"`
	Team        []string `json:"team"`
	Environment []string `json:"environment"`
	System      []string `json:"system"`
}

// Dependencies configures the dependency reading.
type Dependencies struct {
	// FromConfigMaps also follows addresses that reach a pod through a
	// ConfigMap (envFrom, configMapKeyRef). It is off by default: Correlux
	// otherwise reads no ConfigMap on its own, and an account's audit log
	// should not start showing ConfigMap reads because of an upgrade. Turned
	// on, exactly the ConfigMaps the pods in scope name are fetched, by name,
	// and only the hosts in them are kept.
	FromConfigMaps bool `json:"fromConfigMaps"`
}

// Debug configures explicitly created troubleshooting containers.
type Debug struct {
	// RegistryMirror prefixes default Docker Hub repositories; explicit images win.
	RegistryMirror   string   `json:"registryMirror"`
	ToolboxImage     string   `json:"toolboxImage"`
	CurlImage        string   `json:"curlImage"`
	NetworkImage     string   `json:"networkImage"`
	ImagePullSecrets []string `json:"imagePullSecrets"`
	ImagePullPolicy  string   `json:"imagePullPolicy"`
	// NodeShell enables a privileged troubleshooting pod on a chosen node,
	// with the host's filesystem at /host. It is off by default because it is
	// root on that node, whatever RBAC otherwise allows inside the cluster.
	NodeShell bool `json:"nodeShell"`
}

// FleetGroup is one explicitly named set of kubeconfig contexts.
type FleetGroup struct {
	Name     string   `json:"name"`
	Contexts []string `json:"contexts"`
	// Namespaces scopes the group to a few namespaces across every one of its
	// clusters. Empty means every namespace.
	Namespaces []string `json:"namespaces"`
}

// Update controls Correlux's built-in release request outside the Kubernetes
// API: asking the public release feed whether there is a newer version.
//
// It is on, at most once a day, and its answer is a version number and a link.
// Nothing about the user, their clusters or their session leaves the machine.
// Somewhere that forbids the request outright switches it off with one line,
// and the session view says which of the two is happening.
type Update struct {
	// Check enables the once-a-day check. Explicit checks can override false;
	// AirGapped blocks both automatic and explicit checks.
	Check bool `json:"check"`
}

// Startup pins the initial context and namespace.
type Startup struct {
	Context   string `json:"context"`
	Namespace string `json:"namespace"`
}

// Refresh controls Correlux's timed reload.
//
// It is off by default and stays off until the user asks for it: a tool that
// polls a production API server every few seconds without being told to is a
// tool that gets banned from production.
type Refresh struct {
	// Auto starts Correlux with the timed reload already running.
	Auto bool `json:"auto"`
	// Every is the interval as a duration string ("10s", "1m"). Anything
	// shorter than MinInterval is raised to it.
	Every string `json:"every"`
}

// Refresh interval bounds.
const (
	// DefaultRefreshInterval is fast enough that the screen keeps up with a
	// rollout as it happens rather than reporting it afterwards, which is the
	// whole point of watching one.
	//
	// It costs more than the ten seconds it used to be, and deliberately: a
	// timed reload only refetches what the current screen shows, it never
	// stacks a second request on an unanswered one, it stops entirely while an
	// overlay is open, and it backs off exponentially once a cluster starts
	// failing. Somebody who wants it cheaper sets `refresh.every`, and
	// somebody who wants it off presses the key.
	DefaultRefreshInterval = 500 * time.Millisecond
	// MinRefreshInterval stops a mistyped config from turning Correlux into a
	// load generator. 200ms allows responsive pod status updates.
	MinRefreshInterval = 200 * time.Millisecond
)

// Interval reports how often to reload. A malformed value is reported rather
// than silently replaced, so the user learns their config was not honoured.
func (r Refresh) Interval() (time.Duration, error) {
	value := strings.TrimSpace(r.Every)
	if value == "" {
		return DefaultRefreshInterval, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return DefaultRefreshInterval, fmt.Errorf("invalid refresh interval %q: %w", r.Every, err)
	}
	if d < MinRefreshInterval {
		return MinRefreshInterval, nil
	}
	return d, nil
}

// Safety describes how production contexts are recognised and treated.
type Safety struct {
	// ProductionConfirmation requires a stronger confirmation for mutating
	// actions in contexts classified as production.
	ProductionConfirmation bool `json:"productionConfirmation"`

	// ProductionPatterns are regular expressions matched (case-insensitively)
	// against the context name, cluster name and API server URL.
	ProductionPatterns []string `json:"productionPatterns"`

	// ProductionContexts are context names that are always production,
	// regardless of the patterns above.
	ProductionContexts []string `json:"productionContexts"`

	// ReadOnly refuses every change in every context: nothing is scaled,
	// edited, restarted, rolled back, deleted or cordoned, and no shell,
	// debug container or port-forward is opened. It is what a team sets on the
	// laptop that is allowed to look at production and not to touch it.
	ReadOnly bool `json:"readOnly"`

	// ReadOnlyProduction refuses every change in contexts classified as
	// production, and leaves the others as they are.
	ReadOnlyProduction bool `json:"readOnlyProduction"`

	// ReadOnlyContexts are context names in which every change is refused,
	// whatever their classification.
	ReadOnlyContexts []string `json:"readOnlyContexts"`
}

// ReadOnlyIn reports whether changes are refused in a context, and why, in
// words that can be put on screen: a refusal that does not say where it comes
// from sends somebody hunting through RBAC for a rule that is not there.
func (s Safety) ReadOnlyIn(contextName string, production bool) (string, bool) {
	switch {
	case s.ReadOnly:
		return "this session is read-only", true
	case s.ReadOnlyProduction && production:
		return "production contexts are read-only", true
	}
	for _, name := range s.ReadOnlyContexts {
		if name == contextName {
			return contextName + " is configured read-only", true
		}
	}
	return "", false
}

// DefaultProductionPatterns classify a context as production by name. They are
// deliberately conservative: a false positive costs one extra confirmation, a
// false negative costs an outage.
var DefaultProductionPatterns = []string{
	// Any non-letter is a boundary, and digits may follow: "admin@prod",
	// "prod1-eu" and "Prod Cluster" are production as surely as "prod-eu".
	`(^|[^a-z])(prod|prd|production|live)\d*([^a-z]|$)`,
}

// Default returns the configuration used when no file exists.
func Default() Config {
	return Config{
		Theme: ThemeAuto,
		Safety: Safety{
			ProductionConfirmation: true,
			ProductionPatterns:     append([]string(nil), DefaultProductionPatterns...),
		},
		// Absent keys keep the defaults: Load starts from this value and
		// unmarshals the file over it. AirGapped independently blocks checks.
		Update:      Update{Check: true},
		Keybindings: map[string]string{},
	}
}

// Dir returns the OS-appropriate configuration directory for Correlux:
//
//	Linux/BSD: $XDG_CONFIG_HOME/correlux   (default ~/.config/correlux)
//	macOS:     ~/.config/correlux          (XDG_CONFIG_HOME honoured if set)
//	Windows:   %APPDATA%\correlux
func Dir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("CORRELUX_CONFIG_DIR")); v != "" {
		return v, nil
	}
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "correlux"), nil
		}
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "correlux"), nil
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "correlux"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "correlux"), nil
}

// Path returns the full path of the configuration file.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

// Load reads the configuration from path. A missing file yields Default() with
// no error. An unreadable or malformed file yields Default() *and* an error, so
// callers can keep running while telling the user what went wrong.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read %s: %w", path, err)
	}
	if err := unmarshal(data, &cfg); err != nil {
		return Default(), fmt.Errorf("parse %s: %w", path, explainParseError(err))
	}
	if err := validateRegistryMirror(cfg.Debug.RegistryMirror); err != nil {
		return Default(), fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.SourcePath = path
	cfg.normalise()
	return cfg, nil
}

// LoadDefault loads the configuration from the OS-appropriate location.
func LoadDefault() (Config, error) {
	path, err := Path()
	if err != nil {
		return Default(), err
	}
	return Load(path)
}

func (c *Config) normalise() {
	switch c.Theme {
	case ThemeDark, ThemeLight, ThemeAuto:
	case "":
		c.Theme = ThemeAuto
	default:
		c.Warnings = append(c.Warnings, fmt.Sprintf("theme %q is not one of auto, dark, light; using auto", c.Theme))
		c.Theme = ThemeAuto
	}
	if len(c.Safety.ProductionPatterns) == 0 {
		c.Safety.ProductionPatterns = append([]string(nil), DefaultProductionPatterns...)
	}
	if c.Keybindings == nil {
		c.Keybindings = map[string]string{}
	}
}
