#!/bin/sh
# Assembles the public download folder served at busboy.sh/install and
# busboy.sh/dl/*. Nothing else from site/ is copied.
#   sh scripts/downloads.sh OUTDIR VERSION ARCHIVES_DIR
# Copies ARCHIVES_DIR/checksums.txt and every file it lists to
# OUTDIR/dl/vVERSION, adds VERSION to OUTDIR/dl/releases (every version in the
# folder, ascending) and writes dl/latest as the version passed last.
# A deploy replaces every file, so the folder must hold every version ever
# published: scripts/assemble-downloads.sh runs this once per version, the
# latest last.
set -eu
[ $# = 3 ] || { echo "usage: sh scripts/downloads.sh OUTDIR VERSION ARCHIVES_DIR" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
out=$1
version=${2#v}
from=$3
sh "$root/scripts/semver.sh" valid "$version" || { echo "downloads.sh: not a semantic version: $version" >&2; exit 1; }

dest=$out/dl/v$version
mkdir -p "$dest"
for t in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
	awk -v f="busboy_${version}_$t.tar.gz" '{sub(/^\*/, "", $2)} $2 == f {found = 1} END {exit !found}' "$from/checksums.txt" ||
		{ echo "downloads.sh: $from/checksums.txt doesn't list busboy_${version}_$t.tar.gz" >&2; exit 1; }
done
for f in $(awk '{sub(/^\*/, "", $2); print $2}' "$from/checksums.txt"); do
	case $f in
	"busboy_${version}_"*) ;;
	*) echo "downloads.sh: unexpected file in $from/checksums.txt: $f" >&2; exit 1 ;;
	esac
	case $f in */* | *..*) echo "downloads.sh: unexpected file in $from/checksums.txt: $f" >&2; exit 1 ;; esac
	cp "$from/$f" "$dest/"
done
cp "$from/checksums.txt" "$dest/"
cp "$root/site/install" "$out/install"
{ [ ! -f "$out/dl/releases" ] || cat "$out/dl/releases"; printf '%s\n' "$version"; } | sh "$root/scripts/semver.sh" sort >"$out/dl/releases.tmp"
mv "$out/dl/releases.tmp" "$out/dl/releases"
printf '%s\n' "$version" >"$out/dl/latest"
# /dl/releases must not be named /dl/v...: that rule makes files immutable.
cat >"$out/_headers" <<'EOF'
/install
  Content-Type: text/plain; charset=utf-8
  Cache-Control: no-cache
  X-Content-Type-Options: nosniff

/dl/latest
  Content-Type: text/plain; charset=utf-8
  Cache-Control: no-cache
  X-Content-Type-Options: nosniff

/dl/releases
  Content-Type: text/plain; charset=utf-8
  Cache-Control: no-cache
  X-Content-Type-Options: nosniff

/dl/v*
  Cache-Control: public, max-age=31536000, immutable
  X-Content-Type-Options: nosniff
EOF
