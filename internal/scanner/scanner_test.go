package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"f-man/internal/apps"
)

func writeSizedFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	data := make([]byte, size)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestScanMatchesAcrossRootsAndSortsBySize(t *testing.T) {
	home := t.TempDir()
	tmp := t.TempDir()

	// Create matching residue across all roots with distinct sizes.
	configDir := filepath.Join(home, ".config", "spotify")
	dataDir := filepath.Join(home, ".local", "share", "spotify-data")
	cacheDir := filepath.Join(home, ".cache", "spotify")
	stateDir := filepath.Join(home, ".local", "state", "spotify")
	flatpakDir := filepath.Join(home, ".var", "app", "com.spotify.Client")
	tempFile := filepath.Join(tmp, "spotify.lock")

	writeSizedFile(t, filepath.Join(configDir, "prefs"), 100)
	writeSizedFile(t, filepath.Join(dataDir, "nested", "db.sqlite"), 500)
	writeSizedFile(t, filepath.Join(cacheDir, "chunk1"), 1000)
	writeSizedFile(t, filepath.Join(cacheDir, "chunk2"), 250)
	writeSizedFile(t, filepath.Join(stateDir, "history"), 50)
	writeSizedFile(t, filepath.Join(flatpakDir, "config", "settings"), 800)
	writeSizedFile(t, tempFile, 20)

	// Unrelated entry should not match.
	writeSizedFile(t, filepath.Join(home, ".config", "otherapp", "prefs"), 9999)
	// Non-boundary substring should not match "spotify" (e.g. "myspotifyapp").
	writeSizedFile(t, filepath.Join(home, ".config", "myspotifyapp", "prefs"), 4000)

	sc := &Scanner{
		HomeDir:  home,
		TempDirs: []string{tmp},
	}

	app := apps.App{
		ID:     "com.spotify.Client",
		Name:   "Spotify",
		Source: apps.SourceFlatpak,
	}

	res := sc.Scan(app)
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}

	wantOrder := []struct {
		path string
		kind string
		size int64
	}{
		{cacheDir, KindCache, 1250},
		{flatpakDir, KindFlatpakData, 800},
		{dataDir, KindData, 500},
		{configDir, KindConfig, 100},
		{stateDir, KindState, 50},
		{tempFile, KindTemp, 20},
	}

	if len(res.Items) != len(wantOrder) {
		t.Fatalf("got %d items (%+v), want %d", len(res.Items), res.Items, len(wantOrder))
	}

	var wantTotal int64
	for i, w := range wantOrder {
		wantTotal += w.size
		if res.Items[i].Path != w.path || res.Items[i].Kind != w.kind || res.Items[i].SizeBytes != w.size {
			t.Errorf("item[%d] = %+v, want {Path:%s Kind:%s SizeBytes:%d}",
				i, res.Items[i], w.path, w.kind, w.size)
		}
	}

	if res.TotalBytes != wantTotal {
		t.Errorf("TotalBytes = %d, want %d", res.TotalBytes, wantTotal)
	}
}

func TestScanFlatpakExactIDOnlyInVarApp(t *testing.T) {
	home := t.TempDir()

	// Exact reverse-DNS ID should match.
	exactDir := filepath.Join(home, ".var", "app", "org.gimp.GIMP")
	writeSizedFile(t, filepath.Join(exactDir, "data", "brush"), 300)

	// Another Flatpak sharing only a segment ("gnome") should not match.
	otherDir := filepath.Join(home, ".var", "app", "org.gnome.Other")
	writeSizedFile(t, filepath.Join(otherDir, "data", "x"), 500)

	sc := &Scanner{HomeDir: home}
	res := sc.Scan(apps.App{
		ID:     "org.gimp.GIMP",
		Name:   "GIMP",
		Source: apps.SourceFlatpak,
	})

	if len(res.Items) != 1 || res.Items[0].Path != exactDir || res.Items[0].Kind != KindFlatpakData {
		t.Fatalf("got %+v, want only %s", res.Items, exactDir)
	}
}

func TestGenericAndShortTokenRejection(t *testing.T) {
	app := apps.App{
		ID:       "qt",
		Name:     "App Manager",
		ExecPath: "/usr/bin/gnome",
		Source:   apps.SourceRPM,
	}

	tokens, exactIDs := buildMatchTokens(app)
	if len(exactIDs) != 0 {
		t.Errorf("expected no exactIDs, got %v", exactIDs)
	}

	// Single generic/short words must be rejected.
	for _, bad := range []string{"qt", "app", "manager", "gnome", "bin", "run", "tmp", "data", "share", "config", "cache", "kde", "fedora", "linux", "gtk"} {
		for _, tok := range tokens {
			if tok == bad {
				t.Errorf("generic/short token %q should have been rejected", bad)
			}
		}
	}
}

func TestProtectedPaths(t *testing.T) {
	home := t.TempDir()
	tmp := t.TempDir()

	sc := &Scanner{
		HomeDir:  home,
		TempDirs: []string{tmp},
	}
	roots := sc.targetRoots()
	protected := sc.protectedPaths(roots)

	mustProtect := []string{
		"/",
		home,
		filepath.Join(home, ".config"),
		filepath.Join(home, ".local"),
		filepath.Join(home, ".local", "share"),
		filepath.Join(home, ".cache"),
		filepath.Join(home, ".local", "state"),
		filepath.Join(home, ".var"),
		filepath.Join(home, ".var", "app"),
		tmp,
	}

	for _, p := range mustProtect {
		if !isProtectedPath(p, protected) {
			t.Errorf("expected path %q to be protected", p)
		}
	}

	child := filepath.Join(home, ".config", "firefox")
	if isProtectedPath(child, protected) {
		t.Errorf("child path %q should not be protected", child)
	}
}

func TestScanSymlinkLoopSafetyAndAppImageToken(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".config", "obsidian")
	writeSizedFile(t, filepath.Join(cfgDir, "config.json"), 120)

	// Create a symlink pointing back to cfgDir to simulate a loop.
	loopLink := filepath.Join(cfgDir, "self")
	if err := os.Symlink(cfgDir, loopLink); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	// Create a top-level symlink matching the app name pointing outside.
	outsideTarget := filepath.Join(t.TempDir(), "bigfile")
	writeSizedFile(t, outsideTarget, 5000)
	topLink := filepath.Join(home, ".cache", "obsidian")
	if err := os.MkdirAll(filepath.Dir(topLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideTarget, topLink); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	sc := &Scanner{HomeDir: home}
	app := apps.App{
		ID:       "/home/user/Applications/Obsidian.AppImage",
		Name:     "Obsidian",
		Source:   apps.SourceAppImage,
		ExecPath: "/home/user/Applications/Obsidian.AppImage",
	}

	res := sc.Scan(app)
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
	if len(res.Items) != 2 {
		t.Fatalf("got %d items (%+v), want 2", len(res.Items), res.Items)
	}
	if res.Items[0].Path != cfgDir || res.Items[0].SizeBytes != 120 {
		t.Errorf("expected cfgDir size 120 without following loop, got %+v", res.Items[0])
	}
	if res.Items[1].Path != topLink || res.Items[1].SizeBytes != 0 {
		t.Errorf("expected symlink topLink size 0 without following target, got %+v", res.Items[1])
	}
	if res.TotalBytes != 120 {
		t.Errorf("TotalBytes = %d, want 120", res.TotalBytes)
	}
}
