package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"f-man/internal/ui"
)

const usageText = `f-man - minimal system utility

Usage:
  f-man [flags] [command]

Commands:
  (none)      Launch interactive main menu
  install     Install local software from ~/Downloads
  uninstall   Jump straight to the uninstall flow
  clean       Jump straight to the system cleanup flow

Flags:
  --dry-run   Simulate actions without modifying the system
  -h, --help  Show this help message
`

func main() {
	mode, dryRun, err := parseArgs(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usageText)
			return
		}
		fmt.Fprintf(os.Stderr, "f-man: %v\n\n%s", err, usageText)
		os.Exit(2)
	}

	u := ui.New(dryRun)
	switch mode {
	case "menu":
		err = u.RunMenu()
	case "install":
		err = u.RunInstall()
	case "uninstall":
		err = u.RunUninstall()
	case "clean":
		err = u.RunClean()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "f-man: %v\n", err)
		os.Exit(1)
	}
}

// parseArgs parses global flags and an optional subcommand.
// Flags are accepted both before and after the subcommand.
func parseArgs(args []string) (mode string, dryRun bool, err error) {
	fs := flag.NewFlagSet("f-man", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&dryRun, "dry-run", false, "Simulate actions without modifying the system")

	if err := fs.Parse(args); err != nil {
		return "", false, err
	}

	rest := fs.Args()
	if len(rest) == 0 {
		return "menu", dryRun, nil
	}

	mode = rest[0]
	switch mode {
	case "install", "uninstall", "clean":
	default:
		return "", false, fmt.Errorf("unknown command %q", mode)
	}

	// Parse any trailing flags placed after the subcommand.
	if len(rest) > 1 {
		if err := fs.Parse(rest[1:]); err != nil {
			return "", false, err
		}
		if fs.NArg() > 0 {
			return "", false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
		}
	}

	return mode, dryRun, nil
}
