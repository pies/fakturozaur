#!/bin/sh
# Build ./faktury. The first build compiles the GTK bindings, which takes a while.
set -eu
cd "$(dirname "$0")"
if ! pkg-config --exists libadwaita-1 gobject-introspection-1.0; then
  if [ "$(uname)" = Darwin ]; then
    echo "GTK is missing, run macos/setup.sh first" >&2
    exit 1
  fi
  [ -d .sysroot/usr ] || ./setup-headers.sh
  export PKG_CONFIG_PATH="$PWD/.sysroot/usr/lib/x86_64-linux-gnu/pkgconfig"
fi
exec go build "$@"
