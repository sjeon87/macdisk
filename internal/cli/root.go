package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/snapshots"
	"github.com/jeon/macdisk/internal/support"
	"github.com/jeon/macdisk/internal/tui"
)

// Version is the application version string.
const Version = "0.1.0"

// AppDeps provides injectable dependencies for CLI commands and tests.
type AppDeps struct {
	HomeDir   string
	Deleter   *fsutil.SafeDeleter
	AppConfig *apps.Config
	// DevResolver finds developer tool executables for the devtools command.
	DevResolver *devtools.Resolver
	// ActiveCheck reports active processes and browser locks.
	ActiveCheck fsutil.ActiveChecker
	// SnapshotRunner inspects and thins local APFS snapshots.
	SnapshotRunner snapshots.Runner
	// SupportOpts overrides support notice checks in tests. Nil uses default checks.
	SupportOpts *support.Options
	Stdout      io.Writer
	Stderr      io.Writer
	Stdin       io.Reader
}

func defaultDeps(d AppDeps) AppDeps {
	if d.HomeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			d.HomeDir = h
		}
	}
	if d.Deleter == nil {
		d.Deleter = fsutil.NewSafeDeleter(fsutil.MacBackend{}, d.HomeDir, fsutil.DefaultHistoryPath(d.HomeDir))
	}
	if d.AppConfig == nil {
		cfg := apps.DefaultConfig(d.HomeDir)
		d.AppConfig = &cfg
	}
	if d.DevResolver == nil {
		r := devtools.NewResolver(d.HomeDir)
		d.DevResolver = &r
	}
	if d.ActiveCheck == nil {
		d.ActiveCheck = fsutil.NewProcessActiveChecker()
	}
	if d.SnapshotRunner == nil {
		d.SnapshotRunner = snapshots.MacRunner{}
	}
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	if d.Stdin == nil {
		d.Stdin = os.Stdin
	}
	return d
}

// Execute runs the root CLI command with default system dependencies.
func Execute() error {
	return NewRootCmd(AppDeps{}).Execute()
}

// NewRootCmd constructs the root macdisk Cobra command tree.
func NewRootCmd(rawDeps AppDeps) *cobra.Command {
	deps := defaultDeps(rawDeps)

	var tabName string
	var useApparent bool
	var oneFileSystem bool

	rootCmd := &cobra.Command{
		Use:           "macdisk [path]",
		Short:         "Analyze and clean macOS disk space in the terminal",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tab, ok := tui.ParseTab(tabName)
			if !ok {
				return fmt.Errorf("unknown tab %q: use explorer, caches, large, dupes, apps, agents, devtools, projects, or installers", tabName)
			}
			targetPath := deps.HomeDir
			if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
				targetPath = args[0]
			}
			return tui.Run(tui.Config{
				RootPath:      targetPath,
				HomeDir:       deps.HomeDir,
				InitialTab:    tab,
				UseApparent:   useApparent,
				OneFileSystem: oneFileSystem,
				Deleter:       deps.Deleter,
				AppConfig:     *deps.AppConfig,
				DevResolver:    deps.DevResolver,
				ActiveCheck:    deps.ActiveCheck,
				SnapshotRunner: deps.SnapshotRunner,
			})
		},
	}

	rootCmd.SetOut(deps.Stdout)
	rootCmd.SetErr(deps.Stderr)
	rootCmd.SetIn(deps.Stdin)

	rootCmd.Flags().StringVar(&tabName, "tab", "explorer", "Initial tab: explorer, caches, large, dupes, apps, agents, devtools, projects, or installers")
	rootCmd.Flags().BoolVar(&useApparent, "apparent", false, "Show apparent file sizes instead of allocated disk blocks")
	rootCmd.Flags().BoolVar(&oneFileSystem, "one-file-system", false, "Stay on the root filesystem when scanning")

	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print version and platform details",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := fmt.Fprintf(deps.Stdout, "macdisk %s (%s, %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
			return err
		},
	}

	rootCmd.AddCommand(
		versionCmd,
		newScanCmd(deps),
		newCachesCmd(deps),
		newLargeCmd(deps),
		newDupesCmd(deps),
		newAppsCmd(deps),
		newAgentsCmd(deps),
		newDevtoolsCmd(deps),
		newProjectsCmd(deps),
		newInstallersCmd(deps),
		newModelsCmd(deps),
		newSnapshotsCmd(deps),
		newTrashCmd(deps),
	)

	return rootCmd
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func confirmPrompt(in io.Reader, out io.Writer, prompt string) (bool, error) {
	if _, err := fmt.Fprintf(out, "%s [y/N]: ", prompt); err != nil {
		return false, err
	}
	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, nil
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}

func maybePrintCLISupport(deps AppDeps, freedBytes int64, dryRun, asJSON bool) {
	if dryRun || asJSON || freedBytes <= 0 {
		return
	}
	opts := support.Options{HomeDir: deps.HomeDir}
	if deps.SupportOpts != nil {
		opts = *deps.SupportOpts
		if opts.HomeDir == "" {
			opts.HomeDir = deps.HomeDir
		}
	}
	_, _ = support.MaybePrintCLISummary(deps.Stderr, freedBytes, opts)
}
