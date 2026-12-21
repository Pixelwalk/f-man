package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"f-man/internal/apps"
	"f-man/internal/installer"
)

const (
	colorNeonGreen = lipgloss.Color("#39FF14")
	colorNeonPink  = lipgloss.Color("#FF2A85")
	colorCyan      = lipgloss.Color("#5CE1E6")
	colorSlate     = lipgloss.Color("#6C7086")
	colorSubtext   = lipgloss.Color("#A6ADC8")
	colorText      = lipgloss.Color("#F5F7FA")
	colorWarn      = lipgloss.Color("#FFD166")
	colorBorder    = lipgloss.Color("#313244")
	colorBgSelect  = lipgloss.Color("#1E2030")
)

var (
	styleLogoGreen = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleLogoPink = lipgloss.NewStyle().
			Foreground(colorNeonPink).
			Bold(true)

	styleTitle = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleSubtitle = lipgloss.NewStyle().
			Foreground(colorSubtext)

	styleDryRunBadge = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#0D0D0D")).
				Background(colorNeonGreen).
				Bold(true).
				Padding(0, 1)

	styleDangerBadge = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#0D0D0D")).
				Background(colorNeonPink).
				Bold(true).
				Padding(0, 1)

	styleBadgeFlatpak = lipgloss.NewStyle().
				Foreground(colorNeonPink).
				Bold(true)

	styleBadgeRPM = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleBadgeAppImage = lipgloss.NewStyle().
				Foreground(colorCyan).
				Bold(true)

	styleCursor = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleSelectedRow = lipgloss.NewStyle().
				Foreground(colorText).
				Background(colorBgSelect).
				Bold(true)

	styleNormalRow = lipgloss.NewStyle().
			Foreground(colorText)

	styleMuted = lipgloss.NewStyle().
			Foreground(colorSlate)

	styleSize = lipgloss.NewStyle().
			Foreground(colorSubtext)

	styleSizeAccent = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleCheckOn = lipgloss.NewStyle().
			Foreground(colorNeonPink).
			Bold(true)

	styleCheckOff = lipgloss.NewStyle().
			Foreground(colorSlate)

	styleSuccess = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleError = lipgloss.NewStyle().
			Foreground(colorNeonPink).
			Bold(true)

	styleWarning = lipgloss.NewStyle().
			Foreground(colorWarn)

	styleBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(1, 2)

	styleConfirmBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorNeonPink).
			Padding(1, 2)

	styleFilterPrompt = lipgloss.NewStyle().
				Foreground(colorNeonPink).
				Bold(true)

	styleFooter = lipgloss.NewStyle().
			Foreground(colorSlate)

	styleFooterKey = lipgloss.NewStyle().
			Foreground(colorNeonGreen).
			Bold(true)

	styleBtnActive = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#0D0D0D")).
			Background(colorNeonPink).
			Bold(true).
			Padding(0, 2)

	styleBtnActiveGreen = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#0D0D0D")).
				Background(colorNeonGreen).
				Bold(true).
				Padding(0, 2)

	styleBtnInactive = lipgloss.NewStyle().
				Foreground(colorSubtext).
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorBorder).
				Padding(0, 1)
)

const asciiLogo = `  __ 
 / _|     _ __ ___   __ _ _ __
| |_ ___ | '_ ` + "`" + ` _ \ / _` + "`" + ` | '_ \
|  _|___|| | | | | | (_| | | | |
|_|      |_| |_| |_|\__,_|_| |_|`

func renderHeader(dryRun bool, section string) string {
	lines := strings.Split(asciiLogo, "\n")
	var colored []string
	for i, line := range lines {
		if i < 2 {
			colored = append(colored, styleLogoGreen.Render(line))
		} else {
			colored = append(colored, styleLogoPink.Render(line))
		}
	}
	logo := strings.Join(colored, "\n")

	meta := styleSubtitle.Render("System Utility")
	if section != "" {
		meta += styleMuted.Render("  •  ") + styleTitle.Render(section)
	}
	if dryRun {
		meta += "  " + styleDryRunBadge.Render("DRY-RUN")
	}

	return logo + "\n" + meta + "\n"
}

func renderSourceBadge(src apps.Source) string {
	switch src {
	case apps.SourceFlatpak:
		return styleBadgeFlatpak.Render("[flatpak] ")
	case apps.SourceRPM:
		return styleBadgeRPM.Render("[rpm]     ")
	case apps.SourceDEB:
		return styleBadgeRPM.Render("[deb]     ")
	case apps.SourcePacman:
		return styleBadgeRPM.Render("[pacman]  ")
	case apps.SourceAppImage:
		return styleBadgeAppImage.Render("[appimage]")
	case apps.SourceLocal:
		return styleBadgeAppImage.Render("[local]   ")
	default:
		return styleMuted.Render(fmt.Sprintf("[%-8s]", src))
	}
}

func renderInstallBadge(c installer.Candidate) string {
	ext := installer.FormatExt(c.Path)
	label := fmt.Sprintf("[%-10s]", ext)
	if len(ext) > 10 {
		label = "[" + ext + "]"
	}
	switch c.Kind {
	case installer.KindFlatpak:
		return styleBadgeFlatpak.Render(label)
	case installer.KindRPM, installer.KindDEB, installer.KindPacman:
		return styleBadgeRPM.Render(label)
	case installer.KindAppImage:
		return styleBadgeAppImage.Render(label)
	case installer.KindArchive:
		return styleWarning.Render(label)
	default:
		return styleMuted.Render(label)
	}
}

func renderFooter(items ...string) string {
	if len(items) == 0 {
		return ""
	}
	var parts []string
	for i := 0; i+1 < len(items); i += 2 {
		parts = append(parts, styleFooterKey.Render(items[i])+" "+styleFooter.Render(items[i+1]))
	}
	return styleFooter.Render(strings.Join(parts, styleMuted.Render("  •  ")))
}

func truncateText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-1]) + "…"
}

func padRight(s string, width int) string {
	n := lipgloss.Width(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}
