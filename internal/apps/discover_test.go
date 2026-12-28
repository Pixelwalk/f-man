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
				if name == "dpkg-query" || name == "pacman" {
					return nil, exec.ErrNotFound
				}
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

func TestDiscoverLocalDesktopApps(t *testing.T) {
	home := t.TempDir()
	optDir := filepath.Join(t.TempDir(), "opt")
	userDesktop := filepath.Join(home, ".local", "share", "applications")
	localBin := filepath.Join(home, ".local", "bin")
	fmanAppDir := filepath.Join(home, ".local", "share", "f-man", "apps", "coolapp")
	kiroDir := filepath.Join(home, "kiro")
	optAppDir := filepath.Join(optDir, "myopt")

	for _, dir := range []string{userDesktop, localBin, filepath.Join(fmanAppDir, "bin"), kiroDir, optAppDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Symlinked binary in ~/.local/bin -> ~/.local/share/f-man/apps/coolapp/bin/coolapp
	realCool := filepath.Join(fmanAppDir, "bin", "coolapp")
	if err := os.WriteFile(realCool, make([]byte, 300), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fmanAppDir, "extra.dat"), make([]byte, 200), 0o644); err != nil {
		t.Fatal(err)
	}
	coolLink := filepath.Join(localBin, "coolapp")
	if err := os.Symlink(realCool, coolLink); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	coolDesktop := filepath.Join(userDesktop, "coolapp.desktop")
	if err := os.WriteFile(coolDesktop, []byte("[Desktop Entry]\nType=Application\nName=CoolApp\nExec="+coolLink+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Direct user home app dir (~/kiro/kiro)
	kiroBin := filepath.Join(kiroDir, "kiro")
	if err := os.WriteFile(kiroBin, make([]byte, 400), 0o755); err != nil {
		t.Fatal(err)
	}
	kiroDesktop := filepath.Join(userDesktop, "kiro.desktop")
	if err := os.WriteFile(kiroDesktop, []byte("[Desktop Entry]\nType=Application\nName=Kiro\nExec="+kiroBin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. /opt-style app dir
	optBin := filepath.Join(optAppDir, "myopt")
	if err := os.WriteFile(optBin, make([]byte, 150), 0o755); err != nil {
		t.Fatal(err)
	}
	optDesktop := filepath.Join(userDesktop, "myopt.desktop")
	if err := os.WriteFile(optDesktop, []byte("[Desktop Entry]\nType=Application\nName=MyOpt\nExec="+optBin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 4. Missing Exec= target (must be skipped)
	missingDesktop := filepath.Join(userDesktop, "ghost.desktop")
	if err := os.WriteFile(missingDesktop, []byte("[Desktop Entry]\nType=Application\nName=Ghost\nExec="+filepath.Join(home, "nonexistent", "ghost")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 5. Core system path outside local prefixes (must be skipped)
	sysDesktop := filepath.Join(userDesktop, "sysbin.desktop")
	if err := os.WriteFile(sysDesktop, []byte("[Desktop Entry]\nType=Application\nName=SysBin\nExec=/usr/bin/ls\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 6. Already matched RPM entry (must not duplicate as local)
	rpmDesktop := filepath.Join(userDesktop, "firefox.desktop")
	if err := os.WriteFile(rpmDesktop, []byte("[Desktop Entry]\nType=Application\nName=Firefox\nExec="+filepath.Join(home, "firefox")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "firefox"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 7. Flatpak wrapper (must be skipped)
	fpDesktop := filepath.Join(userDesktop, "org.example.FP.desktop")
	if err := os.WriteFile(fpDesktop, []byte("[Desktop Entry]\nType=Application\nName=FP\nExec=/usr/bin/flatpak run org.example.FP\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := &Discoverer{
		HomeDir:       home,
		DesktopDirs:   []string{userDesktop},
		LocalPrefixes: []string{optDir, filepath.Join(home, ".local"), home},
		Run: func(name string, args ...string) ([]byte, error) {
			if name == "rpm" {
				return []byte("firefox\t100000\n"), nil
			}
			return nil, exec.ErrNotFound
		},
	}

	got, _, err := d.Discover()
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	wantNames := []string{"CoolApp", "Firefox", "Kiro", "MyOpt"}
	if len(got) != len(wantNames) {
		t.Fatalf("got %d apps (%+v), want %v", len(got), got, wantNames)
	}
	for i, w := range wantNames {
		if got[i].Name != w {
			t.Errorf("got[%d].Name = %q, want %q", i, got[i].Name, w)
		}
	}

	if got[0].Source != SourceLocal || got[0].SizeBytes != 500 || got[0].DesktopFile != coolDesktop || got[0].ExecPath != coolLink {
		t.Errorf("unexpected CoolApp: %+v", got[0])
	}
	if got[1].Source != SourceRPM {
		t.Errorf("expected Firefox as SourceRPM, got %+v", got[1])
	}
	if got[2].Source != SourceLocal || got[2].SizeBytes != 400 || got[2].DesktopFile != kiroDesktop {
		t.Errorf("unexpected Kiro: %+v", got[2])
	}
	if got[3].Source != SourceLocal || got[3].SizeBytes != 150 || got[3].DesktopFile != optDesktop {
		t.Errorf("unexpected MyOpt: %+v", got[3])
	}
}

func TestDiscoverDEBAndPacman(t *testing.T) {
	deskDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(deskDir, "vlc.desktop"), []byte("[Desktop Entry]\nType=Application\nName=VLC\nExec=/usr/bin/vlc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deskDir, "alacritty.desktop"), []byte("[Desktop Entry]\nType=Application\nName=Alacritty\nExec=/usr/bin/alacritty\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("dpkg-query KiB conversion", func(t *testing.T) {
		d := &Discoverer{
			DesktopDirs: []string{deskDir},
			Run: func(name string, args ...string) ([]byte, error) {
				if name == "dpkg-query" {
					return []byte("vlc\t100\n"), nil
				}
				return nil, exec.ErrNotFound
			},
		}
		got, warns, err := d.Discover()
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		// Only flatpak warning is expected when flatpak is missing.
		for _, w := range warns {
			if w.Source == SourceDEB || w.Source == SourceRPM || w.Source == SourcePacman {
				t.Errorf("unexpected native PM warning: %v", w)
			}
		}
		if len(got) != 1 || got[0].Source != SourceDEB || got[0].ID != "vlc" || got[0].SizeBytes != 100*1024 {
			t.Fatalf("unexpected DEB discovery result: %+v", got)
		}
	})

	t.Run("pacman -Qi parsing", func(t *testing.T) {
		d := &Discoverer{
			DesktopDirs: []string{deskDir},
			Run: func(name string, args ...string) ([]byte, error) {
				if name == "pacman" {
					return []byte("Name            : alacritty\nInstalled Size  : 4.50 MiB\n\n"), nil
				}
				return nil, exec.ErrNotFound
			},
		}
		got, warns, err := d.Discover()
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		for _, w := range warns {
			if w.Source == SourceDEB || w.Source == SourceRPM || w.Source == SourcePacman {
				t.Errorf("unexpected native PM warning: %v", w)
			}
		}
		wantSize := int64(4.5 * 1024 * 1024)
		if len(got) != 1 || got[0].Source != SourcePacman || got[0].ID != "alacritty" || got[0].SizeBytes != wantSize {
			t.Fatalf("unexpected Pacman discovery result: %+v (want size %d)", got, wantSize)
		}
	})
}

func TestDiscoverInterpreterLaunchedLocalApps(t *testing.T) {
	home := t.TempDir()
	optDir := filepath.Join(t.TempDir(), "opt")
	userDesktop := filepath.Join(home, ".local", "share", "applications")

	pyDir := filepath.Join(home, ".local", "share", "myapp")
	optAppDir := filepath.Join(optDir, "myapp")
	shDir := filepath.Join(home, "apps", "tool")

	for _, dir := range []string{userDesktop, pyDir, optAppDir, shDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	pyScript := filepath.Join(pyDir, "main.py")
	optScript := filepath.Join(optAppDir, "app.py")
	shScript := filepath.Join(shDir, "run.sh")

	for p, n := range map[string]int{pyScript: 250, optScript: 350, shScript: 150} {
		if err := os.WriteFile(p, make([]byte, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeDesktop := func(name, content string) string {
		p := filepath.Join(userDesktop, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	writeDesktop("pyapp.desktop", "[Desktop Entry]\nType=Application\nName=PyApp\nExec=python3 "+pyScript+"\n")
	writeDesktop("optpy.desktop", "[Desktop Entry]\nType=Application\nName=OptPy\nExec=/usr/bin/env python3 "+optScript+" %U\n")
	writeDesktop("shelltool.desktop", "[Desktop Entry]\nType=Application\nName=ShellTool\nExec=bash "+shScript+"\n")
	// Plain interpreter with no local script must be skipped.
	writeDesktop("barepython.desktop", "[Desktop Entry]\nType=Application\nName=BarePython\nExec=/usr/bin/python3\n")
	// Inline code (-c) must be skipped.
	writeDesktop("inlinepy.desktop", "[Desktop Entry]\nType=Application\nName=InlinePy\nExec=python3 -c 'print(1)'\n")

	d := &Discoverer{
		HomeDir:       home,
		DesktopDirs:   []string{userDesktop},
		LocalPrefixes: []string{optDir, filepath.Join(home, ".local"), home},
		Run: func(name string, args ...string) ([]byte, error) {
			return nil, exec.ErrNotFound
		},
	}

	got, _, err := d.Discover()
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	want := map[string]string{
		"OptPy":     optScript,
		"PyApp":     pyScript,
		"ShellTool": shScript,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d apps (%+v), want %d", len(got), got, len(want))
	}
	for _, a := range got {
		wantExec, ok := want[a.Name]
		if !ok {
			t.Errorf("unexpected app discovered: %+v", a)
			continue
		}
		if a.Source != SourceLocal {
			t.Errorf("%s Source = %q, want SourceLocal", a.Name, a.Source)
		}
		if a.ExecPath != wantExec {
			t.Errorf("%s ExecPath = %q, want %q", a.Name, a.ExecPath, wantExec)
		}
	}
}

func TestFlatpakNameEnrichedFromExportedDesktopFile(t *testing.T) {
	exportDir := t.TempDir()
	desktopPath := filepath.Join(exportDir, "com.send.client.desktop")
	content := `[Desktop Entry]
Name=Send
Comment=Secure, native email client
Exec=/usr/bin/flatpak run --branch=master --arch=x86_64 --command=send-mail-wrapper com.send.client
Icon=com.send.client
Terminal=false
Type=Application
Categories=Network;Email;
StartupNotify=true
StartupWMClass=com.send.client
X-Flatpak=com.send.client
`
	if err := os.WriteFile(desktopPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	d := &Discoverer{
		FlatpakExportDirs: []string{exportDir},
		Run: func(name string, args ...string) ([]byte, error) {
			if name == "flatpak" {
				return []byte("com.send.client\tclient\t39.5 MB\n"), nil
			}
			return nil, exec.ErrNotFound
		},
	}

	got, _, err := d.Discover()
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d apps (%+v), want 1", len(got), got)
	}
	if got[0].ID != "com.send.client" || got[0].Name != "Send" || got[0].Source != SourceFlatpak || got[0].DesktopFile != desktopPath {
		t.Errorf("unexpected Send flatpak entry: %+v", got[0])
	}
}
