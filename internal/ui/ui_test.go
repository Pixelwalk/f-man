package ui

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"f-man/internal/apps"
	"f-man/internal/cleaner"
	"f-man/internal/installer"
	"f-man/internal/scanner"
)

func TestFormatBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{-5, "0 B"},
		{0, "0 B"},
		{512, "512 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1024 * 1024, "1.0 MB"},
		{5 * 1024 * 1024 * 1024, "5.0 GB"},
	}
	for _, tc := range cases {
		if got := FormatBytes(tc.in); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseSelection(t *testing.T) {
	valid := []struct {
		input string
		max   int
		want  []int
	}{
		{"all", 4, []int{0, 1, 2, 3}},
		{"*", 3, []int{0, 1, 2}},
		{"none", 4, nil},
		{"0", 4, nil},
		{"", 4, nil},
		{"1,3,3", 4, []int{0, 2}},
		{"2-4", 5, []int{1, 2, 3}},
		{"4,1-2", 5, []int{0, 1, 3}},
	}
	for _, tc := range valid {
		got, err := ParseSelection(tc.input, tc.max)
		if err != nil {
			t.Errorf("ParseSelection(%q, %d) unexpected err: %v", tc.input, tc.max, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseSelection(%q, %d) = %v, want %v", tc.input, tc.max, got, tc.want)
		}
	}

	invalid := []string{"5", "0-2", "3-1", "abc", "1-x"}
	for _, in := range invalid {
		if _, err := ParseSelection(in, 4); err == nil {
			t.Errorf("ParseSelection(%q, 4) expected error", in)
		}
	}
}

func TestNonTTYCancellation(t *testing.T) {
	cases := []struct {
		name string
		run  func(*UI) error
		mode string
	}{
		{"menu", (*UI).RunMenu, "mode=menu"},
		{"install", (*UI).RunInstall, "mode=install"},
		{"uninstall", (*UI).RunUninstall, "mode=uninstall"},
		{"clean", (*UI).RunClean, "mode=clean"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			u := &UI{In: strings.NewReader(""), Out: &out, DryRun: true}
			if err := tc.run(u); err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			got := out.String()
			if !strings.Contains(got, "[DRY-RUN]") || !strings.Contains(got, tc.mode) || !strings.Contains(got, "Cancelled.") {
				t.Errorf("unexpected non-TTY output: %q", got)
			}
		})
	}
}

func TestModelMenuNavigationAndResize(t *testing.T) {
	u := &UI{DryRun: true}
	m := newModel(u, "menu")

	// Resize message should update dimensions cleanly.
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m = updated.(*model)
	if m.width != 60 || m.height != 18 {
		t.Fatalf("got size %dx%d, want 60x18", m.width, m.height)
	}

	view := m.View()
	if !strings.Contains(view, "Uninstall an application") ||
		!strings.Contains(view, "Install local software") ||
		!strings.Contains(view, "Clean system caches & junk") ||
		!strings.Contains(view, "DRY-RUN") {
		t.Errorf("menu view missing expected labels: %q", view)
	}

	// Move down to Install local software (index 1), then select it.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(*model)
	if m.menuCursor != 1 {
		t.Fatalf("menuCursor = %d, want 1", m.menuCursor)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	if m.screen != screenScanningDownloads {
		t.Fatalf("screen = %v, want screenScanningDownloads", m.screen)
	}
}

func TestModelInstallFlow(t *testing.T) {
	u := &UI{DryRun: true}
	m := newModel(u, "install")

	updated, _ := m.Update(downloadsScannedMsg{
		candidates: []installer.Candidate{
			{Path: "/home/u/Downloads/coolapp.tar.gz", Name: "coolapp", Kind: installer.KindArchive, SizeBytes: 4096},
			{Path: "/home/u/Downloads/demo.rpm", Name: "demo", Kind: installer.KindRPM, SizeBytes: 2048},
		},
	})
	m = updated.(*model)
	if m.screen != screenInstallList || len(m.filteredCandidates) != 2 {
		t.Fatalf("expected install list with 2 candidates, got screen=%v len=%d", m.screen, len(m.filteredCandidates))
	}

	// Live filter.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m = updated.(*model)
	for _, r := range "cool" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(*model)
	}
	if len(m.filteredCandidates) != 1 || m.filteredCandidates[0].Name != "coolapp" {
		t.Fatalf("expected coolapp after filter, got %+v", m.filteredCandidates)
	}

	// Blur filter, then open confirmation.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	if m.screen != screenInstallConfirm || !strings.Contains(m.View(), "DRY-RUN") {
		t.Fatalf("unexpected confirm screen=%v view=%q", m.screen, m.View())
	}

	// Deliver install result.
	updated, _ = m.Update(installDoneMsg{
		result: installer.InstallResult{
			AppName:     "coolapp",
			InstallDir:  "/home/u/.local/share/f-man/apps/coolapp",
			DesktopFile: "/home/u/.local/share/applications/coolapp.desktop",
			Kind:        installer.KindArchive,
			DryRun:      true,
		},
	})
	m = updated.(*model)
	if m.screen != screenInstallResult || !strings.Contains(m.View(), "DRY-RUN") {
		t.Fatalf("unexpected install result screen=%v view=%q", m.screen, m.View())
	}
}

func TestModelUninstallFilterResidueAndConfirm(t *testing.T) {
	u := &UI{DryRun: true}
	m := newModel(u, "uninstall")

	// Deliver discovered apps directly.
	updated, _ := m.Update(appsDiscoveredMsg{
		apps: []apps.App{
			{ID: "firefox", Name: "Firefox", Source: apps.SourceRPM, SizeBytes: 1024},
			{ID: "com.spotify.Client", Name: "Spotify", Source: apps.SourceFlatpak, SizeBytes: 2048},
		},
	})
	m = updated.(*model)
	if m.screen != screenAppList || len(m.filteredApps) != 2 {
		t.Fatalf("expected app list with 2 apps, got screen=%v len=%d", m.screen, len(m.filteredApps))
	}

	// Activate live filter with '/'.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m = updated.(*model)
	if !m.filtering {
		t.Fatal("expected filtering mode to be active")
	}

	for _, r := range "spot" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(*model)
	}
	if len(m.filteredApps) != 1 || m.filteredApps[0].ID != "com.spotify.Client" {
		t.Fatalf("expected filtered list with Spotify, got %+v", m.filteredApps)
	}

	// Keep filter with Enter, then select app to scan residue.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	if m.filtering {
		t.Fatal("expected filtering to blur on Enter")
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	if m.screen != screenScanningResidue || m.selectedApp.ID != "com.spotify.Client" {
		t.Fatalf("expected residue scan for Spotify, got screen=%v app=%+v", m.screen, m.selectedApp)
	}

	// Deliver residue scan results; all items selected by default.
	updated, _ = m.Update(residueScannedMsg{
		result: scanner.ScanResult{
			Items: []scanner.PathItem{
				{Path: "/home/u/.var/app/com.spotify.Client", SizeBytes: 512, Kind: scanner.KindFlatpakData},
			},
			TotalBytes: 512,
		},
	})
	m = updated.(*model)
	if m.screen != screenResidue || !m.residueSelected[0] {
		t.Fatalf("expected residue screen with item 0 selected, got screen=%v sel=%v", m.screen, m.residueSelected)
	}

	// Move down to Flatpak --delete-data row and toggle it on with Space.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(*model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(*model)
	if !m.deleteFlatpakData {
		t.Fatal("expected deleteFlatpakData to be toggled on")
	}

	// Proceed to confirmation screen.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	if m.screen != screenUninstallConfirm {
		t.Fatalf("expected screenUninstallConfirm, got %v", m.screen)
	}
	confirmView := m.View()
	if !strings.Contains(confirmView, "DRY-RUN") || !strings.Contains(confirmView, "--delete-data=true") {
		t.Errorf("unexpected confirm view: %q", confirmView)
	}

	// Simulate completion.
	updated, _ = m.Update(uninstallDoneMsg{
		result: cleaner.ActionResult{Target: "com.spotify.Client", DryRun: true},
	})
	m = updated.(*model)
	if m.screen != screenUninstallResult || !strings.Contains(m.View(), "DRY-RUN") {
		t.Fatalf("unexpected uninstall result screen=%v view=%q", m.screen, m.View())
	}
}

func TestModelCleanFlow(t *testing.T) {
	u := &UI{DryRun: true}
	m := newModel(u, "clean")

	updated, _ := m.Update(cleanPlannedMsg{
		targets: []cleaner.CleanupTarget{
			{ID: cleaner.TargetThumbnails, Label: "Thumbnail Cache", Available: true, EstimatedBytes: 4096},
			{ID: cleaner.TargetTrash, Label: "User Trash", Available: false},
			{ID: cleaner.TargetOrphanPackages, Label: "Unused / Orphan Packages (3 found)", Available: true},
		},
	})
	m = updated.(*model)
	if m.screen != screenCleanList {
		t.Fatalf("expected screenCleanList, got %v", m.screen)
	}
	if !m.cleanSelected[0] || m.cleanSelected[1] || m.cleanSelected[2] {
		t.Fatalf("expected only safe available cache selected and orphans unchecked, got %v", m.cleanSelected)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(*model)
	if m.screen != screenCleanConfirm {
		t.Fatalf("expected screenCleanConfirm, got %v", m.screen)
	}

	updated, _ = m.Update(cleanDoneMsg{
		results: []cleaner.ActionResult{
			{Target: cleaner.TargetThumbnails, DryRun: true},
		},
	})
	m = updated.(*model)
	if m.screen != screenCleanResult || !strings.Contains(m.View(), "DRY-RUN") {
		t.Fatalf("unexpected clean result screen=%v view=%q", m.screen, m.View())
	}
}

func TestRenderSourceBadgeLocal(t *testing.T) {
	badge := renderSourceBadge(apps.SourceLocal)
	if !strings.Contains(badge, "[local]") {
		t.Errorf("renderSourceBadge(SourceLocal) = %q, want [local]", badge)
	}
}

func TestMultiDistroBadgesAndNeutralText(t *testing.T) {
	if got := renderSourceBadge(apps.SourceDEB); !strings.Contains(got, "[deb]") {
		t.Errorf("expected [deb] badge, got %q", got)
	}
	if got := renderSourceBadge(apps.SourcePacman); !strings.Contains(got, "[pacman]") {
		t.Errorf("expected [pacman] badge, got %q", got)
	}
	if got := renderInstallBadge(installer.Candidate{Path: "/tmp/app.deb", Kind: installer.KindDEB}); !strings.Contains(got, "deb") {
		t.Errorf("expected deb installer badge, got %q", got)
	}
	if got := renderInstallBadge(installer.Candidate{Path: "/tmp/app.pkg.tar.zst", Kind: installer.KindPacman}); !strings.Contains(got, "pkg.tar.zst") {
		t.Errorf("expected pkg.tar.zst installer badge, got %q", got)
	}

	u := &UI{DryRun: false}
	for _, mode := range []string{"menu", "uninstall", "clean", "install"} {
		m := newModel(u, mode)
		if strings.Contains(strings.ToLower(m.View()), "fedora") {
			t.Errorf("mode=%s view should be distro-neutral, got: %q", mode, m.View())
		}
	}
}
