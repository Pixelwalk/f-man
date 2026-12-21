package apps

import "fmt"

// Source identifies where an installed application originated.
type Source string

const (
	SourceFlatpak  Source = "flatpak"
	SourceRPM      Source = "rpm"
	SourceDEB      Source = "deb"
	SourcePacman   Source = "pacman"
	SourceAppImage Source = "appimage"
	SourceLocal    Source = "local"
)

// App represents a discovered user-facing application.
type App struct {
	ID          string
	Name        string
	Source      Source
	SizeBytes   int64
	ExecPath    string
	DesktopFile string
}

// Warning captures a non-fatal error encountered while scanning a source.
type Warning struct {
	Source  Source
	Message string
	Err     error
}

// String formats the warning for terminal display.
func (w Warning) String() string {
	if w.Err != nil {
		return fmt.Sprintf("[%s] %s: %v", w.Source, w.Message, w.Err)
	}
	return fmt.Sprintf("[%s] %s", w.Source, w.Message)
}
