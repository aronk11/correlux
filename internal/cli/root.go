// Package cli wires Correlux's command line: flag parsing, kubeconfig discovery
// and process lifecycle. It owns everything that must happen before the TUI
// takes over the terminal, and nothing that happens afterwards.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"

	"github.com/aronk11/correlux/internal/buildinfo"
	"github.com/aronk11/correlux/internal/config"
	kubeclient "github.com/aronk11/correlux/internal/kube/client"
	"github.com/aronk11/correlux/internal/kube/kubeconfig"
	"github.com/aronk11/correlux/internal/ui/app"
	"github.com/aronk11/correlux/internal/ui/theme"
	"github.com/aronk11/correlux/internal/update"
)

type globalFlags struct {
	kubeconfig    string
	contextName   string
	namespace     string
	allNamespaces bool
	configPath    string
	airGapped     bool
	readOnly      bool
}

// Execute runs Correlux and returns the process exit code.
func Execute() int {
	silenceClientLogs()

	var flags globalFlags
	root := &cobra.Command{
		Use:   "correlux",
		Short: "A terminal Kubernetes operations UI that shows what matters",
		Long: "Correlux is a terminal-native Kubernetes operations UI.\n\n" +
			"It runs against your existing kubeconfig; there is no server, agent or CRD to install.",
		Example: `  correlux                     open the current kubeconfig context
  correlux --context prod-eu   another cluster
  correlux -n payments         one namespace
  correlux --read-only         look, and refuse every change
  correlux doctor              check kubeconfig, access and terminal`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return run(cmd.Context(), flags)
		},
	}

	root.PersistentFlags().StringVar(&flags.kubeconfig, "kubeconfig", "",
		"path to the kubeconfig file (defaults to $KUBECONFIG, then ~/.kube/config)")
	root.PersistentFlags().StringVar(&flags.contextName, "context", "",
		"kubeconfig context to start in")
	root.PersistentFlags().StringVarP(&flags.namespace, "namespace", "n", "",
		"namespace to start in")
	root.PersistentFlags().BoolVarP(&flags.allNamespaces, "all-namespaces", "A", false,
		"start scoped to all namespaces")
	root.PersistentFlags().StringVar(&flags.configPath, "config", "",
		"path to the Correlux config file")
	root.PersistentFlags().BoolVar(&flags.airGapped, "air-gapped", false,
		"disable all release checks and require explicit troubleshooting images")
	root.PersistentFlags().BoolVar(&flags.readOnly, "read-only", false,
		"refuse every change to every cluster, and every shell, debug container and port-forward")
	// Context names come from the kubeconfig on disk: completing them opens no
	// connection, so pressing Tab never authenticates against anything.
	_ = root.RegisterFlagCompletionFunc("context", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		kc, err := kubeconfig.Load(kubeconfig.LoadOptions{ExplicitPath: flags.kubeconfig})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return kc.Names(), cobra.ShellCompDirectiveNoFileComp
	})

	root.AddCommand(newVersionCommand())
	root.AddCommand(newDoctorCommand(&flags))
	root.AddCommand(newUpdateCommand(&flags))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := root.ExecuteContext(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return 130
		}
		fmt.Fprintln(os.Stderr, "correlux: "+err.Error())
		var failed *startupError
		if errors.As(err, &failed) && failed.hint != "" {
			fmt.Fprintln(os.Stderr, "  "+failed.hint)
		} else if hint := usageHint(err); hint != "" {
			fmt.Fprintln(os.Stderr, "  "+hint)
		}
		return 1
	}
	return 0
}

// startup is the resolved state Correlux needs before drawing anything.
type startup struct {
	cfg        config.Config
	kubeconfig *kubeconfig.Config
	factory    *kubeclient.Factory
	classifier *kubeconfig.Classifier
	context    string
	warnings   []string
}

// prepare loads configuration and the kubeconfig. It performs no network I/O,
// so Correlux starts instantly even when the cluster is unreachable — the
// connection state is then shown inside the UI rather than as a startup crash.
func prepare(flags globalFlags) (*startup, error) {
	warnings := make([]string, 0, 2)

	cfg, err := loadConfig(flags.configPath)
	if err != nil {
		// Never fall back to online defaults when a requested policy could
		// not be read. A missing file still yields defaults without error.
		return nil, configError(err, flags.configPath)
	}
	warnings = append(warnings, cfg.Warnings...)
	cfg.AirGapped = cfg.AirGapped || flags.airGapped
	cfg.Safety.ReadOnly = cfg.Safety.ReadOnly || flags.readOnly

	if _, intervalErr := cfg.Refresh.Interval(); intervalErr != nil {
		warnings = append(warnings, intervalErr.Error())
	}

	classifier, patternErrs := kubeconfig.NewClassifier(
		cfg.Safety.ProductionPatterns, cfg.Safety.ProductionContexts)
	for _, e := range patternErrs {
		warnings = append(warnings, "invalid production pattern: "+e.Error())
	}

	kc, err := kubeconfig.Load(kubeconfig.LoadOptions{
		ExplicitPath: flags.kubeconfig,
		Classifier:   classifier,
	})
	if err != nil {
		return nil, kubeconfigError(err)
	}

	contextName, err := kc.ResolveStartContext(flags.contextName, cfg.Startup.Context)
	if err != nil {
		return nil, contextError(err)
	}

	return &startup{
		cfg:        cfg,
		kubeconfig: kc,
		factory:    kubeclient.New(kc.Raw(), kc.LoadingRules(), kubeclient.Options{ReadOnly: readOnlyContexts(cfg.Safety, classifier)}),
		classifier: classifier,
		context:    contextName,
		warnings:   warnings,
	}, nil
}

// readOnlyContexts answers, for the client factory, which contexts refuse
// every write. It classifies with the same classifier and the same three names
// the header's PROD badge comes from, so the context that reads PROD is the
// one that is locked — including one that appeared in a reloaded kubeconfig.
func readOnlyContexts(safety config.Safety, classifier *kubeconfig.Classifier) func(kubeclient.Identity) bool {
	return func(id kubeclient.Identity) bool {
		production := classifier.IsProduction(id.Context, id.Cluster, id.Server)
		_, readOnly := safety.ReadOnlyIn(id.Context, production)
		return readOnly
	}
}

func loadConfig(explicit string) (config.Config, error) {
	if explicit != "" {
		return config.Load(explicit)
	}
	return config.LoadDefault()
}

func run(ctx context.Context, flags globalFlags) error {
	s, err := prepare(flags)
	if err != nil {
		return err
	}

	namespace := flags.namespace
	if namespace == "" {
		namespace = s.cfg.Startup.Namespace
	}

	model := app.New(app.Options{
		Config:         s.cfg,
		Kubeconfig:     s.kubeconfig,
		Factory:        s.factory,
		Classifier:     s.classifier,
		ContextName:    s.context,
		Namespace:      namespace,
		AllNamespaces:  flags.allNamespaces,
		ConfigWarnings: s.warnings,
	})

	defer model.Close()
	program := tea.NewProgram(model, tea.WithContext(ctx))
	if isTerminal(os.Stdout) {
		// Stop the light/dark notifications the TUI asked for, however it
		// ends; a shell left with them on prints them as stray characters.
		defer fmt.Fprint(os.Stdout, ansi.ResetModeLightDark)
	}
	if _, err := program.Run(); err != nil {
		if errors.Is(err, tea.ErrInterrupted) || errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	if isTerminal(os.Stdout) {
		glyphs := theme.GlyphsFor(theme.DetectUnicode(theme.OSEnv))
		fmt.Fprintln(os.Stdout, signOff(time.Now(), &glyphs))
	}
	return nil
}

// signOff is Lux's one line after the screen is handed back: plain text, no
// colour, and only to a terminal, so nothing piped or scripted ever sees it.
func signOff(t time.Time, g *theme.Glyphs) string {
	if h := t.Hour(); h >= 22 || h < 6 {
		return g.OwlSleepy + " Lux keeps watch. Sleep well."
	}
	return g.Owl + " Lux keeps watch. See you soon."
}

// knownNewerRelease reports a newer version if the last background check found
// one. It reads the cache and nothing else.
func knownNewerRelease(current string) string {
	dir, err := config.Dir()
	if err != nil {
		return ""
	}
	release, err := update.Load(update.CachePath(dir))
	if err != nil || !update.Newer(current, release.Version) {
		return ""
	}
	if release.URL != "" {
		return release.Version + " is available — " + release.URL
	}
	return release.Version + " is available"
}

func newVersionCommand() *cobra.Command {
	var short bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := buildinfo.Get()
			if short {
				fmt.Fprintln(cmd.OutOrStdout(), info.Version)
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), info.String())
			fmt.Fprintln(cmd.OutOrStdout(), "  go:     "+info.GoVersion)
			if info.Date != "" {
				fmt.Fprintln(cmd.OutOrStdout(), "  built:  "+info.Date)
			}
			// Whatever the last check learned, and never a check of its own:
			// `correlux version` is run by scripts, and a command that reaches
			// for the network is a command that hangs behind a firewall.
			if newer := knownNewerRelease(info.Version); newer != "" {
				fmt.Fprintln(cmd.OutOrStdout(), "  update: "+newer)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&short, "short", false, "print only the version number")
	return cmd
}
