package cleaner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"f-man/internal/apps"
)

func writeSizedFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestUninstallFlatpakAndRPMCommands(t *testing.T) {
	t.Run("flatpak without delete-data", func(t *testing.T) {
		var gotCmd string
		c := &Cleaner{
			HomeDir: t.TempDir(),
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}

		res := c.UninstallApp(UninstallOptions{
			App: apps.App{ID: "org.gimp.GIMP", Source: apps.SourceFlatpak, SizeBytes: 500},
		})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "flatpak uninstall -y org.gimp.GIMP"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
		if res.FreedBytes != 500 {
			t.Errorf("FreedBytes = %d, want 500", res.FreedBytes)
		}
	})

	t.Run("flatpak with delete-data", func(t *testing.T) {
		var gotCmd string
		c := &Cleaner{
			HomeDir: t.TempDir(),
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}

		res := c.UninstallApp(UninstallOptions{
			App:               apps.App{ID: "com.spotify.Client", Source: apps.SourceFlatpak},
			DeleteFlatpakData: true,
		})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "flatpak uninstall -y --delete-data com.spotify.Client"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
	})

	t.Run("rpm remove command", func(t *testing.T) {
		var gotCmd string
		c := &Cleaner{
			HomeDir: t.TempDir(),
			Run: func(name string, args ...string) ([]byte, error) {
				gotCmd = name + " " + strings.Join(args, " ")
				return nil, nil
			},
		}

		res := c.UninstallApp(UninstallOptions{
			App: apps.App{ID: "firefox", Source: apps.SourceRPM, SizeBytes: 1200},
		})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if want := "sudo dnf remove -y firefox"; gotCmd != want {
			t.Errorf("cmd = %q, want %q", gotCmd, want)
		}
		if res.FreedBytes != 1200 {
			t.Errorf("FreedBytes = %d, want 1200", res.FreedBytes)
		}
	})
}

func TestUninstallAppImageAndResidue(t *testing.T) {
	home := t.TempDir()
	appPath := filepath.Join(home, "Applications", "Obsidian.AppImage")
	cfgDir := filepath.Join(home, ".config", "obsidian")
	writeSizedFile(t, appPath, 300)
	writeSizedFile(t, filepath.Join(cfgDir, "settings.json"), 150)

	c := &Cleaner{HomeDir: home}
	res := c.UninstallApp(UninstallOptions{
		App:          apps.App{ID: appPath, Source: apps.SourceAppImage},
		ResiduePaths: []string{cfgDir},
	})
	if res.Err != nil {
		t.Fatalf("unexpected err: %v", res.Err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
	if res.FreedBytes != 450 {
		t.Errorf("FreedBytes = %d, want 450", res.FreedBytes)
	}
	if _, err := os.Lstat(appPath); !os.IsNotExist(err) {
		t.Errorf("expected AppImage to be deleted, stat err = %v", err)
	}
	if _, err := os.Lstat(cfgDir); !os.IsNotExist(err) {
		t.Errorf("expected residue dir to be deleted, stat err = %v", err)
	}
}

func TestResidueProtectedPathRejection(t *testing.T) {
	home := t.TempDir()
	tmp := t.TempDir()
	configDir := filepath.Join(home, ".config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Symlink inside ~/.cache pointing directly to ~/.config.
	escapeLink := filepath.Join(home, ".cache", "badlink")
	if err := os.MkdirAll(filepath.Dir(escapeLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(configDir, escapeLink); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	c := &Cleaner{
		HomeDir:  home,
		TempDirs: []string{tmp},
		Run:      func(name string, args ...string) ([]byte, error) { return nil, nil },
	}

	badPaths := []string{
		"/",
		home,
		configDir,
		filepath.Join(home, ".local"),
		filepath.Join(home, ".local", "share"),
		filepath.Join(home, ".cache"),
		filepath.Join(home, ".local", "state"),
		filepath.Join(home, ".var"),
		filepath.Join(home, ".var", "app"),
		"/tmp",
		tmp,
		"relative/path",
		filepath.Join(home, ".config", "does-not-exist"),
		escapeLink,
	}

	res := c.UninstallApp(UninstallOptions{
		App:          apps.App{ID: "firefox", Source: apps.SourceRPM},
		ResiduePaths: badPaths,
	})
	if res.Err != nil {
		t.Fatalf("unexpected err: %v", res.Err)
	}
	if len(res.Warnings) != len(badPaths) {
		t.Fatalf("got %d warnings (%v), want %d", len(res.Warnings), res.Warnings, len(badPaths))
	}
	if _, err := os.Stat(configDir); err != nil {
		t.Errorf("protected configDir must still exist: %v", err)
	}
}

func TestDryRunDoesNotMutate(t *testing.T) {
	home := t.TempDir()
	appPath := filepath.Join(home, "Applications", "Tool.AppImage")
	cfgFile := filepath.Join(home, ".config", "tool", "conf")
	writeSizedFile(t, appPath, 200)
	writeSizedFile(t, cfgFile, 100)

	var cmdCalled bool
	c := &Cleaner{
		HomeDir: home,
		DryRun:  true,
		Run: func(name string, args ...string) ([]byte, error) {
			cmdCalled = true
			return nil, nil
		},
	}

	res := c.UninstallApp(UninstallOptions{
		App:          apps.App{ID: appPath, Source: apps.SourceAppImage},
		ResiduePaths: []string{filepath.Dir(cfgFile)},
		DryRun:       true,
	})
	if !res.DryRun || res.Err != nil || res.FreedBytes != 0 {
		t.Fatalf("unexpected dry-run result: %+v", res)
	}
	if cmdCalled {
		t.Error("command runner must not be called in dry-run mode")
	}
	if _, err := os.Stat(appPath); err != nil {
		t.Errorf("AppImage must not be removed in dry-run: %v", err)
	}
	if _, err := os.Stat(cfgFile); err != nil {
		t.Errorf("residue file must not be removed in dry-run: %v", err)
	}
}

func TestPlanCleanupAndPartialFailureIsolation(t *testing.T) {
	home := t.TempDir()
	dnfCache := filepath.Join(t.TempDir(), "dnf-cache")
	writeSizedFile(t, filepath.Join(dnfCache, "pkg.rpm"), 1000)
	writeSizedFile(t, filepath.Join(home, ".cache", "thumbnails", "normal", "a.png"), 400)
	writeSizedFile(t, filepath.Join(home, ".local", "share", "Trash", "files", "old.txt"), 250)
	writeSizedFile(t, filepath.Join(home, ".local", "share", "Trash", "info", "old.txt.trashinfo"), 50)

	c := &Cleaner{
		HomeDir:      home,
		DNFCacheDirs: []string{dnfCache},
		LookPath: func(file string) (string, error) {
			if file == "dnf" || file == "flatpak" {
				return "/usr/bin/" + file, nil
			}
			return "", errors.New("not found")
		},
		Run: func(name string, args ...string) ([]byte, error) {
			if name == "sudo" && len(args) > 0 && args[0] == "dnf" {
				return nil, errors.New("permission denied")
			}
			return nil, nil
		},
	}

	targets, warnings := c.PlanCleanup()
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if len(targets) != 5 {
		t.Fatalf("got %d targets, want 5", len(targets))
	}

	byID := make(map[string]CleanupTarget, len(targets))
	for _, tgt := range targets {
		byID[tgt.ID] = tgt
	}
	if byID[TargetDNFCache].EstimatedBytes != 1000 || !byID[TargetDNFCache].Available {
		t.Errorf("unexpected dnf-cache target: %+v", byID[TargetDNFCache])
	}
	if byID[TargetThumbnails].EstimatedBytes != 400 || !byID[TargetThumbnails].Available {
		t.Errorf("unexpected thumbnails target: %+v", byID[TargetThumbnails])
	}
	if byID[TargetTrash].EstimatedBytes != 300 || !byID[TargetTrash].Available {
		t.Errorf("unexpected trash target: %+v", byID[TargetTrash])
	}
	if byID[TargetJournal].Available {
		t.Errorf("expected journal target to be unavailable")
	}

	// Execute all targets; dnf-cache fails, others must still succeed/skip cleanly.
	results := c.RunCleanup(targets, false)
	if len(results) != 5 {
		t.Fatalf("got %d results, want 5", len(results))
	}

	resByID := make(map[string]ActionResult, len(results))
	for _, r := range results {
		resByID[r.Target] = r
	}

	if resByID[TargetDNFCache].Err == nil {
		t.Error("expected dnf-cache failure")
	}
	if resByID[TargetFlatpakUnused].Err != nil {
		t.Errorf("flatpak-unused should succeed despite dnf-cache error: %v", resByID[TargetFlatpakUnused].Err)
	}
	if resByID[TargetThumbnails].Err != nil || resByID[TargetThumbnails].FreedBytes != 400 {
		t.Errorf("unexpected thumbnails result: %+v", resByID[TargetThumbnails])
	}
	if resByID[TargetTrash].Err != nil || resByID[TargetTrash].FreedBytes != 300 {
		t.Errorf("unexpected trash result: %+v", resByID[TargetTrash])
	}
	if !resByID[TargetJournal].Skipped {
		t.Errorf("expected unavailable journal target to be skipped: %+v", resByID[TargetJournal])
	}

	// Base thumbnails dir must still exist after clearing its contents.
	if _, err := os.Stat(filepath.Join(home, ".cache", "thumbnails")); err != nil {
		t.Errorf("thumbnails base dir should be preserved: %v", err)
	}
}

func TestUninstallSourceLocal(t *testing.T) {
	home := t.TempDir()
	appDir := filepath.Join(home, ".local", "share", "f-man", "apps", "coolapp")
	binPath := filepath.Join(appDir, "bin", "coolapp")
	localBin := filepath.Join(home, ".local", "bin")
	symlinkPath := filepath.Join(localBin, "coolapp")
	desktopPath := filepath.Join(home, ".local", "share", "applications", "coolapp.desktop")
	cfgDir := filepath.Join(home, ".config", "coolapp")

	writeSizedFile(t, binPath, 300)
	writeSizedFile(t, desktopPath, 80)
	writeSizedFile(t, filepath.Join(cfgDir, "settings.json"), 120)
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binPath, symlinkPath); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	app := apps.App{
		ID:          "coolapp",
		Name:        "CoolApp",
		Source:      apps.SourceLocal,
		ExecPath:    symlinkPath,
		DesktopFile: desktopPath,
	}

	t.Run("dry-run does not mutate", func(t *testing.T) {
		c := &Cleaner{HomeDir: home, DryRun: true}
		res := c.UninstallApp(UninstallOptions{App: app, ResiduePaths: []string{cfgDir}, DryRun: true})
		if res.Err != nil || !res.DryRun || res.FreedBytes != 0 {
			t.Fatalf("unexpected dry-run result: %+v", res)
		}
		for _, p := range []string{desktopPath, symlinkPath, appDir, cfgDir} {
			if _, err := os.Lstat(p); err != nil {
				t.Errorf("expected %s to remain untouched in dry-run: %v", p, err)
			}
		}
	})

	t.Run("removes desktop file, symlink, app dir, and residue", func(t *testing.T) {
		c := &Cleaner{HomeDir: home}
		res := c.UninstallApp(UninstallOptions{App: app, ResiduePaths: []string{cfgDir}})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if res.FreedBytes != 500 {
			t.Errorf("FreedBytes = %d, want 500", res.FreedBytes)
		}
		for _, p := range []string{desktopPath, symlinkPath, appDir, cfgDir} {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Errorf("expected %s to be deleted, err=%v", p, err)
			}
		}
	})

	t.Run("protected base dirs are never removed", func(t *testing.T) {
		c := &Cleaner{HomeDir: home}
		res := c.UninstallApp(UninstallOptions{
			App: apps.App{
				ID:          "bad",
				Name:        "Bad",
				Source:      apps.SourceLocal,
				DesktopFile: filepath.Join(home, ".local", "share", "applications"),
				ExecPath:    filepath.Join(home, ".local", "bin"),
			},
			ResiduePaths: []string{
				"/opt",
				"/usr/local",
				filepath.Join(home, ".local"),
				filepath.Join(home, ".local", "share"),
				filepath.Join(home, ".local", "bin"),
			},
		})
		if res.Err != nil {
			t.Fatalf("unexpected err: %v", res.Err)
		}
		if len(res.Warnings) == 0 {
			t.Error("expected warnings for protected paths")
		}
		if _, err := os.Stat(localBin); err != nil {
			t.Errorf("protected ~/.local/bin must still exist: %v", err)
		}
	})
}

func TestMultiDistroUninstallAndCleanup(t *testing.T) {
	t.Run("deb and pacman uninstall commands", func(t *testing.T) {
		var cmds []string
		c := &Cleaner{
			HomeDir: t.TempDir(),
			Run: func(name string, args ...string) ([]byte, error) {
				cmds = append(cmds, name+" "+strings.Join(args, " "))
				return nil, nil
			},
		}
		if res := c.UninstallApp(UninstallOptions{App: apps.App{ID: "vlc", Source: apps.SourceDEB, SizeBytes: 100}}); res.Err != nil {
			t.Fatalf("deb uninstall err: %v", res.Err)
		}
		if res := c.UninstallApp(UninstallOptions{App: apps.App{ID: "alacritty", Source: apps.SourcePacman, SizeBytes: 200}}); res.Err != nil {
			t.Fatalf("pacman uninstall err: %v", res.Err)
		}
		if len(cmds) != 2 || cmds[0] != "sudo apt remove -y vlc" || cmds[1] != "sudo pacman -Rns --noconfirm alacritty" {
			t.Fatalf("unexpected commands: %v", cmds)
		}
	})

	t.Run("apt and pacman cache cleanup planning and execution", func(t *testing.T) {
		aptCache := filepath.Join(t.TempDir(), "apt")
		pacCache := filepath.Join(t.TempDir(), "pacman")
		writeSizedFile(t, filepath.Join(aptCache, "pkg.deb"), 600)
		writeSizedFile(t, filepath.Join(pacCache, "pkg.zst"), 900)

		var cmds []string
		c := &Cleaner{
			HomeDir:         t.TempDir(),
			APTCacheDirs:    []string{aptCache},
			PacmanCacheDirs: []string{pacCache},
			LookPath: func(file string) (string, error) {
				if file == "apt" || file == "pacman" {
					return "/usr/bin/" + file, nil
				}
				return "", errors.New("not found")
			},
			Run: func(name string, args ...string) ([]byte, error) {
				cmds = append(cmds, name+" "+strings.Join(args, " "))
				return nil, nil
			},
		}

		targets, _ := c.PlanCleanup()
		byID := make(map[string]CleanupTarget, len(targets))
		for _, tgt := range targets {
			byID[tgt.ID] = tgt
		}
		if byID[TargetAPTCache].EstimatedBytes != 600 || !byID[TargetAPTCache].Available {
			t.Errorf("unexpected apt-cache target: %+v", byID[TargetAPTCache])
		}
		if byID[TargetPacmanCache].EstimatedBytes != 900 || !byID[TargetPacmanCache].Available {
			t.Errorf("unexpected pacman-cache target: %+v", byID[TargetPacmanCache])
		}

		cmds = nil
		c.RunCleanup([]CleanupTarget{byID[TargetAPTCache], byID[TargetPacmanCache]}, false)
		if len(cmds) != 2 || cmds[0] != "sudo apt clean" || cmds[1] != "sudo pacman -Sc --noconfirm" {
			t.Fatalf("unexpected cleanup cmds: %v", cmds)
		}
	})
}

func TestOrphanPackageCleanup(t *testing.T) {
	mockLookPath := func(bins ...string) func(string) (string, error) {
		set := make(map[string]bool, len(bins))
		for _, b := range bins {
			set[b] = true
		}
		return func(file string) (string, error) {
			if set[file] {
				return "/usr/bin/" + file, nil
			}
			return "", errors.New("not found")
		}
	}

	t.Run("dnf orphan planning and execution", func(t *testing.T) {
		var cmds []string
		c := &Cleaner{
			HomeDir:  t.TempDir(),
			LookPath: mockLookPath("dnf", "rpm"),
			Run: func(name string, args ...string) ([]byte, error) {
				cmd := name + " " + strings.Join(args, " ")
				cmds = append(cmds, cmd)
				if cmd == "dnf autoremove --assumeno" {
					return []byte("Transaction Summary\nRemove 3 Packages\n"), errors.New("exit 1")
				}
				return nil, nil
			},
		}

		tgt, ok := c.planOrphanPackages()
		if !ok || !tgt.Available || tgt.Label != "Unused / Orphan Packages (3 found)" {
			t.Fatalf("unexpected dnf orphan target: ok=%v tgt=%+v", ok, tgt)
		}

		// Dry-run must not execute sudo dnf autoremove.
		dryRes := c.RunCleanup([]CleanupTarget{tgt}, true)
		if len(dryRes) != 1 || !dryRes[0].DryRun || dryRes[0].Err != nil {
			t.Fatalf("unexpected dry-run result: %+v", dryRes)
		}
		if len(cmds) != 1 {
			t.Fatalf("dry-run should not run removal command, got: %v", cmds)
		}

		res := c.RunCleanup([]CleanupTarget{tgt}, false)
		if res[0].Err != nil {
			t.Fatalf("unexpected err: %v", res[0].Err)
		}
		if cmds[len(cmds)-1] != "sudo dnf autoremove -y" {
			t.Fatalf("expected sudo dnf autoremove -y, got %v", cmds)
		}
	})

	t.Run("apt orphan planning and execution", func(t *testing.T) {
		var cmds []string
		c := &Cleaner{
			HomeDir:  t.TempDir(),
			LookPath: mockLookPath("apt", "dpkg-query"),
			Run: func(name string, args ...string) ([]byte, error) {
				cmd := name + " " + strings.Join(args, " ")
				cmds = append(cmds, cmd)
				if cmd == "apt-get -s autoremove" {
					return []byte("0 upgraded, 0 newly installed, 2 to remove and 0 not upgraded.\nRemv libfoo\nRemv libbar\n"), nil
				}
				return nil, nil
			},
		}

		tgt, ok := c.planOrphanPackages()
		if !ok || !tgt.Available || tgt.Label != "Unused / Orphan Packages (2 found)" {
			t.Fatalf("unexpected apt orphan target: ok=%v tgt=%+v", ok, tgt)
		}

		res := c.RunCleanup([]CleanupTarget{tgt}, false)
		if res[0].Err != nil {
			t.Fatalf("unexpected err: %v", res[0].Err)
		}
		if cmds[len(cmds)-1] != "sudo apt autoremove -y" {
			t.Fatalf("expected sudo apt autoremove -y, got %v", cmds)
		}
	})

	t.Run("pacman orphan planning, execution, and empty no-op", func(t *testing.T) {
		var cmds []string
		orphanOut := "libfoo\nlibbar\n"
		c := &Cleaner{
			HomeDir:  t.TempDir(),
			LookPath: mockLookPath("pacman"),
			Run: func(name string, args ...string) ([]byte, error) {
				cmd := name + " " + strings.Join(args, " ")
				cmds = append(cmds, cmd)
				if cmd == "pacman -Qdtq" {
					if orphanOut == "" {
						return nil, errors.New("exit 1")
					}
					return []byte(orphanOut), nil
				}
				return nil, nil
			},
		}

		tgt, ok := c.planOrphanPackages()
		if !ok || !tgt.Available || tgt.Label != "Unused / Orphan Packages (2 found)" {
			t.Fatalf("unexpected pacman orphan target: ok=%v tgt=%+v", ok, tgt)
		}

		res := c.RunCleanup([]CleanupTarget{tgt}, false)
		if res[0].Err != nil {
			t.Fatalf("unexpected err: %v", res[0].Err)
		}
		if cmds[len(cmds)-1] != "sudo pacman -Rns --noconfirm libfoo libbar" {
			t.Fatalf("unexpected pacman remove cmd: %v", cmds)
		}

		// Empty pacman -Qdtq must skip cleanly and never invoke pacman -Rns.
		orphanOut = ""
		cmds = nil
		res = c.RunCleanup([]CleanupTarget{tgt}, false)
		if !res[0].Skipped || res[0].Err != nil {
			t.Fatalf("expected skipped no-op for empty orphans, got %+v", res[0])
		}
		if len(cmds) != 1 || cmds[0] != "pacman -Qdtq" {
			t.Fatalf("must not invoke pacman -Rns when no orphans exist, got %v", cmds)
		}
	})
}

func TestUninstallLocalNeverTargetsSystemInterpreter(t *testing.T) {
	home := t.TempDir()
	desktopPath := filepath.Join(home, ".local", "share", "applications", "bad-interp.desktop")
	writeSizedFile(t, desktopPath, 60)

	var ranCmd bool
	c := &Cleaner{
		HomeDir: home,
		Run: func(name string, args ...string) ([]byte, error) {
			ranCmd = true
			return nil, nil
		},
	}

	for _, interp := range []string{"/usr/bin/python3", "/usr/bin/env", "/bin/bash"} {
		res := c.UninstallApp(UninstallOptions{
			App: apps.App{
				ID:          "interp",
				Name:        "Interp",
				Source:      apps.SourceLocal,
				ExecPath:    interp,
				DesktopFile: desktopPath,
			},
		})
		if res.Err != nil {
			t.Fatalf("unexpected err for %s: %v", interp, res.Err)
		}
		if ranCmd {
			t.Errorf("must never invoke command to delete interpreter %s", interp)
		}
		var sawWarning bool
		for _, w := range res.Warnings {
			if strings.Contains(w.Message, "system interpreter") {
				sawWarning = true
			}
		}
		if !sawWarning {
			t.Errorf("expected system interpreter warning for %s, got %v", interp, res.Warnings)
		}
		if _, err := os.Stat(interp); err != nil {
			// Skip check only if interpreter doesn't exist in this container.
			if !os.IsNotExist(err) {
				t.Errorf("interpreter %s stat error: %v", interp, err)
			}
		}
	}
}
