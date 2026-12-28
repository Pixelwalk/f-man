package cleaner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"f-man/internal/apps"
	"f-man/internal/sysinfo"
)

const (
	TargetDNFCache       = "dnf-cache"
	TargetAPTCache       = "apt-cache"
	TargetPacmanCache    = "pacman-cache"
	TargetOrphanPackages = "orphan-packages"
	TargetFlatpakUnused  = "flatpak-unused"
	TargetThumbnails     = "thumbnails"
	TargetTrash          = "trash"
	TargetJournal        = "journal"
)

// CommandRunner executes an external command and returns its combined output.
type CommandRunner func(name string, args ...string) ([]byte, error)

// UninstallOptions configures a single application uninstall operation.
type UninstallOptions struct {
	App               apps.App
	ResiduePaths      []string
	DeleteFlatpakData bool
	DryRun            bool
}

// CleanupTarget describes a system-wide cleanup item and its estimated size.
type CleanupTarget struct {
	ID             string
	Label          string
	Kind           string
	EstimatedBytes int64
	Available      bool
}

// ActionResult summarizes the outcome of an uninstall or cleanup action.
type ActionResult struct {
	Target     string
	FreedBytes int64
	Skipped    bool
	DryRun     bool
	Warnings   []apps.Warning
	Err        error
}

// Cleaner executes app uninstalls and system cleanup operations.
type Cleaner struct {
	Run             CommandRunner
	LookPath        func(file string) (string, error)
	HomeDir         string
	TempDirs        []string
	DNFCacheDirs    []string
	APTCacheDirs    []string
	PacmanCacheDirs []string
	DryRun          bool
}

// NewCleaner returns a Cleaner configured with standard Linux defaults.
func NewCleaner(dryRun bool) *Cleaner {
	home, _ := os.UserHomeDir()
	return &Cleaner{
		Run:             defaultRunner,
		LookPath:        exec.LookPath,
		HomeDir:         home,
		TempDirs:        []string{"/tmp"},
		DNFCacheDirs:    []string{"/var/cache/dnf", "/var/cache/libdnf5"},
		APTCacheDirs:    []string{"/var/cache/apt/archives"},
		PacmanCacheDirs: []string{"/var/cache/pacman/pkg"},
		DryRun:          dryRun,
	}
}

func defaultRunner(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// UninstallApp removes an app and validated residue paths using default settings.
func UninstallApp(opts UninstallOptions) ActionResult {
	return NewCleaner(opts.DryRun).UninstallApp(opts)
}

// PlanCleanup inspects available system cleanup targets using default settings.
func PlanCleanup() ([]CleanupTarget, []apps.Warning) {
	return NewCleaner(false).PlanCleanup()
}

// RunCleanup executes the selected system cleanup targets using default settings.
func RunCleanup(targets []CleanupTarget, dryRun bool) []ActionResult {
	return NewCleaner(dryRun).RunCleanup(targets, dryRun)
}

func (c *Cleaner) runner() CommandRunner {
	if c.Run != nil {
		return c.Run
	}
	return defaultRunner
}

func (c *Cleaner) lookPath(file string) (string, error) {
	if c.LookPath != nil {
		return c.LookPath(file)
	}
	return exec.LookPath(file)
}

// UninstallApp uninstalls the given app and deletes any validated residue paths.
func (c *Cleaner) UninstallApp(opts UninstallOptions) ActionResult {
	dryRun := opts.DryRun || c.DryRun
	res := ActionResult{
		Target: opts.App.ID,
		DryRun: dryRun,
	}

	if res.Target == "" {
		res.Target = opts.App.Name
	}

	switch opts.App.Source {
	case apps.SourceFlatpak:
		args := []string{"uninstall", "-y"}
		if opts.DeleteFlatpakData {
			args = append(args, "--delete-data")
		}
		args = append(args, opts.App.ID)
		if !dryRun {
			if _, err := c.runner()("flatpak", args...); err != nil {
				res.Err = fmt.Errorf("flatpak uninstall failed: %w", err)
				return res
			}
			res.FreedBytes += opts.App.SizeBytes
		}

	case apps.SourceRPM:
		args := []string{"dnf", "remove", "-y", opts.App.ID}
		if !dryRun {
			if _, err := c.runner()("sudo", args...); err != nil {
				res.Err = fmt.Errorf("dnf remove failed: %w", err)
				return res
			}
			res.FreedBytes += opts.App.SizeBytes
		}

	case apps.SourceDEB:
		args := []string{"apt", "remove", "-y", opts.App.ID}
		if !dryRun {
			if _, err := c.runner()("sudo", args...); err != nil {
				res.Err = fmt.Errorf("apt remove failed: %w", err)
				return res
			}
			res.FreedBytes += opts.App.SizeBytes
		}

	case apps.SourcePacman:
		args := []string{"pacman", "-Rns", "--noconfirm", opts.App.ID}
		if !dryRun {
			if _, err := c.runner()("sudo", args...); err != nil {
				res.Err = fmt.Errorf("pacman remove failed: %w", err)
				return res
			}
			res.FreedBytes += opts.App.SizeBytes
		}

	case apps.SourceAppImage:
		appPath := opts.App.ID
		if appPath == "" {
			appPath = opts.App.ExecPath
		}
		if appPath == "" {
			res.Err = errors.New("appimage path is empty")
			return res
		}
		info, err := os.Lstat(appPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				res.Warnings = append(res.Warnings, apps.Warning{
					Source:  apps.SourceAppImage,
					Message: fmt.Sprintf("AppImage not found: %s", appPath),
				})
			} else {
				res.Err = fmt.Errorf("stat appimage %s: %w", appPath, err)
				return res
			}
		} else if !dryRun {
			size := info.Size()
			if err := os.Remove(appPath); err != nil {
				res.Err = fmt.Errorf("remove appimage %s: %w", appPath, err)
				return res
			}
			res.FreedBytes += size
		}

	case apps.SourceLocal:
		if err := c.uninstallLocal(opts.App, dryRun, &res); err != nil {
			res.Err = err
			return res
		}

	default:
		res.Err = fmt.Errorf("unsupported app source %q", opts.App.Source)
		return res
	}

	protected := c.protectedPaths()
	for _, rawPath := range opts.ResiduePaths {
		cleaned, err := validateResiduePath(rawPath, protected)
		if err != nil {
			res.Warnings = append(res.Warnings, apps.Warning{
				Source:  opts.App.Source,
				Message: fmt.Sprintf("skipped residue path %q", rawPath),
				Err:     err,
			})
			continue
		}

		if dryRun {
			continue
		}

		size, sizeWarns := calcPathSize(cleaned, opts.App.Source)
		res.Warnings = append(res.Warnings, sizeWarns...)

		if err := os.RemoveAll(cleaned); err != nil {
			res.Warnings = append(res.Warnings, apps.Warning{
				Source:  opts.App.Source,
				Message: fmt.Sprintf("could not remove %s", cleaned),
				Err:     err,
			})
			continue
		}
		res.FreedBytes += size
	}

	return res
}

// PlanCleanup returns metadata and estimated reclaimable bytes for supported
// Linux system cleanup targets.
func (c *Cleaner) PlanCleanup() ([]CleanupTarget, []apps.Warning) {
	var (
		targets  []CleanupTarget
		warnings []apps.Warning
	)

	// 1. Native package manager cache(s)
	_, dnfErr := c.lookPath("dnf")
	_, aptErr := c.lookPath("apt")
	if aptErr != nil {
		_, aptErr = c.lookPath("apt-get")
	}
	_, pacErr := c.lookPath("pacman")

	addedPM := false
	if dnfErr == nil {
		addedPM = true
		tgt, war := c.cacheDirTarget(TargetDNFCache, "DNF Package Cache", c.dnfCacheDirs(), apps.SourceRPM, true)
		targets = append(targets, tgt)
		warnings = append(warnings, war...)
	}
	if aptErr == nil {
		addedPM = true
		tgt, war := c.cacheDirTarget(TargetAPTCache, "APT Package Cache", c.aptCacheDirs(), apps.SourceDEB, true)
		targets = append(targets, tgt)
		warnings = append(warnings, war...)
	}
	if pacErr == nil {
		addedPM = true
		tgt, war := c.cacheDirTarget(TargetPacmanCache, "Pacman Package Cache", c.pacmanCacheDirs(), apps.SourcePacman, true)
		targets = append(targets, tgt)
		warnings = append(warnings, war...)
	}
	if !addedPM {
		tgt, war := c.cacheDirTarget(TargetDNFCache, "Package Manager Cache", c.dnfCacheDirs(), "", false)
		targets = append(targets, tgt)
		warnings = append(warnings, war...)
	}

	// 2. Unused Flatpak runtimes
	fpTarget := CleanupTarget{
		ID:    TargetFlatpakUnused,
		Label: "Unused Flatpak Runtimes",
		Kind:  "flatpak",
	}
	if _, err := c.lookPath("flatpak"); err == nil {
		fpTarget.Available = true
	}
	targets = append(targets, fpTarget)

	// 3. Thumbnails cache
	thumbTarget := CleanupTarget{
		ID:    TargetThumbnails,
		Label: "Thumbnail Cache",
		Kind:  "cache",
	}
	if c.HomeDir != "" {
		thumbDir := filepath.Join(filepath.Clean(c.HomeDir), ".cache", "thumbnails")
		if info, err := os.Stat(thumbDir); err == nil && info.IsDir() {
			thumbTarget.Available = true
			sz, war := calcPathSize(thumbDir, "")
			thumbTarget.EstimatedBytes = sz
			warnings = append(warnings, war...)
		}
	}
	targets = append(targets, thumbTarget)

	// 4. User Trash
	trashTarget := CleanupTarget{
		ID:    TargetTrash,
		Label: "User Trash",
		Kind:  "trash",
	}
	if c.HomeDir != "" {
		trashRoot := filepath.Join(filepath.Clean(c.HomeDir), ".local", "share", "Trash")
		var exists bool
		for _, sub := range []string{"files", "info"} {
			dir := filepath.Join(trashRoot, sub)
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				exists = true
				sz, war := calcPathSize(dir, "")
				trashTarget.EstimatedBytes += sz
				warnings = append(warnings, war...)
			}
		}
		trashTarget.Available = exists
	}
	targets = append(targets, trashTarget)

	// 5. Systemd journal
	journalTarget := CleanupTarget{
		ID:    TargetJournal,
		Label: "Systemd Journal (older than 7d)",
		Kind:  "journal",
	}
	if _, err := c.lookPath("journalctl"); err == nil {
		journalTarget.Available = true
	}
	targets = append(targets, journalTarget)

	// 6. Unused / orphan packages (opt-in in UI)
	if orphanTarget, ok := c.planOrphanPackages(); ok {
		targets = append(targets, orphanTarget)
	}

	return targets, warnings
}

func (c *Cleaner) planOrphanPackages() (CleanupTarget, bool) {
	info := sysinfo.Detect(c.lookPath)
	pm := info.Primary()
	if pm == sysinfo.PMNone {
		return CleanupTarget{}, false
	}

	tgt := CleanupTarget{
		ID:        TargetOrphanPackages,
		Label:     "Unused / Orphan Packages",
		Kind:      "packages",
		Available: true,
	}

	switch pm {
	case sysinfo.PMDNF:
		out, _ := c.runner()("dnf", "autoremove", "--assumeno")
		if n, ok := countDNFOrphans(string(out)); ok {
			tgt.Label = fmt.Sprintf("Unused / Orphan Packages (%d found)", n)
		}
	case sysinfo.PMAPT:
		out, _ := c.runner()("apt-get", "-s", "autoremove")
		if n, ok := countAPTOrphans(string(out)); ok {
			tgt.Label = fmt.Sprintf("Unused / Orphan Packages (%d found)", n)
		}
	case sysinfo.PMPacman:
		out, err := c.runner()("pacman", "-Qdtq")
		if err == nil || len(bytesTrimSpace(out)) > 0 {
			orphans := parseNonEmptyLines(string(out))
			tgt.Label = fmt.Sprintf("Unused / Orphan Packages (%d found)", len(orphans))
		}
	}

	return tgt, true
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func parseNonEmptyLines(output string) []string {
	var out []string
	for _, line := range strings.Split(output, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// countDNFOrphans parses DNF autoremove --assumeno output for the number of
// unused packages to remove.
func countDNFOrphans(output string) (int, bool) {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "nothing to do") {
		return 0, true
	}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		tl := strings.ToLower(trimmed)
		if strings.HasPrefix(tl, "remove ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				var n int
				if _, err := fmt.Sscanf(fields[1], "%d", &n); err == nil {
					return n, true
				}
			}
		}
	}
	return 0, false
}

// countAPTOrphans parses `apt-get -s autoremove` output for packages to remove.
func countAPTOrphans(output string) (int, bool) {
	var remvCount int
	var sawSummary bool
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Remv ") {
			remvCount++
			continue
		}
		if strings.Contains(trimmed, " to remove") {
			sawSummary = true
			for _, part := range strings.Split(trimmed, ",") {
				p := strings.TrimSpace(part)
				if strings.HasSuffix(p, "to remove") {
					var n int
					if _, err := fmt.Sscanf(p, "%d", &n); err == nil {
						return n, true
					}
				}
			}
		}
	}
	if remvCount > 0 || sawSummary {
		return remvCount, true
	}
	return 0, false
}

// RunCleanup executes each target independently so a failure in one does not
// abort the remaining targets.
func (c *Cleaner) RunCleanup(targets []CleanupTarget, dryRun bool) []ActionResult {
	effectiveDryRun := dryRun || c.DryRun
	results := make([]ActionResult, 0, len(targets))

	for _, target := range targets {
		results = append(results, c.runSingleCleanup(target, effectiveDryRun))
	}

	return results
}

func (c *Cleaner) runSingleCleanup(target CleanupTarget, dryRun bool) ActionResult {
	res := ActionResult{
		Target: target.ID,
		DryRun: dryRun,
	}

	if !target.Available {
		res.Skipped = true
		return res
	}

	switch target.ID {
	case TargetDNFCache:
		if dryRun {
			return res
		}
		if _, err := c.runner()("sudo", "dnf", "clean", "all"); err != nil {
			res.Err = fmt.Errorf("dnf clean all failed: %w", err)
			return res
		}
		res.FreedBytes = target.EstimatedBytes

	case TargetAPTCache:
		if dryRun {
			return res
		}
		if _, err := c.runner()("sudo", "apt", "clean"); err != nil {
			res.Err = fmt.Errorf("apt clean failed: %w", err)
			return res
		}
		res.FreedBytes = target.EstimatedBytes

	case TargetPacmanCache:
		if dryRun {
			return res
		}
		if _, err := c.runner()("sudo", "pacman", "-Sc", "--noconfirm"); err != nil {
			res.Err = fmt.Errorf("pacman -Sc failed: %w", err)
			return res
		}
		res.FreedBytes = target.EstimatedBytes

	case TargetFlatpakUnused:
		if dryRun {
			return res
		}
		if _, err := c.runner()("flatpak", "uninstall", "--unused", "-y"); err != nil {
			res.Err = fmt.Errorf("flatpak uninstall --unused failed: %w", err)
			return res
		}
		res.FreedBytes = target.EstimatedBytes

	case TargetThumbnails:
		if c.HomeDir == "" {
			res.Skipped = true
			return res
		}
		dir := filepath.Join(filepath.Clean(c.HomeDir), ".cache", "thumbnails")
		if dryRun {
			return res
		}
		freed, war, err := clearDirContents(dir)
		res.FreedBytes = freed
		res.Warnings = append(res.Warnings, war...)
		res.Err = err

	case TargetTrash:
		if c.HomeDir == "" {
			res.Skipped = true
			return res
		}
		trashRoot := filepath.Join(filepath.Clean(c.HomeDir), ".local", "share", "Trash")
		if dryRun {
			return res
		}
		var firstErr error
		for _, sub := range []string{"files", "info"} {
			dir := filepath.Join(trashRoot, sub)
			freed, war, err := clearDirContents(dir)
			res.FreedBytes += freed
			res.Warnings = append(res.Warnings, war...)
			if err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
		}
		res.Err = firstErr

	case TargetJournal:
		if dryRun {
			return res
		}
		if _, err := c.runner()("sudo", "journalctl", "--vacuum-time=7d"); err != nil {
			res.Err = fmt.Errorf("journalctl vacuum failed: %w", err)
			return res
		}
		res.FreedBytes = target.EstimatedBytes

	case TargetOrphanPackages:
		if dryRun {
			return res
		}
		pm := sysinfo.Detect(c.lookPath).Primary()
		switch pm {
		case sysinfo.PMDNF:
			if _, err := c.runner()("sudo", "dnf", "autoremove", "-y"); err != nil {
				res.Err = fmt.Errorf("dnf autoremove failed: %w", err)
				return res
			}
		case sysinfo.PMAPT:
			if _, err := c.runner()("sudo", "apt", "autoremove", "-y"); err != nil {
				res.Err = fmt.Errorf("apt autoremove failed: %w", err)
				return res
			}
		case sysinfo.PMPacman:
			out, err := c.runner()("pacman", "-Qdtq")
			orphans := parseNonEmptyLines(string(out))
			if err != nil && len(orphans) == 0 {
				// pacman -Qdtq exits 1 when there are no orphans.
				res.Skipped = true
				return res
			}
			if len(orphans) == 0 {
				res.Skipped = true
				return res
			}
			args := append([]string{"pacman", "-Rns", "--noconfirm"}, orphans...)
			if _, err := c.runner()("sudo", args...); err != nil {
				res.Err = fmt.Errorf("pacman -Rns failed: %w", err)
				return res
			}
		default:
			res.Skipped = true
		}

	default:
		res.Skipped = true
		res.Err = fmt.Errorf("unknown cleanup target %q", target.ID)
	}

	return res
}

func (c *Cleaner) cacheDirTarget(id, label string, dirs []string, source apps.Source, available bool) (CleanupTarget, []apps.Warning) {
	tgt := CleanupTarget{
		ID:        id,
		Label:     label,
		Kind:      "cache",
		Available: available,
	}
	var warnings []apps.Warning
	for _, dir := range dirs {
		if _, err := os.Stat(dir); err == nil {
			sz, war := calcPathSize(dir, source)
			tgt.EstimatedBytes += sz
			warnings = append(warnings, war...)
		}
	}
	return tgt, warnings
}

func (c *Cleaner) dnfCacheDirs() []string {
	if len(c.DNFCacheDirs) > 0 {
		return c.DNFCacheDirs
	}
	return []string{"/var/cache/dnf", "/var/cache/libdnf5"}
}

func (c *Cleaner) aptCacheDirs() []string {
	if len(c.APTCacheDirs) > 0 {
		return c.APTCacheDirs
	}
	return []string{"/var/cache/apt/archives"}
}

func (c *Cleaner) pacmanCacheDirs() []string {
	if len(c.PacmanCacheDirs) > 0 {
		return c.PacmanCacheDirs
	}
	return []string{"/var/cache/pacman/pkg"}
}

func (c *Cleaner) protectedPaths() map[string]struct{} {
	protected := map[string]struct{}{
		"/":                {},
		"/bin":             {},
		"/sbin":            {},
		"/tmp":             {},
		"/opt":             {},
		"/usr":             {},
		"/usr/bin":         {},
		"/usr/sbin":        {},
		"/usr/local":       {},
		"/usr/local/bin":   {},
		"/usr/local/share": {},
	}
	for _, td := range c.TempDirs {
		if td != "" {
			protected[filepath.Clean(td)] = struct{}{}
		}
	}
	if c.HomeDir != "" {
		home := filepath.Clean(c.HomeDir)
		protected[home] = struct{}{}
		protected[filepath.Dir(home)] = struct{}{}
		protected[filepath.Join(home, ".config")] = struct{}{}
		protected[filepath.Join(home, ".local")] = struct{}{}
		protected[filepath.Join(home, ".local", "bin")] = struct{}{}
		protected[filepath.Join(home, ".local", "share")] = struct{}{}
		protected[filepath.Join(home, ".local", "share", "applications")] = struct{}{}
		protected[filepath.Join(home, ".local", "share", "f-man")] = struct{}{}
		protected[filepath.Join(home, ".local", "share", "f-man", "apps")] = struct{}{}
		protected[filepath.Join(home, ".cache")] = struct{}{}
		protected[filepath.Join(home, ".local", "state")] = struct{}{}
		protected[filepath.Join(home, ".var")] = struct{}{}
		protected[filepath.Join(home, ".var", "app")] = struct{}{}
	}
	return protected
}

func (c *Cleaner) uninstallLocal(app apps.App, dryRun bool, res *ActionResult) error {
	protected := c.protectedPaths()

	// 1. Remove .desktop file if present and not protected.
	if app.DesktopFile != "" {
		cleanedDesktop, err := validateResiduePath(app.DesktopFile, protected)
		if err != nil {
			res.Warnings = append(res.Warnings, apps.Warning{
				Source:  apps.SourceLocal,
				Message: fmt.Sprintf("skipped desktop file %q", app.DesktopFile),
				Err:     err,
			})
		} else if !dryRun {
			sz, war := calcPathSize(cleanedDesktop, apps.SourceLocal)
			res.Warnings = append(res.Warnings, war...)
			if err := os.Remove(cleanedDesktop); err != nil && !errors.Is(err, os.ErrNotExist) {
				if errors.Is(err, os.ErrPermission) {
					if _, sudoErr := c.runner()("sudo", "rm", "-f", cleanedDesktop); sudoErr != nil {
						return fmt.Errorf("remove desktop file %s: %w", cleanedDesktop, sudoErr)
					}
					res.FreedBytes += sz
				} else {
					return fmt.Errorf("remove desktop file %s: %w", cleanedDesktop, err)
				}
			} else if err == nil {
				res.FreedBytes += sz
			}
		}
	}

	// 2. Resolve ExecPath and any symlink target to identify the app dir.
	if app.ExecPath == "" {
		return nil
	}
	execClean := filepath.Clean(app.ExecPath)
	resolvedExec := execClean
	var execIsSymlink bool
	if info, err := os.Lstat(execClean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			execIsSymlink = true
			if r, err := filepath.EvalSymlinks(execClean); err == nil {
				resolvedExec = filepath.Clean(r)
			}
		}
	}

	// Never target a system interpreter binary (e.g. /usr/bin/python3, /usr/bin/env, /bin/bash).
	if isSystemInterpreter(execClean) || isSystemInterpreter(resolvedExec) {
		res.Warnings = append(res.Warnings, apps.Warning{
			Source:  apps.SourceLocal,
			Message: fmt.Sprintf("refusing to target system interpreter %q", app.ExecPath),
		})
		return nil
	}

	appDir := inferLocalAppDir(resolvedExec, c.HomeDir)
	if appDir != "" {
		if _, blocked := protected[filepath.Clean(appDir)]; blocked {
			res.Warnings = append(res.Warnings, apps.Warning{
				Source:  apps.SourceLocal,
				Message: fmt.Sprintf("refusing to remove protected app directory %q", appDir),
			})
			appDir = ""
		}
	}

	// 3. Remove ~/.local/bin symlink pointing into the app directory.
	if execIsSymlink && c.HomeDir != "" {
		localBin := filepath.Join(filepath.Clean(c.HomeDir), ".local", "bin")
		if strings.HasPrefix(execClean, localBin+string(filepath.Separator)) {
			if !dryRun {
				if err := os.Remove(execClean); err != nil && !errors.Is(err, os.ErrNotExist) {
					res.Warnings = append(res.Warnings, apps.Warning{
						Source:  apps.SourceLocal,
						Message: fmt.Sprintf("could not remove symlink %s", execClean),
						Err:     err,
					})
				}
			}
		}
	}

	// 4. Remove the dedicated per-app directory if found.
	if appDir != "" {
		cleanedDir := filepath.Clean(appDir)
		if info, err := os.Lstat(cleanedDir); err == nil && info.IsDir() {
			if !dryRun {
				sz, war := calcPathSize(cleanedDir, apps.SourceLocal)
				res.Warnings = append(res.Warnings, war...)
				if err := os.RemoveAll(cleanedDir); err != nil {
					if errors.Is(err, os.ErrPermission) || strings.HasPrefix(cleanedDir, "/opt"+string(filepath.Separator)) {
						if _, sudoErr := c.runner()("sudo", "rm", "-rf", cleanedDir); sudoErr != nil {
							return fmt.Errorf("remove app dir %s: %w", cleanedDir, sudoErr)
						}
						res.FreedBytes += sz
					} else {
						return fmt.Errorf("remove app dir %s: %w", cleanedDir, err)
					}
				} else {
					res.FreedBytes += sz
				}
			}
		}
	}

	return nil
}

func isSystemInterpreter(path string) bool {
	dir := filepath.Dir(filepath.Clean(path))
	switch dir {
	case "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/bin":
	default:
		return false
	}
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "env", "python", "python3", "bash", "sh", "zsh", "node", "ruby", "perl":
		return true
	}
	return strings.HasPrefix(base, "python3.") || strings.HasPrefix(base, "python2.")
}

func inferLocalAppDir(resolvedExec, home string) string {
	clean := filepath.Clean(resolvedExec)
	if home != "" {
		cleanHome := filepath.Clean(home)
		// ~/.local/share/f-man/apps/<slug>/...
		fmanApps := filepath.Join(cleanHome, ".local", "share", "f-man", "apps")
		if sub, ok := firstSubDir(clean, fmanApps); ok {
			return sub
		}
		// Never treat ~/.local/bin, ~/Applications, or ~/Downloads directly as app dirs.
		for _, skip := range []string{
			filepath.Join(cleanHome, ".local", "bin"),
			filepath.Join(cleanHome, "Applications"),
			filepath.Join(cleanHome, "Downloads"),
		} {
			if strings.HasPrefix(clean, skip+string(filepath.Separator)) {
				return ""
			}
		}
		// Direct non-hidden per-app folder under home (e.g. ~/kiro/kiro).
		rel, err := filepath.Rel(cleanHome, clean)
		if err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			parts := strings.Split(rel, string(filepath.Separator))
			if len(parts) >= 2 && !strings.HasPrefix(parts[0], ".") {
				return filepath.Join(cleanHome, parts[0])
			}
		}
	}

	// /opt/<slug>/...
	if sub, ok := firstSubDir(clean, "/opt"); ok {
		return sub
	}
	return ""
}

func firstSubDir(path, root string) (string, bool) {
	cleanRoot := filepath.Clean(root)
	prefix := cleanRoot + string(filepath.Separator)
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rest, string(filepath.Separator))
	if len(parts) < 2 || parts[0] == "" {
		return "", false
	}
	return filepath.Join(cleanRoot, parts[0]), true
}

func validateResiduePath(raw string, protected map[string]struct{}) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("empty path")
	}
	if !filepath.IsAbs(raw) {
		return "", errors.New("path must be absolute")
	}

	cleaned := filepath.Clean(raw)
	if _, blocked := protected[cleaned]; blocked {
		return "", errors.New("refusing to delete protected path")
	}

	info, err := os.Lstat(cleaned)
	if err != nil {
		return "", err
	}

	// Guard against symlinks whose target resolves to a protected directory.
	if info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
			if _, blocked := protected[filepath.Clean(resolved)]; blocked {
				return "", errors.New("symlink target is a protected path")
			}
		}
	} else {
		if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
			if _, blocked := protected[filepath.Clean(resolved)]; blocked {
				return "", errors.New("resolved path is protected")
			}
		}
	}

	return cleaned, nil
}

func clearDirContents(dir string) (int64, []apps.Warning, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil, nil
		}
		return 0, nil, err
	}

	var (
		freed    int64
		warnings []apps.Warning
	)

	for _, de := range entries {
		full := filepath.Join(dir, de.Name())
		sz, war := calcPathSize(full, "")
		warnings = append(warnings, war...)

		if err := os.RemoveAll(full); err != nil {
			warnings = append(warnings, apps.Warning{
				Message: fmt.Sprintf("could not remove %s", full),
				Err:     err,
			})
			continue
		}
		freed += sz
	}

	return freed, warnings, nil
}

func calcPathSize(path string, source apps.Source) (int64, []apps.Warning) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, []apps.Warning{{
			Source:  source,
			Message: fmt.Sprintf("could not stat %s", path),
			Err:     err,
		}}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, nil
	}
	if !info.IsDir() {
		return info.Size(), nil
	}

	var (
		total    int64
		warnings []apps.Warning
	)
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			warnings = append(warnings, apps.Warning{
				Source:  source,
				Message: fmt.Sprintf("could not access %s", p),
				Err:     walkErr,
			})
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			warnings = append(warnings, apps.Warning{
				Source:  source,
				Message: fmt.Sprintf("could not stat %s", p),
				Err:     err,
			})
			return nil
		}
		total += fi.Size()
		return nil
	})
	if err != nil {
		warnings = append(warnings, apps.Warning{
			Source:  source,
			Message: fmt.Sprintf("error walking %s", path),
			Err:     err,
		})
	}
	return total, warnings
}
