package caches

import (
	"path/filepath"
	"strings"
)

// SafetyLevel describes the risk of removing a cache target.
type SafetyLevel string

const (
	SafetySafe    SafetyLevel = "safe"
	SafetyCaution SafetyLevel = "caution"
	SafetyTrash   SafetyLevel = "trash"
)

// DeleteStrategy defines how Clean removes a cache target.
type DeleteStrategy string

const (
	StrategyDeleteChildren DeleteStrategy = "delete_children"
	StrategyDeletePath     DeleteStrategy = "delete_path"
	StrategyEmptyTrash     DeleteStrategy = "empty_trash"
)

// CacheChild describes one top-level entry inside a cache target directory.
type CacheChild struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	IsDir     bool   `json:"is_dir"`
}

// CacheTarget describes one macOS or developer cache location.
type CacheTarget struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Category      string         `json:"category"`
	Path          string         `json:"path"`
	Safety        SafetyLevel    `json:"safety"`
	Strategy      DeleteStrategy `json:"strategy"`
	Description   string         `json:"description"`
	ProcessNames  []string       `json:"process_names,omitempty"`
	ActiveWarning string         `json:"active_warning,omitempty"`
	SizeBytes     int64          `json:"size_bytes"`
	ItemCount     int64          `json:"item_count"`
	Exists        bool           `json:"exists"`
	Children      []CacheChild   `json:"children,omitempty"`
}

var claimedLibraryCacheNames = map[string]struct{}{
	"Homebrew":      {},
	"pnpm":          {},
	"Yarn":          {},
	"pip":           {},
	"go-build":      {},
	"CocoaPods":     {},
	"ms-playwright": {},
	"pdm":           {},
	"pipenv":        {},
	"ccache":        {},
	"lima":          {},
}

var protectedLibraryCacheNames = map[string]struct{}{
	"CloudKit":     {},
	"FamilyCircle": {},
	"GeoServices":  {},
}

// IsExcludedUserCacheEntry reports whether a ~/Library/Caches entry is excluded from user-caches.
func IsExcludedUserCacheEntry(name string) bool {
	if _, ok := claimedLibraryCacheNames[name]; ok {
		return true
	}
	if _, ok := protectedLibraryCacheNames[name]; ok {
		return true
	}
	if strings.HasPrefix(name, "com.apple.") {
		return true
	}
	return false
}

// DefaultCatalog returns the built-in macOS and developer cache targets under homeDir.
func DefaultCatalog(homeDir string) []CacheTarget {
	lib := filepath.Join(homeDir, "Library")
	libCaches := filepath.Join(lib, "Caches")

	pnpmStorePath := filepath.Join(lib, "pnpm", "store")
	pnpmStoreFallback := filepath.Join(homeDir, ".pnpm-store")

	targets := []CacheTarget{
		{
			ID:           "xcode-derived",
			Name:         "Xcode DerivedData",
			Category:     "Developer Tools",
			Path:         filepath.Join(lib, "Developer", "Xcode", "DerivedData"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"Xcode", "xcodebuild"},
			Description:  "Build intermediates and index files that Xcode creates again on build.",
		},
		{
			ID:           "xcode-ios-support",
			Name:         "Xcode iOS DeviceSupport",
			Category:     "Developer Tools",
			Path:         filepath.Join(lib, "Developer", "Xcode", "iOS DeviceSupport"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"Xcode", "xcodebuild"},
			Description:  "Debug symbols for iOS versions that Xcode copies when needed.",
		},
		{
			ID:           "xcode-archives",
			Name:         "Xcode Archives",
			Category:     "Developer Tools",
			Path:         filepath.Join(lib, "Developer", "Xcode", "Archives"),
			Safety:       SafetyCaution,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"Xcode", "xcodebuild"},
			Description:  "Exported app archives and dSYM debug symbols from past builds.",
		},
		{
			ID:           "simulator-caches",
			Name:         "CoreSimulator Caches",
			Category:     "Developer Tools",
			Path:         filepath.Join(lib, "Developer", "CoreSimulator", "Caches"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"Simulator", "com.apple.CoreSimulator.CoreSimulatorService"},
			Description:  "Temporary simulator dyld caches and runtime files.",
		},
		{
			ID:           "simulator-devices",
			Name:         "CoreSimulator Devices",
			Category:     "Developer Tools",
			Path:         filepath.Join(lib, "Developer", "CoreSimulator", "Devices"),
			Safety:       SafetyCaution,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"Simulator", "com.apple.CoreSimulator.CoreSimulatorService"},
			Description:  "Virtual simulator disk images and app data.",
		},
		{
			ID:           "homebrew",
			Name:         "Homebrew Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(libCaches, "Homebrew"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"brew"},
			Description:  "Downloaded formula bottles and cask installers.",
		},
		{
			ID:           "npm",
			Name:         "npm Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(homeDir, ".npm", "_cacache"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"npm"},
			Description:  "Downloaded npm package tarballs and index metadata.",
		},
		{
			ID:           "pnpm-cache",
			Name:         "pnpm Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(libCaches, "pnpm"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"pnpm"},
			Description:  "Metadata and dlx cache files for pnpm.",
		},
		{
			ID:           "pnpm-store",
			Name:         "pnpm Store",
			Category:     "Developer Tools",
			Path:         chooseExistingPath(pnpmStorePath, pnpmStoreFallback),
			Safety:       SafetyCaution,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"pnpm"},
			Description:  "Content-addressable package store shared across pnpm projects.",
		},
		{
			ID:           "yarn",
			Name:         "Yarn Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(libCaches, "Yarn"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"yarn", "yarnpkg"},
			Description:  "Cached Yarn package archives.",
		},
		{
			ID:           "bun",
			Name:         "Bun Install Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(homeDir, ".bun", "install", "cache"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"bun"},
			Description:  "Cached Bun package tarballs.",
		},
		{
			ID:           "pip",
			Name:         "pip Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(libCaches, "pip"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"pip", "pip3"},
			Description:  "Cached Python wheels and HTTP downloads from pip.",
		},
		{
			ID:           "uv",
			Name:         "uv Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(homeDir, ".cache", "uv"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"uv"},
			Description:  "Cached Python wheels and archive files from uv.",
		},
		{
			ID:           "cargo",
			Name:         "Cargo Registry Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(homeDir, ".cargo", "registry", "cache"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"cargo", "rustc"},
			Description:  "Downloaded Rust crate archives in Cargo.",
		},
		{
			ID:          "go-build",
			Name:        "Go Build Cache",
			Category:    "Developer Tools",
			Path:        filepath.Join(libCaches, "go-build"),
			Safety:      SafetySafe,
			Strategy:    StrategyDeleteChildren,
			Description: "Compiled Go build artifacts that go test and go build recreate.",
		},
		{
			ID:          "go-mod-cache",
			Name:        "Go Module Cache",
			Category:    "Developer Tools",
			Path:        filepath.Join(homeDir, "go", "pkg", "mod", "cache"),
			Safety:      SafetySafe,
			Strategy:    StrategyDeleteChildren,
			Description: "Downloaded Go module zip files and sum metadata.",
		},
		{
			ID:           "gradle",
			Name:         "Gradle Caches",
			Category:     "Developer Tools",
			Path:         filepath.Join(homeDir, ".gradle", "caches"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"gradle"},
			Description:  "Downloaded Gradle artifacts and build cache data.",
		},
		{
			ID:           "cocoapods",
			Name:         "CocoaPods Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(libCaches, "CocoaPods"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"pod"},
			Description:  "Downloaded pod specs and source tarballs.",
		},
		{
			ID:          "playwright",
			Name:        "Playwright Browsers",
			Category:    "Developer Tools",
			Path:        filepath.Join(libCaches, "ms-playwright"),
			Safety:      SafetyCaution,
			Strategy:    StrategyDeleteChildren,
			Description: "Downloaded browser binaries for Playwright tests.",
		},
		{
			ID:          "pub-cache",
			Name:        "Dart Pub Cache",
			Category:    "Developer Tools",
			Path:        filepath.Join(homeDir, ".pub-cache"),
			Safety:      SafetyCaution,
			Strategy:    StrategyDeleteChildren,
			Description: "Downloaded Dart and Flutter packages and globally activated tools.",
		},
		{
			ID:          "pdm",
			Name:        "PDM Cache",
			Category:    "Developer Tools",
			Path:        filepath.Join(libCaches, "pdm"),
			Safety:      SafetySafe,
			Strategy:    StrategyDeleteChildren,
			Description: "Cached Python wheels and HTTP responses from PDM.",
		},
		{
			ID:          "pipenv",
			Name:        "Pipenv Cache",
			Category:    "Developer Tools",
			Path:        filepath.Join(libCaches, "pipenv"),
			Safety:      SafetySafe,
			Strategy:    StrategyDeleteChildren,
			Description: "Cached resolver data and downloads from Pipenv.",
		},
		{
			ID:          "ccache",
			Name:        "ccache Compiler Cache",
			Category:    "Developer Tools",
			Path:        filepath.Join(libCaches, "ccache"),
			Safety:      SafetySafe,
			Strategy:    StrategyDeleteChildren,
			Description: "Cached C and C++ compiler output from ccache.",
		},
		{
			ID:           "lima",
			Name:         "Lima Download Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(libCaches, "lima"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"limactl", "qemu-system-aarch64", "qemu-system-x86_64"},
			Description:  "Downloaded VM images and archives from Lima.",
		},
		{
			ID:           "colima",
			Name:         "Colima Asset Cache",
			Category:     "Developer Tools",
			Path:         filepath.Join(homeDir, ".colima", "cache"),
			Safety:       SafetySafe,
			Strategy:     StrategyDeleteChildren,
			ProcessNames: []string{"colima", "limactl"},
			Description:  "Downloaded VM assets from Colima.",
		},
		{
			ID:          "user-logs",
			Name:        "User Logs",
			Category:    "System and User",
			Path:        filepath.Join(lib, "Logs"),
			Safety:      SafetySafe,
			Strategy:    StrategyDeleteChildren,
			Description: "Diagnostic and application log files in Library/Logs.",
		},
		{
			ID:          "user-caches",
			Name:        "User App Caches",
			Category:    "System and User",
			Path:        libCaches,
			Safety:      SafetyCaution,
			Strategy:    StrategyDeleteChildren,
			Description: "Third-party app caches in Library/Caches, excluding Apple and dedicated targets.",
		},
		{
			ID:          "trash",
			Name:        "User Trash",
			Category:    "System and User",
			Path:        filepath.Join(homeDir, ".Trash"),
			Safety:      SafetyTrash,
			Strategy:    StrategyEmptyTrash,
			Description: "Files already in Trash. Removal uses permanent delete.",
		},
	}

	return targets
}

func chooseExistingPath(primary, fallback string) string {
	if fallback == "" {
		return primary
	}
	if _, err := filepath.Abs(primary); err == nil {
		if infoExists(primary) {
			return primary
		}
		if infoExists(fallback) {
			return fallback
		}
	}
	return primary
}
