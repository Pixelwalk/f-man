// Package installer discovers and installs local software packages and archives.
package installer

import "f-man/internal/apps"

// Kind identifies the type of a local installer candidate.
type Kind string

const (
	KindAppImage Kind = "appimage"
	KindArchive  Kind = "archive"
	KindRPM      Kind = "rpm"
	KindDEB      Kind = "deb"
	KindPacman   Kind = "pacman"
	KindFlatpak  Kind = "flatpak"
)

// Candidate represents a detected local package, AppImage, or archive.
type Candidate struct {
	Path         string
	Name         string
	Kind         Kind
	SizeBytes    int64
	DetectedIcon string
	DetectedExec string
}

// InstallOptions controls how a candidate is installed.
type InstallOptions struct {
	DryRun     bool
	MoveSource bool // If true, move AppImage instead of copying.
}

// InstallResult summarizes the outcome of installing a Candidate.
type InstallResult struct {
	AppName     string
	InstallDir  string
	DesktopFile string
	SymlinkPath string
	Kind        Kind
	DryRun      bool
	Warnings    []apps.Warning
	Err         error
}
