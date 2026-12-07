package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeon/macdisk/internal/agents"
	"github.com/jeon/macdisk/internal/apps"
	"github.com/jeon/macdisk/internal/caches"
	"github.com/jeon/macdisk/internal/devtools"
	"github.com/jeon/macdisk/internal/dupes"
	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
	"github.com/jeon/macdisk/internal/installers"
	"github.com/jeon/macdisk/internal/models"
	"github.com/jeon/macdisk/internal/projects"
	"github.com/jeon/macdisk/internal/scanner"
	"github.com/jeon/macdisk/internal/snapshots"
	"github.com/jeon/macdisk/internal/support"
)

// Config configures the interactive terminal user interface.
type Config struct {
	RootPath        string
	HomeDir         string
	VolumePath      string
	InitialTab      Tab
	UseApparent     bool
	OneFileSystem   bool
	Deleter         *fsutil.SafeDeleter
	AppConfig       apps.Config
	DisableAutoScan bool
	// DevResolver finds developer tool executables. Nil means the default resolver.
	DevResolver *devtools.Resolver
	// ActiveCheck reports active processes and browser locks. Nil uses ProcessActiveChecker.
	ActiveCheck fsutil.ActiveChecker
	// SnapshotRunner inspects and thins local APFS snapshots. Nil uses MacRunner.
	SnapshotRunner snapshots.Runner
	// OpenURL opens a web URL in the browser. Nil uses macOS open.
	OpenURL func(string) error
	// PostExitWriter receives the optional post-exit support summary. Nil uses os.Stdout.
	PostExitWriter io.Writer
}

type volumeInfoMsg struct {
	Stats fsutil.VolumeStats
	Err   error
}

type explorerScanDoneMsg struct {
	Result *scanner.ScanResult
	Err    error
	Gen    int
}

type cachesScanDoneMsg struct {
	Targets []caches.CacheTarget
	Err     error
	Gen     int
}

type largeScanDoneMsg struct {
	Result *scanner.ScanResult
	Err    error
	Gen    int
}

type dupesScanDoneMsg struct {
	Result *dupes.Result
	Err    error
	Gen    int
}

type appsScanDoneMsg struct {
	Result *apps.ScanResult
	Err    error
	Gen    int
}

type agentsScanDoneMsg struct {
	Result *agents.ScanResult
	Err    error
	Gen    int
}

type modelsScanDoneMsg struct {
	Result *models.ScanResult
	Err    error
	Gen    int
}

type snapshotsScanDoneMsg struct {
	Result *snapshots.ScanResult
	Err    error
	Gen    int
}

type snapshotsThinDoneMsg struct {
	Report snapshots.ThinReport
	Err    error
}

type projectsScanDoneMsg struct {
	Result *projects.ScanResult
	Err    error
	Gen    int
}

type installersScanDoneMsg struct {
	Result *installers.ScanResult
	Err    error
	Gen    int
}

type deleteDoneMsg struct {
	ActionTag  string
	Mode       fsutil.DeleteMode
	Succeeded  []DeleteTarget
	Failed     int
	FreedBytes int64
	ErrMsg     string
}

type revealDoneMsg struct {
	Path string
	Err  error
}

type openURLDoneMsg struct {
	URL string
	Err error
}

type scanTickMsg struct{}

type scanProgressTracker struct {
	mu sync.Mutex
	p  scanner.Progress
}

func (s *scanProgressTracker) Set(p scanner.Progress) {
	s.mu.Lock()
	s.p = p
	s.mu.Unlock()
}

func (s *scanProgressTracker) Get() scanner.Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.p
}

type dupesProgressTracker struct {
	mu sync.Mutex
	p  dupes.Progress
}

func (d *dupesProgressTracker) Set(p dupes.Progress) {
	d.mu.Lock()
	d.p = p
	d.mu.Unlock()
}

func (d *dupesProgressTracker) Get() dupes.Progress {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.p
}

type deleteProgress struct {
	Mode        fsutil.DeleteMode
	Total       int
	Completed   int
	Failed      int
	FreedBytes  int64
	CurrentPath string
}

type deleteProgressTracker struct {
	mu sync.Mutex
	p  deleteProgress
}

func (d *deleteProgressTracker) Set(p deleteProgress) {
	d.mu.Lock()
	d.p = p
	d.mu.Unlock()
}

func (d *deleteProgressTracker) Get() deleteProgress {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.p
}

type devtoolsProgressTracker struct {
	mu sync.Mutex
	p  devtools.Progress
}

func (d *devtoolsProgressTracker) Set(p devtools.Progress) {
	d.mu.Lock()
	d.p = p
	d.mu.Unlock()
}

func (d *devtoolsProgressTracker) Get() devtools.Progress {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.p
}

// Model is the root Bubble Tea model for macdisk.
type Model struct {
	cfg         Config
	activeTab   Tab
	width       int
	height      int
	showHelp    bool
	modal       ConfirmModal
	deleting    bool
	deleteState deleteProgress
	volume      fsutil.VolumeStats
	hasVolume   bool
	spinner     spinner.Model
	toast       string
	toastIsErr  bool
	toastUntil  time.Time

	sharedTree *scanner.Node
	explorer   explorerModel
	caches     cachesModel
	large      largeModel
	dupes      dupesModel
	apps       appsModel
	agents     agentsModel
	devtools   devtoolsModel
	projects   projectsModel
	installers installersModel

	scanTracker   *scanProgressTracker
	dupesTracker  *dupesProgressTracker
	deleteTracker *deleteProgressTracker
	devTracker    *devtoolsProgressTracker
	cancels           map[string]context.CancelFunc
	gens              map[string]int
	sessionFreedBytes int64
	supportOpened     bool
}

// NewModel creates a root Model from cfg.
func NewModel(cfg Config) Model {
	if cfg.HomeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			cfg.HomeDir = h
		}
	}
	if cfg.RootPath == "" {
		cfg.RootPath = cfg.HomeDir
	}
	if cfg.RootPath == "" {
		cfg.RootPath = "/"
	}
	if cfg.VolumePath == "" {
		cfg.VolumePath = "/"
	}
	if cfg.Deleter == nil {
		cfg.Deleter = fsutil.NewSafeDeleter(fsutil.MacBackend{}, cfg.HomeDir, fsutil.DefaultHistoryPath(cfg.HomeDir))
	}
	if len(cfg.AppConfig.AppDirs) == 0 && cfg.AppConfig.HomeDir == "" {
		cfg.AppConfig = apps.DefaultConfig(cfg.HomeDir)
	}
	if cfg.DevResolver == nil {
		r := devtools.NewResolver(cfg.HomeDir)
		cfg.DevResolver = &r
	}
	if cfg.ActiveCheck == nil {
		cfg.ActiveCheck = fsutil.NewProcessActiveChecker()
	}
	if cfg.SnapshotRunner == nil {
		cfg.SnapshotRunner = snapshots.MacRunner{}
	}

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(colorPrimary)

	return Model{
		cfg:           cfg,
		activeTab:     cfg.InitialTab,
		modal:         NewConfirmModal(),
		spinner:       sp,
		explorer:      newExplorerModel(cfg.UseApparent),
		caches:        newCachesModel(),
		large:         newLargeModel(cfg.UseApparent),
		dupes:         newDupesModel(),
		apps:          newAppsModel(),
		agents:        newAgentsModel(),
		devtools:      newDevtoolsModel(),
		projects:      newProjectsModel(),
		installers:    newInstallersModel(),
		scanTracker:   &scanProgressTracker{},
		dupesTracker:  &dupesProgressTracker{},
		deleteTracker: &deleteProgressTracker{},
		devTracker:    &devtoolsProgressTracker{},
		cancels:       make(map[string]context.CancelFunc),
		gens:          make(map[string]int),
	}
}

// Run starts the interactive Bubble Tea program on the alternate screen.
func Run(cfg Config) error {
	m := NewModel(cfg)
	p := tea.NewProgram(m, tea.WithAltScreen())
	finalModel, err := p.Run()
	if err != nil {
		return err
	}
	if fm, ok := finalModel.(Model); ok {
		fm.printPostExitSummary()
	}
	return nil
}

func (m Model) printPostExitSummary() {
	if m.supportOpened || m.sessionFreedBytes <= 0 {
		return
	}
	out := m.cfg.PostExitWriter
	if out == nil {
		out = os.Stdout
	}
	_, _ = support.MaybePrintTUISummary(out, m.sessionFreedBytes, support.Options{
		HomeDir: m.cfg.HomeDir,
	})
}

// Init starts initial volume lookup and initial tab scan.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.spinner.Tick,
		fetchVolumeCmd(m.cfg.VolumePath, m.cfg.SnapshotRunner),
	}
	if !m.cfg.DisableAutoScan {
		if cmd := m.ensureTabLoaded(m.activeTab); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// Update handles terminal resize, input keys, scan results, and modal confirmation.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case scanTickMsg:
		if m.explorer.scanning {
			m.explorer.progress = m.scanTracker.Get()
		}
		if m.dupes.scanning {
			m.dupes.progress = m.dupesTracker.Get()
		}
		if m.deleting {
			m.deleteState = m.deleteTracker.Get()
		}
		if m.devtools.phase == devPhaseRunning {
			m.devtools.progress = m.devTracker.Get()
		}
		if m.anyScanning() || m.deleting || m.devtools.phase == devPhaseRunning {
			return m, scanProgressTickCmd()
		}
		return m, nil

	case volumeInfoMsg:
		if msg.Err == nil {
			m.volume = msg.Stats
			m.hasVolume = true
		}
		return m, nil

	case explorerScanDoneMsg:
		if msg.Gen != m.gens["explorer"] {
			return m, nil
		}
		if msg.Err != nil {
			m.explorer.scanning = false
			m.explorer.scanErr = msg.Err.Error()
			return m, nil
		}
		m.explorer.setTree(msg.Result)
		if msg.Result != nil && msg.Result.Root != nil {
			m.sharedTree = msg.Result.Root
			if msg.Result.PermissionErrors > 0 {
				m.setToast(fmt.Sprintf("Skipped %d restricted folders. Grant Full Disk Access if needed.", msg.Result.PermissionErrors), false)
			}
		}
		return m, nil

	case cachesScanDoneMsg:
		if msg.Gen != m.gens["caches"] {
			return m, nil
		}
		m.caches.setTargets(msg.Targets, msg.Err)
		if msg.Err == nil {
			m.devtools.setCacheSizes(msg.Targets)
		}
		return m, nil

	case largeScanDoneMsg:
		if msg.Gen != m.gens["large"] {
			return m, nil
		}
		m.large.scanning = false
		if msg.Err != nil {
			m.large.scanErr = msg.Err.Error()
			return m, nil
		}
		if msg.Result != nil && msg.Result.Root != nil {
			m.sharedTree = msg.Result.Root
			if m.explorer.root == nil {
				m.explorer.setTree(msg.Result)
			}
			m.large.rebuildFromTree(m.sharedTree)
		}
		return m, nil

	case dupesScanDoneMsg:
		if msg.Gen != m.gens["dupes"] {
			return m, nil
		}
		m.dupes.setResult(msg.Result, msg.Err)
		return m, nil

	case appsScanDoneMsg:
		if msg.Gen != m.gens["apps"] {
			return m, nil
		}
		m.apps.setResult(msg.Result, msg.Err)
		if msg.Err == nil && msg.Result != nil && msg.Result.PermissionErrors > 0 {
			m.setToast(fmt.Sprintf("Skipped %d restricted locations. Grant Full Disk Access if needed.", msg.Result.PermissionErrors), false)
		}
		return m, nil

	case agentsScanDoneMsg:
		if msg.Gen != m.gens["agents"] {
			return m, nil
		}
		m.agents.setResult(msg.Result, msg.Err)
		return m, nil

	case modelsScanDoneMsg:
		if msg.Gen != m.gens["models"] {
			return m, nil
		}
		m.agents.setModelResult(msg.Result, msg.Err)
		return m, nil

	case snapshotsScanDoneMsg:
		if msg.Gen != m.gens["snapshots"] {
			return m, nil
		}
		m.caches.setSnapshotResult(msg.Result, msg.Err)
		return m, nil

	case snapshotsThinDoneMsg:
		m.caches.thinning = false
		if msg.Err != nil {
			m.setToast("Snapshot thinning failed: "+msg.Err.Error(), true)
			return m, nil
		}
		if msg.Report.FreedApproxBytes > 0 {
			m.sessionFreedBytes += int64(msg.Report.FreedApproxBytes)
		}
		m.setToast(fmt.Sprintf("Thinned %d Time Machine snapshots (available: %s -> %s).",
			len(msg.Report.ThinnedSnapshots),
			format.FormatBytes(int64(msg.Report.Before.AvailBytes)),
			format.FormatBytes(int64(msg.Report.After.AvailBytes)),
		), false)
		return m, m.withVolumeRefresh(m.startSnapshotsScan())

	case projectsScanDoneMsg:
		if msg.Gen != m.gens["projects"] {
			return m, nil
		}
		m.projects.setResult(msg.Result, msg.Err)
		return m, nil

	case installersScanDoneMsg:
		if msg.Gen != m.gens["installers"] {
			return m, nil
		}
		m.installers.setResult(msg.Result, msg.Err)
		return m, nil

	case deleteDoneMsg:
		m.deleting = false
		return m, m.handleDeleteDone(msg)

	case devtoolsDoneMsg:
		return m, m.handleDevtoolsDone(msg)

	case revealDoneMsg:
		if msg.Err != nil {
			m.setToast("Open in Finder failed: "+msg.Err.Error(), true)
		} else {
			m.setToast("Revealed in Finder: "+filepath.Base(msg.Path), false)
		}
		return m, nil

	case openURLDoneMsg:
		if msg.Err != nil {
			m.setToast("Open support link failed: "+msg.Err.Error(), true)
		} else {
			m.supportOpened = true
			m.setToast("Opened "+msg.URL, false)
		}
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.cancelAll()
			return m, tea.Quit
		}

		if m.deleting {
			return m, nil
		}

		if m.modal.Active {
			confirmed, canceled, cmd := m.modal.Update(msg)
			if confirmed {
				mode := m.modal.Mode
				tag := m.modal.ActionTag
				items := append([]DeleteTarget(nil), m.modal.Items...)
				m.modal.Close()
				m.deleting = true
				initState := deleteProgress{
					Mode:  mode,
					Total: len(items),
				}
				if len(items) > 0 {
					initState.CurrentPath = items[0].Path
				}
				m.deleteState = initState
				m.deleteTracker.Set(initState)
				return m, tea.Batch(m.executeDeleteCmd(tag, mode, items), scanProgressTickCmd())
			}
			if canceled {
				m.setToast("Action canceled.", false)
			}
			return m, cmd
		}

		if m.devtools.overlayActive() {
			cmd := m.devtools.update(msg, &m)
			return m, cmd
		}

		if m.activeTab == TabCaches && m.caches.overlayActive() {
			cmd := m.caches.update(msg, m.bodyHeight(), &m)
			return m, cmd
		}

		if m.showHelp {
			switch msg.String() {
			case "?", "esc", "q":
				m.showHelp = false
			case "b":
				m.showHelp = false
				return m, m.openSupportURLCmd()
			}
			return m, nil
		}

		if m.activeTab == TabExplorer && m.explorer.isTextInputFocused() {
			cmd := m.explorer.update(msg, m.bodyHeight(), &m)
			return m, cmd
		}

		switch msg.String() {
		case "q":
			m.cancelAll()
			return m, tea.Quit
		case "?":
			m.showHelp = true
			return m, nil
		case "1":
			return m, m.switchTab(TabExplorer)
		case "2":
			return m, m.switchTab(TabCaches)
		case "3":
			return m, m.switchTab(TabLarge)
		case "4":
			return m, m.switchTab(TabDupes)
		case "5":
			return m, m.switchTab(TabApps)
		case "6":
			return m, m.switchTab(TabAgents)
		case "7":
			return m, m.switchTab(TabDevTools)
		case "8":
			return m, m.switchTab(TabProjects)
		case "9":
			return m, m.switchTab(TabInstallers)
		case "tab":
			return m, m.switchTab((m.activeTab + 1) % tabCount)
		case "shift+tab":
			return m, m.switchTab((m.activeTab + tabCount - 1) % tabCount)
		}

		var cmd tea.Cmd
		switch m.activeTab {
		case TabExplorer:
			cmd = m.explorer.update(msg, m.bodyHeight(), &m)
		case TabCaches:
			cmd = m.caches.update(msg, m.bodyHeight(), &m)
		case TabLarge:
			cmd = m.large.update(msg, m.bodyHeight(), &m)
		case TabDupes:
			cmd = m.dupes.update(msg, m.bodyHeight(), &m)
		case TabApps:
			cmd = m.apps.update(msg, m.bodyHeight(), &m)
		case TabAgents:
			cmd = m.agents.update(msg, m.bodyHeight(), &m)
		case TabDevTools:
			cmd = m.devtools.update(msg, &m)
		case TabProjects:
			cmd = m.projects.update(msg, m.bodyHeight(), &m)
		case TabInstallers:
			cmd = m.installers.update(msg, m.bodyHeight(), &m)
		}
		return m, cmd
	}

	return m, nil
}

// View renders the header, active tab body, footer, and optional modal overlays.
func (m Model) View() string {
	w := m.width
	h := m.height
	if w <= 0 {
		w = 100
	}
	if h <= 0 {
		h = 30
	}

	if m.deleting {
		return m.renderDeleteProgress(w, h)
	}
	if m.modal.Active {
		return m.modal.View(w, h)
	}
	if m.devtools.overlayActive() {
		return m.devtools.overlayView(w, h, m.spinner)
	}
	if m.showHelp {
		return RenderHelpOverlay(w, h)
	}

	header := m.renderHeader(w)
	footer := m.renderFooter(w)
	bodyH := h - lipgloss.Height(header) - lipgloss.Height(footer)
	if bodyH < 6 {
		bodyH = 6
	}

	var body string
	switch m.activeTab {
	case TabExplorer:
		body = m.explorer.view(w, bodyH, m.spinner)
	case TabCaches:
		body = m.caches.viewWithVolume(w, bodyH, m.spinner, m.volume)
	case TabLarge:
		body = m.large.view(w, bodyH, m.spinner)
	case TabDupes:
		body = m.dupes.view(w, bodyH, m.spinner)
	case TabApps:
		body = m.apps.view(w, bodyH, m.spinner)
	case TabAgents:
		body = m.agents.view(w, bodyH, m.spinner)
	case TabDevTools:
		body = m.devtools.view(w, bodyH, m.spinner)
	case TabProjects:
		body = m.projects.view(w, bodyH, m.spinner)
	case TabInstallers:
		body = m.installers.view(w, bodyH, m.spinner)
	}

	out := header + "\n" + body + "\n" + footer
	if lines := strings.Split(out, "\n"); len(lines) > h {
		out = strings.Join(lines[:h], "\n")
	}
	return out
}

func (m Model) renderDeleteProgress(width, height int) string {
	title := "Moving items to Trash..."
	if m.deleteState.Mode == fsutil.ModePermanent {
		title = "Deleting items permanently..."
	}

	total := m.deleteState.Total
	if total < 1 {
		total = 1
	}
	ratio := float64(m.deleteState.Completed) / float64(total)

	boxW := 66
	if width > 0 && width-6 < boxW {
		boxW = width - 6
	}
	if boxW < 32 {
		boxW = 32
	}

	barW := maxInt(10, boxW-26)
	curPath := format.TruncateMiddle(m.deleteState.CurrentPath, maxInt(16, boxW-12))

	lines := []string{
		titleStyle.Render(m.spinner.View() + " " + title),
		"",
		fmt.Sprintf("%s  %d / %d (%s freed)", RenderBar(ratio, barW), m.deleteState.Completed, m.deleteState.Total, format.FormatBytes(m.deleteState.FreedBytes)),
		mutedStyle.Render("Path: ") + curPath,
	}
	if m.deleteState.Failed > 0 {
		lines = append(lines, toastErrorStyle.Render(fmt.Sprintf("Failed: %d", m.deleteState.Failed)))
	}
	lines = append(lines, "", mutedStyle.Render("Press Ctrl+C to cancel and quit."))

	box := activePanelBorderStyle.Width(boxW).Padding(1, 2).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

func (m *Model) bodyHeight() int {
	h := m.height
	if h <= 0 {
		h = 30
	}
	bh := h - 4
	if bh < 6 {
		bh = 6
	}
	return bh
}

func (m *Model) renderHeader(width int) string {
	volText := ""
	if m.hasVolume && m.volume.TotalBytes > 0 {
		ratio := float64(m.volume.UsedBytes) / float64(m.volume.TotalBytes)
		purgeText := ""
		if m.volume.PurgeableBytes >= 64<<20 {
			purgeText = fmt.Sprintf(", +%s purgeable", format.FormatBytes(int64(m.volume.PurgeableBytes)))
		}
		volText = fmt.Sprintf(
			"Volume %s: %s %s / %s (%s free%s)",
			format.SanitizeDisplay(m.volume.MountPath),
			RenderBar(ratio, 12),
			format.FormatBytes(int64(m.volume.UsedBytes)),
			format.FormatBytes(int64(m.volume.TotalBytes)),
			format.FormatBytes(int64(m.volume.AvailBytes)),
			purgeText,
		)
	}

	top := joinLeftRight(titleStyle.Render("macdisk"), mutedStyle.Render(volText), width)

	tabLine := m.renderTabLine(false)
	if lipgloss.Width(tabLine) > width {
		tabLine = m.renderTabLine(true)
	}
	tabLine = ansi.Truncate(tabLine, width, "…")
	return top + "\n" + tabLine
}

// renderTabLine renders the tab bar. Compact mode uses short labels without horizontal padding for narrow terminals.
func (m *Model) renderTabLine(compact bool) string {
	tabs := make([]string, 0, tabCount)
	activeSt := activeTabStyle
	inactiveSt := inactiveTabStyle
	if compact {
		activeSt = activeSt.Padding(0, 0)
		inactiveSt = inactiveSt.Padding(0, 0)
	}
	for i := TabExplorer; i < tabCount; i++ {
		label := fmt.Sprintf("[%d] %s", int(i)+1, i.String())
		if compact {
			label = fmt.Sprintf("%d %s", int(i)+1, i.ShortString())
		}
		if i == m.activeTab {
			tabs = append(tabs, activeSt.Render(label))
		} else {
			tabs = append(tabs, inactiveSt.Render(label))
		}
	}
	return strings.Join(tabs, " ")
}

func (m *Model) renderFooter(width int) string {
	var hints string
	switch m.activeTab {
	case TabExplorer:
		hints = "Enter/l: open | Backspace/h: up | Space: select | /: filter | s: sort | a: size | m: layout | d: Trash | D: Permanent | ?: help"
	case TabCaches:
		if m.caches.showSnapshots {
			hints = "v: caches | ↑/↓: move | T: thin Time Machine snapshots (10 GiB) | r: rescan | ?: help"
		} else {
			hints = "v: snapshots | Space: select | S: select SAFE | Enter: inspect | x: tool command | d: Trash | D: Permanent | r: rescan"
		}
	case TabLarge:
		hints = "[/]: min size | t: min age | s: sort | a: size | Space: select | o: Finder | d: Trash | D: Permanent | ?: help"
	case TabDupes:
		hints = "↑/↓: move | h/l: switch pane | Space: mark | k: keep oldest | K: keep newest | [/]: min size | d: Trash | D: Permanent | ?: help"
	case TabApps:
		hints = "v: apps/orphans | Enter/l: artifacts | Space: toggle | c: data only | d: Trash | D: Permanent | r: rescan | ?: help"
	case TabAgents:
		if m.agents.showModels {
			hints = "v: agents | Enter/l: models | Space: toggle | t: age | s: sort | o: Finder | d: Trash | D: Permanent | r: rescan"
		} else {
			hints = "v: models | Enter/l: items | Space: toggle | S: SAFE | t: age | f: kind | s: sort | o: Finder | d: Trash | D: Permanent | r: rescan"
		}
	case TabDevTools:
		hints = "Space: select | O: SAFE optimize | S: SAFE | u: clear | f: filter | Enter: run | r: refresh | ?: help"
	case TabProjects:
		hints = "Space: select | S: SAFE stale | f: profile | t: age | s: sort | o: Finder | d: Trash | D: Permanent | r: rescan | ?: help"
	case TabInstallers:
		hints = "Space: select | S: stale | f: kind | t: age | s: sort | o: Finder | d: Trash | D: Permanent | r: rescan | ?: help"
	}

	statusLine := mutedStyle.Render("Press ? for shortcuts, q to quit.")
	if m.toast != "" && time.Now().Before(m.toastUntil) {
		style := toastSuccessStyle
		if m.toastIsErr {
			style = toastErrorStyle
		}
		statusLine = style.Render(ansi.Truncate(format.SanitizeDisplay(m.toast), width, "…"))
	} else {
		statusLine = ansi.Truncate(statusLine, width, "…")
	}

	return statusLine + "\n" + footerBarStyle.Render(ansi.Truncate(hints, width, "…"))
}

func (m *Model) setToast(msg string, isErr bool) {
	m.toast = msg
	m.toastIsErr = isErr
	m.toastUntil = time.Now().Add(6 * time.Second)
}

func (m *Model) openDeleteModal(mode fsutil.DeleteMode, tag, title, warning string, targets []DeleteTarget) {
	if mode == fsutil.ModePermanent {
		m.modal.OpenPermanent(tag, title, warning, targets)
	} else {
		m.modal.OpenTrashWithWarning(tag, title, warning, targets)
	}
}

func (m *Model) switchTab(tab Tab) tea.Cmd {
	m.activeTab = tab
	// Tool lookup reads only file metadata. It does not scan the disk, so it ignores DisableAutoScan.
	if tab == TabDevTools && !m.devtools.loaded {
		m.resolveDevtools()
	}
	if m.cfg.DisableAutoScan {
		return nil
	}
	return m.ensureTabLoaded(tab)
}

func (m *Model) ensureTabLoaded(tab Tab) tea.Cmd {
	switch tab {
	case TabExplorer:
		if m.explorer.root == nil && !m.explorer.scanning {
			return m.startExplorerScan()
		}
	case TabCaches:
		if !m.caches.loaded && !m.caches.scanning {
			return m.startCachesScan()
		}
	case TabLarge:
		if m.sharedTree != nil {
			m.large.rebuildFromTree(m.sharedTree)
			return nil
		}
		if !m.large.loaded && !m.large.scanning {
			return m.startLargeScan()
		}
	case TabDupes:
		if !m.dupes.loaded && !m.dupes.scanning {
			return m.startDupesScan()
		}
	case TabApps:
		if !m.apps.loaded && !m.apps.scanning {
			return m.startAppsScan()
		}
	case TabAgents:
		if !m.agents.loaded && !m.agents.scanning {
			return m.startAgentsScan()
		}
	case TabDevTools:
		if !m.devtools.loaded {
			m.resolveDevtools()
		}
		// The linked cache sizes come from the Caches scan.
		if !m.caches.loaded && !m.caches.scanning {
			return m.startCachesScan()
		}
	case TabProjects:
		if !m.projects.loaded && !m.projects.scanning {
			return m.startProjectsScan()
		}
	case TabInstallers:
		if !m.installers.loaded && !m.installers.scanning {
			return m.startInstallersScan()
		}
	}
	return nil
}

func (m *Model) nextContext(key string) (context.Context, int) {
	if cancel, ok := m.cancels[key]; ok {
		cancel()
	}
	m.gens[key]++
	gen := m.gens[key]
	ctx, cancel := context.WithCancel(context.Background())
	m.cancels[key] = cancel
	return ctx, gen
}

func (m *Model) cancelAll() {
	for _, cancel := range m.cancels {
		cancel()
	}
}

func (m *Model) anyScanning() bool {
	return m.explorer.scanning ||
		m.caches.scanning ||
		m.caches.snapScanning ||
		m.caches.thinning ||
		m.large.scanning ||
		m.dupes.scanning ||
		m.apps.scanning ||
		m.agents.scanning ||
		m.agents.modelScanning ||
		m.projects.scanning ||
		m.installers.scanning
}

func (m *Model) startExplorerScan() tea.Cmd {
	ctx, gen := m.nextContext("explorer")
	m.explorer.scanning = true
	m.explorer.scanErr = ""
	tracker := m.scanTracker
	rootPath := m.cfg.RootPath
	oneFS := m.cfg.OneFileSystem

	cmd := func() tea.Msg {
		res, err := scanner.Scan(ctx, rootPath, scanner.ScanOptions{
			OneFileSystem: oneFS,
			ProgressFn: func(p scanner.Progress) {
				tracker.Set(p)
			},
		})
		return explorerScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
	return tea.Batch(cmd, scanProgressTickCmd())
}

func (m *Model) startCachesScan() tea.Cmd {
	ctx, gen := m.nextContext("caches")
	m.caches.scanning = true
	m.caches.scanErr = ""
	home := m.cfg.HomeDir
	checker := m.cfg.ActiveCheck
	return func() tea.Msg {
		targets, err := caches.ScanWithChecker(ctx, home, checker)
		return cachesScanDoneMsg{Targets: targets, Err: err, Gen: gen}
	}
}

func (m *Model) startLargeScan() tea.Cmd {
	ctx, gen := m.nextContext("large")
	m.large.scanning = true
	m.large.scanErr = ""
	rootPath := m.cfg.RootPath
	oneFS := m.cfg.OneFileSystem
	return func() tea.Msg {
		res, err := scanner.Scan(ctx, rootPath, scanner.ScanOptions{OneFileSystem: oneFS})
		return largeScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) startDupesScan() tea.Cmd {
	ctx, gen := m.nextContext("dupes")
	m.dupes.scanning = true
	m.dupes.scanErr = ""
	minSize := dupesSizeThresholds[m.dupes.sizeIdx]
	tracker := m.dupesTracker
	tree := m.sharedTree
	rootPath := m.cfg.RootPath

	cmd := func() tea.Msg {
		opts := dupes.Options{
			MinSize: minSize,
			ProgressFn: func(p dupes.Progress) {
				tracker.Set(p)
			},
		}
		var res *dupes.Result
		var err error
		if tree != nil {
			res, err = dupes.FindFromTree(ctx, tree, opts)
		} else {
			res, err = dupes.Find(ctx, rootPath, opts)
		}
		return dupesScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
	return tea.Batch(cmd, scanProgressTickCmd())
}

func (m *Model) startAppsScan() tea.Cmd {
	ctx, gen := m.nextContext("apps")
	m.apps.scanning = true
	m.apps.scanErr = ""
	cfg := m.cfg.AppConfig
	if cfg.ActiveCheck == nil {
		cfg.ActiveCheck = m.cfg.ActiveCheck
	}
	return func() tea.Msg {
		res, err := apps.Scan(ctx, cfg)
		return appsScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) startAgentsScan() tea.Cmd {
	ctx, gen := m.nextContext("agents")
	m.agents.scanning = true
	m.agents.scanErr = ""
	home := m.cfg.HomeDir
	return func() tea.Msg {
		res, err := agents.Scan(ctx, agents.ScanOptions{HomeDir: home})
		return agentsScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) startModelsScan() tea.Cmd {
	ctx, gen := m.nextContext("models")
	m.agents.modelScanning = true
	m.agents.modelErr = ""
	home := m.cfg.HomeDir
	return func() tea.Msg {
		res, err := models.Scan(ctx, models.ScanOptions{HomeDir: home})
		return modelsScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) startSnapshotsScan() tea.Cmd {
	ctx, gen := m.nextContext("snapshots")
	m.caches.snapScanning = true
	m.caches.snapErr = ""
	runner := m.cfg.SnapshotRunner
	volPath := m.cfg.VolumePath
	return func() tea.Msg {
		res, err := snapshots.Scan(ctx, runner, volPath)
		return snapshotsScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) startSnapshotsThin() tea.Cmd {
	ctx, _ := m.nextContext("snapshots-thin")
	runner := m.cfg.SnapshotRunner
	volPath := m.cfg.VolumePath
	return func() tea.Msg {
		rep, err := snapshots.Thin(ctx, runner, snapshots.ThinOptions{
			MountPoint: volPath,
			Bytes:      10 * 1024 * 1024 * 1024,
			Urgency:    4,
		})
		return snapshotsThinDoneMsg{Report: rep, Err: err}
	}
}

func (m *Model) startProjectsScan() tea.Cmd {
	ctx, gen := m.nextContext("projects")
	m.projects.scanning = true
	m.projects.scanErr = ""
	home := m.cfg.HomeDir
	return func() tea.Msg {
		res, err := projects.Scan(ctx, projects.ScanOptions{HomeDir: home})
		return projectsScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) startInstallersScan() tea.Cmd {
	ctx, gen := m.nextContext("installers")
	m.installers.scanning = true
	m.installers.scanErr = ""
	home := m.cfg.HomeDir
	return func() tea.Msg {
		res, err := installers.Scan(ctx, installers.ScanOptions{HomeDir: home})
		return installersScanDoneMsg{Result: res, Err: err, Gen: gen}
	}
}

func (m *Model) executeDeleteCmd(tag string, mode fsutil.DeleteMode, items []DeleteTarget) tea.Cmd {
	deleter := m.cfg.Deleter
	tracker := m.deleteTracker
	ctx, _ := m.nextContext("delete")

	return func() tea.Msg {
		var succeeded []DeleteTarget
		var failed int
		var freed int64
		var lastErr string

		for i, it := range items {
			tracker.Set(deleteProgress{
				Mode:        mode,
				Total:       len(items),
				Completed:   i,
				Failed:      failed,
				FreedBytes:  freed,
				CurrentPath: it.Path,
			})
			rec, err := deleter.Delete(ctx, it.Path, mode, false)
			if err != nil {
				failed++
				lastErr = err.Error()
			} else {
				freed += rec.Bytes
				succeeded = append(succeeded, it)
			}
			tracker.Set(deleteProgress{
				Mode:        mode,
				Total:       len(items),
				Completed:   i + 1,
				Failed:      failed,
				FreedBytes:  freed,
				CurrentPath: it.Path,
			})
		}

		return deleteDoneMsg{
			ActionTag:  tag,
			Mode:       mode,
			Succeeded:  succeeded,
			Failed:     failed,
			FreedBytes: freed,
			ErrMsg:     lastErr,
		}
	}
}

func (m *Model) handleDeleteDone(msg deleteDoneMsg) tea.Cmd {
	if msg.FreedBytes > 0 {
		m.sessionFreedBytes += msg.FreedBytes
	}
	switch msg.ActionTag {
	case "explorer":
		m.explorer.applyDelete(msg.Succeeded)
	case "large":
		m.large.applyDelete(msg.Succeeded)
		for _, s := range msg.Succeeded {
			removeNodeByPath(m.sharedTree, s.Path)
		}
		m.explorer.rebuildVisible()
	case "dupes":
		m.dupes.applyDelete(msg.Succeeded)
		for _, s := range msg.Succeeded {
			removeNodeByPath(m.sharedTree, s.Path)
		}
		m.explorer.rebuildVisible()
	case "apps":
		m.apps.applyDelete(msg.Succeeded)
	case "agents":
		m.agents.applyDelete(msg.Succeeded)
	case "models":
		m.agents.applyModelsDelete(msg.Succeeded)
	case "projects":
		m.projects.applyDelete(msg.Succeeded)
	case "installers":
		m.installers.applyDelete(msg.Succeeded)
	}

	actionVerb := "Moved"
	suffix := "to Trash"
	if msg.Mode == fsutil.ModePermanent {
		actionVerb = "Deleted"
		suffix = "permanently"
	}

	if msg.Failed > 0 && len(msg.Succeeded) == 0 {
		m.setToast("Delete failed: "+msg.ErrMsg, true)
	} else if msg.Failed > 0 {
		m.setToast(fmt.Sprintf("%s %d items (%s) %s. Failed: %d (%s)", actionVerb, len(msg.Succeeded), format.FormatBytes(msg.FreedBytes), suffix, msg.Failed, msg.ErrMsg), true)
	} else {
		m.setToast(fmt.Sprintf("%s %d items (%s) %s.", actionVerb, len(msg.Succeeded), format.FormatBytes(msg.FreedBytes), suffix), false)
	}

	cmds := []tea.Cmd{fetchVolumeCmd(m.cfg.VolumePath, m.cfg.SnapshotRunner)}
	if msg.ActionTag == "caches" || msg.ActionTag == "caches-children" {
		if !m.cfg.DisableAutoScan {
			cmds = append(cmds, m.startCachesScan())
		}
	}
	if msg.ActionTag == "agents" {
		if !m.cfg.DisableAutoScan {
			cmds = append(cmds, m.startAgentsScan())
		}
	}
	if msg.ActionTag == "models" {
		if !m.cfg.DisableAutoScan {
			cmds = append(cmds, m.startModelsScan())
		}
	}
	return tea.Batch(cmds...)
}

// openDevtools switches to the Dev Tools tab. The cursor goes to the first command linked to focusTargetID.
func (m *Model) openDevtools(focusTargetID string) tea.Cmd {
	cmd := m.switchTab(TabDevTools)
	if focusTargetID != "" && !m.devtools.focusTarget(focusTargetID) {
		m.setToast("No dev tool command for this cache target.", false)
	}
	return cmd
}

// resolveDevtools finds the installed developer tools. It reads only file metadata, so it runs in the update loop.
func (m *Model) resolveDevtools() {
	m.devtools.setStatuses(devtools.Resolve(devtools.DefaultCatalog(), *m.cfg.DevResolver))
	m.devtools.setCacheSizes(m.caches.targets)
}

// refreshDevtools finds the developer tools again and scans the linked cache sizes again.
func (m *Model) refreshDevtools() tea.Cmd {
	m.resolveDevtools()
	m.setToast(fmt.Sprintf("Found %d of %d dev tool commands.", m.devtools.installedCount(), len(m.devtools.statuses)), false)
	if m.cfg.DisableAutoScan || m.caches.scanning {
		return nil
	}
	return m.startCachesScan()
}

func (m *Model) startDevtoolsRun(queue []devtools.Status) tea.Cmd {
	if len(queue) == 0 {
		m.devtools.phase = devPhaseList
		return nil
	}
	ctx, _ := m.nextContext("devtools")
	tracker := m.devTracker
	home := m.cfg.HomeDir
	resolver := *m.cfg.DevResolver
	checker := m.cfg.ActiveCheck
	cmds := append([]devtools.Status(nil), queue...)

	m.devtools.phase = devPhaseRunning
	m.devtools.progress = devtools.Progress{Total: len(cmds), Command: cmds[0]}
	tracker.Set(m.devtools.progress)

	run := func() tea.Msg {
		report, err := devtools.Run(ctx, cmds, devtools.RunOptions{
			HomeDir:     home,
			Resolver:    resolver,
			Measure:     true,
			ProgressFn:  tracker.Set,
			ActiveCheck: checker,
		})
		return devtoolsDoneMsg{Report: report, Err: err}
	}
	return tea.Batch(run, scanProgressTickCmd())
}

func (m *Model) handleDevtoolsDone(msg devtoolsDoneMsg) tea.Cmd {
	if msg.Report.FreedBytes > 0 {
		m.sessionFreedBytes += msg.Report.FreedBytes
	}
	m.devtools.phase = devPhaseResults
	m.devtools.report = msg.Report
	m.devtools.runErr = ""
	if msg.Err != nil {
		m.devtools.runErr = msg.Err.Error()
	}
	m.devtools.queue = nil
	m.devtools.selected = make(map[string]bool)

	ok := len(msg.Report.Results) - msg.Report.Failed - msg.Report.Skipped
	switch {
	case msg.Err != nil:
		m.setToast(fmt.Sprintf("Dev tool run stopped after %d commands: %s", len(msg.Report.Results), msg.Err.Error()), true)
	case msg.Report.Failed > 0:
		m.setToast(fmt.Sprintf("Ran %d dev tool commands (%s freed). Skipped: %d, Failed: %d", ok, format.FormatBytes(msg.Report.FreedBytes), msg.Report.Skipped, msg.Report.Failed), true)
	case msg.Report.Skipped > 0:
		m.setToast(fmt.Sprintf("Ran %d dev tool commands (%s freed). Skipped: %d", ok, format.FormatBytes(msg.Report.FreedBytes), msg.Report.Skipped), false)
	default:
		m.setToast(fmt.Sprintf("Ran %d dev tool commands (%s freed).", ok, format.FormatBytes(msg.Report.FreedBytes)), false)
	}

	cmds := []tea.Cmd{fetchVolumeCmd(m.cfg.VolumePath, m.cfg.SnapshotRunner)}
	if !m.cfg.DisableAutoScan {
		cmds = append(cmds, m.startCachesScan())
	}
	return tea.Batch(cmds...)
}

func removeNodeByPath(root *scanner.Node, targetPath string) bool {
	if root == nil {
		return false
	}
	for _, c := range root.Children {
		if c.Path == targetPath {
			return root.RemoveChild(c)
		}
		if c.IsDir && strings.HasPrefix(targetPath, c.Path+"/") {
			if removeNodeByPath(c, targetPath) {
				return true
			}
		}
	}
	return false
}

// withVolumeRefresh batches a volume space lookup with cmd.
func (m *Model) withVolumeRefresh(cmd tea.Cmd) tea.Cmd {
	volCmd := fetchVolumeCmd(m.cfg.VolumePath, m.cfg.SnapshotRunner)
	if cmd == nil {
		return volCmd
	}
	return tea.Batch(cmd, volCmd)
}

func fetchVolumeCmd(path string, runner snapshots.Runner) tea.Cmd {
	return func() tea.Msg {
		stats, err := fsutil.VolumeInfo(path)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if runner != nil {
				if p, perr := runner.PurgeableSpace(ctx, path); perr == nil {
					stats.PurgeableBytes = p
				}
			} else if p, perr := fsutil.PurgeableSpace(ctx, path); perr == nil {
				stats.PurgeableBytes = p
			}
		}
		return volumeInfoMsg{Stats: stats, Err: err}
	}
}

func revealInFinderCmd(path string) tea.Cmd {
	return func() tea.Msg {
		err := exec.Command("open", "-R", path).Run()
		return revealDoneMsg{Path: path, Err: err}
	}
}

func (m *Model) openSupportURLCmd() tea.Cmd {
	opener := m.cfg.OpenURL
	if opener == nil {
		opener = openBrowserURL
	}
	homeDir := m.cfg.HomeDir
	return func() tea.Msg {
		err := opener(support.URL)
		if err == nil && homeDir != "" {
			_ = support.RecordShown(support.DefaultStatePath(homeDir), time.Now())
		}
		return openURLDoneMsg{URL: support.URL, Err: err}
	}
}

func openBrowserURL(rawURL string) error {
	return exec.Command("open", rawURL).Run()
}

func scanProgressTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return scanTickMsg{}
	})
}

func joinLeftRight(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+1+rw <= width {
		gap := width - lw - rw
		return left + strings.Repeat(" ", gap) + right
	}
	if width-lw-1 >= 4 {
		clampedRight := ansi.Truncate(right, width-lw-1, "…")
		gap := width - lw - lipgloss.Width(clampedRight)
		if gap < 1 {
			gap = 1
		}
		return ansi.Truncate(left+strings.Repeat(" ", gap)+clampedRight, width, "")
	}
	return ansi.Truncate(left, width, "…")
}

func padRightWidth(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func padLeftWidth(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return strings.Repeat(" ", width-w) + s
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
