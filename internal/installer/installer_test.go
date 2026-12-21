package installer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func createTestZip(t *testing.T, zipPath string, files map[string]struct {
	data []byte
	mode os.FileMode
}) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for name, entry := range files {
		hdr := &zip.FileHeader{
			Name:   name,
			Method: zip.Deflate,
		}
		hdr.SetMode(entry.mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func createTestTarGz(t *testing.T, tarPath string, entries []struct {
	name string
	data []byte
	mode int64
}) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()

	for _, e := range entries {
		hdr := &tar.Header{
			Name: e.name,
			Mode: e.mode,
			Size: int64(len(e.data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanDownloads(t *testing.T) {
	dir := t.TempDir()

	writeFile := func(name string, age time.Duration) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	writeFile("notes.txt", 1*time.Minute)
	writeFile("partial.AppImage.part", 1*time.Minute)
	writeFile("browser.tar.gz.crdownload", 1*time.Minute)
	writeFile("old-tool.AppImage", 10*time.Minute)
	writeFile("app.tar.gz", 5*time.Minute)
	writeFile("pkg.rpm", 3*time.Minute)
	writeFile("bundle.flatpakref", 2*time.Minute)
	writeFile("newest.zip", 30*time.Second)

	inst := &Installer{DownloadsDir: dir}
	got, warnings := inst.ScanDownloads(dir)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}

	wantOrder := []struct {
		name string
		kind Kind
	}{
		{"newest", KindArchive},
		{"bundle", KindFlatpak},
		{"pkg", KindRPM},
		{"app", KindArchive},
		{"old-tool", KindAppImage},
	}

	if len(got) != len(wantOrder) {
		t.Fatalf("got %d candidates (%+v), want %d", len(got), got, len(wantOrder))
	}
	for i, w := range wantOrder {
		if got[i].Name != w.name || got[i].Kind != w.kind {
			t.Errorf("got[%d] = {Name:%q Kind:%q}, want {Name:%q Kind:%q}",
				i, got[i].Name, got[i].Kind, w.name, w.kind)
		}
	}
}

func TestZipSlipRejection(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")

	t.Run("zip traversal rejected", func(t *testing.T) {
		zipPath := filepath.Join(dir, "evil.zip")
		createTestZip(t, zipPath, map[string]struct {
			data []byte
			mode os.FileMode
		}{
			"../escape.txt": {data: []byte("boom"), mode: 0o644},
		})
		inst := NewInstaller()
		if err := inst.ExtractArchive(zipPath, dest); err == nil {
			t.Fatal("expected zip-slip error")
		}
	})

	t.Run("tar.gz traversal rejected", func(t *testing.T) {
		tarPath := filepath.Join(dir, "evil.tar.gz")
		createTestTarGz(t, tarPath, []struct {
			name string
			data []byte
			mode int64
		}{
			{name: "sub/../../escape.txt", data: []byte("boom"), mode: 0o644},
		})
		inst := NewInstaller()
		if err := inst.ExtractArchive(tarPath, dest); err == nil {
			t.Fatal("expected tar.gz path traversal error")
		}
	})

	t.Run("absolute path rejected", func(t *testing.T) {
		tarPath := filepath.Join(dir, "abs.tar.gz")
		createTestTarGz(t, tarPath, []struct {
			name string
			data []byte
			mode int64
		}{
			{name: "/etc/passwd", data: []byte("boom"), mode: 0o644},
		})
		inst := NewInstaller()
		if err := inst.ExtractArchive(tarPath, dest); err == nil {
			t.Fatal("expected absolute path error")
		}
	})
}

func TestArchiveInstallDetectExecIconSymlinkDesktop(t *testing.T) {
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		t.Fatal(err)
	}

	tarPath := filepath.Join(downloads, "coolapp.tar.gz")
	elfPayload := append([]byte{0x7f, 'E', 'L', 'F'}, []byte("binary")...)
	createTestTarGz(t, tarPath, []struct {
		name string
		data []byte
		mode int64
	}{
		{name: "coolapp-1.0/lib/libfoo.so.1", data: elfPayload, mode: 0o755},
		{name: "coolapp-1.0/uninstall", data: []byte("#!/bin/sh\n"), mode: 0o755},
		{name: "coolapp-1.0/bin/coolapp", data: elfPayload, mode: 0o755},
		{name: "coolapp-1.0/icons/coolapp.svg", data: []byte("<svg></svg>"), mode: 0o644},
		{name: "coolapp-1.0/icons/other.png", data: make([]byte, 512), mode: 0o644},
	})

	var dbUpdated bool
	inst := &Installer{
		HomeDir:      home,
		DownloadsDir: downloads,
		LookPath: func(file string) (string, error) {
			if file == "update-desktop-database" {
				return "/usr/bin/update-desktop-database", nil
			}
			return "", errors.New("not found")
		},
		Run: func(name string, args ...string) ([]byte, error) {
			if name == "update-desktop-database" {
				dbUpdated = true
			}
			return nil, nil
		},
	}

	c := Candidate{Path: tarPath, Name: "coolapp", Kind: KindArchive}
	res := inst.Install(c, InstallOptions{})
	if res.Err != nil {
		t.Fatalf("unexpected err: %v", res.Err)
	}
	if !dbUpdated {
		t.Error("expected update-desktop-database to be invoked")
	}

	wantInstallDir := filepath.Join(home, ".local", "share", "f-man", "apps", "coolapp")
	wantExec := filepath.Join(wantInstallDir, "bin", "coolapp")
	wantIcon := filepath.Join(wantInstallDir, "icons", "coolapp.svg")
	wantSymlink := filepath.Join(home, ".local", "bin", "coolapp")
	wantDesktop := filepath.Join(home, ".local", "share", "applications", "coolapp.desktop")

	if res.InstallDir != wantInstallDir || res.SymlinkPath != wantSymlink || res.DesktopFile != wantDesktop {
		t.Fatalf("unexpected result paths: %+v", res)
	}

	linkTarget, err := os.Readlink(wantSymlink)
	if err != nil {
		t.Fatalf("readlink %s: %v", wantSymlink, err)
	}
	if linkTarget != wantExec {
		t.Errorf("symlink target = %q, want %q", linkTarget, wantExec)
	}

	desktopData, err := os.ReadFile(wantDesktop)
	if err != nil {
		t.Fatalf("read desktop file: %v", err)
	}
	desktopStr := string(desktopData)
	for _, want := range []string{"Type=Application", "Name=coolapp", "Exec=" + wantExec, "Icon=" + wantIcon} {
		if !strings.Contains(desktopStr, want) {
			t.Errorf("desktop file missing %q:\n%s", want, desktopStr)
		}
	}
}

func TestInstallAppImageAndDryRunAndPackages(t *testing.T) {
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	appImg := filepath.Join(downloads, "Obsidian.AppImage")
	if err := os.WriteFile(appImg, []byte("appimage"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("dry-run does not mutate", func(t *testing.T) {
		var ranCmd bool
		inst := &Installer{
			HomeDir: home,
			Run: func(name string, args ...string) ([]byte, error) {
				ranCmd = true
				return nil, nil
			},
		}
		res := inst.Install(Candidate{Path: appImg, Name: "Obsidian", Kind: KindAppImage}, InstallOptions{DryRun: true})
		if res.Err != nil || !res.DryRun {
			t.Fatalf("unexpected result: %+v", res)
		}
		if ranCmd {
			t.Error("must not run commands in dry-run")
		}
		if _, err := os.Stat(filepath.Join(home, "Applications", "Obsidian.AppImage")); !os.IsNotExist(err) {
			t.Error("AppImage should not be copied in dry-run")
		}
	})

	t.Run("appimage install copies, chmods, writes desktop", func(t *testing.T) {
		inst := &Installer{
			HomeDir:  home,
			LookPath: func(string) (string, error) { return "", errors.New("missing") },
		}
		res := inst.Install(Candidate{Path: appImg, Name: "Obsidian", Kind: KindAppImage}, InstallOptions{})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		installed := filepath.Join(home, "Applications", "Obsidian.AppImage")
		info, err := os.Stat(installed)
		if err != nil {
			t.Fatalf("stat installed AppImage: %v", err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("expected executable mode, got %v", info.Mode())
		}
		if _, err := os.Stat(res.DesktopFile); err != nil {
			t.Errorf("expected desktop file %s: %v", res.DesktopFile, err)
		}
	})

	t.Run("rpm command construction", func(t *testing.T) {
		var gotCmd string
		inst := &Installer{
			HomeDir: home,
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}
		res := inst.Install(Candidate{Path: "/tmp/foo.rpm", Name: "foo", Kind: KindRPM}, InstallOptions{})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "sudo dnf install -y /tmp/foo.rpm"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
	})

	t.Run("flatpak command construction", func(t *testing.T) {
		var gotCmd string
		inst := &Installer{
			HomeDir: home,
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}
		res := inst.Install(Candidate{Path: "/tmp/app.flatpakref", Name: "app", Kind: KindFlatpak}, InstallOptions{})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "flatpak install -y /tmp/app.flatpakref"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
	})

	t.Run("deb command construction with apt and dpkg fallback", func(t *testing.T) {
		if kind, ok := DetectKind("code.deb"); !ok || kind != KindDEB {
			t.Fatalf("DetectKind(code.deb) = (%v, %v), want (deb, true)", kind, ok)
		}
		var gotCmd string
		inst := &Installer{
			HomeDir:  home,
			LookPath: func(file string) (string, error) { return "/usr/bin/" + file, nil },
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}
		res := inst.Install(Candidate{Path: "/tmp/code.deb", Name: "code", Kind: KindDEB}, InstallOptions{})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "sudo apt install -y /tmp/code.deb"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}

		// Fallback to dpkg when apt is missing.
		inst.LookPath = func(file string) (string, error) {
			if file == "dpkg" {
				return "/usr/bin/dpkg", nil
			}
			return "", errors.New("not found")
		}
		res = inst.Install(Candidate{Path: "/tmp/code.deb", Name: "code", Kind: KindDEB}, InstallOptions{})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "sudo dpkg -i /tmp/code.deb"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
	})

	t.Run("pacman pkg.tar.zst detection and command", func(t *testing.T) {
		if kind, ok := DetectKind("app-1.0.pkg.tar.zst"); !ok || kind != KindPacman {
			t.Fatalf("DetectKind(pkg.tar.zst) = (%v, %v), want (pacman, true)", kind, ok)
		}
		if ext := FormatExt("/tmp/app-1.0.pkg.tar.zst"); ext != "pkg.tar.zst" {
			t.Fatalf("FormatExt = %q, want pkg.tar.zst", ext)
		}
		var gotCmd string
		inst := &Installer{
			HomeDir: home,
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}
		res := inst.Install(Candidate{Path: "/tmp/app-1.0.pkg.tar.zst", Name: "app", Kind: KindPacman}, InstallOptions{})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "sudo pacman -U --noconfirm /tmp/app-1.0.pkg.tar.zst"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
	})
}
