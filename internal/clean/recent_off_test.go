package clean

import "github.com/burgoa-labs/busboy/internal/scan/worktrees"

// The recent-activity guard (RECENT_ACTIVITY) keeps anything touched in the
// last 7 days. Fixture repos are created seconds before each test, so the
// older tests that check other rules run with it off; the safety harness and
// the recency tests turn it back on explicitly.
func init() { worktrees.DefaultRecentDays = -1 }
