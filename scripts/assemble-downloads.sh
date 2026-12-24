#!/bin/sh
# Builds the folder the busboy-downloads Worker deploys (busboy.sh/install and
# busboy.sh/dl/*) for a release, keeping every version busboy.sh already serves.
#   sh scripts/assemble-downloads.sh OUTDIR WORKDIR TAG
# WORKDIR/TAG must already hold the release's checksums.txt and archives
# (gh release download TAG --dir WORKDIR/TAG). OUTDIR must be empty or absent.
#
# A deploy replaces every file, and busboy.sh has no directory listing, so the
# versions to keep come from what the site records about itself:
#   dl/releases  every published version (scripts/downloads.sh writes it)
#   dl/latest    the published latest version (the only record on sites
#                deployed before dl/releases existed)
# plus every non-draft stable GitHub release and every v* tag whose
# dl/vX/checksums.txt is on busboy.sh. Every version busboy.sh serves is
# fetched again (from its GitHub release when there is one, else from
# busboy.sh), checked against its checksums.txt, and must match what busboy.sh
# serves byte for byte; anything missing or different fails before a deploy.
# dl/latest becomes the highest stable version (never a prerelease, never an
# older tag); WORKDIR/latest gets the same version.
#
# Environment:
#   BASE_URL         default https://busboy.sh
#   FIRST_DEPLOY     true: allow a site with no dl/latest (a Worker that has never
#                    been deployed). Otherwise a missing dl/latest fails.
#   GITHUB_RELEASES  if set, used instead of gh release list: lines "TAG stable"
#                    or "TAG prerelease" (empty: no GitHub releases, gh unused)
#   REPO_TAGS        if set, used instead of git tag -l 'v*'
set -eu
[ $# = 3 ] || { echo "usage: sh scripts/assemble-downloads.sh OUTDIR WORKDIR TAG" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
out=$1
work=$2
tag=$3
base=${BASE_URL:-https://busboy.sh}
platforms="darwin_arm64 darwin_amd64 linux_arm64 linux_amd64"

if [ "${GITHUB_ACTIONS:-}" = true ]; then e='::error::' w='::warning::' n='::notice::'; else e='error: ' w='warning: ' n=''; fi
die() { echo "$e$*" >&2; exit 1; }
warn() { echo "$w$*" >&2; }
note() { echo "$n$*"; }
semver() { sh "$root/scripts/semver.sh" "$@"; }
has() { [ -s "$2" ] && grep -qxF "$1" "$2"; } # has LINE FILE

# fetch URL FILE prints the HTTP status (000: no response).
fetch() {
	curl -sS -L --retry 4 --retry-delay 3 --connect-timeout 20 --max-time 600 \
		-H 'Cache-Control: no-cache' -o "$2" -w '%{http_code}' "$1" 2>"$2.err" || true
}

# listed SUMS prints the file names a checksums file lists.
listed() { awk '{sub(/^\*/, "", $2); print $2}' "$1"; }

# sums SUMS prints a checksums file normalized for comparison.
sums() { awk '{sub(/^\*/, "", $2); print $1, $2}' "$1" | LC_ALL=C sort; }

# verify VERSION DIR: DIR/checksums.txt lists the four archives and only
# busboy_VERSION_* files, and every listed file is in DIR with that checksum.
verify() {
	[ -s "$2/checksums.txt" ] || { echo "$2/checksums.txt is missing or empty" >&2; return 1; }
	for t in $platforms; do
		listed "$2/checksums.txt" | grep -qxF "busboy_$1_$t.tar.gz" ||
			{ echo "$2/checksums.txt doesn't list busboy_$1_$t.tar.gz" >&2; return 1; }
	done
	for f in $(listed "$2/checksums.txt"); do
		case $f in "busboy_$1_"*) ;; *) echo "$2/checksums.txt lists an unexpected file: $f" >&2; return 1 ;; esac
		case $f in */* | *..*) echo "$2/checksums.txt lists an unexpected file: $f" >&2; return 1 ;; esac
	done
	(cd "$2" && sha256sum -c --strict checksums.txt >/dev/null) || { echo "$2: checksums don't match" >&2; return 1; }
}

# from_github VERSION DIR downloads the GitHub release vVERSION into DIR.
from_github() {
	rm -rf "$2" && mkdir -p "$2" || return 1
	gh release download "v$1" --dir "$2"
}

# from_site VERSION DIR downloads busboy.sh/dl/vVERSION into DIR, using the
# checksums.txt already fetched to $work/site/v$1.checksums.
from_site() {
	rm -rf "$2" && mkdir -p "$2"
	cp "$work/site/v$1.checksums" "$2/checksums.txt" || return 1
	for f in $(listed "$2/checksums.txt"); do
		case $f in "busboy_$1_"*) ;; *) echo "unexpected file in $base/dl/v$1/checksums.txt: $f" >&2; return 1 ;; esac
		case $f in */* | *..*) echo "unexpected file in $base/dl/v$1/checksums.txt: $f" >&2; return 1 ;; esac
		code=$(fetch "$base/dl/v$1/$f" "$2/$f")
		[ "$code" = 200 ] || { echo "$base/dl/v$1/$f: HTTP $code $(cat "$2/$f.err")" >&2; return 1; }
		rm -f "$2/$f.err"
	done
}

case $tag in v*) ;; *) die "the tag must start with v: $tag" ;; esac
version=${tag#v}
semver valid "$version" || die "the tag isn't a semantic version: $tag"
[ -s "$work/$tag/checksums.txt" ] || die "$work/$tag/checksums.txt is missing: download the release first"
if [ -d "$out" ] && [ -n "$(ls -A "$out")" ]; then die "$out isn't empty"; fi
mkdir -p "$out"
rm -rf "$work/site" "$work/lists" && mkdir -p "$work/site" "$work/lists"
L=$work/lists

# 1. What busboy.sh records about itself.
code=$(fetch "$base/dl/releases" "$work/site/releases")
case $code in
200) semver sort <"$work/site/releases" >"$L/recorded" || die "$base/dl/releases isn't a list of versions" ;;
404) : >"$L/recorded" ;; # sites deployed before dl/releases existed
*) die "$base/dl/releases: HTTP $code $(cat "$work/site/releases.err")" ;;
esac
code=$(fetch "$base/dl/latest" "$work/site/latest")
site_latest=
case $code in
200)
	site_latest=$(tr -d '[:space:]' <"$work/site/latest")
	semver valid "$site_latest" || die "$base/dl/latest isn't a version: $site_latest"
	printf '%s\n' "$site_latest" >>"$L/recorded"
	semver sort <"$L/recorded" >"$L/recorded.tmp" && mv "$L/recorded.tmp" "$L/recorded"
	;;
404)
	# Every deploy writes dl/latest, so a 404 means the Worker has never been
	# deployed, or its route or files are gone. Deploying then could drop every
	# version published so far, so it takes FIRST_DEPLOY=true to go on.
	[ -s "$L/recorded" ] && die "$base/dl/releases exists but $base/dl/latest is missing"
	case ${FIRST_DEPLOY:-} in
	true | 1) warn "$base/dl/latest is missing; FIRST_DEPLOY is set, so this deploy starts busboy.sh/dl from scratch" ;;
	*) die "$base/dl/latest is missing (HTTP 404). A deploy now could delete every version published so far. If the downloads Worker has really never been deployed, set FIRST_DEPLOY=true (repository variable DOWNLOADS_FIRST_DEPLOY) for this run." ;;
	esac
	;;
*) die "$base/dl/latest: HTTP $code $(cat "$work/site/latest.err")" ;;
esac

# 2. GitHub releases (drafts excluded) and v* tags.
if [ "${GITHUB_RELEASES+set}" = set ]; then
	printf '%s\n' "$GITHUB_RELEASES" >"$L/gh-raw"
else
	gh release list --exclude-drafts --limit 1000 --json tagName,isPrerelease \
		--jq '.[] | .tagName + " " + (if .isPrerelease then "prerelease" else "stable" end)' >"$L/gh-raw" ||
		die "can't list the GitHub releases"
fi
: >"$L/gh-all"
: >"$L/gh-stable"
while read -r t kind; do
	[ -n "$t" ] || continue
	v=${t#v}
	if [ "$t" = "$v" ] || ! semver valid "$v"; then warn "skipping GitHub release $t: not a v<semver> tag"; continue; fi
	echo "$v" >>"$L/gh-all"
	[ "$kind" = stable ] && echo "$v" >>"$L/gh-stable"
done <"$L/gh-raw"
if [ "${REPO_TAGS+set}" = set ]; then
	printf '%s\n' "$REPO_TAGS" >"$L/tags-raw"
else
	git -C "$root" tag -l 'v*' >"$L/tags-raw"
fi
: >"$L/tags"
while read -r t; do
	[ -n "$t" ] || continue
	v=${t#v}
	if [ "$t" = "$v" ] || ! semver valid "$v"; then warn "skipping tag $t: not a v<semver> tag"; continue; fi
	echo "$v" >>"$L/tags"
done <"$L/tags-raw"

# 3. Which of them busboy.sh serves. Recorded versions must be there; a
# stable GitHub release or the tag being released that isn't there yet gets
# published now; a bare tag that isn't there was never released.
: >"$L/published"
: >"$L/final"
cat "$L/recorded" "$L/gh-stable" "$L/tags" >"$L/candidates"
echo "$version" >>"$L/candidates"
for v in $(semver sort <"$L/candidates"); do
	code=$(fetch "$base/dl/v$v/checksums.txt" "$work/site/v$v.checksums")
	case $code in
	200) echo "$v" >>"$L/published" ;;
	404)
		if has "$v" "$L/recorded"; then
			die "busboy.sh lists $v (dl/releases or dl/latest) but $base/dl/v$v/checksums.txt is missing"
		elif [ "$v" != "$version" ] && ! has "$v" "$L/gh-stable"; then
			note "tag v$v has no stable GitHub release and isn't on busboy.sh: not published"
			continue
		fi
		;;
	*) die "$base/dl/v$v/checksums.txt: HTTP $code $(cat "$work/site/v$v.checksums.err")" ;;
	esac
	echo "$v" >>"$L/final"
done
if [ -z "$site_latest" ] && [ -s "$L/published" ]; then
	die "busboy.sh serves $(tr '\n' ' ' <"$L/published")but has no dl/latest"
fi

# 4. Fetch and check every version but the one being released.
: >"$L/sources"
for v in $(cat "$L/final"); do
	[ "$v" = "$version" ] && continue
	dir=$work/v$v
	src=
	if has "$v" "$L/gh-all"; then
		if from_github "$v" "$dir" && verify "$v" "$dir"; then
			src="GitHub release"
		else
			warn "the GitHub release v$v can't be downloaded or doesn't match its checksums; trying busboy.sh"
		fi
	fi
	if [ -z "$src" ]; then
		has "$v" "$L/published" || die "v$v: the GitHub release can't be used and busboy.sh doesn't serve it"
		from_site "$v" "$dir" || die "v$v: can't download it from busboy.sh"
		verify "$v" "$dir" || die "v$v: the files busboy.sh serves don't match their checksums.txt"
		src=busboy.sh
	fi
	if has "$v" "$L/published" && [ "$(sums "$dir/checksums.txt")" != "$(sums "$work/site/v$v.checksums")" ]; then
		die "v$v: the GitHub release's files differ from what busboy.sh serves; refusing to replace published files"
	fi
	echo "$v $src" >>"$L/sources"
done

# 5. The version being released. Already published (a re-run) is fine only
# with the same files.
verify "$version" "$work/$tag" || die "$tag: the release's files don't match its checksums.txt"
if has "$version" "$L/published"; then
	[ "$(sums "$work/$tag/checksums.txt")" = "$(sums "$work/site/v$version.checksums")" ] ||
		die "$tag is already on busboy.sh with different files; refusing to replace them"
	note "$tag is already on busboy.sh with the same files"
fi
echo "$version this release" >>"$L/sources"

# 6. Assemble, the highest stable version last so it becomes dl/latest.
latest=$(semver max-stable <"$L/final") || die "no stable version to point dl/latest at (versions: $(tr '\n' ' ' <"$L/final"))"
for v in $(grep -vxF "$latest" "$L/final") "$latest"; do
	if [ "$v" = "$version" ]; then dir=$work/$tag; else dir=$work/v$v; fi
	sh "$root/scripts/downloads.sh" "$out" "$v" "$dir"
done
[ "$(cat "$out/dl/latest")" = "$latest" ] || die "dl/latest is $(cat "$out/dl/latest"), want $latest"
[ "$(cat "$out/dl/releases")" = "$(cat "$L/final")" ] || die "dl/releases doesn't list every version"
for v in $(cat "$L/published"); do
	[ "$(sums "$out/dl/v$v/checksums.txt")" = "$(sums "$work/site/v$v.checksums")" ] || die "dl/v$v changed"
done
printf '%s\n' "$latest" >"$work/latest"

echo "busboy.sh/dl will serve:"
while read -r v src; do
	flags=
	has "$v" "$L/published" || flags=" (new)"
	[ "$v" = "$latest" ] && flags="$flags (latest)"
	echo "  $v from $src$flags"
done <"$L/sources"
