package projects

import (
	"fmt"
	"strings"
)

// TargetRule defines a project-local build or dependency directory and its detection markers.
// Entries inside NextTo and Contains are AND conditions for that rule.
type TargetRule struct {
	Name     string   `json:"name"`
	NextTo   []string `json:"next_to,omitempty"`
	Contains []string `json:"contains,omitempty"`
	Caution  bool     `json:"caution,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// Profile groups TargetRules for one language or framework ecosystem.
type Profile struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Rules       []TargetRule `json:"rules"`
}

// DefaultProfiles returns the built-in ecosystem profiles.
func DefaultProfiles() []Profile {
	return []Profile{
		{
			ID:          "node",
			Name:        "Node.js",
			Description: "JavaScript and TypeScript dependencies and build outputs.",
			Rules: []TargetRule{
				{Name: "node_modules"},
				{Name: ".angular"},
				{Name: ".next", NextTo: []string{"package.json"}},
				{Name: ".nuxt", NextTo: []string{"package.json"}},
				{Name: ".svelte-kit", NextTo: []string{"package.json"}},
				{Name: ".parcel-cache", NextTo: []string{"package.json"}},
				{Name: ".nx", NextTo: []string{"nx.json"}},
				{Name: ".output", Contains: []string{"nitro.json"}},
				{Name: ".vite", Contains: []string{"deps"}},
				{Name: ".turbo", NextTo: []string{"turbo.json"}},
				{Name: ".turbo", NextTo: []string{"turbo.jsonc"}},
				{Name: "storybook-static", NextTo: []string{"package.json", ".storybook"}, Contains: []string{"index.html", "iframe.html"}},
				{Name: ".docusaurus", Contains: []string{"DONT-EDIT-THIS-FOLDER"}},
				{Name: "coverage", Contains: []string{"coverage-final.json"}},
				{Name: "coverage", Contains: []string{"lcov.info"}},
				{Name: "coverage", Contains: []string{"clover.xml"}},
			},
		},
		{
			ID:          "python",
			Name:        "Python",
			Description: "Virtual environments and Python test or lint caches.",
			Rules: []TargetRule{
				{Name: "__pycache__"},
				{Name: ".pytest_cache", Contains: []string{"CACHEDIR.TAG"}},
				{Name: ".mypy_cache", Contains: []string{"CACHEDIR.TAG"}},
				{Name: ".ruff_cache", Contains: []string{"CACHEDIR.TAG"}},
				{Name: ".tox", NextTo: []string{"tox.ini"}},
				{Name: ".tox", NextTo: []string{"tox.toml"}},
				{Name: ".tox", NextTo: []string{"pyproject.toml"}},
				{Name: ".tox", NextTo: []string{"setup.cfg"}},
				{Name: ".nox", NextTo: []string{"noxfile.py"}},
				{Name: ".venv", Contains: []string{"pyvenv.cfg"}},
				{Name: "venv", Contains: []string{"pyvenv.cfg"}},
				{Name: "env", Contains: []string{"pyvenv.cfg"}},
			},
		},
		{
			ID:          "rust",
			Name:        "Rust",
			Description: "Cargo target build directories.",
			Rules: []TargetRule{
				{Name: "target", NextTo: []string{"Cargo.toml"}},
			},
		},
		{
			ID:          "swift",
			Name:        "Swift",
			Description: "Swift Package Manager build directories.",
			Rules: []TargetRule{
				{Name: ".build", NextTo: []string{"Package.swift"}},
			},
		},
		{
			ID:          "java",
			Name:        "Java",
			Description: "Maven and Gradle build outputs.",
			Rules: []TargetRule{
				{Name: "target", NextTo: []string{"pom.xml"}},
				{Name: "build", NextTo: []string{"build.gradle"}},
				{Name: "build", NextTo: []string{"build.gradle.kts"}},
				{Name: ".gradle", NextTo: []string{"settings.gradle"}},
				{Name: ".gradle", NextTo: []string{"settings.gradle.kts"}},
				{Name: ".gradle", NextTo: []string{"build.gradle"}},
				{Name: ".gradle", NextTo: []string{"build.gradle.kts"}},
			},
		},
		{
			ID:          "android",
			Name:        "Android",
			Description: "Android Gradle and native C++ build outputs.",
			Rules: []TargetRule{
				{Name: "build", NextTo: []string{"build.gradle"}},
				{Name: "build", NextTo: []string{"build.gradle.kts"}},
				{Name: ".cxx", NextTo: []string{"build.gradle"}},
				{Name: ".cxx", NextTo: []string{"build.gradle.kts"}},
			},
		},
		{
			ID:          "dart",
			Name:        "Dart / Flutter",
			Description: "Dart tool and Flutter build outputs.",
			Rules: []TargetRule{
				{Name: ".dart_tool", NextTo: []string{"pubspec.yaml"}},
				{Name: "build", NextTo: []string{"pubspec.yaml"}},
			},
		},
		{
			ID:          "dotnet",
			Name:        ".NET",
			Description: ".NET intermediate object directories.",
			Rules: []TargetRule{
				{Name: "obj", Contains: []string{"project.assets.json"}},
			},
		},
		{
			ID:          "cpp",
			Name:        "C / C++",
			Description: "CMake build artifacts.",
			Rules: []TargetRule{
				{Name: "CMakeFiles", NextTo: []string{"CMakeCache.txt"}},
				{Name: "CMakeFiles", NextTo: []string{"cmake_install.cmake"}},
				{Name: "cmake-build-debug", Contains: []string{"CMakeCache.txt"}},
				{Name: "cmake-build-release", Contains: []string{"CMakeCache.txt"}},
			},
		},
		{
			ID:          "php",
			Name:        "PHP",
			Description: "Composer vendor dependency directories.",
			Rules: []TargetRule{
				{Name: "vendor", NextTo: []string{"composer.json"}, Contains: []string{"autoload.php"}},
			},
		},
		{
			ID:          "elixir",
			Name:        "Elixir",
			Description: "Mix build outputs and dependencies.",
			Rules: []TargetRule{
				{Name: "_build", NextTo: []string{"mix.exs"}},
				{Name: "deps", NextTo: []string{"mix.exs"}},
				{Name: ".elixir_ls"},
			},
		},
		{
			ID:          "scala",
			Name:        "Scala",
			Description: "sbt, Bloop, and Metals build caches.",
			Rules: []TargetRule{
				{Name: "target", NextTo: []string{"build.sbt"}},
				{Name: "target", NextTo: []string{"build.properties"}},
				{Name: ".bloop", NextTo: []string{"build.sbt"}},
				{Name: ".metals", NextTo: []string{"build.sbt"}},
			},
		},
		{
			ID:          "haskell",
			Name:        "Haskell",
			Description: "Cabal and Stack build directories.",
			Rules: []TargetRule{
				{Name: "dist-newstyle", Contains: []string{"cache"}},
				{Name: ".stack-work"},
			},
		},
		{
			ID:          "zig",
			Name:        "Zig",
			Description: "Zig build cache and output folders.",
			Rules: []TargetRule{
				{Name: ".zig-cache", NextTo: []string{"build.zig"}},
				{Name: "zig-cache", NextTo: []string{"build.zig"}},
				{Name: "zig-out", NextTo: []string{"build.zig"}},
			},
		},
		{
			ID:          "unity",
			Name:        "Unity",
			Description: "Unity asset cache Library folders.",
			Rules: []TargetRule{
				{
					Name:    "Library",
					NextTo:  []string{"Assets", "ProjectSettings"},
					Caution: true,
					Note:    "Unity reimports all project assets when opened again.",
				},
			},
		},
		{
			ID:          "unreal",
			Name:        "Unreal Engine",
			Description: "Unreal intermediate and derived data caches.",
			Rules: []TargetRule{
				{Name: "Intermediate", NextTo: []string{"Config", "Content"}},
				{Name: "DerivedDataCache", NextTo: []string{"Config", "Content"}},
			},
		},
		{
			ID:          "godot",
			Name:        "Godot",
			Description: "Godot editor import and state caches.",
			Rules: []TargetRule{
				{
					Name:    ".import",
					NextTo:  []string{"project.godot"},
					Caution: true,
					Note:    "Contains local editor import cache.",
				},
				{
					Name:    ".godot",
					NextTo:  []string{"project.godot"},
					Caution: true,
					Note:    "Contains local editor state and export settings.",
				},
			},
		},
		{
			ID:          "terraform",
			Name:        "Terraform",
			Description: "Local Terraform provider plugins and workspace state.",
			Rules: []TargetRule{
				{
					Name:    ".terraform",
					NextTo:  []string{".terraform.lock.hcl"},
					Caution: true,
					Note:    "Resets the active Terraform workspace to default.",
				},
			},
		},
		{
			ID:          "go",
			Name:        "Go",
			Description: "Vendored Go module directories.",
			Rules: []TargetRule{
				{
					Name:    "vendor",
					NextTo:  []string{"go.mod"},
					Caution: true,
					Note:    "Vendored Go dependencies. Delete only if module downloads remain available.",
				},
			},
		},
	}
}

// ResolveProfiles resolves profile IDs ("all" or empty returns all built-in profiles).
func ResolveProfiles(names []string) ([]Profile, error) {
	all := DefaultProfiles()
	if len(names) == 0 {
		return all, nil
	}

	byID := make(map[string]Profile, len(all))
	for _, p := range all {
		byID[p.ID] = p
	}

	var out []Profile
	seen := make(map[string]bool)
	for _, raw := range names {
		for _, part := range strings.Split(raw, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if id == "all" {
				return all, nil
			}
			p, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("unknown project profile %q", id)
			}
			if !seen[p.ID] {
				seen[p.ID] = true
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		return all, nil
	}
	return out, nil
}
