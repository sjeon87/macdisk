package agents

import (
	"time"

	"github.com/jeon/macdisk/internal/fsutil"
)

// ItemKind categorizes an AI agent artifact.
type ItemKind string

const (
	KindSession  ItemKind = "session"
	KindArchive  ItemKind = "archive"
	KindCache    ItemKind = "cache"
	KindLog      ItemKind = "log"
	KindSnapshot ItemKind = "snapshot"
)

// SafetyLevel describes removal safety for an AI agent item.
type SafetyLevel string

const (
	SafetySafe    SafetyLevel = "safe"
	SafetyCaution SafetyLevel = "caution"
	SafetyActive  SafetyLevel = "active"
)

// SessionItem describes one cleanable session, archive, cache, log, or snapshot item.
type SessionItem struct {
	ID             string        `json:"id"`
	AgentID        string        `json:"agent_id"`
	AgentName      string        `json:"agent_name"`
	Kind           ItemKind      `json:"kind"`
	Safety         SafetyLevel   `json:"safety"`
	Title          string        `json:"title"`
	PrimaryPath    string        `json:"primary_path"`
	Paths          []string      `json:"paths"`
	DeleteChildren bool          `json:"delete_children"`
	SizeBytes      int64         `json:"size_bytes"`
	ItemCount      int64         `json:"item_count"`
	ModTime        time.Time     `json:"mod_time"`
	Age            time.Duration `json:"age"`
	Active         bool          `json:"active"`
}

// AgentSummary aggregates cleanable and protected disk usage for one AI agent.
type AgentSummary struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	RootPath       string        `json:"root_path"`
	Detected       bool          `json:"detected"`
	TotalBytes     int64         `json:"total_bytes"`
	SessionBytes   int64         `json:"session_bytes"`
	CacheLogBytes  int64         `json:"cache_log_bytes"`
	SnapshotBytes  int64         `json:"snapshot_bytes"`
	ProtectedBytes int64         `json:"protected_bytes"`
	SessionCount   int           `json:"session_count"`
	ActiveCount    int           `json:"active_count"`
	Items          []SessionItem `json:"items"`
}

// ScanResult holds all detected AI agent summaries and totals.
type ScanResult struct {
	Agents         []AgentSummary `json:"agents"`
	TotalCleanable int64          `json:"total_cleanable"`
	TotalSessions  int            `json:"total_sessions"`
	TotalProtected int64          `json:"total_protected"`
}

// ScanOptions configures AI agent scanning.
type ScanOptions struct {
	HomeDir      string
	Now          time.Time
	ActiveWindow time.Duration
}

// CleanOptions configures AI agent artifact removal.
type CleanOptions struct {
	Mode        fsutil.DeleteMode
	DryRun      bool
	AllowActive bool
}

// CleanResult stores the removal result for one item or path.
type CleanResult struct {
	ItemID  string `json:"item_id"`
	AgentID string `json:"agent_id"`
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	DryRun  bool   `json:"dry_run"`
	Error   string `json:"error,omitempty"`
}

// CleanReport summarizes an AI agent cleanup run.
type CleanReport struct {
	Results    []CleanResult `json:"results"`
	FreedBytes int64         `json:"freed_bytes"`
	Failed     int           `json:"failed"`
}
