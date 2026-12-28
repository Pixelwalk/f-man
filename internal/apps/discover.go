package apps

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CommandRunner executes an external command and returns its stdout bytes.
type CommandRunner func(name string, args ...string) ([]byte, error)

// Discoverer finds installed applications across Flatpak, RPM, AppImage, and local sources.
type Discoverer struct {
	Run               CommandRunner
	DesktopDirs       []string
	FlatpakExportDirs []string
	AppImageDirs      []string
	HomeDir           string
	LocalPrefixes     []string
}

// NewDiscoverer returns a Discoverer configured with standard Linux paths
// and the default os/exec command runner.
func NewDiscoverer() *Discoverer {
	home, _ := os.UserHomeDir()

	desktopDirs := []string{"/usr/share/applications"}
	flatpakExportDirs := []string{"/var/lib/flatpak/exports/share/applications"}
	var appImageDirs []string
	localPrefixes := []string{"/opt", "/usr/local"}
	if home != "" {
		desktopDirs = append(desktopDirs, filepath.Join(home, ".local", "share", "applications"))
		flatpakExportDirs = append([]string{filepath.Join(home, ".local", "share", "flatpak", "exports", "share", "applications")}, flatpakExportDirs...)
		appImageDirs = []string{
			filepath.Join(home, "Applications"),
			filepath.Join(home, "Downloads"),
		}
		localPrefixes = append(localPrefixes, filepath.Join(home, ".local"), home)
	}

	return &Discoverer{
		Run:               defaultRunner,
		DesktopDirs:       desktopDirs,
		FlatpakExportDirs: flatpakExportDirs,
		AppImageDirs:      appImageDirs,
		HomeDir:           home,
		LocalPrefixes:     localPrefixes,
	}
}

// Discover scans all configured sources using default settings.
func Discover() ([]App, []Warning, error) {
	return NewDiscoverer().Discover()
}

func defaultRunner(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

// Discover scans Flatpak, native package managers (RPM, DEB, Pacman), AppImages,
// and standalone local desktop apps, returning a deduplicated list sorted
// case-insensitively by Name alongside any warnings.
func (d *Discoverer) Discover() ([]App, []Warning, error) {
	run := d.Run
	if run == nil {
		run = defaultRunner
	}

	var (
		all      []App
		warnings []Warning
	)

	flatpakApps, flatpakWarnings := discoverFlatpak(run)
	enrichFlatpakNames(flatpakApps, d.FlatpakExportDirs)
	all = append(all, flatpakApps...)
	warnings = append(warnings, flatpakWarnings...)

	desktopEntries, desktopWarnings := scanAllDesktopEntries(d.DesktopDirs)
	warnings = append(warnings, desktopWarnings...)

	allMatchedDesktops := make(map[string]struct{})

	rpmApps, rpmMatched, rpmWarnings := discoverRPMFromEntries(run, desktopEntries)
	all = append(all, rpmApps...)
	for k := range rpmMatched {
		allMatchedDesktops[k] = struct{}{}
	}
	warnings = append(warnings, rpmWarnings...)

	debApps, debMatched, debWarnings := discoverDEBFromEntries(run, desktopEntries)
	all = append(all, debApps...)
	for k := range debMatched {
		allMatchedDesktops[k] = struct{}{}
	}
	warnings = append(warnings, debWarnings...)

	pacmanApps, pacmanMatched, pacmanWarnings := discoverPacmanFromEntries(run, desktopEntries)
	all = append(all, pacmanApps...)
	for k := range pacmanMatched {
		allMatchedDesktops[k] = struct{}{}
	}
	warnings = append(warnings, pacmanWarnings...)

	appImages, appImageWarnings := discoverAppImages(d.AppImageDirs)
	all = append(all, appImages...)
	warnings = append(warnings, appImageWarnings...)

	localApps := discoverLocalDesktopApps(desktopEntries, allMatchedDesktops, all, d.effectiveLocalPrefixes(), d.HomeDir)
	all = append(all, localApps...)

	result := deduplicateAndSort(all)
	return result, warnings, nil
}

func (d *Discoverer) effectiveLocalPrefixes() []string {
	if len(d.LocalPrefixes) > 0 {
		return d.LocalPrefixes
	}
	prefixes := []string{"/opt", "/usr/local"}
	if d.HomeDir != "" {
		prefixes = append(prefixes, filepath.Join(d.HomeDir, ".local"), d.HomeDir)
	}
	return prefixes
}

// enrichFlatpakNames replaces fallback Flatpak list names (such as "client"
// for locally-built Flatpaks lacking AppStream metadata) with the Name= from
// their exported .desktop file when available.
func enrichFlatpakNames(flatpakApps []App, exportDirs []string) {
	if len(flatpakApps) == 0 || len(exportDirs) == 0 {
		return
	}
	for i := range flatpakApps {
		id := flatpakApps[i].ID
		if id == "" {
			continue
		}
		for _, dir := range exportDirs {
			if dir == "" {
				continue
			}
			desktopPath := filepath.Join(dir, id+".desktop")
			entry, ok, err := parseDesktopFile(desktopPath)
			if err != nil || !ok {
				continue
			}
			if entry.Name != "" {
				flatpakApps[i].Name = entry.Name
			}
			flatpakApps[i].DesktopFile = desktopPath
			break
		}
	}
}

func discoverFlatpak(run CommandRunner) ([]App, []Warning) {
	out, err := run("flatpak", "list", "--app", "--columns=application,name,size")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, []Warning{{
				Source:  SourceFlatpak,
				Message: "flatpak not found; skipping Flatpak apps",
			}}
		}
		// Fall back to the two-column invocation if size column is unsupported.
		out, err = run("flatpak", "list", "--app", "--columns=application,name")
		if err != nil {
			return nil, []Warning{{
				Source:  SourceFlatpak,
				Message: "failed to list Flatpak apps",
				Err:     err,
			}}
		}
	}

	return parseFlatpakOutput(string(out)), nil
}

func parseFlatpakOutput(output string) []App {
	var apps []App
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		id := strings.TrimSpace(fields[0])
		name := strings.TrimSpace(fields[1])
		if id == "" {
			continue
		}
		if name == "" {
			name = id
		}
		var size int64
		if len(fields) >= 3 {
			size = parseHumanSize(fields[2])
		}
		apps = append(apps, App{
			ID:        id,
			Name:      name,
			Source:    SourceFlatpak,
			SizeBytes: size,
		})
	}
	return apps
}

type desktopEntry struct {
	Name        string
	ExecPath    string
	ExecLine    string
	DesktopFile string
	IsFlatpak   bool
}

func scanAllDesktopEntries(desktopDirs []string) ([]desktopEntry, []Warning) {
	var (
		entries  []desktopEntry
		warnings []Warning
	)

	for _, dir := range desktopDirs {
		if dir == "" {
			continue
		}
		dirEntries, err := scanDesktopDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			warnings = append(warnings, Warning{
				Source:  SourceRPM,
				Message: fmt.Sprintf("could not read %s", dir),
				Err:     err,
			})
			continue
		}
		entries = append(entries, dirEntries...)
	}

	return entries, warnings
}

func discoverRPMFromEntries(run CommandRunner, entries []desktopEntry) ([]App, map[string]struct{}, []Warning) {
	matched := make(map[string]struct{})
	if len(entries) == 0 {
		return nil, matched, nil
	}

	out, err := run("rpm", "-qa", "--queryformat", "%{NAME}\t%{SIZE}\n")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, matched, nil
		}
		return nil, matched, []Warning{{
			Source:  SourceRPM,
			Message: "failed to query RPM packages",
			Err:     err,
		}}
	}

	rpmPackages := parseRPMOutput(string(out))
	apps, matched := matchDesktopToSourceWithSet(entries, rpmPackages, SourceRPM)
	return apps, matched, nil
}

func discoverDEBFromEntries(run CommandRunner, entries []desktopEntry) ([]App, map[string]struct{}, []Warning) {
	matched := make(map[string]struct{})
	if len(entries) == 0 {
		return nil, matched, nil
	}

	out, err := run("dpkg-query", "-W", "-f=${Package}\t${Installed-Size}\n")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, matched, nil
		}
		return nil, matched, []Warning{{
			Source:  SourceDEB,
			Message: "failed to query DEB packages",
			Err:     err,
		}}
	}

	debPackages := parseDEBOutput(string(out))
	apps, matched := matchDesktopToSourceWithSet(entries, debPackages, SourceDEB)
	return apps, matched, nil
}

func parseDEBOutput(output string) map[string]rpmInfo {
	pkgs := make(map[string]rpmInfo)
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		name, sizeStr, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		// dpkg Installed-Size is reported in KiB.
		sizeKiB, _ := strconv.ParseInt(strings.TrimSpace(sizeStr), 10, 64)
		pkgs[strings.ToLower(name)] = rpmInfo{
			name: name,
			size: sizeKiB * 1024,
		}
	}
	return pkgs
}

func discoverPacmanFromEntries(run CommandRunner, entries []desktopEntry) ([]App, map[string]struct{}, []Warning) {
	matched := make(map[string]struct{})
	if len(entries) == 0 {
		return nil, matched, nil
	}

	out, err := run("pacman", "-Qi")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, matched, nil
		}
		return nil, matched, []Warning{{
			Source:  SourcePacman,
			Message: "failed to query Pacman packages",
			Err:     err,
		}}
	}

	pacmanPackages := parsePacmanOutput(string(out))
	apps, matched := matchDesktopToSourceWithSet(entries, pacmanPackages, SourcePacman)
	return apps, matched, nil
}

func parsePacmanOutput(output string) map[string]rpmInfo {
	pkgs := make(map[string]rpmInfo)
	var curName string
	var curSize int64

	flush := func() {
		if curName != "" {
			pkgs[strings.ToLower(curName)] = rpmInfo{
				name: curName,
				size: curSize,
			}
		}
		curName = ""
		curSize = 0
	}

	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			flush()
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "Name":
			curName = val
		case "Installed Size":
			curSize = parseHumanSize(val)
		}
	}
	flush()
	return pkgs
}

func matchDesktopToSourceWithSet(entries []desktopEntry, pkgs map[string]rpmInfo, source Source) ([]App, map[string]struct{}) {
	matched := make(map[string]struct{})
	var apps []App
	for _, entry := range entries {
		if entry.IsFlatpak {
			continue
		}
		info, ok := findMatchingRPM(entry, pkgs)
		if !ok {
			continue
		}
		if entry.DesktopFile != "" {
			matched[filepath.Clean(entry.DesktopFile)] = struct{}{}
		}
		apps = append(apps, App{
			ID:          info.name,
			Name:        entry.Name,
			Source:      source,
			SizeBytes:   info.size,
			ExecPath:    entry.ExecPath,
			DesktopFile: entry.DesktopFile,
		})
	}
	return apps, matched
}

func discoverLocalDesktopApps(entries []desktopEntry, matchedDesktops map[string]struct{}, existing []App, prefixes []string, home string) []App {
	knownDesktops := make(map[string]struct{}, len(matchedDesktops)+len(existing))
	for p := range matchedDesktops {
		knownDesktops[filepath.Clean(p)] = struct{}{}
	}
	knownExecs := make(map[string]struct{}, len(existing)*2)
	knownFlatpakIDs := make(map[string]struct{})
	for _, a := range existing {
		if a.DesktopFile != "" {
			knownDesktops[filepath.Clean(a.DesktopFile)] = struct{}{}
		}
		if a.ExecPath != "" {
			cleanExec := filepath.Clean(a.ExecPath)
			knownExecs[cleanExec] = struct{}{}
			if resolved, err := filepath.EvalSymlinks(cleanExec); err == nil {
				knownExecs[filepath.Clean(resolved)] = struct{}{}
			}
		}
		if a.Source == SourceFlatpak {
			knownFlatpakIDs[strings.ToLower(a.ID)] = struct{}{}
		}
	}

	var (
		localApps   []App
		seenIDs     = make(map[string]struct{})
		seenExecs   = make(map[string]struct{})
		seenDesktop = make(map[string]struct{})
	)

	for _, entry := range entries {
		if entry.IsFlatpak {
			continue
		}
		cleanDesktop := filepath.Clean(entry.DesktopFile)
		if _, skip := knownDesktops[cleanDesktop]; skip {
			continue
		}
		if _, skip := seenDesktop[cleanDesktop]; skip {
			continue
		}

		// Skip Flatpak-exported .desktop files whose basename matches a known Flatpak ID.
		stem := strings.TrimSuffix(filepath.Base(cleanDesktop), filepath.Ext(cleanDesktop))
		if _, isFP := knownFlatpakIDs[strings.ToLower(stem)]; isFP {
			continue
		}

		execPath, resolvedExec, ok := resolveLocalExecTarget(entry, prefixes, home)
		if !ok {
			continue
		}

		if _, skip := knownExecs[execPath]; skip {
			continue
		}
		if _, skip := knownExecs[resolvedExec]; skip {
			continue
		}
		if _, skip := seenExecs[resolvedExec]; skip {
			continue
		}

		id := strings.ToLower(stem)
		if id == "" {
			id = strings.ToLower(filepath.Base(resolvedExec))
		}
		if _, dup := seenIDs[id]; dup {
			continue
		}

		size := measureLocalAppSize(resolvedExec, home)

		seenIDs[id] = struct{}{}
		seenExecs[resolvedExec] = struct{}{}
		seenDesktop[cleanDesktop] = struct{}{}

		localApps = append(localApps, App{
			ID:          id,
			Name:        entry.Name,
			Source:      SourceLocal,
			SizeBytes:   size,
			ExecPath:    execPath,
			DesktopFile: entry.DesktopFile,
		})
	}

	return localApps
}

var interpreterNames = map[string]struct{}{
	"env":     {},
	"python":  {},
	"python3": {},
	"bash":    {},
	"sh":      {},
	"zsh":     {},
	"node":    {},
	"ruby":    {},
	"perl":    {},
}

func isInterpreterName(tok string) bool {
	base := strings.ToLower(filepath.Base(tok))
	if _, ok := interpreterNames[base]; ok {
		return true
	}
	if strings.HasPrefix(base, "python3.") || strings.HasPrefix(base, "python2.") {
		return true
	}
	return false
}

// resolveLocalExecTarget resolves a .desktop entry's target executable or
// script path, unwrapping system interpreters/wrappers (env, python3, bash,
// sh, zsh, node, ruby, perl) to locate a local script under prefixes.
func resolveLocalExecTarget(entry desktopEntry, prefixes []string, home string) (execPath, resolvedExec string, ok bool) {
	// Prefer parsing the full Exec= line when available so interpreter-launched
	// local scripts can be extracted.
	if strings.TrimSpace(entry.ExecLine) != "" {
		tokens := splitExecTokens(entry.ExecLine)
		if target, found := extractTargetFromTokens(tokens, prefixes, home); found {
			execPath = filepath.Clean(target)
			resolvedExec = execPath
			if r, err := filepath.EvalSymlinks(execPath); err == nil {
				resolvedExec = filepath.Clean(r)
			}
			return execPath, resolvedExec, true
		}
		// If the command starts with a known interpreter and no local script
		// was found, skip it rather than falling back to /usr/bin/python3 etc.
		for _, tok := range tokens {
			if tok == "" || strings.HasPrefix(tok, "%") {
				continue
			}
			if strings.Contains(tok, "=") && !strings.HasPrefix(tok, "/") {
				continue
			}
			if isInterpreterName(tok) {
				return "", "", false
			}
			break
		}
	}

	if entry.ExecPath == "" {
		return "", "", false
	}
	execPath = entry.ExecPath
	if !filepath.IsAbs(execPath) {
		resolved, err := exec.LookPath(execPath)
		if err != nil {
			return "", "", false
		}
		execPath = resolved
	}
	execPath = filepath.Clean(execPath)

	info, err := os.Stat(execPath)
	if err != nil || info.IsDir() {
		return "", "", false
	}

	resolvedExec = execPath
	if r, err := filepath.EvalSymlinks(execPath); err == nil {
		resolvedExec = filepath.Clean(r)
	}

	if !isUnderAnyPrefix(resolvedExec, prefixes) && !isUnderAnyPrefix(execPath, prefixes) {
		return "", "", false
	}
	return execPath, resolvedExec, true
}

func extractTargetFromTokens(tokens []string, prefixes []string, home string) (string, bool) {
	inWrapper := false
	skipNext := false

	for _, tok := range tokens {
		if tok == "" || strings.HasPrefix(tok, "%") {
			continue
		}
		if skipNext {
			skipNext = false
			continue
		}
		// Skip env variable assignments like FOO=bar.
		if strings.Contains(tok, "=") && !strings.HasPrefix(tok, "/") {
			continue
		}

		if !inWrapper {
			if isInterpreterName(tok) {
				inWrapper = true
				continue
			}
			// Not an interpreter-launched command.
			return "", false
		}

		// Inside an interpreter/wrapper command: handle chained interpreters
		// (e.g., /usr/bin/env python3 /opt/myapp/app.py).
		if isInterpreterName(tok) {
			continue
		}

		// Flags passed to env/interpreter.
		if strings.HasPrefix(tok, "-") {
			switch tok {
			case "-c", "-m", "-e", "--eval":
				// Inline code or module execution — no standalone local script file.
				return "", false
			case "-u", "-C", "--unset", "--chdir":
				// env flags that consume the following argument.
				skipNext = true
			}
			continue
		}

		candidate := tok
		if strings.HasPrefix(candidate, "~/") && home != "" {
			candidate = filepath.Join(home, candidate[2:])
		}
		if !filepath.IsAbs(candidate) {
			continue
		}
		clean := filepath.Clean(candidate)
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			continue
		}
		resolved := clean
		if r, err := filepath.EvalSymlinks(clean); err == nil {
			resolved = filepath.Clean(r)
		}
		if isUnderAnyPrefix(resolved, prefixes) || isUnderAnyPrefix(clean, prefixes) {
			return clean, true
		}
	}

	return "", false
}

func isUnderAnyPrefix(path string, prefixes []string) bool {
	clean := filepath.Clean(path)
	for _, p := range prefixes {
		if p == "" {
			continue
		}
		cp := filepath.Clean(p)
		if cp == "/" {
			continue
		}
		if strings.HasPrefix(clean, cp+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// measureLocalAppSize estimates the disk usage of a standalone local app
// without following symlink loops. If the resolved binary lives inside a
// dedicated per-app directory (e.g. ~/.local/share/f-man/apps/<slug>, /opt/<slug>,
// or ~/<appdir>), it measures that directory; otherwise it returns the file size.
func measureLocalAppSize(resolvedExec, home string) int64 {
	if appDir := inferAppDir(resolvedExec, home); appDir != "" {
		return safeDirSize(appDir)
	}
	info, err := os.Lstat(resolvedExec)
	if err != nil {
		return 0
	}
	return info.Size()
}

func inferAppDir(resolvedExec, home string) string {
	clean := filepath.Clean(resolvedExec)
	if home != "" {
		cleanHome := filepath.Clean(home)
		// ~/.local/share/f-man/apps/<slug>/...
		fmanApps := filepath.Join(cleanHome, ".local", "share", "f-man", "apps")
		if sub, ok := firstChildDir(clean, fmanApps); ok {
			return sub
		}
		// Avoid treating ~/.local/bin, ~/Applications, ~/Downloads directly as app dirs.
		localBin := filepath.Join(cleanHome, ".local", "bin")
		if strings.HasPrefix(clean, localBin+string(filepath.Separator)) {
			return ""
		}
		appsFolder := filepath.Join(cleanHome, "Applications")
		if strings.HasPrefix(clean, appsFolder+string(filepath.Separator)) {
			return ""
		}
		// Direct per-app folder under home (e.g. ~/kiro/kiro or ~/kiro/bin/kiro),
		// skipping hidden dotfiles/dirs like ~/.local or ~/.config.
		rel, err := filepath.Rel(cleanHome, clean)
		if err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			parts := strings.Split(rel, string(filepath.Separator))
			if len(parts) >= 2 && !strings.HasPrefix(parts[0], ".") {
				return filepath.Join(cleanHome, parts[0])
			}
		}
	}

	// /opt/<slug>/...
	if sub, ok := firstChildDir(clean, "/opt"); ok {
		return sub
	}
	return ""
}

func firstChildDir(path, root string) (string, bool) {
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

func safeDirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

type rpmInfo struct {
	name string
	size int64
}

func parseRPMOutput(output string) map[string]rpmInfo {
	pkgs := make(map[string]rpmInfo)
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		name, sizeStr, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(sizeStr), 10, 64)
		pkgs[strings.ToLower(name)] = rpmInfo{
			name: name,
			size: size,
		}
	}
	return pkgs
}

func matchDesktopToRPM(entries []desktopEntry, rpmPkgs map[string]rpmInfo) []App {
	var apps []App
	for _, entry := range entries {
		if entry.IsFlatpak {
			continue
		}
		info, ok := findMatchingRPM(entry, rpmPkgs)
		if !ok {
			continue
		}
		apps = append(apps, App{
			ID:          info.name,
			Name:        entry.Name,
			Source:      SourceRPM,
			SizeBytes:   info.size,
			ExecPath:    entry.ExecPath,
			DesktopFile: entry.DesktopFile,
		})
	}
	return apps
}

func findMatchingRPM(entry desktopEntry, rpmPkgs map[string]rpmInfo) (rpmInfo, bool) {
	candidates := candidatePackageNames(entry)
	for _, c := range candidates {
		if info, ok := rpmPkgs[c]; ok {
			return info, true
		}
	}
	return rpmInfo{}, false
}

func candidatePackageNames(entry desktopEntry) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}

	if entry.DesktopFile != "" {
		base := filepath.Base(entry.DesktopFile)
		add(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	if entry.ExecPath != "" {
		add(filepath.Base(entry.ExecPath))
	}
	if entry.Name != "" {
		add(strings.ReplaceAll(entry.Name, " ", "-"))
	}

	return out
}

func scanDesktopDir(dir string) ([]desktopEntry, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var result []desktopEntry
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".desktop") {
			continue
		}
		fullPath := filepath.Join(dir, de.Name())
		entry, ok, err := parseDesktopFile(fullPath)
		if err != nil || !ok {
			continue
		}
		result = append(result, entry)
	}
	return result, nil
}

func parseDesktopFile(path string) (desktopEntry, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return desktopEntry{}, false, err
	}
	defer f.Close()

	var (
		inDesktopEntry bool
		entryType      string
		name           string
		execLine       string
		noDisplay      bool
		hidden         bool
	)

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			if inDesktopEntry {
				// Stop after leaving the main [Desktop Entry] section.
				break
			}
			inDesktopEntry = line == "[Desktop Entry]"
			continue
		}
		if !inDesktopEntry {
			continue
		}

		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)

		switch key {
		case "Type":
			entryType = val
		case "Name":
			if name == "" {
				name = val
			}
		case "Exec":
			execLine = val
		case "NoDisplay":
			noDisplay = strings.EqualFold(val, "true")
		case "Hidden":
			hidden = strings.EqualFold(val, "true")
		}
	}

	if err := scanner.Err(); err != nil {
		return desktopEntry{}, false, err
	}

	if !inDesktopEntry || noDisplay || hidden || name == "" {
		return desktopEntry{}, false, nil
	}
	if entryType != "" && entryType != "Application" {
		return desktopEntry{}, false, nil
	}

	execPath := extractExecBinary(execLine)
	isFlatpak := strings.EqualFold(filepath.Base(execPath), "flatpak")

	return desktopEntry{
		Name:        name,
		ExecPath:    execPath,
		ExecLine:    execLine,
		DesktopFile: path,
		IsFlatpak:   isFlatpak,
	}, true, nil
}

// extractExecBinary pulls the executable token from a .desktop Exec= value,
// ignoring leading quotes, env variable assignments, and field codes.
func extractExecBinary(execLine string) string {
	execLine = strings.TrimSpace(execLine)
	if execLine == "" {
		return ""
	}

	tokens := splitExecTokens(execLine)
	for _, tok := range tokens {
		if tok == "" || strings.HasPrefix(tok, "%") {
			continue
		}
		if tok == "env" {
			continue
		}
		if strings.Contains(tok, "=") && !strings.HasPrefix(tok, "/") {
			continue
		}
		return tok
	}
	return ""
}

func splitExecTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	var quote rune
	escaped := false

	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			continue
		}
		if r == ' ' || r == '\t' {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func discoverAppImages(dirs []string) ([]App, []Warning) {
	var (
		apps     []App
		warnings []Warning
	)

	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			warnings = append(warnings, Warning{
				Source:  SourceAppImage,
				Message: fmt.Sprintf("could not read %s", dir),
				Err:     err,
			})
			continue
		}

		for _, de := range entries {
			if de.IsDir() {
				continue
			}
			ext := filepath.Ext(de.Name())
			if !strings.EqualFold(ext, ".appimage") {
				continue
			}
			fullPath := filepath.Join(dir, de.Name())
			info, err := os.Stat(fullPath)
			if err != nil {
				warnings = append(warnings, Warning{
					Source:  SourceAppImage,
					Message: fmt.Sprintf("could not stat %s", fullPath),
					Err:     err,
				})
				continue
			}
			apps = append(apps, App{
				ID:        fullPath,
				Name:      strings.TrimSuffix(de.Name(), ext),
				Source:    SourceAppImage,
				SizeBytes: info.Size(),
				ExecPath:  fullPath,
			})
		}
	}

	return apps, warnings
}

func deduplicateAndSort(apps []App) []App {
	if len(apps) == 0 {
		return nil
	}

	seen := make(map[string]App, len(apps))
	for _, app := range apps {
		key := string(app.Source) + "\x00" + strings.ToLower(app.ID)
		existing, ok := seen[key]
		if !ok {
			seen[key] = app
			continue
		}
		// Prefer the entry with more metadata (size, exec path, desktop file).
		if existing.SizeBytes == 0 && app.SizeBytes > 0 {
			existing.SizeBytes = app.SizeBytes
		}
		if existing.ExecPath == "" && app.ExecPath != "" {
			existing.ExecPath = app.ExecPath
		}
		if existing.DesktopFile == "" && app.DesktopFile != "" {
			existing.DesktopFile = app.DesktopFile
		}
		seen[key] = existing
	}

	result := make([]App, 0, len(seen))
	for _, app := range seen {
		result = append(result, app)
	}

	sort.Slice(result, func(i, j int) bool {
		ni := strings.ToLower(result[i].Name)
		nj := strings.ToLower(result[j].Name)
		if ni != nj {
			return ni < nj
		}
		if result[i].Source != result[j].Source {
			return result[i].Source < result[j].Source
		}
		return result[i].ID < result[j].ID
	})

	return result
}

// parseHumanSize converts strings such as "123.4 MB" or "450 kB" to bytes.
func parseHumanSize(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}

	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}

	// Handle non-breaking space separators sometimes emitted by flatpak.
	numStr := strings.ReplaceAll(fields[0], ",", ".")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || val < 0 {
		return 0
	}

	unit := "b"
	if len(fields) >= 2 {
		unit = strings.ToLower(fields[1])
	}

	var mult float64
	switch unit {
	case "b", "bytes":
		mult = 1
	case "kb", "k":
		mult = 1_000
	case "kib":
		mult = 1024
	case "mb", "m":
		mult = 1_000_000
	case "mib":
		mult = 1024 * 1024
	case "gb", "g":
		mult = 1_000_000_000
	case "gib":
		mult = 1024 * 1024 * 1024
	case "tb", "t":
		mult = 1_000_000_000_000
	case "tib":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0
	}

	return int64(math.Round(val * mult))
}
