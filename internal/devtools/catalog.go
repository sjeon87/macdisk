// Package devtools runs the built-in cleanup commands of developer tools.
//
// Each tool knows its own cache layout best. For example, "pnpm store prune"
// removes only packages that no project uses, and "brew cleanup" keeps the
// current bottles. These commands are often better than a raw folder delete.
package devtools

import (
	"strings"

	"github.com/jeon/macdisk/internal/caches"
)

// Kind tells how much data a command removes.
type Kind string

const (
	// KindOptimize removes only stale or unused data. The warm cache stays.
	KindOptimize Kind = "optimize"
	// KindPurge removes the full cache. The tool downloads or builds the data again.
	KindPurge Kind = "purge"
)

// Command describes one built-in cleanup command of a developer tool.
type Command struct {
	ID       string             `json:"id"`
	Category string             `json:"category"`
	Tool     string             `json:"tool"`
	Name     string             `json:"name"`
	Binaries []string           `json:"binaries"`
	Args     []string           `json:"args"`
	Kind     Kind               `json:"kind"`
	Safety   caches.SafetyLevel `json:"safety"`
	// Requires lists more executables that must exist, for example a Cargo plugin.
	Requires []string `json:"requires,omitempty"`
	// DetectPaths lists paths relative to the home directory. When set, one of them must exist.
	DetectPaths []string `json:"detect_paths,omitempty"`
	// CacheTargetIDs links the command to cache targets. Run measures these targets before and after.
	CacheTargetIDs  []string `json:"cache_target_ids,omitempty"`
	ActiveProcesses []string `json:"active_processes,omitempty"`
	Description     string   `json:"description"`
}

// CommandLine returns the shell form of the command with its first candidate binary.
func (c Command) CommandLine() string {
	bin := ""
	if len(c.Binaries) > 0 {
		bin = c.Binaries[0]
	}
	return joinCommandLine(bin, c.Args)
}

func joinCommandLine(bin string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	if bin != "" {
		parts = append(parts, bin)
	}
	parts = append(parts, args...)
	return strings.Join(parts, " ")
}

// Command categories, in display order.
const (
	CategoryPackages   = "Package Managers"
	CategoryLanguages  = "Languages and Build Tools"
	CategoryContainers = "Containers and VMs"
	CategoryApple      = "Apple Developer Tools"
)

// DefaultCatalog returns the built-in developer tool cleanup commands, grouped by category.
func DefaultCatalog() []Command {
	return []Command{
		// Package managers.
		{
			ID:              "brew-cleanup",
			Category:        CategoryPackages,
			Tool:            "Homebrew",
			Name:            "Remove old versions and stale downloads",
			Binaries:        []string{"brew"},
			Args:            []string{"cleanup"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"homebrew"},
			ActiveProcesses: []string{"brew"},
			Description:     "Removes outdated formula versions and downloads older than the Homebrew cleanup age.",
		},
		{
			ID:              "brew-cleanup-all",
			Category:        CategoryPackages,
			Tool:            "Homebrew",
			Name:            "Remove all cached downloads",
			Binaries:        []string{"brew"},
			Args:            []string{"cleanup", "--prune=all", "-s"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"homebrew"},
			ActiveProcesses: []string{"brew"},
			Description:     "Removes old versions and every cached bottle and cask download.",
		},
		{
			ID:              "brew-autoremove",
			Category:        CategoryPackages,
			Tool:            "Homebrew",
			Name:            "Uninstall unused dependencies",
			Binaries:        []string{"brew"},
			Args:            []string{"autoremove"},
			Kind:            KindOptimize,
			Safety:          caches.SafetyCaution,
			ActiveProcesses: []string{"brew"},
			Description:     "Uninstalls formulae that were installed only as dependencies and that no formula needs now.",
		},
		{
			ID:              "npm-cache-verify",
			Category:        CategoryPackages,
			Tool:            "npm",
			Name:            "Verify cache and remove unused data",
			Binaries:        []string{"npm"},
			Args:            []string{"cache", "verify"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"npm"},
			ActiveProcesses: []string{"npm"},
			Description:     "Checks the npm cache index and removes data that no index entry uses.",
		},
		{
			ID:              "npm-cache-clean",
			Category:        CategoryPackages,
			Tool:            "npm",
			Name:            "Clear the npm cache",
			Binaries:        []string{"npm"},
			Args:            []string{"cache", "clean", "--force"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"npm"},
			ActiveProcesses: []string{"npm"},
			Description:     "Removes all cached npm package data.",
		},
		{
			ID:              "pnpm-store-prune",
			Category:        CategoryPackages,
			Tool:            "pnpm",
			Name:            "Prune unreferenced store packages",
			Binaries:        []string{"pnpm"},
			Args:            []string{"store", "prune"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"pnpm-store", "pnpm-cache"},
			ActiveProcesses: []string{"pnpm"},
			Description:     "Removes packages from the pnpm store that no project references.",
		},
		{
			ID:              "yarn-cache-clean",
			Category:        CategoryPackages,
			Tool:            "Yarn",
			Name:            "Clear the Yarn cache",
			Binaries:        []string{"yarn"},
			Args:            []string{"cache", "clean"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"yarn"},
			ActiveProcesses: []string{"yarn", "yarnpkg"},
			Description:     "Removes the global Yarn package cache.",
		},
		{
			ID:              "bun-cache-rm",
			Category:        CategoryPackages,
			Tool:            "Bun",
			Name:            "Clear the Bun install cache",
			Binaries:        []string{"bun"},
			Args:            []string{"pm", "cache", "rm"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"bun"},
			ActiveProcesses: []string{"bun"},
			Description:     "Removes the global Bun package cache.",
		},
		{
			ID:              "pip-cache-purge",
			Category:        CategoryPackages,
			Tool:            "pip",
			Name:            "Clear the pip cache",
			Binaries:        []string{"pip3", "pip"},
			Args:            []string{"cache", "purge"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"pip"},
			ActiveProcesses: []string{"pip", "pip3"},
			Description:     "Removes cached wheels and HTTP downloads from pip.",
		},
		{
			ID:              "uv-cache-prune",
			Category:        CategoryPackages,
			Tool:            "uv",
			Name:            "Prune unused cache entries",
			Binaries:        []string{"uv"},
			Args:            []string{"cache", "prune"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"uv"},
			ActiveProcesses: []string{"uv"},
			Description:     "Removes unused uv cache entries and old cache versions.",
		},
		{
			ID:              "uv-cache-clean",
			Category:        CategoryPackages,
			Tool:            "uv",
			Name:            "Clear the uv cache",
			Binaries:        []string{"uv"},
			Args:            []string{"cache", "clean"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"uv"},
			ActiveProcesses: []string{"uv"},
			Description:     "Removes all uv cache data.",
		},
		{
			ID:              "pdm-cache-clear",
			Category:        CategoryPackages,
			Tool:            "PDM",
			Name:            "Clear the PDM cache",
			Binaries:        []string{"pdm"},
			Args:            []string{"cache", "clear"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"pdm"},
			ActiveProcesses: []string{"pdm"},
			Description:     "Removes cached wheels, HTTP responses, and metadata from PDM.",
		},
		{
			ID:              "pipenv-clear",
			Category:        CategoryPackages,
			Tool:            "Pipenv",
			Name:            "Clear the Pipenv and pip caches",
			Binaries:        []string{"pipenv"},
			Args:            []string{"--clear"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"pipenv"},
			ActiveProcesses: []string{"pipenv"},
			Description:     "Removes the Pipenv resolver cache and the pip cache that Pipenv uses.",
		},
		{
			ID:              "conda-clean",
			Category:        CategoryPackages,
			Tool:            "Conda",
			Name:            "Remove unused packages and tarballs",
			Binaries:        []string{"conda", "mamba", "micromamba"},
			Args:            []string{"clean", "--all", "--yes"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			ActiveProcesses: []string{"conda", "mamba", "micromamba"},
			Description:     "Removes unused packages, tarballs, and index caches from Conda, Mamba, or Micromamba.",
		},
		{
			ID:              "gem-cleanup",
			Category:        CategoryPackages,
			Tool:            "RubyGems",
			Name:            "Remove old gem versions",
			Binaries:        []string{"gem"},
			Args:            []string{"cleanup"},
			Kind:            KindOptimize,
			Safety:          caches.SafetyCaution,
			ActiveProcesses: []string{"gem"},
			Description:     "Uninstalls old versions of installed gems. Projects that pin an old version must install it again.",
		},
		{
			ID:              "composer-clear-cache",
			Category:        CategoryPackages,
			Tool:            "Composer",
			Name:            "Clear the Composer cache",
			Binaries:        []string{"composer"},
			Args:            []string{"clear-cache"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			ActiveProcesses: []string{"composer"},
			Description:     "Removes the Composer package cache.",
		},
		{
			ID:              "pod-cache-clean",
			Category:        CategoryPackages,
			Tool:            "CocoaPods",
			Name:            "Clear the CocoaPods cache",
			Binaries:        []string{"pod"},
			Args:            []string{"cache", "clean", "--all"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"cocoapods"},
			ActiveProcesses: []string{"pod"},
			Description:     "Removes all cached pod sources.",
		},
		{
			ID:              "mise-prune",
			Category:        CategoryPackages,
			Tool:            "mise",
			Name:            "Remove unused tool versions",
			Binaries:        []string{"mise"},
			Args:            []string{"--yes", "prune"},
			Kind:            KindOptimize,
			Safety:          caches.SafetyCaution,
			ActiveProcesses: []string{"mise"},
			Description:     "Uninstalls tool versions that no tracked config file uses.",
		},
		{
			ID:          "nix-store-optimise",
			Category:    CategoryPackages,
			Tool:        "Nix",
			Name:        "Hard-link identical store files",
			Binaries:    []string{"nix-store"},
			Args:        []string{"--optimise"},
			Kind:        KindOptimize,
			Safety:      caches.SafetySafe,
			Description: "Replaces identical files in the Nix store with hard links. No store path is removed.",
		},
		{
			ID:          "nix-collect-garbage",
			Category:    CategoryPackages,
			Tool:        "Nix",
			Name:        "Delete old generations and collect garbage",
			Binaries:    []string{"nix-collect-garbage"},
			Args:        []string{"--delete-old"},
			Kind:        KindPurge,
			Safety:      caches.SafetyCaution,
			Description: "Deletes old profile generations and unreachable store paths. Rollback to old generations stops working.",
		},

		// Languages and build tools.
		{
			ID:          "go-clean-testcache",
			Category:    CategoryLanguages,
			Tool:        "Go",
			Name:        "Expire cached test results",
			Binaries:    []string{"go"},
			Args:        []string{"clean", "-testcache"},
			Kind:        KindOptimize,
			Safety:      caches.SafetySafe,
			Description: "Marks all cached go test results as expired.",
		},
		{
			ID:             "go-clean-cache",
			Category:       CategoryLanguages,
			Tool:           "Go",
			Name:           "Clear the Go build cache",
			Binaries:       []string{"go"},
			Args:           []string{"clean", "-cache"},
			Kind:           KindPurge,
			Safety:         caches.SafetySafe,
			CacheTargetIDs: []string{"go-build"},
			Description:    "Removes compiled build artifacts. The next go build compiles them again.",
		},
		{
			ID:             "go-clean-modcache",
			Category:       CategoryLanguages,
			Tool:           "Go",
			Name:           "Clear the Go module cache",
			Binaries:       []string{"go"},
			Args:           []string{"clean", "-modcache"},
			Kind:           KindPurge,
			Safety:         caches.SafetyCaution,
			CacheTargetIDs: []string{"go-mod-cache"},
			Description:    "Removes all downloaded modules. Offline builds fail until Go downloads them again.",
		},
		{
			ID:              "cargo-cache-autoclean",
			Category:        CategoryLanguages,
			Tool:            "Cargo",
			Name:            "Autoclean registry and git caches",
			Binaries:        []string{"cargo"},
			Args:            []string{"cache", "--autoclean"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			Requires:        []string{"cargo-cache"},
			ActiveProcesses: []string{"cargo", "rustc"},
			Description:     "Removes extracted crate sources and git checkouts. Needs the cargo-cache plugin.",
		},
		{
			ID:              "deno-clean",
			Category:        CategoryLanguages,
			Tool:            "Deno",
			Name:            "Clear the Deno cache",
			Binaries:        []string{"deno"},
			Args:            []string{"clean"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			ActiveProcesses: []string{"deno"},
			Description:     "Removes the global Deno module and compile cache.",
		},
		{
			ID:              "pub-cache-clean",
			Category:        CategoryLanguages,
			Tool:            "Flutter",
			Name:            "Clear the Dart pub cache",
			Binaries:        []string{"flutter", "dart"},
			Args:            []string{"pub", "cache", "clean", "--force"},
			Kind:            KindPurge,
			Safety:          caches.SafetyCaution,
			CacheTargetIDs:  []string{"pub-cache"},
			ActiveProcesses: []string{"flutter", "dart"},
			Description:     "Removes all downloaded Dart packages and global activations. Run pub get in each project again.",
		},
		{
			ID:             "gradle-stop",
			Category:       CategoryLanguages,
			Tool:           "Gradle",
			Name:           "Stop Gradle daemons",
			Binaries:       []string{"gradle"},
			Args:           []string{"--stop"},
			Kind:           KindOptimize,
			Safety:         caches.SafetySafe,
			CacheTargetIDs: []string{"gradle"},
			Description:    "Stops all Gradle daemons. This frees memory and unlocks cache files so that Gradle can clean them.",
		},
		{
			ID:              "ccache-cleanup",
			Category:        CategoryLanguages,
			Tool:            "ccache",
			Name:            "Trim the cache to its size limit",
			Binaries:        []string{"ccache"},
			Args:            []string{"--cleanup"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"ccache"},
			ActiveProcesses: []string{"ccache"},
			Description:     "Removes old ccache entries until the cache is below its size and file limits.",
		},
		{
			ID:              "ccache-clear",
			Category:        CategoryLanguages,
			Tool:            "ccache",
			Name:            "Clear the ccache cache",
			Binaries:        []string{"ccache"},
			Args:            []string{"--clear"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"ccache"},
			ActiveProcesses: []string{"ccache"},
			Description:     "Removes all cached compiler output. The next C or C++ builds compile everything again.",
		},
		{
			ID:              "playwright-uninstall",
			Category:        CategoryLanguages,
			Tool:            "Playwright",
			Name:            "Remove all downloaded browsers",
			Binaries:        []string{"playwright"},
			Args:            []string{"uninstall", "--all"},
			Kind:            KindPurge,
			Safety:          caches.SafetyCaution,
			CacheTargetIDs:  []string{"playwright"},
			ActiveProcesses: []string{"playwright"},
			Description:     "Removes the browsers of all Playwright installations. Tests fail until you run playwright install again.",
		},

		// Containers and VMs.
		{
			ID:          "docker-builder-prune",
			Category:    CategoryContainers,
			Tool:        "Docker",
			Name:        "Prune dangling build cache",
			Binaries:    []string{"docker"},
			Args:        []string{"builder", "prune", "--force"},
			Kind:        KindOptimize,
			Safety:      caches.SafetySafe,
			Description: "Removes dangling BuildKit cache. Needs a running Docker daemon.",
		},
		{
			ID:          "docker-image-prune",
			Category:    CategoryContainers,
			Tool:        "Docker",
			Name:        "Prune dangling images",
			Binaries:    []string{"docker"},
			Args:        []string{"image", "prune", "--force"},
			Kind:        KindOptimize,
			Safety:      caches.SafetySafe,
			Description: "Removes untagged images that no container uses. Needs a running Docker daemon.",
		},
		{
			ID:          "docker-system-prune",
			Category:    CategoryContainers,
			Tool:        "Docker",
			Name:        "Prune stopped containers and unused data",
			Binaries:    []string{"docker"},
			Args:        []string{"system", "prune", "--force"},
			Kind:        KindPurge,
			Safety:      caches.SafetyCaution,
			Description: "Removes stopped containers, unused networks, dangling images, and build cache.",
		},
		{
			ID:          "podman-image-prune",
			Category:    CategoryContainers,
			Tool:        "Podman",
			Name:        "Prune dangling images",
			Binaries:    []string{"podman"},
			Args:        []string{"image", "prune", "--force"},
			Kind:        KindOptimize,
			Safety:      caches.SafetySafe,
			Description: "Removes untagged images that no container uses. Needs a running Podman machine.",
		},
		{
			ID:          "podman-system-prune",
			Category:    CategoryContainers,
			Tool:        "Podman",
			Name:        "Prune stopped containers and unused data",
			Binaries:    []string{"podman"},
			Args:        []string{"system", "prune", "--force"},
			Kind:        KindPurge,
			Safety:      caches.SafetyCaution,
			Description: "Removes stopped containers, unused pods, networks, dangling images, and build cache.",
		},
		{
			ID:              "lima-prune",
			Category:        CategoryContainers,
			Tool:            "Lima",
			Name:            "Prune unused VM image downloads",
			Binaries:        []string{"limactl"},
			Args:            []string{"prune", "--keep-referred"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"lima"},
			ActiveProcesses: []string{"limactl", "qemu-system-aarch64", "qemu-system-x86_64"},
			Description:     "Removes cached VM image downloads that no instance or template refers to.",
		},
		{
			ID:              "colima-prune",
			Category:        CategoryContainers,
			Tool:            "Colima",
			Name:            "Clear downloaded VM assets",
			Binaries:        []string{"colima"},
			Args:            []string{"prune", "--force"},
			Kind:            KindPurge,
			Safety:          caches.SafetySafe,
			CacheTargetIDs:  []string{"colima"},
			ActiveProcesses: []string{"colima", "limactl"},
			Description:     "Empties the Colima asset cache. Colima downloads the assets again when it needs them.",
		},

		// Apple developer tools.
		{
			ID:              "simctl-delete-unavailable",
			Category:        CategoryApple,
			Tool:            "Xcode",
			Name:            "Delete unavailable simulators",
			Binaries:        []string{"xcrun"},
			Args:            []string{"simctl", "delete", "unavailable"},
			Kind:            KindOptimize,
			Safety:          caches.SafetySafe,
			DetectPaths:     []string{"Library/Developer/CoreSimulator/Devices"},
			CacheTargetIDs:  []string{"simulator-devices"},
			ActiveProcesses: []string{"Simulator"},
			Description:     "Deletes simulator devices for runtimes that Xcode no longer supports.",
		},
	}
}
