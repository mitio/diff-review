#!/bin/sh
# Installs the latest diff-review release into ~/.local/bin (DIFF_REVIEW_INSTALL_DIR overrides), with a `dr` link.
# curl -fsSL https://raw.githubusercontent.com/mitio/diff-review/main/install.sh | sh
set -eu

repo=mitio/diff-review
dir=${DIFF_REVIEW_INSTALL_DIR:-"$HOME/.local/bin"}

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) echo "unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) echo "unsupported CPU: $(uname -m)" >&2; exit 1 ;;
esac
asset="diff-review-$os-$arch"

tag=$(curl -fsSI "https://github.com/$repo/releases/latest" | tr -d '\r' | sed -n 's|^[Ll]ocation: .*/releases/tag/||p')
[ -n "$tag" ] || { echo "no release found" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
base="https://github.com/$repo/releases/download/$tag"
curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS"

check() {
  want=$(awk -v a="$1" '$2 == a { print $1 }' "$tmp/SHA256SUMS")
  if command -v sha256sum >/dev/null; then got=$(sha256sum "$tmp/$1" | awk '{print $1}')
  else got=$(shasum -a 256 "$tmp/$1" | awk '{print $1}'); fi
  if [ -z "$want" ] || [ "$got" != "$want" ]; then echo "checksum mismatch for $1" >&2; exit 1; fi
}

if grep -q " $asset.gz\$" "$tmp/SHA256SUMS" && command -v gunzip >/dev/null; then
  curl -fsSL -o "$tmp/$asset.gz" "$base/$asset.gz"
  check "$asset.gz"
  gunzip "$tmp/$asset.gz"
else
  curl -fsSL -o "$tmp/$asset" "$base/$asset"
fi
check "$asset"

if command -v gh >/dev/null; then
  status=0
  out=$(gh attestation verify "$tmp/$asset" --repo "$repo" --signer-workflow "$repo/.github/workflows/release.yml" 2>&1) || status=$?
  if [ "$status" = 0 ]; then echo "verified build provenance"
  elif [ "$status" = 4 ] || printf '%s' "$out" | grep -qE 'unknown (command|flag)'; then
    echo "gh cannot check build provenance; relying on SHA256SUMS"
  else echo "$out" >&2; echo "provenance check failed" >&2; exit 1; fi
fi

chmod 755 "$tmp/$asset"
mkdir -p "$dir"
# a rename within the directory gives a new inode: macOS kills a signed binary that was overwritten in place
cp "$tmp/$asset" "$dir/.diff-review.new"
mv -f "$dir/.diff-review.new" "$dir/diff-review"
ln -sf diff-review "$dir/dr"
echo "installed diff-review $tag to $dir"
case ":$PATH:" in *":$dir:"*) ;; *) echo "add $dir to your PATH" ;; esac
