package core

// Decide is deny-by-default. Removable needs one complete proof set from the
// rule AND no Block or Warn. Missing evidence is never read as "safe".
func Decide(rule Rule, reasons []Reason) Verdict {
	have := map[string]bool{}
	v := Removable
	for _, r := range reasons {
		switch r.Severity {
		case Block:
			return Keep
		case Warn:
			v = Review
		case Proof:
			have[r.Code] = true
		}
	}
	if rule.ReportOnly {
		return ReportOnly
	}
	for _, set := range rule.ProofSets {
		ok := true
		for _, code := range set {
			if !have[code] {
				ok = false
				break
			}
		}
		if ok {
			return v
		}
	}
	return Keep
}

// conservativeness: higher is more conservative.
func rank(v Verdict) int {
	switch v {
	case Removable:
		return 0
	case Review:
		return 1
	case ReportOnly:
		return 2
	default:
		return 3 // Keep and anything unknown
	}
}

// MostConservative returns whichever verdict allows less. Config rules use
// this so they can only ever make an engine verdict stricter.
func MostConservative(vs ...Verdict) Verdict {
	out := Removable
	for _, v := range vs {
		if rank(v) > rank(out) {
			out = v
		}
	}
	return out
}
