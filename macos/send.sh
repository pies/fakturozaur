#!/bin/bash
# Copy the source to a Mac: macos/send.sh user@host. Only the source goes there: no invoices,
# certificates or keys, which are not in this folder.
set -euo pipefail
[ $# -eq 1 ] || { echo "usage: $0 user@host" >&2; exit 1; }
cd "$(dirname "$0")/.."
rsync -az --delete --exclude .sysroot --exclude /faktury --exclude /macos/out --exclude '*.db*' ./ "$1:faktury/"
echo "Copied. On the Mac: cd faktury && macos/setup.sh && macos/package.sh"
