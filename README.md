# f-man

A terminal-based system utility and package manager for Linux distributions (currently focused on Fedora), built especially for new Linux desktop users who want a straightforward way to install standalone software, uninstall apps with their leftover files, and clean up system caches without memorizing CLI commands.
<img width="2276" height="1161" alt="Screenshot From 2026-12-20 17-25-33" src="https://github.com/user-attachments/assets/69f62fe1-8db6-4013-bb6f-23ec67d7fb70" />
<img width="2276" height="1161" alt="Screenshot From 2026-12-20 17-26-28" src="https://github.com/user-attachments/assets/e6d8eab1-16f3-47e5-be54-cc168dae6cc1" />
## Features

- **Install local software:** Scans `~/Downloads` for standalone `.rpm`, `.flatpak`, `.flatpakref`, `.AppImage`, and archive files (`.tar.gz`, `.tgz`, `.tar.xz`, `.tar.bz2`, `.zip`), skipping partial downloads (`.part`, `.crdownload`, `.tmp`). Safely extracts archives with path-traversal protection, detects the primary executable and icon, installs archives into `~/.local/share/f-man/apps/` (and AppImages into `~/Applications`), symlinks binaries into `~/.local/bin/`, and registers `.desktop` launcher entries so apps appear in your desktop menu.
- **Uninstall applications:** Discovers installed Flatpak, RPM/DNF (user-facing desktop apps), and AppImage applications. Scans for associated leftover files in `~/.config`, `~/.local/share`, `~/.cache`, `~/.local/state`, `~/.var/app`, and user-owned `/tmp` entries, letting you review and selectively remove them.
- **System cleanup:** Inspects and clears DNF package cache, unused Flatpak runtimes, user thumbnails, Trash, and systemd journal logs older than 7 days.
- **Interactive TUI & dry-run mode:** Full-screen terminal interface with arrow-key navigation, live `/` filtering, progress indicators, explicit confirmation before destructive actions, and a global `--dry-run` flag to preview changes without touching the system.

## Requirements

- Go 1.24+ (to build from source)
- Standard Fedora/Linux desktop utilities as needed: `dnf`, `rpm`, `flatpak`, `journalctl`, `tar`

## Installation

```bash
git clone [https://github.com/Pixelwalk/f-man.git](https://github.com/Pixelwalk/f-man.git)
cd f-man
make build && make install
