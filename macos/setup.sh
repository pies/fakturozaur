#!/bin/bash
# Get what building Fakturozaur on a Mac needs. Homebrew has to be there: https://brew.sh
set -euo pipefail
command -v brew >/dev/null || { echo "Install Homebrew first: https://brew.sh" >&2; exit 1; }
xcode-select -p >/dev/null || { echo "Run xcode-select --install first" >&2; exit 1; }
brew install go pkgconf gtk4 libadwaita gobject-introspection librsvg adwaita-icon-theme
echo "Ready. Now: ./build.sh -o faktury . && ./faktury, or macos/package.sh"
