package ui

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"f-man/internal/apps"
	"f-man/internal/cleaner"
	"f-man/internal/installer"
	"f-man/internal/scanner"
)

// UI configures and runs f-man's interactive Bubble Tea terminal interface.
type UI struct {
	In     io.Reader
	Out    io.Writer
	DryRun bool

	Discover      func() ([]apps.App, []apps.Warning, error)
	Scan          func(apps.App) scanner.ScanResult
	Uninstall     func(cleaner.UninstallOptions) cleaner.ActionResult
	PlanCleanup   func() ([]cleaner.CleanupTarget, []apps.Warning)
	RunCleanup    func([]cleaner.CleanupTarget, bool) []cleaner.ActionResult
	ScanDownloads func(dir string) ([]installer.Candidate, []apps.Warning)
	InstallLocal  func(installer.Candidate, installer.InstallOptions) installer.InstallResult
}

// New returns a UI configured with stdin/stdout and the real backend packages.
func New(dryRun bool) *UI {
	return &UI{
		In:            os.Stdin,
		Out:           os.Stdout,
		DryRun:        dryRun,
		Discover:      apps.Discover,
		Scan:          scanner.Scan,
		Uninstall:     cleaner.UninstallApp,
		PlanCleanup:   cleaner.PlanCleanup,
		RunCleanup:    cleaner.RunCleanup,
		ScanDownloads: installer.ScanDownloads,
		InstallLocal:  installer.Install,
	}
}

// RunMenu launches the interactive main menu.
func (u *UI) RunMenu() error {
	return u.run("menu")
}

// RunInstall launches the interactive local package/archive install flow.
func (u *UI) RunInstall() error {
	return u.run("install")
}

// RunUninstall launches the interactive uninstall flow.
func (u *UI) RunUninstall() error {
	return u.run("uninstall")
}

// RunClean launches the interactive system cleanup flow.
func (u *UI) RunClean() error {
	return u.run("clean")
}

func (u *UI) run(startMode string) error {
	in := u.In
	if in == nil {
		in = os.Stdin
	}
	out := u.Out
	if out == nil {
		out = os.Stdout
	}

	if !isTTY(in) {
		tag := ""
		if u.DryRun {
			tag = " [DRY-RUN]"
		}
		_, _ = fmt.Fprintf(out, "f-man%s: interactive TTY required (mode=%s). Cancelled.\n", tag, startMode)
		return nil
	}

	m := newModel(u, startMode)
	p := tea.NewProgram(
		m,
		tea.WithAltScreen(),
		tea.WithInput(in),
		tea.WithOutput(out),
	)
	_, err := p.Run()
	return err
}

func isTTY(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func filterApps(list []apps.App, query string) []apps.App {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return list
	}
	var out []apps.App
	for _, a := range list {
		if strings.Contains(strings.ToLower(a.Name), q) ||
			strings.Contains(strings.ToLower(a.ID), q) ||
			strings.Contains(strings.ToLower(string(a.Source)), q) {
			out = append(out, a)
		}
	}
	return out
}

func filterCandidates(list []installer.Candidate, query string) []installer.Candidate {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return list
	}
	var out []installer.Candidate
	for _, c := range list {
		if strings.Contains(strings.ToLower(c.Name), q) ||
			strings.Contains(strings.ToLower(c.Path), q) ||
			strings.Contains(strings.ToLower(string(c.Kind)), q) {
			out = append(out, c)
		}
	}
	return out
}

// FormatBytes formats a byte count into a concise human-readable string.
func FormatBytes(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	div := float64(unit)
	exp := 0
	for n := float64(bytes) / unit; n >= unit && exp < len(units)-1; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %s", float64(bytes)/div, units[exp])
}

// ParseSelection parses 1-based user selections ("all", "none", "1,3", "2-4")
// into sorted, deduplicated 0-based indices bounded by [0, max).
func ParseSelection(input string, max int) ([]int, error) {
	if max <= 0 {
		return nil, nil
	}
	raw := strings.ToLower(strings.TrimSpace(input))
	if raw == "" || raw == "none" || raw == "0" {
		return nil, nil
	}
	if raw == "all" || raw == "*" {
		out := make([]int, max)
		for i := 0; i < max; i++ {
			out[i] = i
		}
		return out, nil
	}

	seen := make(map[int]struct{})
	for _, part := range strings.Split(raw, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		if startStr, endStr, isRange := strings.Cut(tok, "-"); isRange {
			start, err := strconv.Atoi(strings.TrimSpace(startStr))
			if err != nil {
				return nil, fmt.Errorf("invalid range start %q", startStr)
			}
			end, err := strconv.Atoi(strings.TrimSpace(endStr))
			if err != nil {
				return nil, fmt.Errorf("invalid range end %q", endStr)
			}
			if start < 1 || end < 1 || start > max || end > max || start > end {
				return nil, fmt.Errorf("range %d-%d out of bounds (1-%d)", start, end, max)
			}
			for i := start; i <= end; i++ {
				seen[i-1] = struct{}{}
			}
			continue
		}

		n, err := strconv.Atoi(tok)
		if err != nil {
			return nil, fmt.Errorf("invalid index %q", tok)
		}
		if n < 1 || n > max {
			return nil, fmt.Errorf("index %d out of bounds (1-%d)", n, max)
		}
		seen[n-1] = struct{}{}
	}

	out := make([]int, 0, len(seen))
	for i := range seen {
		out = append(out, i)
	}
	sort.Ints(out)
	return out, nil
}
