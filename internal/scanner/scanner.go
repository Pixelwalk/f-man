package scanner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"f-man/internal/apps"
)

const (
	KindConfig      = "config"
	KindData        = "data"
	KindCache       = "cache"
	KindState       = "state"
	KindFlatpakData = "flatpak-data"
	KindTemp        = "temp"
)

// PathItem represents a leftover file or directory associated with an app.
type PathItem struct {
	Path      string
	SizeBytes int64
	Kind      string
}

// ScanResult holds all matched residue items, their total size, and warnings.
type ScanResult struct {
	Items      []PathItem
	TotalBytes int64
	Warnings   []apps.Warning
}

// Scanner inspects user directories and temp folders for leftover app files.
type Scanner struct {
	HomeDir  string
	TempDirs []string
}

// NewScanner returns a Scanner configured with the current user's home directory
// and /tmp.
func NewScanner() *Scanner {
	home, _ := os.UserHomeDir()
	return &Scanner{
		HomeDir:  home,
		TempDirs: []string{"/tmp"},
	}
}

// Scan finds leftover files for app using default system paths.
func Scan(app apps.App) ScanResult {
	return NewScanner().Scan(app)
}

type targetRoot struct {
	path string
	kind string
}

// blockedTokens contains generic terms that must never be used as match tokens.
var blockedTokens = map[string]struct{}{
	"app":          {},
	"application":  {},
	"applications": {},
	"appimage":     {},
	"bin":          {},
	"browser":      {},
	"cache":        {},
	"cli":          {},
	"client":       {},
	"com":          {},
	"config":       {},
	"core":         {},
	"data":         {},
	"desktop":      {},
	"dev":          {},
	"editor":       {},
	"etc":          {},
	"fedora":       {},
	"flatpak":      {},
	"flathub":      {},
	"freedesktop":  {},
	"github":       {},
	"gitlab":       {},
	"gnome":        {},
	"gtk":          {},
	"gui":          {},
	"home":         {},
	"io":           {},
	"kde":          {},
	"lib":          {},
	"linux":        {},
	"local":        {},
	"main":         {},
	"manager":      {},
	"net":          {},
	"opt":          {},
	"org":          {},
	"player":       {},
	"qt":           {},
	"run":          {},
	"server":       {},
	"share":        {},
	"snap":         {},
	"state":        {},
	"system":       {},
	"tmp":          {},
	"tool":         {},
	"tools":        {},
	"usr":          {},
	"var":          {},
	"viewer":       {},
}

// Scan inspects configured target directories for residue tied to app.
func (s *Scanner) Scan(app apps.App) ScanResult {
	tokens, exactIDs := buildMatchTokens(app)
	if len(tokens) == 0 && len(exactIDs) == 0 {
		return ScanResult{}
	}

	roots := s.targetRoots()
	protected := s.protectedPaths(roots)
	uid := os.Getuid()

	var (
		items    []PathItem
		warnings []apps.Warning
		seen     = make(map[string]struct{})
	)

	for _, root := range roots {
		entries, err := os.ReadDir(root.path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			warnings = append(warnings, apps.Warning{
				Source:  app.Source,
				Message: fmt.Sprintf("could not read %s", root.path),
				Err:     err,
			})
			continue
		}

		for _, de := range entries {
			fullPath := filepath.Clean(filepath.Join(root.path, de.Name()))
			if isProtectedPath(fullPath, protected) {
				continue
			}
			if _, exists := seen[fullPath]; exists {
				continue
			}

			if !matchesEntry(de.Name(), root.kind, tokens, exactIDs) {
				continue
			}

			if root.kind == KindTemp && !isOwnedByUID(fullPath, uid) {
				continue
			}

			size, sizeWarnings := calcSize(fullPath, app.Source)
			warnings = append(warnings, sizeWarnings...)

			seen[fullPath] = struct{}{}
			items = append(items, PathItem{
				Path:      fullPath,
				SizeBytes: size,
				Kind:      root.kind,
			})
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].SizeBytes != items[j].SizeBytes {
			return items[i].SizeBytes > items[j].SizeBytes
		}
		return items[i].Path < items[j].Path
	})

	var total int64
	for _, item := range items {
		total += item.SizeBytes
	}

	return ScanResult{
		Items:      items,
		TotalBytes: total,
		Warnings:   warnings,
	}
}

func (s *Scanner) targetRoots() []targetRoot {
	var roots []targetRoot
	if s.HomeDir != "" {
		home := filepath.Clean(s.HomeDir)
		roots = append(roots,
			targetRoot{path: filepath.Join(home, ".config"), kind: KindConfig},
			targetRoot{path: filepath.Join(home, ".local", "share"), kind: KindData},
			targetRoot{path: filepath.Join(home, ".cache"), kind: KindCache},
			targetRoot{path: filepath.Join(home, ".local", "state"), kind: KindState},
			targetRoot{path: filepath.Join(home, ".var", "app"), kind: KindFlatpakData},
		)
	}
	for _, td := range s.TempDirs {
		if td == "" {
			continue
		}
		roots = append(roots, targetRoot{
			path: filepath.Clean(td),
			kind: KindTemp,
		})
	}
	return roots
}

func (s *Scanner) protectedPaths(roots []targetRoot) map[string]struct{} {
	protected := map[string]struct{}{
		"/": {},
	}
	if s.HomeDir != "" {
		home := filepath.Clean(s.HomeDir)
		protected[home] = struct{}{}
		protected[filepath.Join(home, ".local")] = struct{}{}
		protected[filepath.Join(home, ".var")] = struct{}{}
	}
	for _, r := range roots {
		protected[filepath.Clean(r.path)] = struct{}{}
	}
	return protected
}

func isProtectedPath(p string, protected map[string]struct{}) bool {
	_, ok := protected[filepath.Clean(p)]
	return ok
}

// buildMatchTokens derives normalized candidate tokens and exact reverse-DNS IDs
// from an app's ID, Name, and ExecPath.
func buildMatchTokens(app apps.App) (tokens []string, exactIDs map[string]struct{}) {
	exactIDs = make(map[string]struct{})
	seen := make(map[string]struct{})

	addToken := func(raw string) {
		tok := strings.ToLower(strings.TrimSpace(raw))
		tok = stripAppImageExt(tok)
		if !isValidToken(tok) {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	if id := strings.TrimSpace(app.ID); id != "" {
		base := id
		if app.Source == apps.SourceAppImage || strings.Contains(id, string(filepath.Separator)) {
			base = filepath.Base(id)
		}
		baseLower := strings.ToLower(stripAppImageExt(base))
		if isReverseDNS(baseLower) {
			exactIDs[baseLower] = struct{}{}
			for _, seg := range strings.Split(baseLower, ".") {
				addToken(seg)
			}
		} else {
			addToken(baseLower)
		}
	}

	if name := strings.TrimSpace(app.Name); name != "" {
		nameLower := strings.ToLower(stripAppImageExt(name))
		addToken(nameLower)
		addToken(strings.ReplaceAll(nameLower, " ", "-"))
		addToken(strings.ReplaceAll(nameLower, " ", "_"))
		addToken(strings.ReplaceAll(nameLower, " ", ""))
	}

	if execPath := strings.TrimSpace(app.ExecPath); execPath != "" {
		execBase := strings.ToLower(stripAppImageExt(filepath.Base(execPath)))
		if isReverseDNS(execBase) {
			exactIDs[execBase] = struct{}{}
			for _, seg := range strings.Split(execBase, ".") {
				addToken(seg)
			}
		} else {
			addToken(execBase)
		}
	}

	return tokens, exactIDs
}

func stripAppImageExt(s string) string {
	if strings.HasSuffix(strings.ToLower(s), ".appimage") {
		return s[:len(s)-len(".appimage")]
	}
	return s
}

func isReverseDNS(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) < 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	return true
}

func isValidToken(tok string) bool {
	if len(tok) < 3 {
		return false
	}
	if _, blocked := blockedTokens[tok]; blocked {
		return false
	}
	return true
}

func matchesEntry(entryName, kind string, tokens []string, exactIDs map[string]struct{}) bool {
	entryLower := strings.ToLower(entryName)

	// In ~/.var/app, prefer exact reverse-DNS app ID matches.
	if kind == KindFlatpakData {
		if _, ok := exactIDs[entryLower]; ok {
			return true
		}
		for _, tok := range tokens {
			if entryLower == tok {
				return true
			}
		}
		return false
	}

	if _, ok := exactIDs[entryLower]; ok {
		return true
	}

	trimmed := strings.TrimPrefix(entryLower, ".")
	for _, tok := range tokens {
		if entryLower == tok || trimmed == tok {
			return true
		}
		if hasBoundaryMatch(trimmed, tok) {
			return true
		}
	}

	return false
}

// hasBoundaryMatch reports whether tok appears inside s bounded by start/end
// or a common separator ('.', '-', '_').
func hasBoundaryMatch(s, tok string) bool {
	start := 0
	for {
		idx := strings.Index(s[start:], tok)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(tok)

		leftOK := pos == 0 || isTokenSep(s[pos-1])
		rightOK := end == len(s) || isTokenSep(s[end])
		if leftOK && rightOK {
			return true
		}

		start = pos + 1
	}
}

func isTokenSep(b byte) bool {
	return b == '.' || b == '-' || b == '_'
}

func isOwnedByUID(path string, uid int) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	return int(stat.Uid) == uid
}

// calcSize computes the recursive size of path without following symlinks.
func calcSize(path string, source apps.Source) (int64, []apps.Warning) {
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
