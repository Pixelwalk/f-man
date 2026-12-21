package sysinfo

import (
	"errors"
	"testing"
)

func TestDetectPackageManagers(t *testing.T) {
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

	if got := Detect(mockLookPath("dnf", "rpm")).Primary(); got != PMDNF {
		t.Errorf("expected PMDNF, got %q", got)
	}
	if got := Detect(mockLookPath("apt", "dpkg-query")).Primary(); got != PMAPT {
		t.Errorf("expected PMAPT, got %q", got)
	}
	if got := Detect(mockLookPath("pacman")).Primary(); got != PMPacman {
		t.Errorf("expected PMPacman, got %q", got)
	}
	if got := Detect(mockLookPath()).Primary(); got != PMNone {
		t.Errorf("expected PMNone, got %q", got)
	}
}
