#!/usr/bin/env bash
# Print the GitHub Release notes for a version: its CHANGELOG.md section
# followed by download instructions. Fails if the changelog has no entry.
#   scripts/release-notes.sh 0.2.0
set -euo pipefail
v="${1:?usage: $0 <version, e.g. 0.2.0>}"
v="${v#v}"
changelog="${CHANGELOG:-CHANGELOG.md}"

section="$(awk -v v="$v" '
  /^## \[/ { if (found) exit; found = index($0, "## [" v "]") == 1; next }
  /^\[[^]]+\]: / { if (found) exit }
  found
' "$changelog" | sed -e '/./,$!d')"

if [[ -z "${section//[[:space:]]/}" ]]; then
  echo "error: $changelog has no entry for [$v]; add '## [$v] - YYYY-MM-DD' with the changes" >&2
  exit 1
fi

cat <<NOTES
$section

## Download

| Platform | File |
|---|---|
| Debian / Ubuntu (x86-64) | \`coursetrack_${v}_amd64.deb\` |
| Debian / Ubuntu (ARM64) | \`coursetrack_${v}_arm64.deb\` |
| Fedora / RHEL (x86-64) | \`coursetrack-${v}-1.x86_64.rpm\` |
| Fedora / RHEL (ARM64) | \`coursetrack-${v}-1.aarch64.rpm\` |
| Linux (any distro) | \`ct_${v}_linux_amd64.tar.gz\`, \`ct_${v}_linux_arm64.tar.gz\` |
| macOS (Apple silicon / Intel) | \`ct_${v}_darwin_arm64.tar.gz\`, \`ct_${v}_darwin_amd64.tar.gz\` |
| Windows (x86-64) | \`ct_${v}_windows_amd64.zip\` |

- **Debian/Ubuntu:** \`sudo apt install ./coursetrack_${v}_amd64.deb\`
- **Fedora/RHEL:** \`sudo dnf install ./coursetrack-${v}-1.x86_64.rpm\`
- **Go:** \`go install github.com/gnarayyan/coursetrack/cmd/ct@v${v}\`
- **Other:** extract the archive and put \`ct\` on your PATH.

Then run \`ct add "/path/to/course"\` and \`ct serve -open\`.
Verify downloads with \`sha256sum -c SHA256SUMS --ignore-missing\`.
NOTES
