# macdisk

[![Buy Me a Coffee](https://img.shields.io/badge/Buy%20Me%20a%20Coffee-lungo-FFDD00?style=flat-square&logo=buymeacoffee&logoColor=000000)](https://www.buymeacoffee.com/lungo)

`macdisk` is a macOS disk space analyzer and optimizer in Go. It provides an interactive terminal user interface (TUI) and scriptable CLI commands.

## Features

- **Explorer and Squarified Treemap**: Scans directory trees in parallel with APFS block accounting and hardlink deduplication. Displays a folder list alongside a proportional treemap.
- **Mac and Developer Cache Cleaner**: Scans Xcode, Homebrew, npm, pnpm, Yarn, Bun, pip, uv, PDM, Pipenv, Cargo, Go, Gradle, CocoaPods, Playwright, Dart pub, ccache, Lima, and Colima caches. Also scans User Logs, User Caches, and Trash without duplicate counts.
- **Large and Old File Finder**: Filters files by minimum size and age. Ranks files by size, age, or stale score.
- **Duplicate File Finder**: Compares files through a four-stage pipeline (file size, partial hash, and full SHA-256 hash). Skips hardlinks and symlinks.
- **App Uninstaller and Leftover Cleaner**: Reads `Info.plist` files to link `/Applications` and `~/Applications` bundles with `~/Library` data. Identifies orphaned reverse-DNS folders from deleted apps.
- **AI Agent Session Analyzer and Cleaner**: Inspects Codex, Antigravity, Gemini CLI, Hermes, Claude Code, OpenCode, Windsurf, Cursor, Claude Desktop, Copilot, and Pi directories. Separates cleanable sessions, caches, logs, and snapshots from protected databases and config files.
- **Dev Tools Tab**: Runs the built-in optimize and prune commands of developer tools. The catalog has 38 commands in four groups:
  - Package managers: Homebrew, npm, pnpm, Yarn, Bun, pip, uv, PDM, Pipenv, Conda (also Mamba and Micromamba), RubyGems, Composer, CocoaPods, mise, and Nix.
  - Languages and build tools: Go, Cargo, Deno, Flutter and Dart, Gradle, ccache, and Playwright.
  - Containers and VMs: Docker, Podman, Lima, and Colima.
  - Apple developer tools: Xcode simulators.

  Each tool knows its own cache layout. For example, `pnpm store prune` removes only packages that no project uses. macdisk measures the linked cache folders before and after each command.

## Build and Install

Run these commands inside `/Users/jeon/sw-projects/macdisk`:

```sh
make build
make test
make vet
```

Install the binary into your Go bin path:

```sh
make install
```

Build directly with Go:

```sh
go build -o ./bin/macdisk ./cmd/macdisk
```

## TUI Keybindings

Launch the interactive TUI with `./bin/macdisk` or `./bin/macdisk [path]`.

| Key | Scope | Action |
|---|---|---|
| `1`..`7` | Global | Switch to Explorer, Caches, Large, Duplicates, Apps, Agents, or Dev Tools |
| `Tab` / `Shift+Tab` | Global | Cycle through tabs |
| `?` | Global | Toggle help overlay |
| `q` / `Ctrl+C` | Global | Cancel active scans and quit |
| `j` / `k` / `↑` / `↓` | Lists | Move cursor down or up |
| `Enter` / `l` | Explorer / Apps | Open directory or focus detail pane |
| `Backspace` / `h` | Explorer / Apps | Return to parent folder or list pane |
| `Space` | All Tabs | Toggle item selection |
| `u` | All Tabs | Clear selection |
| `/` | Explorer | Filter entries by name |
| `s` / `a` / `m` | Explorer | Cycle sort, size mode, or treemap layout |
| `S` | Caches / Agents | Select all `SAFE` targets or agent items |
| `[` / `]` / `t` | Large / Dupes / Agents | Adjust minimum size or age filter |
| `f` | Agents | Cycle kind filter (`All`, `Sessions`, `Caches & Logs`, `Snapshots`) |
| `x` | Caches | Go to the Dev Tools tab. The cursor goes to the command for the current cache target. |
| `O` / `S` | Dev Tools | Select all `SAFE` optimize commands, or all `SAFE` commands |
| `f` / `r` | Dev Tools | Cycle filter (`All`, `Ready`, `Optimize`, `Purge`), or find the tools again |
| `Enter` / `Esc` | Dev Tools | Confirm and run selected commands. `Esc` cancels a running command. |
| `k` / `K` | Duplicates | Mark all copies except oldest or newest |
| `v` / `c` | Apps | Switch apps or orphans, or select Library data only |
| `o` | Explorer / Large / Dupes / Agents | Reveal item in Finder |
| `d` | All Tabs | Move selected items to Trash |
| `D` | All Tabs | Delete selected items permanently |
| `r` | All Tabs | Rescan active view |

## CLI Commands

Run `./bin/macdisk --help` to inspect all options.

```sh
# Print version and platform
./bin/macdisk version

# Scan a directory tree and print ASCII bars
./bin/macdisk scan ~ --top 20 --depth 2
./bin/macdisk scan ~ --json

# Inspect and clean macOS and developer caches
./bin/macdisk caches
./bin/macdisk caches clean --safe --dry-run
./bin/macdisk caches clean --safe --yes

# Find large or old files
./bin/macdisk large ~ --min-size 100MiB --older-than 90d --sort score

# Find duplicate files
./bin/macdisk dupes ~ --min-size 10MiB

# Inspect apps and orphaned ~/Library leftovers
./bin/macdisk apps
./bin/macdisk apps --leftovers
./bin/macdisk apps inspect com.example.App
./bin/macdisk apps remove com.example.App --data-only --dry-run

# Inspect and clean AI agent sessions, caches, logs, and snapshots
./bin/macdisk agents
./bin/macdisk agents --agent codex --top 20
./bin/macdisk agents clean --safe --dry-run
./bin/macdisk agents clean --agent codex --older-than 30d --dry-run

# Run the built-in cleanup commands of developer tools
./bin/macdisk devtools                              # list commands and installed tools
./bin/macdisk devtools run --optimize --dry-run     # plan safe optimize commands
./bin/macdisk devtools run brew-cleanup pnpm-store-prune
./bin/macdisk devtools run --safe --yes --json

# Move paths to Trash safely
./bin/macdisk trash /path/to/old-file --dry-run
```

## Safety Model

1. **Move to Trash by Default**: Cleanup actions move files to the macOS Trash through `/usr/bin/trash` or Finder AppleScript.
2. **Permanent Delete Confirmation**: Permanent deletion requires `--permanent` in the CLI or typing `DELETE` in the TUI dialog.
3. **Protected Paths**: `SafeDeleter` rejects `/`, `/System`, `/Applications`, `/Library`, `/Users`, `/usr`, `/bin`, `/sbin`, `/etc`, `/var`, `/dev`, `/Volumes`, and top-level user directories (`~`, `~/Library`, `~/Desktop`, `~/Documents`, `~/Downloads`, `~/Pictures`, `~/Movies`, `~/Music`, `~/.Trash`).
4. **Full Disk Access**: macOS restricts access to protected user folders such as `~/Library/Mail` and `~/Library/Messages`. `macdisk` counts permission errors and continues scanning. Grant Full Disk Access to your terminal application in System Settings if you need complete coverage.

## Dev Tool Command Kinds

Each dev tool command has a kind and a safety level.

| Kind | Effect | Examples |
|---|---|---|
| `OPTIMIZE` | Removes only stale or unused data. The warm cache stays. | `brew cleanup`, `npm cache verify`, `pnpm store prune`, `uv cache prune`, `ccache --cleanup`, `nix-store --optimise`, `docker image prune --force` |
| `PURGE` | Removes the full cache. The tool downloads or builds the data again. | `npm cache clean --force`, `go clean -cache`, `pip3 cache purge`, `pdm cache clear`, `colima prune --force` |

`CAUTION` commands can remove data that you cannot get back easily: `brew autoremove`, `go clean -modcache`, `flutter pub cache clean --force`, `playwright uninstall --all`, `docker system prune --force`, `podman system prune --force`, `gem cleanup`, `mise --yes prune`, and `nix-collect-garbage --delete-old`. Only `--all` or an explicit ID selects them in the CLI. In the TUI, `O` and `S` do not select them.

macdisk runs each command from your home folder, without a terminal input, with `HOMEBREW_NO_AUTO_UPDATE=1`, and with a 20-minute time limit (`--timeout`). A failed command does not stop the next command. The freed size counts only the linked cache folders, so Docker and other tools without a linked folder show `-`.

## Support

If `macdisk` frees disk space on your Mac, you can support the project on Buy Me a Coffee.

<a href="https://www.buymeacoffee.com/lungo" target="_blank"><img src="https://cdn.buymeacoffee.com/buttons/v2/default-yellow.png" alt="Buy Me a Coffee" height="45"></a>
