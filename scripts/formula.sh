#!/bin/sh
# Prints the Homebrew formula for a release.
#   sh scripts/formula.sh VERSION CHECKSUMS_FILE > Formula/busboy.rb
set -eu
[ $# = 2 ] || { echo "usage: sh scripts/formula.sh VERSION CHECKSUMS_FILE" >&2; exit 2; }
version=${1#v}
sums=$2

sha() {
	s=$(awk -v f="busboy_${version}_$1.tar.gz" '$2 == f {print $1}' "$sums")
	[ -n "$s" ] || { echo "formula.sh: no checksum for $1 in $sums" >&2; exit 1; }
	echo "$s"
}
darwin_arm64=$(sha darwin_arm64)
darwin_amd64=$(sha darwin_amd64)
linux_arm64=$(sha linux_arm64)
linux_amd64=$(sha linux_amd64)
base=https://busboy.sh/dl/v$version/busboy_$version

cat <<EOF
class Busboy < Formula
  desc "Finds the disk space AI coding agents leave behind, and clears it with undo"
  homepage "https://busboy.sh"
  version "$version"
  license "FSL-1.1-MIT"

  on_macos do
    on_arm do
      url "${base}_darwin_arm64.tar.gz"
      sha256 "$darwin_arm64"
    end
    on_intel do
      url "${base}_darwin_amd64.tar.gz"
      sha256 "$darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "${base}_linux_arm64.tar.gz"
      sha256 "$linux_arm64"
    end
    on_intel do
      url "${base}_linux_amd64.tar.gz"
      sha256 "$linux_amd64"
    end
  end

  def install
    bin.install "busboy"
    bin.install_symlink "busboy" => "bb"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/busboy --version")
  end
end
EOF
