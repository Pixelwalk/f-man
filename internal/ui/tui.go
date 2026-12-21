package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"f-man/internal/apps"
	"f-man/internal/cleaner"
	"f-man/internal/installer"
	"f-man/internal/scanner"
)

type screen int

const (
	screenMenu screen = iota
	screenScanningDownloads
	screenInstallList
	screenInstallConfirm
	screenInstalling
	screenInstallResult
	screenScanningApps
	screenAppList
	screenScanningResidue
	screenResidue
	screenUninstallConfirm
	screenUninstalling
	screenUninstallResult
	screenScanningClean
	screenCleanList
	screenCleanConfirm
	screenCleaning
	screenCleanResult
)

type menuOption struct {
	label string
	desc  string
	key   string
}

var mainMenuOptions = []menuOption{
	{label: "Uninstall an application", desc: "Discover Flatpak, native, AppImage & local apps + leftover files", key: "uninstall"},
	{label: "Install local software", desc: "Scan ~/Downloads for AppImages, archives & packages", key: "install"},
	{label: "Clean system caches & junk", desc: "Package cache, unused Flatpaks, thumbnails, trash, journal", key: "clean"},
	{label: "Quit", desc: "Exit f-man", key: "quit"},
}

type progressTickMsg struct{}

type downloadsScannedMsg struct {
	candidates []installer.Candidate
	warnings   []apps.Warning
}

type installDoneMsg struct {
	result installer.InstallResult
}

type appsDiscoveredMsg struct {
	apps     []apps.App
	warnings []apps.Warning
	err      error
}

type residueScannedMsg struct {
	result scanner.ScanResult
}

type uninstallDoneMsg struct {
	result cleaner.ActionResult
}

type cleanPlannedMsg struct {
	targets  []cleaner.CleanupTarget
	warnings []apps.Warning
}

type cleanDoneMsg struct {
	results []cleaner.ActionResult
}

type model struct {
	ui     *UI
	screen screen
	width  int
	height int

	spinner  spinner.Model
	progress progress.Model
	filter   textinput.Model

	scanPercent float64
	scanLabel   string

	// Main menu state
	menuCursor int

	// Local installer state
	allCandidates      []installer.Candidate
	filteredCandidates []installer.Candidate
	installWarnings    []apps.Warning
	installCursor      int
	installScroll      int
	installFiltering   bool
	installFilter      textinput.Model
	selectedCandidate  installer.Candidate
	installPlan        installer.InstallResult
	installResult      installer.InstallResult

	// App list state
	allApps      []apps.App
	filteredApps []apps.App
	appWarnings  []apps.Warning
	appErr       error
	appCursor    int
	appScroll    int
	filtering    bool

	// Residue / uninstall state
	selectedApp       apps.App
	residueItems      []scanner.PathItem
	residueSelected   map[int]bool
	residueWarnings   []apps.Warning
	residueCursor     int
	residueScroll     int
	deleteFlatpakData bool
	confirmCursor     int // 0 = confirm action, 1 = cancel
	uninstallResult   cleaner.ActionResult

	// Cleanup state
	cleanTargets  []cleaner.CleanupTarget
	cleanSelected map[int]bool
	cleanWarnings []apps.Warning
	cleanCursor   int
	cleanScroll   int
	cleanResults  []cleaner.ActionResult
}

func newModel(u *UI, startMode string) *model {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(colorNeonPink).Bold(true)

	pr := progress.New(
		progress.WithGradient("#39FF14", "#FF2A85"),
		progress.WithoutPercentage(),
	)

	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "type to filter apps..."
	ti.TextStyle = lipgloss.NewStyle().Foreground(colorText)
	ti.PlaceholderStyle = lipgloss.NewStyle().Foreground(colorSlate)
	ti.Cursor.Style = lipgloss.NewStyle().Foreground(colorNeonGreen)

	iti := textinput.New()
	iti.Prompt = ""
	iti.Placeholder = "type to filter installers..."
	iti.TextStyle = lipgloss.NewStyle().Foreground(colorText)
	iti.PlaceholderStyle = lipgloss.NewStyle().Foreground(colorSlate)
	iti.Cursor.Style = lipgloss.NewStyle().Foreground(colorNeonGreen)

	m := &model{
		ui:              u,
		screen:          screenMenu,
		width:           96,
		height:          28,
		spinner:         sp,
		progress:        pr,
		filter:          ti,
		installFilter:   iti,
		residueSelected: make(map[int]bool),
		cleanSelected:   make(map[int]bool),
	}

	switch startMode {
	case "install":
		m.screen = screenScanningDownloads
		m.scanLabel = "Scanning ~/Downloads for local packages & archives..."
	case "uninstall":
		m.screen = screenScanningApps
		m.scanLabel = "Discovering installed apps..."
	case "clean":
		m.screen = screenScanningClean
		m.scanLabel = "Inspecting system cleanup targets..."
	}

	return m
}

func (m *model) Init() tea.Cmd {
	switch m.screen {
	case screenScanningDownloads:
		return tea.Batch(m.spinner.Tick, tickProgress(), m.scanDownloadsCmd())
	case screenScanningApps:
		return tea.Batch(m.spinner.Tick, tickProgress(), m.discoverAppsCmd())
	case screenScanningClean:
		return tea.Batch(m.spinner.Tick, tickProgress(), m.planCleanupCmd())
	default:
		return m.spinner.Tick
	}
}

func (m *model) scanDownloadsCmd() tea.Cmd {
	scan := m.ui.ScanDownloads
	if scan == nil {
		scan = installer.ScanDownloads
	}
	return func() tea.Msg {
		cands, warns := scan("")
		return downloadsScannedMsg{candidates: cands, warnings: warns}
	}
}

func (m *model) installLocalCmd(c installer.Candidate, opts installer.InstallOptions) tea.Cmd {
	inst := m.ui.InstallLocal
	if inst == nil {
		inst = installer.Install
	}
	return func() tea.Msg {
		res := inst(c, opts)
		return installDoneMsg{result: res}
	}
}

func tickProgress() tea.Cmd {
	return tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg {
		return progressTickMsg{}
	})
}

func (m *model) discoverAppsCmd() tea.Cmd {
	discover := m.ui.Discover
	if discover == nil {
		discover = apps.Discover
	}
	return func() tea.Msg {
		list, warns, err := discover()
		return appsDiscoveredMsg{apps: list, warnings: warns, err: err}
	}
}

func (m *model) scanResidueCmd(app apps.App) tea.Cmd {
	scan := m.ui.Scan
	if scan == nil {
		scan = scanner.Scan
	}
	return func() tea.Msg {
		res := scan(app)
		return residueScannedMsg{result: res}
	}
}

func (m *model) uninstallCmd(opts cleaner.UninstallOptions) tea.Cmd {
	uninstall := m.ui.Uninstall
	if uninstall == nil {
		uninstall = cleaner.UninstallApp
	}
	return func() tea.Msg {
		res := uninstall(opts)
		return uninstallDoneMsg{result: res}
	}
}

func (m *model) planCleanupCmd() tea.Cmd {
	plan := m.ui.PlanCleanup
	if plan == nil {
		plan = cleaner.PlanCleanup
	}
	return func() tea.Msg {
		targets, warns := plan()
		return cleanPlannedMsg{targets: targets, warnings: warns}
	}
}

func (m *model) runCleanupCmd(targets []cleaner.CleanupTarget, dryRun bool) tea.Cmd {
	run := m.ui.RunCleanup
	if run == nil {
		run = cleaner.RunCleanup
	}
	return func() tea.Msg {
		results := run(targets, dryRun)
		return cleanDoneMsg{results: results}
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		barW := m.contentWidth() - 12
		if barW < 20 {
			barW = 20
		}
		if barW > 56 {
			barW = 56
		}
		m.progress.Width = barW
		m.ensureInstallVisible()
		m.ensureAppVisible()
		m.ensureResidueVisible()
		m.ensureCleanVisible()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case progressTickMsg:
		if m.isBusyScreen() {
			if m.scanPercent < 0.90 {
				m.scanPercent += (0.94 - m.scanPercent) * 0.14
			}
			cmd := m.progress.SetPercent(m.scanPercent)
			return m, tea.Batch(cmd, tickProgress())
		}
		return m, nil

	case progress.FrameMsg:
		pm, cmd := m.progress.Update(msg)
		m.progress = pm.(progress.Model)
		return m, cmd

	case downloadsScannedMsg:
		m.allCandidates = msg.candidates
		m.installWarnings = msg.warnings
		m.filteredCandidates = filterCandidates(m.allCandidates, m.installFilter.Value())
		m.installCursor = 0
		m.installScroll = 0
		m.scanPercent = 1.0
		m.screen = screenInstallList
		return m, m.progress.SetPercent(1.0)

	case installDoneMsg:
		m.installResult = msg.result
		m.scanPercent = 1.0
		m.screen = screenInstallResult
		return m, nil

	case appsDiscoveredMsg:
		m.allApps = msg.apps
		m.appWarnings = msg.warnings
		m.appErr = msg.err
		m.filteredApps = filterApps(m.allApps, m.filter.Value())
		m.appCursor = 0
		m.appScroll = 0
		m.scanPercent = 1.0
		m.screen = screenAppList
		return m, m.progress.SetPercent(1.0)

	case residueScannedMsg:
		m.residueItems = msg.result.Items
		m.residueWarnings = msg.result.Warnings
		m.residueSelected = make(map[int]bool, len(m.residueItems))
		for i := range m.residueItems {
			m.residueSelected[i] = true
		}
		m.residueCursor = 0
		m.residueScroll = 0
		m.deleteFlatpakData = false
		m.scanPercent = 1.0
		m.screen = screenResidue
		return m, m.progress.SetPercent(1.0)

	case uninstallDoneMsg:
		m.uninstallResult = msg.result
		m.scanPercent = 1.0
		m.screen = screenUninstallResult
		return m, nil

	case cleanPlannedMsg:
		m.cleanTargets = msg.targets
		m.cleanWarnings = msg.warnings
		m.cleanSelected = make(map[int]bool, len(m.cleanTargets))
		for i, tgt := range m.cleanTargets {
			if tgt.Available && tgt.ID != cleaner.TargetOrphanPackages {
				m.cleanSelected[i] = true
			}
		}
		m.cleanCursor = 0
		m.cleanScroll = 0
		m.scanPercent = 1.0
		m.screen = screenCleanList
		return m, m.progress.SetPercent(1.0)

	case cleanDoneMsg:
		m.cleanResults = msg.results
		m.scanPercent = 1.0
		m.screen = screenCleanResult
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m.handleKey(msg)
	}

	return m, nil
}

func (m *model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.screen {
	case screenMenu:
		return m.updateMenu(msg)
	case screenInstallList:
		return m.updateInstallList(msg)
	case screenInstallConfirm:
		return m.updateInstallConfirm(msg)
	case screenInstallResult:
		return m.updateResultScreen(msg)
	case screenAppList:
		return m.updateAppList(msg)
	case screenResidue:
		return m.updateResidue(msg)
	case screenUninstallConfirm:
		return m.updateUninstallConfirm(msg)
	case screenUninstallResult:
		return m.updateResultScreen(msg)
	case screenCleanList:
		return m.updateCleanList(msg)
	case screenCleanConfirm:
		return m.updateCleanConfirm(msg)
	case screenCleanResult:
		return m.updateResultScreen(msg)
	default:
		if msg.String() == "q" {
			return m, tea.Quit
		}
		return m, nil
	}
}

func (m *model) updateMenu(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if m.menuCursor > 0 {
			m.menuCursor--
		} else {
			m.menuCursor = len(mainMenuOptions) - 1
		}
	case "down", "j":
		if m.menuCursor < len(mainMenuOptions)-1 {
			m.menuCursor++
		} else {
			m.menuCursor = 0
		}
	case "enter":
		switch mainMenuOptions[m.menuCursor].key {
		case "install":
			m.installFilter.SetValue("")
			m.installFiltering = false
			m.screen = screenScanningDownloads
			m.scanPercent = 0.05
			m.scanLabel = "Scanning ~/Downloads for local packages & archives..."
			return m, tea.Batch(m.spinner.Tick, tickProgress(), m.scanDownloadsCmd())
		case "uninstall":
			m.filter.SetValue("")
			m.filtering = false
			m.screen = screenScanningApps
			m.scanPercent = 0.05
			m.scanLabel = "Discovering installed apps..."
			return m, tea.Batch(m.spinner.Tick, tickProgress(), m.discoverAppsCmd())
		case "clean":
			m.screen = screenScanningClean
			m.scanPercent = 0.05
			m.scanLabel = "Inspecting system cleanup targets..."
			return m, tea.Batch(m.spinner.Tick, tickProgress(), m.planCleanupCmd())
		case "quit":
			return m, tea.Quit
		}
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m *model) updateInstallList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.installFiltering {
		switch msg.String() {
		case "esc":
			m.installFiltering = false
			m.installFilter.Blur()
			m.installFilter.SetValue("")
			m.filteredCandidates = filterCandidates(m.allCandidates, "")
			m.installCursor = 0
			m.installScroll = 0
			return m, nil
		case "enter":
			m.installFiltering = false
			m.installFilter.Blur()
			return m, nil
		case "up":
			if m.installCursor > 0 {
				m.installCursor--
				m.ensureInstallVisible()
			}
			return m, nil
		case "down":
			if m.installCursor < len(m.filteredCandidates)-1 {
				m.installCursor++
				m.ensureInstallVisible()
			}
			return m, nil
		}

		var cmd tea.Cmd
		m.installFilter, cmd = m.installFilter.Update(msg)
		m.filteredCandidates = filterCandidates(m.allCandidates, m.installFilter.Value())
		if m.installCursor >= len(m.filteredCandidates) {
			m.installCursor = 0
		}
		m.installScroll = 0
		return m, cmd
	}

	switch msg.String() {
	case "/":
		m.installFiltering = true
		m.installFilter.Focus()
		return m, textinput.Blink
	case "esc":
		if m.installFilter.Value() != "" {
			m.installFilter.SetValue("")
			m.filteredCandidates = filterCandidates(m.allCandidates, "")
			m.installCursor = 0
			m.installScroll = 0
			return m, nil
		}
		m.screen = screenMenu
		return m, nil
	case "q":
		return m, tea.Quit
	case "up", "k":
		if m.installCursor > 0 {
			m.installCursor--
			m.ensureInstallVisible()
		}
	case "down", "j":
		if m.installCursor < len(m.filteredCandidates)-1 {
			m.installCursor++
			m.ensureInstallVisible()
		}
	case "pgup":
		m.installCursor -= m.listViewportHeight()
		if m.installCursor < 0 {
			m.installCursor = 0
		}
		m.ensureInstallVisible()
	case "pgdown":
		m.installCursor += m.listViewportHeight()
		if m.installCursor >= len(m.filteredCandidates) {
			m.installCursor = len(m.filteredCandidates) - 1
		}
		if m.installCursor < 0 {
			m.installCursor = 0
		}
		m.ensureInstallVisible()
	case "enter":
		if len(m.filteredCandidates) == 0 {
			return m, nil
		}
		m.selectedCandidate = m.filteredCandidates[m.installCursor]
		// Preview target paths via dry-run planning.
		m.installPlan = installer.Install(m.selectedCandidate, installer.InstallOptions{DryRun: true})
		m.confirmCursor = 0
		m.screen = screenInstallConfirm
	}
	return m, nil
}

func (m *model) updateInstallConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "h", "up", "k":
		m.confirmCursor = 0
	case "right", "l", "down", "j":
		m.confirmCursor = 1
	case "tab":
		m.confirmCursor = 1 - m.confirmCursor
	case "n", "esc":
		m.screen = screenInstallList
	case "q":
		return m, tea.Quit
	case "y":
		return m.startInstall()
	case "enter":
		if m.confirmCursor == 0 {
			return m.startInstall()
		}
		m.screen = screenInstallList
	}
	return m, nil
}

func (m *model) startInstall() (tea.Model, tea.Cmd) {
	opts := installer.InstallOptions{DryRun: m.ui.DryRun}
	m.screen = screenInstalling
	m.scanPercent = 0.25
	m.scanLabel = fmt.Sprintf("Installing %s...", m.selectedCandidate.Name)
	if m.ui.DryRun {
		m.scanLabel = fmt.Sprintf("Simulating install of %s...", m.selectedCandidate.Name)
	}
	return m, tea.Batch(m.spinner.Tick, tickProgress(), m.installLocalCmd(m.selectedCandidate, opts))
}

func (m *model) updateAppList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.filtering {
		switch msg.String() {
		case "esc":
			m.filtering = false
			m.filter.Blur()
			m.filter.SetValue("")
			m.filteredApps = filterApps(m.allApps, "")
			m.appCursor = 0
			m.appScroll = 0
			return m, nil
		case "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		case "up":
			if m.appCursor > 0 {
				m.appCursor--
				m.ensureAppVisible()
			}
			return m, nil
		case "down":
			if m.appCursor < len(m.filteredApps)-1 {
				m.appCursor++
				m.ensureAppVisible()
			}
			return m, nil
		}

		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		m.filteredApps = filterApps(m.allApps, m.filter.Value())
		if m.appCursor >= len(m.filteredApps) {
			m.appCursor = 0
		}
		m.appScroll = 0
		return m, cmd
	}

	switch msg.String() {
	case "/":
		m.filtering = true
		m.filter.Focus()
		return m, textinput.Blink
	case "esc":
		if m.filter.Value() != "" {
			m.filter.SetValue("")
			m.filteredApps = filterApps(m.allApps, "")
			m.appCursor = 0
			m.appScroll = 0
			return m, nil
		}
		m.screen = screenMenu
		return m, nil
	case "q":
		return m, tea.Quit
	case "up", "k":
		if m.appCursor > 0 {
			m.appCursor--
			m.ensureAppVisible()
		}
	case "down", "j":
		if m.appCursor < len(m.filteredApps)-1 {
			m.appCursor++
			m.ensureAppVisible()
		}
	case "pgup":
		m.appCursor -= m.listViewportHeight()
		if m.appCursor < 0 {
			m.appCursor = 0
		}
		m.ensureAppVisible()
	case "pgdown":
		m.appCursor += m.listViewportHeight()
		if m.appCursor >= len(m.filteredApps) {
			m.appCursor = len(m.filteredApps) - 1
		}
		if m.appCursor < 0 {
			m.appCursor = 0
		}
		m.ensureAppVisible()
	case "enter":
		if len(m.filteredApps) == 0 {
			return m, nil
		}
		m.selectedApp = m.filteredApps[m.appCursor]
		m.screen = screenScanningResidue
		m.scanPercent = 0.05
		m.scanLabel = fmt.Sprintf("Scanning leftover files for %s...", m.selectedApp.Name)
		return m, tea.Batch(m.spinner.Tick, tickProgress(), m.scanResidueCmd(m.selectedApp))
	}
	return m, nil
}

func (m *model) residueRowCount() int {
	n := len(m.residueItems)
	if m.selectedApp.Source == apps.SourceFlatpak {
		n++ // extra row for Flatpak --delete-data toggle
	}
	return n
}

func (m *model) updateResidue(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.residueRowCount()
	switch msg.String() {
	case "esc":
		m.screen = screenAppList
		return m, nil
	case "q":
		return m, tea.Quit
	case "up", "k":
		if m.residueCursor > 0 {
			m.residueCursor--
			m.ensureResidueVisible()
		}
	case "down", "j":
		if m.residueCursor < rows-1 {
			m.residueCursor++
			m.ensureResidueVisible()
		}
	case " ":
		if rows == 0 {
			return m, nil
		}
		if m.residueCursor < len(m.residueItems) {
			m.residueSelected[m.residueCursor] = !m.residueSelected[m.residueCursor]
		} else if m.selectedApp.Source == apps.SourceFlatpak {
			m.deleteFlatpakData = !m.deleteFlatpakData
		}
	case "a":
		if len(m.residueItems) == 0 {
			return m, nil
		}
		allOn := true
		for i := range m.residueItems {
			if !m.residueSelected[i] {
				allOn = false
				break
			}
		}
		for i := range m.residueItems {
			m.residueSelected[i] = !allOn
		}
	case "enter":
		m.confirmCursor = 0
		m.screen = screenUninstallConfirm
	}
	return m, nil
}

func (m *model) updateUninstallConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "h", "up", "k":
		m.confirmCursor = 0
	case "right", "l", "down", "j":
		m.confirmCursor = 1
	case "tab":
		m.confirmCursor = 1 - m.confirmCursor
	case "n", "esc":
		m.screen = screenResidue
	case "q":
		return m, tea.Quit
	case "y":
		return m.startUninstall()
	case "enter":
		if m.confirmCursor == 0 {
			return m.startUninstall()
		}
		m.screen = screenResidue
	}
	return m, nil
}

func (m *model) startUninstall() (tea.Model, tea.Cmd) {
	var paths []string
	for i, item := range m.residueItems {
		if m.residueSelected[i] {
			paths = append(paths, item.Path)
		}
	}
	opts := cleaner.UninstallOptions{
		App:               m.selectedApp,
		ResiduePaths:      paths,
		DeleteFlatpakData: m.deleteFlatpakData,
		DryRun:            m.ui.DryRun,
	}
	m.screen = screenUninstalling
	m.scanPercent = 0.25
	m.scanLabel = fmt.Sprintf("Removing %s...", m.selectedApp.Name)
	if m.ui.DryRun {
		m.scanLabel = fmt.Sprintf("Simulating removal of %s...", m.selectedApp.Name)
	}
	return m, tea.Batch(m.spinner.Tick, tickProgress(), m.uninstallCmd(opts))
}

func (m *model) updateCleanList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.screen = screenMenu
		return m, nil
	case "q":
		return m, tea.Quit
	case "up", "k":
		if m.cleanCursor > 0 {
			m.cleanCursor--
			m.ensureCleanVisible()
		}
	case "down", "j":
		if m.cleanCursor < len(m.cleanTargets)-1 {
			m.cleanCursor++
			m.ensureCleanVisible()
		}
	case " ":
		if len(m.cleanTargets) == 0 {
			return m, nil
		}
		if m.cleanTargets[m.cleanCursor].Available {
			m.cleanSelected[m.cleanCursor] = !m.cleanSelected[m.cleanCursor]
		}
	case "a":
		allOn := true
		for i, tgt := range m.cleanTargets {
			if tgt.Available && !m.cleanSelected[i] {
				allOn = false
				break
			}
		}
		for i, tgt := range m.cleanTargets {
			if tgt.Available {
				m.cleanSelected[i] = !allOn
			}
		}
	case "enter":
		if m.selectedCleanCount() == 0 {
			return m, nil
		}
		m.confirmCursor = 0
		m.screen = screenCleanConfirm
	}
	return m, nil
}

func (m *model) updateCleanConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "h", "up", "k":
		m.confirmCursor = 0
	case "right", "l", "down", "j":
		m.confirmCursor = 1
	case "tab":
		m.confirmCursor = 1 - m.confirmCursor
	case "n", "esc":
		m.screen = screenCleanList
	case "q":
		return m, tea.Quit
	case "y":
		return m.startClean()
	case "enter":
		if m.confirmCursor == 0 {
			return m.startClean()
		}
		m.screen = screenCleanList
	}
	return m, nil
}

func (m *model) startClean() (tea.Model, tea.Cmd) {
	var selected []cleaner.CleanupTarget
	for i, tgt := range m.cleanTargets {
		if tgt.Available && m.cleanSelected[i] {
			selected = append(selected, tgt)
		}
	}
	m.screen = screenCleaning
	m.scanPercent = 0.25
	m.scanLabel = "Cleaning selected system targets..."
	if m.ui.DryRun {
		m.scanLabel = "Simulating system cleanup..."
	}
	return m, tea.Batch(m.spinner.Tick, tickProgress(), m.runCleanupCmd(selected, m.ui.DryRun))
}

func (m *model) updateResultScreen(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter", "esc":
		m.screen = screenMenu
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m *model) isBusyScreen() bool {
	return m.screen == screenScanningDownloads ||
		m.screen == screenInstalling ||
		m.screen == screenScanningApps ||
		m.screen == screenScanningResidue ||
		m.screen == screenUninstalling ||
		m.screen == screenScanningClean ||
		m.screen == screenCleaning
}

func (m *model) ensureInstallVisible() {
	vh := m.listViewportHeight()
	if m.installCursor < m.installScroll {
		m.installScroll = m.installCursor
	}
	if m.installCursor >= m.installScroll+vh {
		m.installScroll = m.installCursor - vh + 1
	}
	if m.installScroll < 0 {
		m.installScroll = 0
	}
}

func (m *model) contentWidth() int {
	w := m.width - 4
	if w < 44 {
		w = 44
	}
	if w > 110 {
		w = 110
	}
	return w
}

func (m *model) listViewportHeight() int {
	h := m.height - 14
	if h < 4 {
		h = 4
	}
	return h
}

func (m *model) ensureAppVisible() {
	vh := m.listViewportHeight()
	if m.appCursor < m.appScroll {
		m.appScroll = m.appCursor
	}
	if m.appCursor >= m.appScroll+vh {
		m.appScroll = m.appCursor - vh + 1
	}
	if m.appScroll < 0 {
		m.appScroll = 0
	}
}

func (m *model) ensureResidueVisible() {
	vh := m.listViewportHeight()
	if m.residueCursor < m.residueScroll {
		m.residueScroll = m.residueCursor
	}
	if m.residueCursor >= m.residueScroll+vh {
		m.residueScroll = m.residueCursor - vh + 1
	}
	if m.residueScroll < 0 {
		m.residueScroll = 0
	}
}

func (m *model) ensureCleanVisible() {
	vh := m.listViewportHeight()
	if m.cleanCursor < m.cleanScroll {
		m.cleanScroll = m.cleanCursor
	}
	if m.cleanCursor >= m.cleanScroll+vh {
		m.cleanScroll = m.cleanCursor - vh + 1
	}
	if m.cleanScroll < 0 {
		m.cleanScroll = 0
	}
}

func (m *model) selectedResidueBytes() (count int, total int64) {
	for i, item := range m.residueItems {
		if m.residueSelected[i] {
			count++
			total += item.SizeBytes
		}
	}
	return count, total
}

func (m *model) selectedCleanCount() int {
	var count int
	for i, tgt := range m.cleanTargets {
		if tgt.Available && m.cleanSelected[i] {
			count++
		}
	}
	return count
}

func (m *model) selectedCleanBytes() int64 {
	var total int64
	for i, tgt := range m.cleanTargets {
		if tgt.Available && m.cleanSelected[i] {
			total += tgt.EstimatedBytes
		}
	}
	return total
}

func (m *model) View() string {
	var body string
	var footer string
	var section string

	switch m.screen {
	case screenMenu:
		section = "Main Menu"
		body = m.viewMenu()
		footer = renderFooter("↑/↓", "navigate", "enter", "select", "q", "quit")

	case screenScanningDownloads, screenInstalling, screenScanningApps, screenScanningResidue, screenUninstalling, screenScanningClean, screenCleaning:
		section = "Working"
		body = m.viewBusy()
		footer = renderFooter("ctrl+c", "abort")

	case screenInstallList:
		section = "Install Local Software"
		body = m.viewInstallList()
		if m.installFiltering {
			footer = renderFooter("type", "filter", "↑/↓", "move", "enter", "keep filter", "esc", "clear")
		} else {
			footer = renderFooter("↑/↓", "navigate", "/", "filter", "enter", "install", "esc", "back", "q", "quit")
		}

	case screenInstallConfirm:
		section = "Confirm Install"
		body = m.viewInstallConfirm()
		footer = renderFooter("←/→", "switch", "enter", "confirm", "y/n", "quick choose", "esc", "back")

	case screenInstallResult:
		section = "Install Complete"
		body = m.viewInstallResult()
		footer = renderFooter("enter", "main menu", "q", "quit")

	case screenAppList:
		section = "Uninstall Application"
		body = m.viewAppList()
		if m.filtering {
			footer = renderFooter("type", "filter", "↑/↓", "move", "enter", "keep filter", "esc", "clear")
		} else {
			footer = renderFooter("↑/↓", "navigate", "/", "filter", "enter", "scan leftovers", "esc", "back", "q", "quit")
		}

	case screenResidue:
		section = "Leftover Residue"
		body = m.viewResidue()
		footer = renderFooter("↑/↓", "move", "space", "toggle", "a", "all/none", "enter", "confirm", "esc", "back")

	case screenUninstallConfirm:
		section = "Confirm Uninstall"
		body = m.viewUninstallConfirm()
		footer = renderFooter("←/→", "switch", "enter", "confirm", "y/n", "quick choose", "esc", "back")

	case screenUninstallResult:
		section = "Uninstall Complete"
		body = m.viewUninstallResult()
		footer = renderFooter("enter", "main menu", "q", "quit")

	case screenCleanList:
		section = "System Cleanup"
		body = m.viewCleanList()
		footer = renderFooter("↑/↓", "move", "space", "toggle", "a", "all/none", "enter", "confirm", "esc", "back")

	case screenCleanConfirm:
		section = "Confirm Cleanup"
		body = m.viewCleanConfirm()
		footer = renderFooter("←/→", "switch", "enter", "confirm", "y/n", "quick choose", "esc", "back")

	case screenCleanResult:
		section = "Cleanup Complete"
		body = m.viewCleanResult()
		footer = renderFooter("enter", "main menu", "q", "quit")
	}

	header := renderHeader(m.ui.DryRun, section)
	return lipgloss.NewStyle().Padding(1, 2).Render(header + "\n" + body + "\n\n" + footer)
}

func (m *model) viewMenu() string {
	var rows []string
	for i, opt := range mainMenuOptions {
		cursor := "  "
		label := styleNormalRow.Render(opt.label)
		desc := styleMuted.Render(opt.desc)
		if i == m.menuCursor {
			cursor = styleCursor.Render("▸ ")
			label = styleLogoGreen.Render(opt.label)
		}
		rows = append(rows, cursor+label+"\n    "+desc)
	}
	return styleBox.Width(m.contentWidth()).Render(strings.Join(rows, "\n\n"))
}

func (m *model) viewBusy() string {
	content := m.spinner.View() + " " + styleTitle.Render(m.scanLabel) + "\n\n" + m.progress.View()
	return styleBox.Width(m.contentWidth()).Render(content)
}

func (m *model) viewInstallList() string {
	w := m.contentWidth()
	var b strings.Builder

	if m.installFiltering {
		b.WriteString(styleFilterPrompt.Render("/ ") + m.installFilter.View() + "\n")
	} else if q := m.installFilter.Value(); q != "" {
		b.WriteString(styleMuted.Render("Filter: ") + styleLogoPink.Render(q) + styleMuted.Render("  (esc to clear)") + "\n")
	} else {
		b.WriteString(styleMuted.Render(fmt.Sprintf("%d package(s)/archive(s) in ~/Downloads  •  press '/' to filter", len(m.filteredCandidates))) + "\n")
	}

	for _, warn := range m.installWarnings {
		b.WriteString(styleWarning.Render("⚠ "+warn.String()) + "\n")
	}
	b.WriteString("\n")

	if len(m.filteredCandidates) == 0 {
		b.WriteString(styleMuted.Render("No supported installers (.AppImage, .tar.*, .zip, .rpm, .deb, .pkg.tar.zst, .flatpak) found."))
		return styleBox.Width(w).Render(b.String())
	}

	innerW := w - 6
	vh := m.listViewportHeight()
	end := m.installScroll + vh
	if end > len(m.filteredCandidates) {
		end = len(m.filteredCandidates)
	}

	for i := m.installScroll; i < end; i++ {
		cand := m.filteredCandidates[i]
		badge := renderInstallBadge(cand)
		sizeStr := FormatBytes(cand.SizeBytes)
		nameMax := innerW - 32
		if nameMax < 16 {
			nameMax = 16
		}
		nameStr := truncateText(cand.Name, nameMax)

		left := fmt.Sprintf("  %s %s", badge, nameStr)
		if i == m.installCursor {
			left = fmt.Sprintf("%s%s %s", styleCursor.Render("▸ "), badge, styleLogoGreen.Render(nameStr))
		}

		gap := innerW - lipgloss.Width(left) - len(sizeStr)
		if gap < 1 {
			gap = 1
		}
		line := left + strings.Repeat(" ", gap) + styleSize.Render(sizeStr)
		if i == m.installCursor {
			pathLine := "                " + styleMuted.Render(truncateText(cand.Path, innerW-18))
			line = styleSelectedRow.Width(innerW).Render(line) + "\n" + pathLine
		}
		b.WriteString(line)
		if i < end-1 {
			b.WriteString("\n")
		}
	}

	if len(m.filteredCandidates) > vh {
		b.WriteString("\n\n" + styleMuted.Render(fmt.Sprintf("Showing %d–%d of %d", m.installScroll+1, end, len(m.filteredCandidates))))
	}

	return styleBox.Width(w).Render(b.String())
}

func (m *model) viewInstallConfirm() string {
	cand := m.selectedCandidate
	plan := m.installPlan

	var b strings.Builder
	if m.ui.DryRun {
		b.WriteString(styleDryRunBadge.Render("DRY-RUN MODE — NO CHANGES WILL BE MADE") + "\n\n")
	} else {
		b.WriteString(styleTitle.Render("CONFIRM INSTALLATION") + "\n\n")
	}

	b.WriteString(fmt.Sprintf("App Name:     %s %s\n", renderInstallBadge(cand), styleTitle.Render(cand.Name)))
	b.WriteString(fmt.Sprintf("Source File:  %s\n", styleMuted.Render(cand.Path)))
	b.WriteString(fmt.Sprintf("Target Path:  %s\n", styleLogoGreen.Render(plan.InstallDir)))
	if plan.SymlinkPath != "" {
		b.WriteString(fmt.Sprintf("CLI Symlink:  %s\n", styleMuted.Render(plan.SymlinkPath)))
	}
	if plan.DesktopFile != "" {
		b.WriteString(fmt.Sprintf("Launcher:     %s\n", styleMuted.Render(plan.DesktopFile)))
	}
	if cand.DetectedExec != "" {
		b.WriteString(fmt.Sprintf("Binary:       %s\n", styleMuted.Render(cand.DetectedExec)))
	} else if cand.Kind == installer.KindArchive {
		b.WriteString(fmt.Sprintf("Binary:       %s\n", styleMuted.Render("auto-detected after extraction")))
	}
	if cand.DetectedIcon != "" {
		b.WriteString(fmt.Sprintf("Icon:         %s\n", styleMuted.Render(cand.DetectedIcon)))
	} else if cand.Kind == installer.KindArchive || cand.Kind == installer.KindAppImage {
		b.WriteString(fmt.Sprintf("Icon:         %s\n", styleMuted.Render("auto-detected or fallback icon")))
	}
	b.WriteString("\n")

	yesBtn := styleBtnInactive.Render("Install")
	noBtn := styleBtnInactive.Render("Cancel")
	if m.confirmCursor == 0 {
		if m.ui.DryRun {
			yesBtn = styleBtnActiveGreen.Render("Simulate Install")
		} else {
			yesBtn = styleBtnActiveGreen.Render("Install")
		}
	} else {
		noBtn = styleBtnActive.Render("Cancel")
	}
	b.WriteString(yesBtn + "   " + noBtn)

	return styleConfirmBox.Width(m.contentWidth()).Render(b.String())
}

func (m *model) viewInstallResult() string {
	res := m.installResult
	var b strings.Builder

	switch {
	case res.Err != nil:
		b.WriteString(styleError.Render("✖ Install failed: "+res.Err.Error()) + "\n")
	case res.DryRun:
		b.WriteString(styleSuccess.Render("✓ [DRY-RUN] Simulated install of "+res.AppName) + "\n")
		b.WriteString(styleMuted.Render("No files, symlinks, or packages were modified.") + "\n")
	default:
		b.WriteString(styleSuccess.Render("✓ Installed "+res.AppName) + "\n")
	}

	if res.InstallDir != "" {
		b.WriteString("Installed to: " + styleLogoGreen.Render(res.InstallDir) + "\n")
	}
	if res.SymlinkPath != "" {
		b.WriteString("CLI symlink:  " + styleMuted.Render(res.SymlinkPath) + "\n")
	}
	if res.DesktopFile != "" {
		b.WriteString("Launcher:     " + styleMuted.Render(res.DesktopFile) + "\n")
	}

	if len(res.Warnings) > 0 {
		b.WriteString("\n")
		for _, w := range res.Warnings {
			b.WriteString(styleWarning.Render("⚠ "+w.String()) + "\n")
		}
	}

	return styleBox.Width(m.contentWidth()).Render(strings.TrimRight(b.String(), "\n"))
}

func (m *model) viewAppList() string {
	w := m.contentWidth()
	var b strings.Builder

	// Filter bar
	if m.filtering {
		b.WriteString(styleFilterPrompt.Render("/ ") + m.filter.View() + "\n")
	} else if q := m.filter.Value(); q != "" {
		b.WriteString(styleMuted.Render("Filter: ") + styleLogoPink.Render(q) + styleMuted.Render("  (esc to clear)") + "\n")
	} else {
		b.WriteString(styleMuted.Render(fmt.Sprintf("%d app(s) found  •  press '/' to filter", len(m.filteredApps))) + "\n")
	}

	if m.appErr != nil {
		b.WriteString(styleError.Render("Error: "+m.appErr.Error()) + "\n")
	}
	for _, warn := range m.appWarnings {
		b.WriteString(styleWarning.Render("⚠ "+warn.String()) + "\n")
	}
	b.WriteString("\n")

	if len(m.filteredApps) == 0 {
		b.WriteString(styleMuted.Render("No matching applications."))
		return styleBox.Width(w).Render(b.String())
	}

	innerW := w - 6
	vh := m.listViewportHeight()
	end := m.appScroll + vh
	if end > len(m.filteredApps) {
		end = len(m.filteredApps)
	}

	for i := m.appScroll; i < end; i++ {
		app := m.filteredApps[i]
		badge := renderSourceBadge(app.Source)
		sizeStr := FormatBytes(app.SizeBytes)
		nameMax := innerW - 30
		if nameMax < 16 {
			nameMax = 16
		}
		nameStr := truncateText(app.Name, nameMax)

		left := fmt.Sprintf("  %s %s", badge, nameStr)
		if i == m.appCursor {
			left = fmt.Sprintf("%s%s %s", styleCursor.Render("▸ "), badge, styleLogoGreen.Render(nameStr))
		}

		gap := innerW - lipgloss.Width(left) - len(sizeStr)
		if gap < 1 {
			gap = 1
		}
		line := left + strings.Repeat(" ", gap) + styleSize.Render(sizeStr)
		if i == m.appCursor {
			idLine := "              " + styleMuted.Render(truncateText(app.ID, innerW-16))
			line = styleSelectedRow.Width(innerW).Render(line) + "\n" + idLine
		}
		b.WriteString(line)
		if i < end-1 {
			b.WriteString("\n")
		}
	}

	if len(m.filteredApps) > vh {
		b.WriteString("\n\n" + styleMuted.Render(fmt.Sprintf("Showing %d–%d of %d", m.appScroll+1, end, len(m.filteredApps))))
	}

	return styleBox.Width(w).Render(b.String())
}

func (m *model) viewResidue() string {
	w := m.contentWidth()
	innerW := w - 6
	var b strings.Builder

	b.WriteString(renderSourceBadge(m.selectedApp.Source) + " " + styleTitle.Render(m.selectedApp.Name) + "\n")
	b.WriteString(styleMuted.Render(m.selectedApp.ID) + "\n\n")

	for _, warn := range m.residueWarnings {
		b.WriteString(styleWarning.Render("⚠ "+warn.String()) + "\n")
	}

	if len(m.residueItems) == 0 {
		b.WriteString(styleMuted.Render("No leftover residue files found.") + "\n")
	} else {
		cnt, total := m.selectedResidueBytes()
		b.WriteString(styleSubtitle.Render(fmt.Sprintf("Selected %d/%d leftover item(s)  •  ", cnt, len(m.residueItems))) +
			styleSizeAccent.Render(FormatBytes(total)) + "\n\n")

		vh := m.listViewportHeight()
		end := m.residueScroll + vh
		if end > len(m.residueItems) {
			end = len(m.residueItems)
		}
		for i := m.residueScroll; i < end; i++ {
			item := m.residueItems[i]
			cursor := "  "
			if i == m.residueCursor {
				cursor = styleCursor.Render("▸ ")
			}
			check := styleCheckOff.Render("[ ]")
			if m.residueSelected[i] {
				check = styleCheckOn.Render("[✓]")
			}
			kind := styleMuted.Render(fmt.Sprintf("[%-12s]", item.Kind))
			sizeStr := FormatBytes(item.SizeBytes)
			pathMax := innerW - 28 - len(sizeStr)
			if pathMax < 16 {
				pathMax = 16
			}
			pathStr := truncateText(item.Path, pathMax)

			left := fmt.Sprintf("%s%s %s %s", cursor, check, kind, pathStr)
			gap := innerW - lipgloss.Width(left) - len(sizeStr)
			if gap < 1 {
				gap = 1
			}
			line := left + strings.Repeat(" ", gap) + styleSize.Render(sizeStr)
			if i == m.residueCursor {
				line = styleSelectedRow.Width(innerW).Render(line)
			}
			b.WriteString(line + "\n")
		}
	}

	if m.selectedApp.Source == apps.SourceFlatpak {
		fpIdx := len(m.residueItems)
		cursor := "  "
		if m.residueCursor == fpIdx {
			cursor = styleCursor.Render("▸ ")
		}
		check := styleCheckOff.Render("[ ]")
		if m.deleteFlatpakData {
			check = styleCheckOn.Render("[✓]")
		}
		line := fmt.Sprintf("%s%s %s", cursor, check, styleLogoPink.Render("Delete Flatpak user data (--delete-data)"))
		if m.residueCursor == fpIdx {
			line = styleSelectedRow.Width(innerW).Render(line)
		}
		b.WriteString("\n" + line)
	}

	return styleBox.Width(w).Render(strings.TrimRight(b.String(), "\n"))
}

func (m *model) viewUninstallConfirm() string {
	cnt, resBytes := m.selectedResidueBytes()
	estTotal := m.selectedApp.SizeBytes + resBytes

	var b strings.Builder
	if m.ui.DryRun {
		b.WriteString(styleDryRunBadge.Render("DRY-RUN MODE — NO CHANGES WILL BE MADE") + "\n\n")
	} else {
		b.WriteString(styleDangerBadge.Render("CONFIRM REMOVAL") + "\n\n")
	}
	b.WriteString(fmt.Sprintf("Application:  %s %s\n", renderSourceBadge(m.selectedApp.Source), styleTitle.Render(m.selectedApp.Name)))
	b.WriteString(fmt.Sprintf("Package/ID:   %s\n", styleMuted.Render(m.selectedApp.ID)))
	b.WriteString(fmt.Sprintf("Leftovers:    %d selected (%s)\n", cnt, FormatBytes(resBytes)))
	if m.selectedApp.Source == apps.SourceFlatpak {
		b.WriteString(fmt.Sprintf("Flatpak data: --delete-data=%t\n", m.deleteFlatpakData))
	}
	b.WriteString("\nTotal space to free: " + styleSizeAccent.Render(FormatBytes(estTotal)) + "\n\n")

	yesBtn := styleBtnInactive.Render("Uninstall")
	noBtn := styleBtnInactive.Render("Cancel")
	if m.confirmCursor == 0 {
		if m.ui.DryRun {
			yesBtn = styleBtnActiveGreen.Render("Simulate Uninstall")
		} else {
			yesBtn = styleBtnActive.Render("Uninstall")
		}
	} else {
		noBtn = styleBtnActiveGreen.Render("Cancel")
	}
	b.WriteString(yesBtn + "   " + noBtn)

	return styleConfirmBox.Width(m.contentWidth()).Render(b.String())
}

func (m *model) viewUninstallResult() string {
	res := m.uninstallResult
	var b strings.Builder

	switch {
	case res.Err != nil:
		b.WriteString(styleError.Render("✖ Uninstall failed: "+res.Err.Error()) + "\n")
	case res.DryRun:
		b.WriteString(styleSuccess.Render("✓ [DRY-RUN] Simulated uninstall of "+res.Target) + "\n")
		b.WriteString(styleMuted.Render("No files or packages were modified.") + "\n")
	default:
		b.WriteString(styleSuccess.Render("✓ Uninstalled "+res.Target) + "\n")
		b.WriteString("Space freed: " + styleSizeAccent.Render(FormatBytes(res.FreedBytes)) + "\n")
	}

	if len(res.Warnings) > 0 {
		b.WriteString("\n")
		for _, w := range res.Warnings {
			b.WriteString(styleWarning.Render("⚠ "+w.String()) + "\n")
		}
	}

	return styleBox.Width(m.contentWidth()).Render(strings.TrimRight(b.String(), "\n"))
}

func (m *model) viewCleanList() string {
	w := m.contentWidth()
	innerW := w - 6
	var b strings.Builder

	for _, warn := range m.cleanWarnings {
		b.WriteString(styleWarning.Render("⚠ "+warn.String()) + "\n")
	}

	if len(m.cleanTargets) == 0 {
		b.WriteString(styleMuted.Render("No cleanup targets available."))
		return styleBox.Width(w).Render(b.String())
	}

	b.WriteString(styleSubtitle.Render(fmt.Sprintf("Selected %d target(s)  •  Est. ", m.selectedCleanCount())) +
		styleSizeAccent.Render(FormatBytes(m.selectedCleanBytes())) + "\n\n")

	for i, tgt := range m.cleanTargets {
		cursor := "  "
		if i == m.cleanCursor {
			cursor = styleCursor.Render("▸ ")
		}
		check := styleCheckOff.Render("[ ]")
		if tgt.Available && m.cleanSelected[i] {
			check = styleCheckOn.Render("[✓]")
		}

		label := tgt.Label
		sizeStr := FormatBytes(tgt.EstimatedBytes)
		if tgt.EstimatedBytes == 0 {
			sizeStr = "varies"
		}
		if !tgt.Available {
			label = styleMuted.Render(label)
			sizeStr = "unavailable"
		}

		left := fmt.Sprintf("%s%s %s", cursor, check, label)
		gap := innerW - lipgloss.Width(left) - len(sizeStr)
		if gap < 1 {
			gap = 1
		}
		line := left + strings.Repeat(" ", gap) + styleSize.Render(sizeStr)
		if i == m.cleanCursor {
			line = styleSelectedRow.Width(innerW).Render(line)
		}
		b.WriteString(line)
		if i < len(m.cleanTargets)-1 {
			b.WriteString("\n")
		}
	}

	return styleBox.Width(w).Render(b.String())
}

func (m *model) viewCleanConfirm() string {
	var b strings.Builder
	if m.ui.DryRun {
		b.WriteString(styleDryRunBadge.Render("DRY-RUN MODE — NO CHANGES WILL BE MADE") + "\n\n")
	} else {
		b.WriteString(styleDangerBadge.Render("CONFIRM SYSTEM CLEANUP") + "\n\n")
	}
	b.WriteString(fmt.Sprintf("Targets selected: %d\n", m.selectedCleanCount()))
	b.WriteString("Estimated space:  " + styleSizeAccent.Render(FormatBytes(m.selectedCleanBytes())) + "\n\n")

	yesBtn := styleBtnInactive.Render("Clean Now")
	noBtn := styleBtnInactive.Render("Cancel")
	if m.confirmCursor == 0 {
		if m.ui.DryRun {
			yesBtn = styleBtnActiveGreen.Render("Simulate Clean")
		} else {
			yesBtn = styleBtnActive.Render("Clean Now")
		}
	} else {
		noBtn = styleBtnActiveGreen.Render("Cancel")
	}
	b.WriteString(yesBtn + "   " + noBtn)

	return styleConfirmBox.Width(m.contentWidth()).Render(b.String())
}

func (m *model) viewCleanResult() string {
	var b strings.Builder
	var totalFreed int64

	for _, res := range m.cleanResults {
		switch {
		case res.Err != nil:
			b.WriteString(styleError.Render("✖ "+res.Target+": "+res.Err.Error()) + "\n")
		case res.Skipped:
			b.WriteString(styleMuted.Render("– "+res.Target+" (skipped)") + "\n")
		case res.DryRun:
			b.WriteString(styleSuccess.Render("✓ [DRY-RUN] "+res.Target) + styleMuted.Render(" (no changes made)") + "\n")
		default:
			totalFreed += res.FreedBytes
			b.WriteString(styleSuccess.Render("✓ "+res.Target) + "  " + styleSizeAccent.Render(FormatBytes(res.FreedBytes)) + "\n")
		}
		for _, w := range res.Warnings {
			b.WriteString("  " + styleWarning.Render("⚠ "+w.String()) + "\n")
		}
	}

	b.WriteString("\n")
	if m.ui.DryRun {
		b.WriteString(styleDryRunBadge.Render("DRY-RUN COMPLETE — 0 B MODIFIED"))
	} else {
		b.WriteString("Total reclaimed: " + styleSizeAccent.Render(FormatBytes(totalFreed)))
	}

	return styleBox.Width(m.contentWidth()).Render(b.String())
}
