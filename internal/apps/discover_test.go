package apps

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDesktopFile(t *testing.T) {
	dir := t.TempDir()

	writeFile := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}

	t.Run("valid GUI app", func(t *testing.T) {
		p := writeFile("firefox.desktop", `[Desktop Entry]
Type=Application
Name=Firefox
Exec=env MOZ_ENABLE_WAYLAND=1 /usr/bin/firefox %u
Terminal=false

[Desktop Action new-window]
Name=New Window
Exec=/usr/bin/firefox --new-window
`)
		entry, ok, err := parseDesktopFile(p)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !ok {
			t.Fatal("expected entry to be accepted")
		}
		if entry.Name != "Firefox" {
			t.Errorf("Name = %q, want %q", entry.Name, "Firefox")
		}
		if entry.ExecPath != "/usr/bin/firefox" {
			t.Errorf("ExecPath = %q, want %q", entry.ExecPath, "/usr/bin/firefox")
		}
		if entry.DesktopFile != p {
			t.Errorf("DesktopFile = %q, want %q", entry.DesktopFile, p)
		}
		if entry.IsFlatpak {
			t.Error("expected IsFlatpak to be false")
		}
	})

	t.Run("skips NoDisplay", func(t *testing.T) {
		p := writeFile("nodisplay.desktop", `[Desktop Entry]
Type=Application
Name=Internal Tool
Exec=/usr/bin/internal
NoDisplay=true
`)
		if _, ok, err := parseDesktopFile(p); err != nil || ok {
			t.Fatalf("expected NoDisplay entry to be skipped (ok=%v, err=%v)", ok, err)
		}
	})

	t.Run("skips Hidden", func(t *testing.T) {
		p := writeFile("hidden.desktop", `[Desktop Entry]
Type=Application
Name=Hidden Tool
Exec=/usr/bin/hidden
Hidden=true
`)
		if _, ok, err := parseDesktopFile(p); err != nil || ok {
			t.Fatalf("expected Hidden entry to be skipped (ok=%v, err=%v)", ok, err)
		}
	})

	t.Run("skips non-Application type", func(t *testing.T) {
		p := writeFile("link.desktop", `[Desktop Entry]
Type=Link
Name=Website
URL=https://example.com
`)
		if _, ok, err := parseDesktopFile(p); err != nil || ok {
			t.Fatalf("expected Link entry to be skipped (ok=%v, err=%v)", ok, err)
		}
	})

	t.Run("flags flatpak wrapper", func(t *testing.T) {
		p := writeFile("org.example.App.desktop", `[Desktop Entry]
Type=Application
Name=Example Flatpak
Exec=/usr/bin/flatpak run --branch=stable org.example.App
`)
		entry, ok, err := parseDesktopFile(p)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !ok {
			t.Fatal("expected entry to be parsed")
		}
		if !entry.IsFlatpak {
			t.Error("expected IsFlatpak to be true")
		}
	})
}

func TestDiscoverAppImages(t *testing.T) {
	appsDir := filepath.Join(t.TempDir(), "Applications")
	downloadsDir := filepath.Join(t.TempDir(), "Downloads")
	missingDir := filepath.Join(t.TempDir(), "DoesNotExist")

	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	obsidianPath := filepath.Join(appsDir, "Obsidian-1.6.AppImage")
	obsidianData := []byte("0123456789abcdef")
	if err := os.WriteFile(obsidianPath, obsidianData, 0o755); err != nil {
		t.Fatal(err)
	}

	toolPath := filepath.Join(downloadsDir, "mytool.appimage")
	toolData := []byte("hello")
	if err := os.WriteFile(toolPath, toolData, 0o755); err != nil {
		t.Fatal(err)
	}

	// Non-AppImage file and nested AppImage directory should be ignored.
	if err := os.WriteFile(filepath.Join(downloadsDir, "archive.tar.gz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(downloadsDir, "fake.AppImage"), 0o755); err != nil {
		t.Fatal(err)
	}

	found, warnings := discoverAppImages([]string{appsDir, downloadsDir, missingDir})
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings for missing dir, got %v", warnings)
	}
	if len(found) != 2 {
		t.Fatalf("got %d AppImages, want 2: %+v", len(found), found)
	}

	byID := make(map[string]App, len(found))
	for _, a := range found {
		byID[a.ID] = a
	}

	obs, ok := byID[obsidianPath]
	if !ok {
		t.Fatalf("missing Obsidian AppImage %q", obsidianPath)
	}
	if obs.Source != SourceAppImage || obs.Name != "Obsidian-1.6" || obs.SizeBytes != int64(len(obsidianData)) {
		t.Errorf("unexpected Obsidian app: %+v", obs)
	}

	tool, ok := byID[toolPath]
	if !ok {
		t.Fatalf("missing mytool AppImage %q", toolPath)
	}
	if tool.Source != SourceAppImage || tool.Name != "mytool" || tool.SizeBytes != int64(len(toolData)) {
		t.Errorf("unexpected mytool app: %+v", tool)
	}
}

func TestDiscoverSortingDeduplicationAndWarnings(t *testing.T) {
	sysDesktop := filepath.Join(t.TempDir(), "sys-apps")
	userDesktop := filepath.Join(t.TempDir(), "user-apps")
	appImageDir := filepath.Join(t.TempDir(), "Applications")

	for _, dir := range []string{sysDesktop, userDesktop, appImageDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Duplicate RPM desktop entry for firefox across system and user dirs.
	firefoxDesktop := `[Desktop Entry]
Type=Application
Name=Firefox
Exec=/usr/bin/firefox %u
`
	if err := os.WriteFile(filepath.Join(sysDesktop, "firefox.desktop"), []byte(firefoxDesktop), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDesktop, "firefox.desktop"), []byte(firefoxDesktop), 0o644); err != nil {
		t.Fatal(err)
	}

	// Flatpak wrapper desktop file must not be counted as an RPM app.
	flatpakWrapper := `[Desktop Entry]
Type=Application
Name=Spotify
Exec=flatpak run com.spotify.Client
`
	if err := os.WriteFile(filepath.Join(sysDesktop, "com.spotify.Client.desktop"), []byte(flatpakWrapper), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(appImageDir, "blender.AppImage"), []byte("123456"), 0o755); err != nil {
		t.Fatal(err)
	}

	d := &Discoverer{
		DesktopDirs:  []string{sysDesktop, userDesktop},
		AppImageDirs: []string{appImageDir},
		Run: func(name string, args ...string) ([]byte, error) {
			joined := name + " " + strings.Join(args, " ")
			switch joined {
			case "flatpak list --app --columns=application,name,size":
				return []byte("com.spotify.Client\tSpotify\t250 MB\n"), nil
			case "rpm -qa --queryformat %{NAME}\t%{SIZE}\n":
				return []byte("glibc\t10000000\nfirefox\t250000000\nspotify\t500\n"), nil
			default:
				return nil, errors.New("unexpected command: " + joined)
			}
		},
	}

	got, warnings, err := d.Discover()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}

	// Expect case-insensitive alphabetical order: blender, Firefox, Spotify.
	// glibc must be excluded; duplicate firefox must be deduplicated.
	wantNames := []string{"blender", "Firefox", "Spotify"}
	if len(got) != len(wantNames) {
		t.Fatalf("got %d apps (%+v), want %d", len(got), got, len(wantNames))
	}
	for i, want := range wantNames {
		if got[i].Name != want {
			t.Errorf("got[%d].Name = %q, want %q", i, got[i].Name, want)
		}
	}

	if got[1].Source != SourceRPM || got[1].ID != "firefox" || got[1].SizeBytes != 250000000 {
		t.Errorf("unexpected Firefox entry: %+v", got[1])
	}
	if got[2].Source != SourceFlatpak || got[2].ID != "com.spotify.Client" || got[2].SizeBytes != 250_000_000 {
		t.Errorf("unexpected Spotify entry: %+v", got[2])
	}
}

func TestDiscoverFlatpakMissingAndFallback(t *testing.T) {
	t.Run("missing flatpak binary returns warning", func(t *testing.T) {
		apps, warnings := discoverFlatpak(func(name string, args ...string) ([]byte, error) {
			return nil, exec.ErrNotFound
		})
		if len(apps) != 0 {
			t.Fatalf("expected no apps, got %+v", apps)
		}
		if len(warnings) != 1 || warnings[0].Source != SourceFlatpak {
			t.Fatalf("expected 1 flatpak warning, got %v", warnings)
		}
	})

	t.Run("falls back when size column fails", func(t *testing.T) {
		var calls int
		apps, warnings := discoverFlatpak(func(name string, args ...string) ([]byte, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("unknown column size")
			}
			return []byte("org.gimp.GIMP\tGIMP\n"), nil
		})
		if len(warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", warnings)
		}
		if len(apps) != 1 || apps[0].ID != "org.gimp.GIMP" || apps[0].Name != "GIMP" || apps[0].SizeBytes != 0 {
			t.Fatalf("unexpected apps: %+v", apps)
		}
	})
}
