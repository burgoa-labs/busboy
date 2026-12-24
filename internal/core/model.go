// Package core holds Busboy's verdict model, the deny-by-default decision
// function, and the single subprocess Runner every probe goes through.
package core

import "sort"

// Severity says how a reason affects the verdict.
type Severity string

const (
	Proof Severity = "proof" // positive evidence that removing is safe
	Warn  Severity = "warn"  // a human should look first
	Block Severity = "block" // never remove
	Info  Severity = "info"  // context only; never changes the verdict
)

// Verdict is the outcome for one item.
type Verdict string

const (
	Removable  Verdict = "removable"
	Review     Verdict = "review"
	Keep       Verdict = "keep"
	ReportOnly Verdict = "report_only"
)

// Reason codes. JSON always carries these stable codes; human text comes
// from the i18n catalog (key "reason.<CODE>").
const (
	ReachableFromRemote  = "REACHABLE_FROM_REMOTE"
	MergedPRContainsHead = "MERGED_PR_CONTAINS_HEAD"
	CleanTree            = "CLEAN_TREE"
	RegenerableByRule    = "REGENERABLE_BY_RULE"
	AppNotRunning        = "APP_NOT_RUNNING"

	UniqueCommits     = "UNIQUE_COMMITS"
	DirtyTracked      = "DIRTY_TRACKED"
	UntrackedFiles    = "UNTRACKED_FILES"
	Locked            = "LOCKED"
	LiveSession       = "LIVE_SESSION"
	OpenPR            = "OPEN_PR"
	NoPRProof         = "NO_PR_PROOF"
	CommitsAfterMerge = "COMMITS_AFTER_MERGE"
	MainWorktree      = "MAIN_WORKTREE"
	ProbeFailed       = "PROBE_FAILED"
	PathEscape        = "PATH_ESCAPE"
	// Additions beyond the original set of reasons.
	NotGitignored = "NOT_GITIGNORED"
	ContainsGit   = "CONTAINS_GIT"

	PRClosedUnmerged    = "PR_CLOSED_UNMERGED"
	NotableIgnoredFiles = "NOTABLE_IGNORED_FILES"
	PatchEquivalentOnly = "PATCH_EQUIVALENT_ONLY"
	StaleRemoteRefs     = "STALE_REMOTE_REFS"
	StashMatch          = "STASH_MATCH"
	OrphanDir           = "ORPHAN_DIR"
	OwnerRepoMissing    = "OWNER_REPO_MISSING"
	CategoryReview      = "CATEGORY_REVIEW"
	DockerData          = "DOCKER_DATA" // Docker's own files: never removable app data

	AgentStateHint = "AGENT_STATE_HINT"
	CategoryMatch  = "CATEGORY_MATCH"

	// Recent activity, self, upstream and symlink reasons.
	RecentActivity   = "RECENT_ACTIVITY"   // created or used recently: someone may be about to work here
	SelfCwd          = "SELF_CWD"          // busboy itself was started from inside this folder
	NoUpstream       = "NO_UPSTREAM"       // branch never pushed and differs from its base
	SymlinkedIgnored = "SYMLINKED_IGNORED" // ignored .env etc. are symlinks to elsewhere (cheap to remove)

	// AppRunning: a process named in a category's block_if_running is running
	// somewhere on the Mac (not necessarily inside the folder). Same block as
	// LIVE_SESSION, which now only counts processes working inside the path.
	AppRunning = "APP_RUNNING"

	// TempFile: an entry in a system temp folder. macOS clears
	// unused ones after 3 days, so it is review at most.
	TempFile = "TEMP_FILE"
	// AppData: an app's cache or offline data. Review at most, moved
	// only by an explicit rm pick.
	AppData = "APP_DATA"

	// ProjectInUse: a program (usually a dev server such as next dev) is
	// working in the project that owns this build or dependency folder. Its
	// working folder is the project, not the folder itself, so LIVE_SESSION
	// alone misses it. Blocks like LIVE_SESSION.
	ProjectInUse = "PROJECT_IN_USE"
)

// Reason is one piece of evidence about an item.
type Reason struct {
	Code     string            `json:"code"`
	Severity Severity          `json:"severity"`
	Message  string            `json:"message"`
	Args     map[string]string `json:"-"`
	Evidence []string          `json:"evidence,omitempty"`
}

// NewReason builds a reason; Message is filled in later by the i18n layer.
func NewReason(code string, sev Severity, args map[string]string, evidence ...string) Reason {
	return Reason{Code: code, Severity: sev, Args: args, Evidence: evidence}
}

// SafetyClass is how much a path's contents matter, from S0 (your own data) to S4.
type SafetyClass string

const (
	S0 SafetyClass = "S0"
	S1 SafetyClass = "S1"
	S2 SafetyClass = "S2"
	S3 SafetyClass = "S3"
	S4 SafetyClass = "S4"
)

// Rule tells Decide which proofs make an item removable.
type Rule struct {
	ID         string
	Class      SafetyClass
	ReportOnly bool
	// ProofSets: any ONE inner set must be fully present. An empty inner set
	// is trivially satisfied (used for review-only rules, which always carry a warn).
	ProofSets [][]string
}

// Fingerprint pins what must not change between scan/plan and a later move.
type Fingerprint struct {
	Head       string `json:"head,omitempty"`
	StatusHash string `json:"status_hash,omitempty"`
	StashRefs  string `json:"stash_refs,omitempty"`
	DirMTimeNs int64  `json:"dir_mtime_ns"`
	Locked     bool   `json:"locked"`
	LiveProcs  []int  `json:"live_procs,omitempty"`
	SizeBytes  int64  `json:"size_bytes"`
	// Dev and Ino are the filesystem object the scan saw, and ContentNs the
	// newest modification or change time inside it: a replaced folder or a
	// same-size edit is caught before a move. 0 means not recorded.
	Dev       uint64 `json:"dev,omitempty"`
	Ino       uint64 `json:"ino,omitempty"`
	ContentNs int64  `json:"content_ns,omitempty"`
}

// Item groups (Item.Group).
const (
	GroupTemp    = "temp"     // system temp folders macOS also clears
	GroupAppData = "app_data" // app caches and offline data
	// GroupRemembered: a path from ~/.busboy/remembered.yaml,
	// moved only by an explicit rm pick.
	GroupRemembered = "remembered"
)

// Item is one candidate found by a scanner.
type Item struct {
	ID           string      `json:"id"`
	Rule         string      `json:"rule"`
	Kind         string      `json:"kind"`
	Category     string      `json:"category,omitempty"`
	Label        string      `json:"label,omitempty"`
	SafetyClass  SafetyClass `json:"safety_class"`
	Path         string      `json:"path"`
	OwnerRepo    string      `json:"owner_repo,omitempty"`
	Branch       string      `json:"branch,omitempty"`
	SizeBytes    int64       `json:"size_bytes"`
	SizeComplete bool        `json:"size_complete"`
	NewestMTime  int64       `json:"newest_mtime_unix,omitempty"`
	NestedIn     string      `json:"nested_in,omitempty"`
	Verdict      Verdict     `json:"verdict"`
	// HeldBack says why a removable item is held back by a protection (a
	// pin, an open dev session, a recently active project). Such an item is
	// never "safe to clear": every screen counts it as held back instead.
	HeldBack string `json:"held_back,omitempty"`
	// Group marks items the listings treat apart: "temp" (macOS also clears
	// these) and "app_data" (moved only by an explicit rm pick).
	Group         string      `json:"group,omitempty"`
	Reasons       []Reason    `json:"reasons"`
	UniqueCommits []string    `json:"unique_commits"`
	Fingerprint   Fingerprint `json:"fingerprint"`
}

// LiveItemsByPath indexes scan items that represent filesystem entries.
func LiveItemsByPath(items []Item) map[string]Item {
	out := make(map[string]Item, len(items))
	for _, it := range items {
		if it.Kind != "stale_registration" {
			out[it.Path] = it
		}
	}
	return out
}

// Codes returns the sorted set of non-info reason codes (used heavily in tests).
func (it Item) Codes() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range it.Reasons {
		if r.Severity == Info || seen[r.Code] {
			continue
		}
		seen[r.Code] = true
		out = append(out, r.Code)
	}
	sort.Strings(out)
	return out
}

// Has reports whether the item carries a reason code.
func (it Item) Has(code string) bool {
	for _, r := range it.Reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}
