package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/aronk11/correlux/internal/buildinfo"
	"github.com/aronk11/correlux/internal/config"
	"github.com/aronk11/correlux/internal/domain/application"
	"github.com/aronk11/correlux/internal/domain/diagnosis"
	"github.com/aronk11/correlux/internal/domain/fleet"
	"github.com/aronk11/correlux/internal/domain/inspection"
	"github.com/aronk11/correlux/internal/domain/usage"
	kubeclient "github.com/aronk11/correlux/internal/kube/client"
	kubediscovery "github.com/aronk11/correlux/internal/kube/discovery"
	"github.com/aronk11/correlux/internal/kube/kubeconfig"
	"github.com/aronk11/correlux/internal/kube/resources"
	"github.com/aronk11/correlux/internal/ui/async"
	"github.com/aronk11/correlux/internal/ui/components"
	"github.com/aronk11/correlux/internal/ui/layout"
	"github.com/aronk11/correlux/internal/ui/palette"
	"github.com/aronk11/correlux/internal/ui/theme"
	"github.com/aronk11/correlux/internal/update"
)

// overlayKind identifies the modal currently on screen.
type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayPalette
	overlayContexts
	overlayNamespaces
	overlayResources
	// overlayPrompt asks for a value: the replica count of a workload, say.
	overlayPrompt
	// overlayConfirm is the last thing between a keystroke and a change to the
	// cluster.
	overlayConfirm
	overlayHelp
	// overlayFleetPicker chooses which clusters are in a fleet group, so the
	// fleet can be assembled on screen instead of in a text editor.
	overlayFleetPicker
	// overlayFleetNamespaces scopes the fleet to a few namespaces, across every
	// cluster in it.
	overlayFleetNamespaces
	// overlaySort chooses the column a table is ordered by. It lists the
	// headings on screen, so what somebody can read is what they can sort on —
	// the same rule the filter follows.
	overlaySort
	// overlaySplit chooses what a new pane shows.
	overlaySplit
	// overlayOperations lists what the controller behind an object can be
	// asked to do. Choosing a row leads to the confirmation, never past it.
	overlayOperations
)

// viewKind identifies the full-window view behind any overlay.
type viewKind int

const (
	// viewApplications is the dashboard Correlux opens on: what is deployed here
	// and what state it is in. It is the zero value because it is home.
	viewApplications viewKind = iota
	// viewApplication is one application and the objects it is made of.
	viewApplication
	// viewWhy is the explanation of why an application is unhealthy.
	viewWhy
	// viewObject is one object: what it is, what it is related to, and the
	// document the server holds for it.
	viewObject
	// viewLogs is the output of one or more containers.
	viewLogs
	// viewFleet is several clusters at once, read-only.
	viewFleet
	// viewFleetResource is one resource kind across those clusters.
	viewFleetResource
	// viewOverview is the session and connection summary.
	viewOverview
	// viewTable lists the objects of one resource kind.
	viewTable
	// viewUsage is where the pods are and what they use.
	viewUsage
	// viewActivity is the recent Kubernetes Event timeline for the active scope.
	viewActivity
)

// Options configures the application at start-up.
type Options struct {
	Config        config.Config
	Kubeconfig    *kubeconfig.Config
	Factory       *kubeclient.Factory
	Classifier    *kubeconfig.Classifier
	ContextName   string
	Namespace     string
	AllNamespaces bool
	// ConfigWarnings are non-fatal problems found while starting up; they are
	// shown once so the user knows their config was not fully honoured.
	ConfigWarnings []string
	// Env supplies environment lookups for capability detection.
	Env theme.Env
}

// Model is the root Bubble Tea model.
type Model struct {
	// pane is the pane that has the focus, or the one a message is being
	// handled for. Its fields are promoted, so m.view is that pane's view.
	*pane

	restorePending  *config.SavedInvestigation
	localReports    map[string]inspection.Report
	observations    map[string][]objectObservation
	snapshots       map[string]objectObservation
	forwards        map[int]*forwardSession
	forwardSequence int
	cfg             config.Config
	keys            KeyMap
	theme           *theme.Theme
	caps            theme.Capabilities
	kubeconfig      *kubeconfig.Config
	factory         *kubeclient.Factory
	classifier      *kubeconfig.Classifier

	// Session state: what the next keystroke will act on.
	contextName   string
	namespace     string
	allNamespaces bool

	// Remote state, each with an explicit lifecycle.
	cluster    async.Value[kubeclient.ClusterInfo]
	namespaces async.Value[kubeclient.NamespaceList]
	catalog    async.Value[*kubediscovery.Catalog]
	apps       async.Value[applicationList]
	// evidence is the extra context a diagnosis needs. It is loaded for the
	// scope the user is looking at, never for the whole cluster.
	evidence async.Value[application.Context]
	// permissions is what this account may do in the active scope, asked when
	// the session screen is opened.
	permissions async.Value[[]kubeclient.Permission]
	// usage is the rollup of where the pods are and what they use. The report
	// is computed when its inputs land rather than on every frame, and
	// usageLive keeps those inputs so a newer snapshot can be rolled up
	// against the same reading.
	usage     async.Value[usage.Report]
	usageLive usage.Live
	// updateCheck is whether there is a newer Correlux than this one. It is the
	// only remote value in here that is not a cluster's, and it carries the
	// same explicit lifecycle as the rest: a check that did not happen must
	// never read as "up to date".
	updateCheck async.Value[update.Release]

	// fleetDraft is the membership being edited in the picker, and
	// fleetDraftGroup the group it belongs to. It is held here rather than in
	// the selector because the list is rebuilt from the filter on every
	// keystroke: a tick stored in a row would not survive somebody typing.
	fleetDraft      map[string]bool
	fleetDraftGroup string
	// fleetNSDraft is the namespace scope being edited, held here for the same
	// reason: the rows are rebuilt from the filter on every keystroke.
	fleetNSDraft map[string]bool

	// The fleet overview. It is read-only and explicitly opted into: the
	// members are the contexts named in the configuration, plus whatever was
	// added for this session.
	fleetMembers     []fleet.Member
	fleetExtra       []string
	activeFleetGroup string
	fleetResults     <-chan fleet.Member
	fleetGeneration  uint64
	// fleetReadAt is when the fleet was last asked, for pacing its reload.
	fleetReadAt time.Time
	// pendingApplication and pendingObject are opened once the cluster they
	// belong to has loaded, which is how Enter in the fleet view lands on the
	// right screen in the right cluster.
	pendingApplication string
	pendingObject      objectRef

	// One resource kind across the fleet.
	fleetResource  kubediscovery.Resource
	fleetParts     []resources.Part
	fleetPartsChan <-chan resources.Part
	fleetTable     resources.Merged
	// fleetPending counts the list calls still out, and fleetClusters the
	// clusters they cover. A fleet scoped to namespaces makes several calls per
	// cluster, and a count of requests must never be printed as a count of
	// clusters.
	fleetPending  int
	fleetClusters int
	// findings are the diagnoses per application key, computed once per load
	// rather than on every frame: View must stay a cheap pure function.
	findings map[string][]diagnosis.Diagnosis
	// lastHealth is each application's health at the previous refresh, for
	// one cluster; recovered names the ones that went from broken to healthy
	// since, which Lux says out loud once. lastHealthWithEvidence says
	// whether that health was judged with evidence still believed.
	lastHealth             map[string]application.Health
	lastHealthContext      string
	lastHealthWithEvidence bool
	recovered              []string
	// now is the clock Lux's time-of-day lines read; nil means time.Now.
	now func() time.Time
	// greeted is set once Lux has said hello, and greeting holds the hello
	// while it is still on screen. cheerSeq is the message that was Lux's
	// latest cheer, so the face can tell it from news.
	greeted  bool
	greeting string
	cheerSeq uint64
	// executable is the binary an update would replace; empty means the
	// running one.
	executable string

	// The timed reload. It is off until the user turns it on, and it only ever
	// refetches what is on screen.
	autoRefresh     bool
	refreshEvery    time.Duration
	refreshSeq      uint64
	refreshFailures int

	// busySeq identifies the current burst of reloading, and busyShown says
	// whether the header is admitting to it.
	//
	// A manual refresh admits to it at once, because the user pressed a key
	// and an unacknowledged keystroke reads as a dropped one. A timed reload
	// waits out a grace period first: at a two-second interval, a header that
	// blinks on every tick of a cluster that answers in eighty milliseconds
	// reports nothing except that something is flashing.
	busySeq   uint64
	busyShown bool

	// In-flight markers, so a timed reload never stacks a second request on
	// top of one that has not answered yet.
	appsLoading     bool
	evidenceLoading bool
	// evidenceReadAt is when the evidence last came back, successfully or
	// not, which is what its freshness is measured from.
	evidenceReadAt time.Time
	// evidenceGoodAt is when it last came back successfully.
	evidenceGoodAt time.Time
	clusterLoading bool
	usageLoading   bool

	// In-flight work, cancelled when it becomes irrelevant.
	cancelCluster    context.CancelFunc
	cancelNamespaces context.CancelFunc
	cancelCatalog    context.CancelFunc
	cancelApps       context.CancelFunc
	cancelEvidence   context.CancelFunc
	cancelUsage      context.CancelFunc
	cancelFleet      context.CancelFunc

	// The panes on screen, in the order they are laid out. There is always at
	// least one, and panes[focus] is the one the keyboard is talking to.
	panes      []*pane
	focus      int
	nextPaneID int
	// tabs are the screenfuls of panes; the one at tabIndex is in front, and
	// its panes are the ones above.
	tabs     []*tab
	tabIndex int
	// paneTouched records that a pane other than the focused one handled
	// something, so what the palette offers is rebuilt for the one in front.
	paneTouched bool
	// split is which way the screen is divided; zoomed gives the focused pane
	// all of it for a while, and crowded says the terminal left no choice.
	split   layout.Split
	zoomed  bool
	crowded bool
	// fullBody is the body before it was divided, and rules the lines drawn
	// between panes that sit side by side.
	fullBody layout.Rect
	rules    []layout.Rect
	// driverID is the pane companions take their subject from; followKey is
	// the selection they were last told about and followSeq retires a
	// catch-up the selection has since moved on from.
	driverID  int
	followKey string
	followSeq uint64
	// pendingSplit is the direction the split picker is choosing content for.
	pendingSplit layout.Split
	splitPicker  *components.Selector

	// Geometry.
	screen        layout.Screen
	width, height int
	resize        *layout.Debouncer

	// Overlays.
	overlay  overlayKind
	registry *palette.Registry
	cmdPal   *components.Selector
	// The two overlays that guard a change to the cluster.
	pending      *pendingAction
	confirmInput components.Input
	promptInput  components.Input
	promptTitle  string
	promptRef    objectRef
	promptNote   string
	promptError  string
	// promptAccept turns the typed value into the next step, usually a
	// confirmation.
	promptAccept func(*Model, string) tea.Cmd
	// promptRefresh, when set, rewrites the note as the value is typed. Nil
	// means the replica prompt's own note.
	promptRefresh func(*Model)
	// promptKubectl marks the prompt as the kubectl one, which completes on
	// Tab, recalls with the arrows and lists candidates under the input.
	promptKubectl bool
	kubectl       kubectlPrompt

	// restartGen retires the answer to a restart's look-up. The document is
	// read before the confirmation is offered, and one that arrives for an
	// object nobody is pointing at any more must not open a gate.
	restartGen uint64
	// rollbackGen does the same for a rollback's look-up of the revisions.
	rollbackGen uint64
	// operationsGen does the same for the document an operations list is
	// built from.
	operationsGen uint64
	// operations is the list on screen while overlayOperations is open.
	operations       *operationsMenu
	operationsPicker *components.Selector

	// The document handed to the user's editor, and what it looked like before
	// they touched it.
	editPath      string
	editOriginal  string
	ctxPicker     *components.Selector
	fleetPicker   *components.Selector
	fleetNSPicker *components.Selector
	nsPicker      *components.Selector
	// nsChoice, when set, turns the namespace picker into a chooser for one
	// purpose: Enter hands the name to it instead of switching the scope.
	nsChoice   *namespaceChoice
	resPicker  *components.Selector
	sortPicker *components.Selector

	// Transient status message.
	message       string
	messageStatus theme.Status
	messageSeq    uint64

	// configPath is where the config file lives, whether or not it exists yet,
	// so help can tell the user where to put their keybindings.
	configPath string

	ready    bool
	quitting bool
}

// New builds the root model. It performs no I/O: the first Kubernetes call
// happens in Init, so the UI paints immediately even against a dead cluster.
//
//nolint:gocritic // hugeParam: this is called once, at start-up, by value on purpose
func New(opts Options) *Model {
	env := opts.Env
	if env == nil {
		env = theme.OSEnv
	}
	caps := theme.DetectCapabilities(env)
	keys, unknown := NewKeyMap(opts.Config.Keybindings)

	m := &Model{
		cfg:           opts.Config,
		keys:          keys,
		caps:          caps,
		theme:         theme.New(caps, opts.Config.Theme),
		kubeconfig:    opts.Kubeconfig,
		factory:       opts.Factory,
		classifier:    opts.Classifier,
		contextName:   opts.ContextName,
		namespace:     opts.Namespace,
		allNamespaces: opts.AllNamespaces,
		resize:        layout.NewDebouncer(layout.DefaultResizeDebounce),
		registry:      palette.NewRegistry(),
		pane:          newPane(0),
	}
	m.panes = []*pane{m.pane}
	m.tabs = []*tab{{panes: m.panes}}
	// The first group is the one the session opens on. When a top-level fleet
	// list is present that is the implicit "default", so a configuration that
	// predates named groups keeps opening exactly the clusters it always did.
	if groups := m.fleetGroups(); len(groups) > 0 {
		m.activeFleetGroup = groups[0].Name
	}

	// A malformed interval is reported by the caller as a config warning; the
	// UI keeps working on the default.
	m.refreshEvery, _ = opts.Config.Refresh.Interval()
	m.autoRefresh = opts.Config.Refresh.Auto

	m.configPath = opts.Config.SourcePath
	if m.configPath == "" {
		if path, err := config.Path(); err == nil {
			m.configPath = path
		}
	}

	if m.namespace == "" {
		if kctx, ok := m.kubeconfig.Context(m.contextName); ok {
			m.namespace = kctx.Namespace
		}
	}

	m.confirmInput = newInput("")
	m.promptInput = newInput("")

	m.cmdPal = components.NewSelector("Command", "Type a command…", m.filterCommands)
	m.cmdPal.EmptyMessage = "No command matches."
	m.cmdPal.Footer = "Enter run   Esc cancel"

	m.ctxPicker = components.NewSelector("Clusters", "Filter clusters…", m.filterContexts)
	m.ctxPicker.EmptyMessage = "No context matches."
	m.ctxPicker.Footer = "Enter switch   Esc cancel"

	m.fleetPicker = components.NewSelector("Clusters in the fleet", "Filter clusters…", m.filterFleetPicker)
	m.fleetPicker.EmptyMessage = "No context matches."
	m.fleetPicker.Multi = true

	m.fleetNSPicker = components.NewSelector(
		"Namespaces in the fleet", "Filter namespaces…", m.filterFleetNamespaces)
	m.fleetNSPicker.EmptyMessage = "No namespace matches."
	m.fleetNSPicker.Multi = true

	m.nsPicker = components.NewSelector("Namespaces", "Filter namespaces…", m.filterNamespaces)
	m.nsPicker.Footer = "Enter switch   Esc cancel"

	m.resPicker = components.NewSelector("Resources", "Filter resource kinds…", m.filterResources)
	m.sortPicker = components.NewSelector("Sort by", "Filter columns…", m.filterSortColumns)
	m.splitPicker = components.NewSelector("Open beside", "Filter…", m.filterSplitChoices)
	m.splitPicker.EmptyMessage = "Nothing matches."
	m.operationsPicker = components.NewSelector("Operations", "Filter operations…", m.filterOperations)
	m.operationsPicker.EmptyMessage = "No operation matches."
	m.resPicker.EmptyMessage = "No resource kind matches."
	m.resPicker.Footer = "Enter open   Esc cancel"

	warnings := opts.ConfigWarnings
	for _, action := range unknown {
		warnings = append(warnings, "unknown keybinding action in config: "+action)
	}
	if len(warnings) > 0 {
		m.message = warnings[0]
		m.messageStatus = theme.StatusWarning
	}

	m.rebuildCommands()
	return m
}

// Init starts the first round of work: measure the terminal, learn its
// background colour, and probe the cluster.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		tea.RequestBackgroundColor,
		// Ask to be told when the system switches between light and dark
		// (mode 2031); terminals that do not know it ignore the request.
		tea.Raw(xansi.SetModeLightDark),
		m.probeCluster(),
		m.loadNamespaces(),
		m.loadCatalog(),
		m.loadApplications(),
		expireMessage(m.messageSeq, 8*time.Second),
	}
	// Last, and never waited for: whether Correlux itself is out of date is the
	// least urgent thing on this screen.
	if cmd := m.checkForUpdate(false); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.autoRefresh {
		cmds = append(cmds, scheduleAutoRefresh(m.refreshSeq, m.refreshEvery))
	}
	return tea.Batch(cmds...)
}

// Context reports the active kubeconfig context.
func (m *Model) Context() string { return m.contextName }

// Namespace reports the active namespace scope.
func (m *Model) Namespace() string { return m.namespace }

// currentContext returns the kubeconfig entry for the active context.
func (m *Model) currentContext() kubeconfig.Context {
	kctx, _ := m.kubeconfig.Context(m.contextName)
	return kctx
}

// scopeLabel renders the active scope for the header.
func (m *Model) scopeLabel() string {
	if m.allNamespaces {
		return "all namespaces"
	}
	if m.namespace == "" {
		return "default"
	}
	return m.namespace
}

// version renders the build version for the header.
func (m *Model) version() string { return buildinfo.Get().Version }

// saveViewportState persists the current viewport position so it can be restored
// when returning to this view later.
func (m *Model) saveViewportState(view viewKind) {
	switch view {
	case viewApplications:
		m.savedViewports[view] = m.appPort
	case viewApplication:
		m.savedViewports[view] = m.detailPort
	case viewWhy:
		m.savedViewports[view] = m.whyPort
	case viewObject:
		m.savedViewports[view] = m.objectPort
	case viewLogs:
		m.savedViewports[view] = m.logPort
	case viewFleet:
		m.savedViewports[view] = m.fleetPort
	case viewFleetResource:
		m.savedViewports[view] = m.fleetTablePort
	case viewOverview:
		m.savedViewports[view] = m.helpPort
	case viewTable:
		m.savedViewports[view] = m.tablePort
	case viewUsage:
		m.savedViewports[view] = m.usagePort
	case viewActivity:
		m.savedViewports[view] = m.activityPort
	}
}

// restoreViewportState restores the previously saved viewport position for a view,
// allowing users to land where they left off.
func (m *Model) restoreViewportState(view viewKind) {
	saved, ok := m.savedViewports[view]
	if !ok {
		return
	}
	switch view {
	case viewApplications:
		m.appPort = saved
	case viewApplication:
		m.detailPort = saved
	case viewWhy:
		m.whyPort = saved
	case viewObject:
		m.objectPort = saved
	case viewLogs:
		m.logPort = saved
	case viewFleet:
		m.fleetPort = saved
	case viewFleetResource:
		m.fleetTablePort = saved
	case viewOverview:
		m.helpPort = saved
	case viewTable:
		m.tablePort = saved
	case viewUsage:
		m.usagePort = saved
	case viewActivity:
		m.activityPort = saved
	}
}

// OpenResourceForTest opens a resource kind by its kubectl-style name. It
// exists so integration tests can drive the application the way a user does,
// without exporting the whole action surface.
func (m *Model) OpenResourceForTest(name string) tea.Cmd { return m.openResource(name) }

// SwitchNamespaceForTest changes the active scope from an integration test.
func (m *Model) SwitchNamespaceForTest(namespace string) tea.Cmd { return m.switchNamespace(namespace) }

// ShowSessionForTest switches to the session and connection view.
func (m *Model) ShowSessionForTest() tea.Cmd { return m.backToOverview() }

// OpenApplicationForTest opens one application's detail view by name.
func (m *Model) OpenApplicationForTest(name string) tea.Cmd { return m.openApplication(name) }

// OpenObjectForTest opens one object by kind and name.
func (m *Model) OpenObjectForTest(kind, name, namespace string) tea.Cmd {
	return m.openObject(objectRef{Kind: kind, Name: name, Namespace: namespace})
}

// PressForTest delivers one keystroke, so an integration test can drive
// Correlux the way a user does rather than through a back door.
func (m *Model) PressForTest(keystroke string) tea.Cmd {
	_, cmd := m.Update(keyPress(keystroke))
	return cmd
}

// OpenFleetForTest opens the fleet overview over the given contexts.
func (m *Model) OpenFleetForTest(contexts ...string) tea.Cmd {
	m.cfg.Fleet = contexts
	return m.openFleet()
}

// ScopeFleetForTest narrows the fleet to a few namespaces, the way the picker
// does, so an integration test can check what the clusters are actually asked.
func (m *Model) ScopeFleetForTest(namespaces ...string) {
	m.cfg.FleetNamespaces = namespaces
}

// BrowseAcrossFleetForTest lists one kind across every cluster in the fleet.
func (m *Model) BrowseAcrossFleetForTest(name string) tea.Cmd {
	return m.openFleetResourceByName(name)
}

// OpenUsageForTest opens the resource-usage view.
func (m *Model) OpenUsageForTest() tea.Cmd { return m.openUsage() }

// OpenLogsForTest reads the logs of one object.
func (m *Model) OpenLogsForTest(kind, name, namespace string) tea.Cmd {
	m.objectTarget = objectRef{Kind: kind, Name: name, Namespace: namespace}
	m.view = viewObject
	return m.openLogs()
}

// ShowYAMLForTest switches the object view to the server's document.
func (m *Model) ShowYAMLForTest() { m.toggleObjectYAML() }

// ExplainForTest opens the WHY view for the named application.
func (m *Model) ExplainForTest(name string) tea.Cmd {
	if cmd := m.openApplication(name); cmd != nil {
		return tea.Batch(cmd, m.explain())
	}
	return m.explain()
}
