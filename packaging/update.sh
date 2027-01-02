#!/usr/bin/env bash
# Sets the version and checksums of a released version in a package checkout.
# Usage: update.sh aur|homebrew CHECKOUT VERSION SHA256SUMS
set -euo pipefail

fail() {
  printf 'update.sh: %s\n' "$1" >&2
  exit 1
}

[[ $# == 4 ]] || fail 'expected aur|homebrew CHECKOUT VERSION SHA256SUMS'
kind="$1" checkout="$2" version="$3" sums="$4"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "invalid version: $version"

checksum() {
  local value
  value="$(awk -v name="$1" '$2 == name { print $1 }' "$sums")"
  [[ "$value" =~ ^[0-9a-f]{64}$ ]] || fail "no checksum for $1"
  printf '%s' "$value"
}

# A rerun for an old release must not downgrade the package.
check_order() {
  [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "cannot read the current version: $1"
  [[ "$(printf '%s\n' "$1" "$version" | sort -V | tail -n 1)" == "$version" ]] ||
    fail "the package is already at $1, which is newer than $version"
}

case "$kind" in
  aur)
    current="$(sed -n 's/^pkgver=//p' "$checkout/PKGBUILD")"
    check_order "$current"
    x86_64="$(checksum exposuremap-linux-amd64.tar.gz)"
    aarch64="$(checksum exposuremap-linux-arm64.tar.gz)"
    files=("$checkout/PKGBUILD" "$checkout/.SRCINFO")
    if [[ "$current" != "$version" ]]; then
      sed -i "s/^pkgver=.*/pkgver=$version/; s/^pkgrel=.*/pkgrel=1/" "$checkout/PKGBUILD"
      # .SRCINFO is what makepkg --printsrcinfo prints, which needs Arch Linux.
      sed -i "s/${current//./\\.}/$version/g; s/^\(\tpkgrel = \).*/\11/" "$checkout/.SRCINFO"
    fi
    sed -i "s/^\(sha256sums_x86_64=\).*/\1('$x86_64')/; s/^\(sha256sums_aarch64=\).*/\1('$aarch64')/" "$checkout/PKGBUILD"
    sed -i "s/^\(\tsha256sums_x86_64 = \).*/\1$x86_64/; s/^\(\tsha256sums_aarch64 = \).*/\1$aarch64/" "$checkout/.SRCINFO"
    wanted=("$x86_64" "$aarch64")
    ;;
  homebrew)
    formula="$checkout/Formula/exposuremap.rb"
    current="$(sed -n 's/^  version "\(.*\)"$/\1/p' "$formula")"
    check_order "$current"
    files=("$formula")
    wanted=()
    sed -i "s/^  version \".*\"$/  version \"$version\"/; s|/download/v[0-9.]*/|/download/v$version/|" "$formula"
    for target in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
      value="$(checksum "exposuremap-$target.tar.gz")"
      sed -i "/exposuremap-$target\.tar\.gz\"/{n;s/sha256 \".*\"/sha256 \"$value\"/;}" "$formula"
      wanted+=("$value")
    done
    ;;
  *) fail "unknown package: $kind" ;;
esac

for file in "${files[@]}"; do
  grep -qF "$version" "$file" || fail "$file does not have the new version"
  for value in "${wanted[@]}"; do
    grep -qF "$value" "$file" || fail "$file does not have all new checksums"
  done
done
