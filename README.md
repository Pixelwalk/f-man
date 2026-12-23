# f-man

A terminal-based system utility and package manager for Linux distributions (currently focused on Fedora), built especially for new Linux desktop users who want a straightforward way to install standalone software, uninstall apps with their leftover files, and clean up system caches without memorizing CLI commands.
<img width="2276" height="1161" alt="Screenshot From 2026-12-20 17-25-33" src="https://github.com/user-attachments/assets/69f62fe1-8db6-4013-bb6f-23ec67d7fb70" />
<img width="2276" height="1161" alt="Screenshot From 2026-12-20 17-26-28" src="https://github.com/user-attachments/assets/e6d8eab1-16f3-47e5-be54-cc168dae6cc1" />

## Features

- **Install local software:** Scans `~/Downloads` for standalone `.rpm`, `.deb`, `.pkg.tar.zst`, `.pkg.tar.xz`, `.flatpak`, `.flatpakref`, `.AppImage`, and archive files (`.tar.gz`, `.tgz`, `.tar.xz`, `.tar.bz2`, `.zip`), skipping partial downloads (`.part`, `.crdownload`, `.tmp`). Uses the active distro's package manager for native packages, safely extracts archives with path-traversal protection, detects the primary executable and icon, installs archives into `~/.local/share/f-man/apps/` (and AppImages into `~/Applications`), symlinks binaries into `~/.local/bin/`, and registers `.desktop` launcher entries so apps appear in your desktop menu.
- **Uninstall applications:** Automatically detects and lists installed Flatpak, RPM/DNF, DEB/APT, Pacman (user-facing desktop apps), AppImage, and standalone/local `.desktop` applications (such as extracted archives in `/opt/`, `~/.local/share/f-man/apps/`, or `~/.local/share/applications/`). Scans for associated leftover files in `~/.config`, `~/.local/share`, `~/.cache`, `~/.local/state`, `~/.var/app`, and user-owned `/tmp` entries, letting you review and selectively remove them.
- **System cleanup:** Detects the active package manager cache (DNF, APT, or Pacman) alongside universal targets including unused Flatpak runtimes, user thumbnails, Trash, and systemd journal logs older than 7 days.
- **Interactive TUI & dry-run mode:** Full-screen terminal interface with arrow-key navigation, live `/` filtering, progress indicators, explicit confirmation before destructive actions, and a global `--dry-run` flag to preview changes without touching the system.

## Requirements

- Go 1.24+ (to build from source)
- Standard Linux desktop utilities (automatically detected, only used when available):
  - **Native package managers:** `dnf`/`rpm` (Fedora/RHEL-based), `apt`/`dpkg-query` (Debian/Ubuntu-based), or `pacman` (Arch-based)
  - **Universal tools:** `flatpak`, `journalctl`, `tar`

## Installation

```bash
git clone [https://github.com/Pixelwalk/f-man.git](https://github.com/Pixelwalk/f-man.git)
cd f-man
make build && make install

Download the package for your distribution from the [v1.0.0 Release](https://github.com/Pixelwalk/f-man/releases/tag/v1.0.0) and install it:

- **Fedora / RHEL (`x86_64`):**
  `sudo dnf install ./f-man_1.0.0_x86_64.rpm`
- **Debian / Ubuntu / Mint (`amd64`):**
  `sudo apt install ./f-man_1.0.0_amd64.deb`
- **Arch / Manjaro / EndeavourOS (`x86_64`):**
  `sudo pacman -U ./f-man_1.0.0_x86_64.pkg.tar.zst`

*(ARM64 / `aarch64` packages and standalone static binaries are also attached to the release.)*

Once installed, run `f-man` from any terminal.
