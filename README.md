# macdisk

[![Buy Me a Coffee](https://img.shields.io/badge/Buy%20Me%20a%20Coffee-lungo-FFDD00?style=flat-square&logo=buymeacoffee&logoColor=000000)](https://www.buymeacoffee.com/lungo)

`macdisk` is a macOS disk space analyzer and optimizer in Go. It provides an interactive terminal user interface (TUI) and scriptable CLI commands.

## Features

- **Explorer and Squarified Treemap**: Scans directory trees in parallel with APFS block accounting, hardlink deduplication, and APFS clone deduplication. Skips offloaded iCloud placeholders (`SF_DATALESS`) without downloading them. Displays a folder list alongside a proportional treemap.
- **Mac and Developer Cache Cleaner**: Scans Xcode, Homebrew, npm, pnpm, Yarn, Bun, pip, uv, PDM, and Pipenv caches. Scans Cargo, Go, Gradle, CocoaPods, Playwright, Dart pub, ccache, Lima, and Colima caches. Also scans User Logs, User Caches, and Trash without duplicate counts. Checks active owner processes and Chromium `SingletonLock` files before cleaning. Includes an APFS Snapshots & Purgeable Space sub-view (`v`).
- **Large and Old File Finder**: Filters files by minimum size and age. Ranks files by size, age, or stale score. Skips offloaded iCloud placeholders by default.
- **Duplicate File Finder**: Compares files through a four-stage pipeline (file size, partial hash, and full SHA-256 hash). Skips hardlinks, symlinks, and offloaded iCloud placeholders.
- **App Uninstaller and Leftover Cleaner**: Reads `Info.plist` files and App Group entitlements to link `/Applications` and `~/Applications` bundles with `~/Library` data. Protects data shared across multiple apps or vendor suites as read-only. Shows `/Library` system artifacts as read-only locations for manual review. Checks running app processes before removal and counts permission errors for Full Disk Access. Identifies orphaned reverse-DNS folders from deleted apps.
- **AI Agent Session Analyzer and Local Models**: Inspects Codex, Antigravity, Gemini CLI, Hermes, Claude Code, OpenCode, Windsurf, Cursor, Claude Desktop, Copilot, and Pi directories. Separates cleanable sessions, caches, logs, and snapshots from protected databases and config files. Press `v` to inspect local AI and LLM model weights across Ollama, Hugging Face, LM Studio, MLX, and PyTorch Hub. Also inspects vLLM and Whisper stores with shared-blob protection for Ollama.
- **Dev Tools Tab**: Runs the built-in optimize and prune commands of developer tools and skips active owner tools unless allowed. The catalog has 38 commands in four groups:
  - Package managers: Homebrew, npm, pnpm, Yarn, Bun, pip, uv, PDM, Pipenv, Conda (also Mamba and Micromamba), RubyGems, Composer, CocoaPods, mise, and Nix.
  - Languages and build tools: Go, Cargo, Deno, Flutter and Dart, Gradle, ccache, and Playwright.
  - Containers and VMs: Docker, Podman, Lima, and Colima.
  - Apple developer tools: Xcode simulators.

  Each tool knows its own cache layout. For example, `pnpm store prune` removes only packages that no project uses. macdisk measures the linked cache folders before and after each command.
- **Project Build and Dependency Cleaner**: Scans workspace folders across 19 ecosystem profiles (`node`, `python`, `rust`, `swift`, `java`, `android`, `dart`, `dotnet`, `cpp`, `php`, `elixir`, `scala`, `haskell`, `zig`, `unity`, `unreal`, `godot`, `terraform`, and `go`) using project-marker validation. Protects workspaces modified in the last 7 days and folders that hold nested `.git` repositories or key files.
- **Forgotten Installer Finder**: Scans Downloads, Desktop, Documents, Homebrew downloads, Mail Downloads, iCloud Downloads, and Telegram Desktop for `.dmg`, `.pkg`, `.mpkg`, `.iso`, `.xip`, and installer `.zip` archives without extracting them.
- **APFS Snapshots and Purgeable Space**: Queries macOS purgeable capacity, lists local Time Machine and third-party APFS snapshots, and runs bounded `tmutil thinlocalsnapshots` cleanup.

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
| `1`..`9` | Global | Switch to Explorer, Caches, Large, Duplicates, Apps, Agents, Dev Tools, Projects, or Installers |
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
| `v` | Caches / Agents / Apps | Switch sub-view (Snapshots, Local AI Models, or Orphans) |
| `T` | Caches (Snapshots) | Thin local Time Machine snapshots |
| `S` | Caches / Agents / Projects / Installers | Select safe targets, stale project folders, or stale installers |
| `[` / `]` / `t` | Large / Dupes / Agents / Projects / Installers | Adjust minimum size or age filter |
| `f` | Agents / Dev Tools / Projects / Installers | Cycle kind or profile filter |
| `x` | Caches | Go to the Dev Tools tab. The cursor goes to the command for the current cache target. |
| `O` / `S` | Dev Tools | Select all `SAFE` optimize commands, or all `SAFE` commands |
| `r` | All Tabs | Rescan active view |
| `Enter` / `Esc` | Dev Tools | Confirm and run selected commands. `Esc` cancels a running command. |
| `k` / `K` | Duplicates | Mark all copies except oldest or newest |
| `c` | Apps | Select Library data only |
| `o` | Explorer / Large / Dupes / Agents / Projects / Installers | Reveal item in Finder |
| `d` | All Tabs | Move selected items to Trash |
| `D` | All Tabs | Delete selected items permanently |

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
./bin/macdisk apps inspect /Applications/Sample.app
./bin/macdisk apps remove com.example.App --data-only --dry-run
./bin/macdisk apps remove Sample /Applications/Other.app --allow-active --dry-run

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

# Find and clean project-local build and dependency folders
./bin/macdisk projects --list-profiles
./bin/macdisk projects ~/Projects --profiles node,rust,python
./bin/macdisk projects clean ~/Projects --stale --dry-run

# Find and clean leftover installer packages and disk images
./bin/macdisk installers
./bin/macdisk installers clean --older-than 30d --dry-run

# Inspect and clean local AI and LLM model weights
./bin/macdisk models
./bin/macdisk models clean --provider huggingface --older-than 90d --dry-run

# Inspect APFS purgeable space and thin local Time Machine snapshots
./bin/macdisk snapshots
./bin/macdisk snapshots thin --bytes 10GB --dry-run

# Move paths to Trash safely
./bin/macdisk trash /path/to/old-file --dry-run
```

## Safety Model

1. **Move to Trash by Default**: Cleanup actions move files to the macOS Trash through `/usr/bin/trash` or Finder AppleScript. If `/usr/bin/trash` fails with a permission error in an interactive terminal, `macdisk` calls Finder for macOS authentication.
2. **Permanent Delete Confirmation**: Permanent deletion requires `--permanent` in the CLI or typing `DELETE` in the TUI dialog.
3. **Protected Paths**: `SafeDeleter` rejects `/`, `/System`, `/Applications`, `/Library`, `/Users`, `/usr`, `/bin`, `/sbin`, `/etc`, `/var`, `/dev`, `/Volumes`, top-level user directories (`~`, `~/Library`, `~/Desktop`, `~/Documents`, `~/Downloads`, `~/Pictures`, `~/Movies`, `~/Music`, `~/.Trash`), credential directories (`~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.kube`, `~/Library/Keychains`), `.env*` secret files, package manager credentials (`.npmrc`, `.yarnrc`, `.pypirc`, `.netrc`), Finder favorites (`FavoriteItems.sfl*`), and `.git`, `.vscode`, `.idea`, or `.zed` paths outside Trash.
4. **Offloaded iCloud Protection**: Scanners detect `SF_DATALESS` placeholders. Duplicate hashing, default large-file searches, installer ZIP checks, and local model sizing skip them so macOS does not download offloaded files.
5. **Active-Process and Lock Guards**: Cache, dev-tool, and app cleaners skip running apps, running tools, or Chromium browsers holding a `SingletonLock` unless you pass `--allow-active`. In the TUI, selecting a running app shows a warning dialog before removal.
6. **Full Disk Access**: macOS restricts access to protected user folders such as `~/Library/Mail` and `~/Library/Messages`. `macdisk` counts permission errors and continues scanning. Grant Full Disk Access to your terminal application in System Settings if you need complete coverage.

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
