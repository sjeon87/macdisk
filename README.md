# macdisk

`macdisk` is a macOS disk space analyzer and optimizer in Go. It provides an interactive terminal user interface (TUI) and scriptable CLI commands.

## Features

- **Explorer and Squarified Treemap**: Scans directory trees in parallel with APFS block accounting and hardlink deduplication. Displays a folder list alongside a proportional treemap.
- **Mac and Developer Cache Cleaner**: Scans Xcode, Homebrew, npm, pnpm, Yarn, Bun, pip, uv, Cargo, Go, Gradle, CocoaPods, and Playwright caches. Also scans User Logs, User Caches, and Trash without duplicate counts.
- **Large and Old File Finder**: Filters files by minimum size and age. Ranks files by size, age, or stale score.
- **Duplicate File Finder**: Compares files through a four-stage pipeline (file size, partial hash, and full SHA-256 hash). Skips hardlinks and symlinks.
- **App Uninstaller and Leftover Cleaner**: Reads `Info.plist` files to link `/Applications` and `~/Applications` bundles with `~/Library` data. Identifies orphaned reverse-DNS folders from deleted apps.
- **AI Agent Session Analyzer and Cleaner**: Inspects Codex, Antigravity, Gemini CLI, Hermes, Claude Code, OpenCode, Windsurf, Cursor, Claude Desktop, Copilot, and Pi directories. Separates cleanable sessions, caches, logs, and snapshots from protected databases and config files.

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
| `1`..`6` | Global | Switch to Explorer, Caches, Large, Duplicates, Apps, or Agents |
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

# Move paths to Trash safely
./bin/macdisk trash /path/to/old-file --dry-run
```

## Safety Model

1. **Move to Trash by Default**: Cleanup actions move files to the macOS Trash through `/usr/bin/trash` or Finder AppleScript.
2. **Permanent Delete Confirmation**: Permanent deletion requires `--permanent` in the CLI or typing `DELETE` in the TUI dialog.
3. **Protected Paths**: `SafeDeleter` rejects `/`, `/System`, `/Applications`, `/Library`, `/Users`, `/usr`, `/bin`, `/sbin`, `/etc`, `/var`, `/dev`, `/Volumes`, and top-level user directories (`~`, `~/Library`, `~/Desktop`, `~/Documents`, `~/Downloads`, `~/Pictures`, `~/Movies`, `~/Music`, `~/.Trash`).
4. **Full Disk Access**: macOS restricts access to protected user folders such as `~/Library/Mail` and `~/Library/Messages`. `macdisk` counts permission errors and continues scanning. Grant Full Disk Access to your terminal application in System Settings if you need complete coverage.
