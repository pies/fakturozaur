#!/bin/sh
# Unpack the development headers the build needs into .sysroot, without root.
# (Not needed when libadwaita-1-dev and libgirepository-1.0-dev are installed.)
set -eu
cd "$(dirname "$0")"
root=$PWD/.sysroot
lib=usr/lib/x86_64-linux-gnu
mkdir -p "$root"
cd "$root"
for p in libadwaita-1-dev libgirepository-1.0-dev gobject-introspection; do
  apt-get download "$p"
done
for d in ./*.deb; do dpkg -x "$d" .; done
rm -f ./*.deb
# What the linker looks for: links to the libraries of the system.
ln -sfn /$lib/libadwaita-1.so.0 $lib/libadwaita-1.so
ln -sfn /$lib/libgirepository-1.0.so.1 $lib/libgirepository-1.0.so
for pc in $lib/pkgconfig/*.pc; do
  sed -i -e "s#^prefix=.*#prefix=$root/usr#" -e '/^Requires.private:/d' "$pc"
done
