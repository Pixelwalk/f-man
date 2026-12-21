// Package sysinfo detects available Linux package managers and system tools.
package sysinfo

import "os/exec"

// PackageManager identifies a native Linux package manager family.
type PackageManager string

const (
	PMNone   PackageManager = ""
	PMDNF    PackageManager = "dnf"
	PMAPT    PackageManager = "apt"
	PMPacman PackageManager = "pacman"
)

// Info records which package managers and system utilities are available.
type Info struct {
	HasDNF        bool
	HasRPM        bool
	HasAPT        bool
	HasDPKG       bool
	HasPacman     bool
	HasFlatpak    bool
	HasJournalctl bool
}

// Detect probes PATH using lookPath (defaulting to exec.LookPath).
func Detect(lookPath func(string) (string, error)) Info {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	has := func(bin string) bool {
		_, err := lookPath(bin)
		return err == nil
	}
	return Info{
		HasDNF:        has("dnf"),
		HasRPM:        has("rpm"),
		HasAPT:        has("apt") || has("apt-get"),
		HasDPKG:       has("dpkg-query"),
		HasPacman:     has("pacman"),
		HasFlatpak:    has("flatpak"),
		HasJournalctl: has("journalctl"),
	}
}

// Primary returns the preferred native package manager detected on the system.
func (i Info) Primary() PackageManager {
	switch {
	case i.HasDNF && i.HasRPM:
		return PMDNF
	case i.HasAPT && i.HasDPKG:
		return PMAPT
	case i.HasPacman:
		return PMPacman
	default:
		return PMNone
	}
}
