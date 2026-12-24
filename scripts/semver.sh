#!/bin/sh
# Semantic version helpers (https://semver.org precedence) for the release
# scripts. Versions have no leading v. sort -V gets prereleases wrong
# (it puts 1.0.0 before 1.0.0-rc1); this doesn't.
#   sh scripts/semver.sh valid VERSION      exit 0 if VERSION is a semver
#   sh scripts/semver.sh stable VERSION     exit 0 if VERSION has no prerelease part
#   sh scripts/semver.sh sort < LIST        print LIST ascending, one per line, duplicates dropped
#   sh scripts/semver.sh max-stable < LIST  print the highest version that isn't a prerelease
# sort and max-stable fail if a line isn't a semver (blank lines are skipped).
# Like goreleaser's prerelease: auto, a version is a prerelease when it has a
# -suffix; +build metadata alone doesn't make one, and precedence ignores it.
set -eu
[ $# -ge 1 ] || { echo "usage: sh scripts/semver.sh valid|stable VERSION | sort|max-stable < LIST" >&2; exit 2; }
cmd=$1

awkprog='
function valid(v,   core, pre, n, i, ids) {
	if (v !~ /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/) return 0
	sub(/\+.*/, "", v)
	if (index(v, "-") == 0) return 1
	pre = substr(v, index(v, "-") + 1)
	n = split(pre, ids, ".")
	for (i = 1; i <= n; i++) {
		if (ids[i] == "") return 0
		if (ids[i] ~ /^0[0-9]+$/) return 0 # numeric identifiers have no leading zeros
	}
	if (pre ~ /\.$/ || pre ~ /^\./) return 0
	return 1
}
function stable(v) { sub(/\+.*/, "", v); return index(v, "-") == 0 }
function isnum(s) { return s ~ /^[0-9]+$/ }
# numcmp compares digit strings without leading zeros, of any length.
function numcmp(a, b) {
	if (length(a) != length(b)) return length(a) < length(b) ? -1 : 1
	if (a == b) return 0
	return a < b ? -1 : 1
}
# cmp returns -1, 0 or 1 by semver precedence.
function cmp(a, b,   pa, pb, ca, cb, xa, xb, na, nb, i, c) {
	sub(/\+.*/, "", a); sub(/\+.*/, "", b)
	pa = ""; pb = ""
	if (index(a, "-")) { pa = substr(a, index(a, "-") + 1); a = substr(a, 1, index(a, "-") - 1) }
	if (index(b, "-")) { pb = substr(b, index(b, "-") + 1); b = substr(b, 1, index(b, "-") - 1) }
	split(a, ca, "."); split(b, cb, ".")
	for (i = 1; i <= 3; i++) { c = numcmp(ca[i], cb[i]); if (c) return c }
	if (pa == "" && pb == "") return 0
	if (pa == "") return 1  # 1.0.0 > 1.0.0-rc1
	if (pb == "") return -1
	na = split(pa, xa, "."); nb = split(pb, xb, ".")
	for (i = 1; i <= na && i <= nb; i++) {
		if (isnum(xa[i]) && isnum(xb[i])) { c = numcmp(xa[i], xb[i]); if (c) return c; continue }
		if (isnum(xa[i])) return -1 # numeric < alphanumeric
		if (isnum(xb[i])) return 1
		if (xa[i] != xb[i]) return xa[i] < xb[i] ? -1 : 1
	}
	if (na == nb) return 0
	return na < nb ? -1 : 1
}
'

case $cmd in
valid | stable)
	[ $# = 2 ] || { echo "usage: sh scripts/semver.sh $cmd VERSION" >&2; exit 2; }
	LC_ALL=C awk -v v="$2" -v cmd="$cmd" "$awkprog"'
		BEGIN { if (!valid(v)) exit 1; if (cmd == "stable" && !stable(v)) exit 1; exit 0 }'
	;;
sort | max-stable)
	[ $# = 1 ] || { echo "usage: sh scripts/semver.sh $cmd < LIST" >&2; exit 2; }
	LC_ALL=C awk -v cmd="$cmd" "$awkprog"'
		{ gsub(/^[ \t\r]+|[ \t\r]+$/, "") }
		$0 == "" { next }
		!valid($0) { printf "semver.sh: not a semantic version: %s\n", $0 > "/dev/stderr"; bad = 1; exit 1 }
		!($0 in seen) { seen[$0] = 1; v[++n] = $0 }
		END {
			if (bad) exit 1
			for (i = 2; i <= n; i++) { # insertion sort: the lists are short
				x = v[i]
				for (j = i - 1; j >= 1 && cmp(v[j], x) > 0; j--) v[j + 1] = v[j]
				v[j + 1] = x
			}
			if (cmd == "sort") { for (i = 1; i <= n; i++) print v[i]; exit 0 }
			for (i = n; i >= 1; i--) if (stable(v[i])) { print v[i]; exit 0 }
			exit 1
		}'
	;;
*)
	echo "semver.sh: unknown command $cmd" >&2
	exit 2
	;;
esac
