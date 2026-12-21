package installer

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"f-man/internal/apps"
)

// CommandRunner executes an external command and returns combined output.
type CommandRunner func(name string, args ...string) ([]byte, error)

// Installer scans local downloads and installs packages, AppImages, and archives.
type Installer struct {
	HomeDir      string
	DownloadsDir string
	Run          CommandRunner
	LookPath     func(file string) (string, error)
}

// NewInstaller returns an Installer configured with standard user directories.
func NewInstaller() *Installer {
	home, _ := os.UserHomeDir()
	downloads := ""
	if home != "" {
		downloads = filepath.Join(home, "Downloads")
	}
	return &Installer{
		HomeDir:      home,
		DownloadsDir: downloads,
		Run:          defaultRunner,
		LookPath:     exec.LookPath,
	}
}

func defaultRunner(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

func (inst *Installer) runner() CommandRunner {
	if inst.Run != nil {
		return inst.Run
	}
	return defaultRunner
}

func (inst *Installer) lookPath(file string) (string, error) {
	if inst.LookPath != nil {
		return inst.LookPath(file)
	}
	return exec.LookPath(file)
}

// ScanDownloads scans dir (defaulting to ~/Downloads) for installable files.
func ScanDownloads(dir string) ([]Candidate, []apps.Warning) {
	inst := NewInstaller()
	if strings.TrimSpace(dir) != "" {
		inst.DownloadsDir = dir
	}
	return inst.ScanDownloads(dir)
}

// Install installs c using default user directories and command runners.
func Install(c Candidate, opts InstallOptions) InstallResult {
	return NewInstaller().Install(c, opts)
}

// ScanDownloads performs a shallow scan of dir (or inst.DownloadsDir if empty)
// sorted by modification time descending (tie-break by name ascending).
func (inst *Installer) ScanDownloads(dir string) ([]Candidate, []apps.Warning) {
	target := strings.TrimSpace(dir)
	if target == "" {
		target = inst.DownloadsDir
	}
	if target == "" {
		return nil, []apps.Warning{{
			Message: "could not determine Downloads directory",
		}}
	}

	entries, err := os.ReadDir(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, []apps.Warning{{
			Message: fmt.Sprintf("could not read %s", target),
			Err:     err,
		}}
	}

	type datedCandidate struct {
		c       Candidate
		modTime int64
	}

	var found []datedCandidate
	var warnings []apps.Warning

	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		fileName := de.Name()
		lower := strings.ToLower(fileName)

		// Skip partial/incomplete browser downloads.
		if strings.HasSuffix(lower, ".part") ||
			strings.HasSuffix(lower, ".crdownload") ||
			strings.HasSuffix(lower, ".tmp") {
			continue
		}

		kind, ok := DetectKind(fileName)
		if !ok {
			continue
		}

		fullPath := filepath.Join(target, fileName)
		info, err := os.Stat(fullPath)
		if err != nil {
			warnings = append(warnings, apps.Warning{
				Message: fmt.Sprintf("could not stat %s", fullPath),
				Err:     err,
			})
			continue
		}

		found = append(found, datedCandidate{
			c: Candidate{
				Path:      fullPath,
				Name:      cleanDisplayName(fileName),
				Kind:      kind,
				SizeBytes: info.Size(),
			},
			modTime: info.ModTime().UnixNano(),
		})
	}

	sort.Slice(found, func(i, j int) bool {
		if found[i].modTime != found[j].modTime {
			return found[i].modTime > found[j].modTime
		}
		return strings.ToLower(found[i].c.Name) < strings.ToLower(found[j].c.Name)
	})

	result := make([]Candidate, len(found))
	for i, item := range found {
		result[i] = item.c
	}
	return result, warnings
}

// DetectKind classifies a filename by supported package/archive extension.
func DetectKind(fileName string) (Kind, bool) {
	lower := strings.ToLower(fileName)
	switch {
	case strings.HasSuffix(lower, ".appimage"):
		return KindAppImage, true
	case strings.HasSuffix(lower, ".pkg.tar.zst"),
		strings.HasSuffix(lower, ".pkg.tar.xz"):
		return KindPacman, true
	case strings.HasSuffix(lower, ".tar.gz"),
		strings.HasSuffix(lower, ".tgz"),
		strings.HasSuffix(lower, ".tar.xz"),
		strings.HasSuffix(lower, ".tar.bz2"),
		strings.HasSuffix(lower, ".zip"):
		return KindArchive, true
	case strings.HasSuffix(lower, ".rpm"):
		return KindRPM, true
	case strings.HasSuffix(lower, ".deb"):
		return KindDEB, true
	case strings.HasSuffix(lower, ".flatpak"),
		strings.HasSuffix(lower, ".flatpakref"):
		return KindFlatpak, true
	default:
		return "", false
	}
}

// FormatExt returns a short lowercase badge label for a candidate path.
func FormatExt(path string) string {
	lower := strings.ToLower(filepath.Base(path))
	for _, ext := range []string{".pkg.tar.zst", ".pkg.tar.xz", ".tar.gz", ".tar.xz", ".tar.bz2", ".tgz", ".zip", ".appimage", ".rpm", ".deb", ".flatpakref", ".flatpak"} {
		if strings.HasSuffix(lower, ext) {
			return strings.TrimPrefix(ext, ".")
		}
	}
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(lower)), ".")
}

// Slugify converts a display name or filename into a safe lowercase identifier.
func Slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "app"
	}
	return out
}

func cleanDisplayName(fileName string) string {
	lower := strings.ToLower(fileName)
	for _, ext := range []string{".pkg.tar.zst", ".pkg.tar.xz", ".tar.gz", ".tar.xz", ".tar.bz2", ".tgz", ".zip", ".appimage", ".rpm", ".deb", ".flatpakref", ".flatpak"} {
		if strings.HasSuffix(lower, ext) {
			return fileName[:len(fileName)-len(ext)]
		}
	}
	return strings.TrimSuffix(fileName, filepath.Ext(fileName))
}

// Install performs installation for the given Candidate according to its Kind.
func (inst *Installer) Install(c Candidate, opts InstallOptions) InstallResult {
	appName := strings.TrimSpace(c.Name)
	if appName == "" {
		appName = cleanDisplayName(filepath.Base(c.Path))
	}
	slug := Slugify(appName)

	res := InstallResult{
		AppName: appName,
		Kind:    c.Kind,
		DryRun:  opts.DryRun,
	}

	if c.Path == "" {
		res.Err = errors.New("candidate path is empty")
		return res
	}

	switch c.Kind {
	case KindAppImage:
		return inst.installAppImage(c, slug, opts, res)
	case KindArchive:
		return inst.installArchive(c, slug, opts, res)
	case KindRPM:
		return inst.installRPM(c, opts, res)
	case KindDEB:
		return inst.installDEB(c, opts, res)
	case KindPacman:
		return inst.installPacman(c, opts, res)
	case KindFlatpak:
		return inst.installFlatpak(c, opts, res)
	default:
		res.Err = fmt.Errorf("unsupported installer kind %q", c.Kind)
		return res
	}
}

func (inst *Installer) installAppImage(c Candidate, slug string, opts InstallOptions, res InstallResult) InstallResult {
	if inst.HomeDir == "" {
		res.Err = errors.New("home directory not configured")
		return res
	}

	appsDir := filepath.Join(inst.HomeDir, "Applications")
	destPath := filepath.Join(appsDir, filepath.Base(c.Path))
	desktopDir := filepath.Join(inst.HomeDir, ".local", "share", "applications")
	desktopPath := filepath.Join(desktopDir, slug+".desktop")

	res.InstallDir = appsDir
	res.DesktopFile = desktopPath

	if opts.DryRun {
		return res
	}

	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		res.Err = fmt.Errorf("create %s: %w", appsDir, err)
		return res
	}

	if filepath.Clean(c.Path) != filepath.Clean(destPath) {
		if opts.MoveSource {
			if err := moveFile(c.Path, destPath); err != nil {
				res.Err = fmt.Errorf("move AppImage: %w", err)
				return res
			}
		} else {
			if err := copyFile(c.Path, destPath, 0o755); err != nil {
				res.Err = fmt.Errorf("copy AppImage: %w", err)
				return res
			}
		}
	}

	if err := os.Chmod(destPath, 0o755); err != nil {
		res.Err = fmt.Errorf("chmod AppImage: %w", err)
		return res
	}

	icon := c.DetectedIcon
	if icon == "" {
		icon = "application-x-executable"
	}

	if err := writeDesktopFile(desktopPath, res.AppName, destPath, icon); err != nil {
		res.Err = fmt.Errorf("write desktop file: %w", err)
		return res
	}

	if warn := inst.updateDesktopDB(desktopDir); warn != nil {
		res.Warnings = append(res.Warnings, *warn)
	}
	return res
}

func (inst *Installer) installArchive(c Candidate, slug string, opts InstallOptions, res InstallResult) InstallResult {
	if inst.HomeDir == "" {
		res.Err = errors.New("home directory not configured")
		return res
	}

	installDir := filepath.Join(inst.HomeDir, ".local", "share", "f-man", "apps", slug)
	binDir := filepath.Join(inst.HomeDir, ".local", "bin")
	symlinkPath := filepath.Join(binDir, slug)
	desktopDir := filepath.Join(inst.HomeDir, ".local", "share", "applications")
	desktopPath := filepath.Join(desktopDir, slug+".desktop")

	res.InstallDir = installDir
	res.SymlinkPath = symlinkPath
	res.DesktopFile = desktopPath

	if opts.DryRun {
		return res
	}

	if _, err := os.Stat(c.Path); err != nil {
		res.Err = fmt.Errorf("stat archive: %w", err)
		return res
	}

	stagingDir, err := os.MkdirTemp("", "f-man-extract-*")
	if err != nil {
		res.Err = fmt.Errorf("create staging dir: %w", err)
		return res
	}
	defer os.RemoveAll(stagingDir)

	if err := inst.ExtractArchive(c.Path, stagingDir); err != nil {
		res.Err = err
		return res
	}

	// Unwrap single top-level directory if present.
	srcRoot := unwrapSingleDir(stagingDir)

	execRel := c.DetectedExec
	iconRel := c.DetectedIcon
	if execRel == "" {
		execRel = DetectExecutable(srcRoot, slug)
	}
	if iconRel == "" {
		iconRel = DetectIcon(srcRoot, slug)
	}

	// Make sure we never replace an unexpected path; installDir is scoped under ~/.local/share/f-man/apps/<slug>.
	if err := os.MkdirAll(filepath.Dir(installDir), 0o755); err != nil {
		res.Err = fmt.Errorf("create apps root: %w", err)
		return res
	}
	if err := os.RemoveAll(installDir); err != nil {
		res.Err = fmt.Errorf("clear previous install dir: %w", err)
		return res
	}
	if err := moveDir(srcRoot, installDir); err != nil {
		res.Err = fmt.Errorf("install archive contents: %w", err)
		return res
	}

	execPath := ""
	if execRel != "" {
		execPath = filepath.Join(installDir, execRel)
		if info, err := os.Stat(execPath); err == nil && !info.IsDir() {
			_ = os.Chmod(execPath, info.Mode()|0o111)
		}
	}

	iconValue := "application-x-executable"
	if iconRel != "" {
		candidateIcon := filepath.Join(installDir, iconRel)
		if _, err := os.Stat(candidateIcon); err == nil {
			iconValue = candidateIcon
		}
	}

	if execPath != "" {
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			res.Warnings = append(res.Warnings, apps.Warning{
				Message: fmt.Sprintf("could not create %s", binDir),
				Err:     err,
			})
		} else {
			_ = os.Remove(symlinkPath)
			if err := os.Symlink(execPath, symlinkPath); err != nil {
				res.Warnings = append(res.Warnings, apps.Warning{
					Message: fmt.Sprintf("could not create symlink %s", symlinkPath),
					Err:     err,
				})
				res.SymlinkPath = ""
			}
		}

		if err := writeDesktopFile(desktopPath, res.AppName, execPath, iconValue); err != nil {
			res.Warnings = append(res.Warnings, apps.Warning{
				Message: "could not write desktop file",
				Err:     err,
			})
			res.DesktopFile = ""
		} else if warn := inst.updateDesktopDB(desktopDir); warn != nil {
			res.Warnings = append(res.Warnings, *warn)
		}
	} else {
		res.Warnings = append(res.Warnings, apps.Warning{
			Message: "no primary executable detected in archive; skipped symlink and desktop entry",
		})
		res.SymlinkPath = ""
		res.DesktopFile = ""
	}

	return res
}

func (inst *Installer) installRPM(c Candidate, opts InstallOptions, res InstallResult) InstallResult {
	res.InstallDir = "system (dnf)"
	if opts.DryRun {
		return res
	}
	if _, err := inst.runner()("sudo", "dnf", "install", "-y", c.Path); err != nil {
		res.Err = fmt.Errorf("dnf install failed: %w", err)
	}
	return res
}

func (inst *Installer) installDEB(c Candidate, opts InstallOptions, res InstallResult) InstallResult {
	res.InstallDir = "system (apt)"
	if opts.DryRun {
		return res
	}
	if _, err := inst.lookPath("apt"); err == nil {
		if _, err := inst.runner()("sudo", "apt", "install", "-y", c.Path); err != nil {
			res.Err = fmt.Errorf("apt install failed: %w", err)
		}
		return res
	}
	if _, err := inst.lookPath("dpkg"); err == nil {
		if _, err := inst.runner()("sudo", "dpkg", "-i", c.Path); err != nil {
			res.Err = fmt.Errorf("dpkg install failed (run 'sudo apt-get install -f' if dependencies are missing): %w", err)
		}
		return res
	}
	res.Err = errors.New("neither apt nor dpkg found on PATH")
	return res
}

func (inst *Installer) installPacman(c Candidate, opts InstallOptions, res InstallResult) InstallResult {
	res.InstallDir = "system (pacman)"
	if opts.DryRun {
		return res
	}
	if _, err := inst.runner()("sudo", "pacman", "-U", "--noconfirm", c.Path); err != nil {
		res.Err = fmt.Errorf("pacman install failed: %w", err)
	}
	return res
}

func (inst *Installer) installFlatpak(c Candidate, opts InstallOptions, res InstallResult) InstallResult {
	res.InstallDir = "flatpak"
	if opts.DryRun {
		return res
	}
	if _, err := inst.runner()("flatpak", "install", "-y", c.Path); err != nil {
		res.Err = fmt.Errorf("flatpak install failed: %w", err)
	}
	return res
}

func (inst *Installer) updateDesktopDB(desktopDir string) *apps.Warning {
	if _, err := inst.lookPath("update-desktop-database"); err != nil {
		return nil // non-fatal if missing
	}
	if _, err := inst.runner()("update-desktop-database", desktopDir); err != nil {
		return &apps.Warning{
			Message: "update-desktop-database returned an error",
			Err:     err,
		}
	}
	return nil
}

// ExtractArchive safely extracts a supported archive into destDir, rejecting
// path traversal ("..") and absolute-path entries.
func (inst *Installer) ExtractArchive(archivePath, destDir string) error {
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archivePath, destDir)
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractTarCompressed(archivePath, destDir, "gzip")
	case strings.HasSuffix(lower, ".tar.bz2"):
		return extractTarCompressed(archivePath, destDir, "bzip2")
	case strings.HasSuffix(lower, ".tar.xz"):
		return inst.extractTarXZ(archivePath, destDir)
	default:
		return fmt.Errorf("unsupported archive format: %s", filepath.Base(archivePath))
	}
}

func safeJoin(destDir, entryName string) (string, error) {
	if strings.HasPrefix(entryName, "/") || strings.HasPrefix(entryName, `\`) {
		return "", fmt.Errorf("unsafe archive entry path %q", entryName)
	}
	cleaned := filepath.Clean(entryName)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("zip-slip path traversal detected: %q", entryName)
	}
	target := filepath.Join(destDir, cleaned)
	destClean := filepath.Clean(destDir)
	if target != destClean && !strings.HasPrefix(target, destClean+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry escapes destination: %q", entryName)
	}
	return target, nil
}

func extractZip(archivePath, destDir string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer r.Close()

	for _, f := range r.File {
		target, err := safeJoin(destDir, f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode()
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func extractTarCompressed(archivePath, destDir, codec string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	var tr *tar.Reader
	switch codec {
	case "gzip":
		gz, err := gzip.NewReader(f)
		if err != nil {
			return fmt.Errorf("open gzip stream: %w", err)
		}
		defer gz.Close()
		tr = tar.NewReader(gz)
	case "bzip2":
		tr = tar.NewReader(bzip2.NewReader(f))
	default:
		return fmt.Errorf("unsupported compression %q", codec)
	}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}

		target, err := safeJoin(destDir, hdr.Name)
		if err != nil {
			return err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := fs.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			// Reject symlinks that resolve outside destDir.
			if filepath.IsAbs(hdr.Linkname) {
				return fmt.Errorf("unsafe absolute symlink %q -> %q", hdr.Name, hdr.Linkname)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), hdr.Linkname))
			destClean := filepath.Clean(destDir)
			if resolved != destClean && !strings.HasPrefix(resolved, destClean+string(filepath.Separator)) {
				return fmt.Errorf("symlink escapes destination: %q -> %q", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
	return nil
}

func (inst *Installer) extractTarXZ(archivePath, destDir string) error {
	// Validate archive member paths before extracting.
	listOut, err := inst.runner()("tar", "-tJf", archivePath)
	if err != nil {
		return fmt.Errorf("list tar.xz entries: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(listOut))
	for sc.Scan() {
		entry := strings.TrimSpace(sc.Text())
		if entry == "" {
			continue
		}
		if _, err := safeJoin(destDir, entry); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}

	if _, err := inst.runner()("tar", "-xJf", archivePath, "-C", destDir); err != nil {
		return fmt.Errorf("extract tar.xz: %w", err)
	}
	return nil
}

func unwrapSingleDir(stagingDir string) string {
	entries, err := os.ReadDir(stagingDir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return stagingDir
	}
	return filepath.Join(stagingDir, entries[0].Name())
}

// DetectExecutable scans root and returns the relative path of the most likely
// primary executable for an app matching slug.
func DetectExecutable(root, slug string) string {
	type scored struct {
		rel   string
		score int
	}
	var candidates []scored

	slugLower := strings.ToLower(slug)
	slugCompact := strings.ReplaceAll(slugLower, "-", "")

	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		depth := strings.Count(rel, string(filepath.Separator))
		if depth > 3 {
			return nil
		}

		name := d.Name()
		lower := strings.ToLower(name)
		if shouldSkipExecutable(lower) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}
		isELF := hasELFMagic(p)
		isExec := info.Mode()&0o111 != 0
		if !isELF && !isExec {
			return nil
		}

		score := 0
		if isELF {
			score += 50
		}
		if isExec {
			score += 20
		}
		if depth == 0 {
			score += 15
		} else if strings.HasPrefix(strings.ToLower(rel), "bin"+string(filepath.Separator)) {
			score += 25
		}
		if lower == slugLower || lower == slugCompact {
			score += 60
		} else if slugLower != "" && strings.Contains(lower, slugLower) {
			score += 35
		}
		candidates = append(candidates, scored{rel: rel, score: score})
		return nil
	})

	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].rel < candidates[j].rel
	})
	return candidates[0].rel
}

func shouldSkipExecutable(lowerName string) bool {
	if strings.Contains(lowerName, ".so.") || strings.HasSuffix(lowerName, ".so") {
		return true
	}
	for _, ext := range []string{".txt", ".md", ".pdf", ".html", ".json", ".xml", ".png", ".svg", ".jpg", ".ico", ".desktop", ".dll", ".exe", ".bat", ".ps1"} {
		if strings.HasSuffix(lowerName, ext) {
			return true
		}
	}
	for _, bad := range []string{"uninstall", "crashpad", "chrome-sandbox", "chrome_crashpad", "xdg-open"} {
		if strings.Contains(lowerName, bad) {
			return true
		}
	}
	return false
}

func hasELFMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic == [4]byte{0x7f, 'E', 'L', 'F'}
}

// DetectIcon scans root and returns the relative path of the best icon
// (preferring .svg or largest .png matching slug/icon/logo).
func DetectIcon(root, slug string) string {
	type scored struct {
		rel   string
		score int
		size  int64
	}
	var candidates []scored

	slugLower := strings.ToLower(slug)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".svg" && ext != ".png" {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		if strings.Count(rel, string(filepath.Separator)) > 5 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		lower := strings.ToLower(d.Name())
		score := 0
		if ext == ".svg" {
			score += 40
		} else {
			score += 20
		}
		if slugLower != "" && strings.Contains(lower, slugLower) {
			score += 50
		}
		if strings.Contains(lower, "icon") || strings.Contains(lower, "logo") {
			score += 25
		}
		if strings.Contains(strings.ToLower(rel), "icon") {
			score += 10
		}
		candidates = append(candidates, scored{rel: rel, score: score, size: info.Size()})
		return nil
	})

	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		if candidates[i].size != candidates[j].size {
			return candidates[i].size > candidates[j].size
		}
		return candidates[i].rel < candidates[j].rel
	})
	return candidates[0].rel
}

func writeDesktopFile(desktopPath, name, execPath, icon string) error {
	if err := os.MkdirAll(filepath.Dir(desktopPath), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Exec=%s
Icon=%s
Terminal=false
Categories=Utility;
`, name, quoteExec(execPath), icon)
	return os.WriteFile(desktopPath, []byte(content), 0o644)
}

func quoteExec(path string) string {
	if strings.ContainsAny(path, " \t\"") {
		return `"` + strings.ReplaceAll(path, `"`, `\"`) + `"`
	}
	return path
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := copyFile(src, dst, info.Mode()); err != nil {
		return err
	}
	return os.Remove(src)
}

func moveDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-filesystem fallback: recursive copy then remove src.
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			_ = os.Remove(target)
			return os.Symlink(link, target)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(p, target, info.Mode())
	})
}
