#!/bin/bash
# Build macos/out/Fakturozaur.app with GTK inside, and a zip of it. Runs on a Mac after setup.sh.
# The app needs this version of macOS or a newer one, and the same kind of processor,
# because so do Homebrew's libraries.
#
# Without SIGN_AS the app is only signed for itself, and macOS asks before the first start.
set -euo pipefail
cd "$(dirname "$0")/.."
version=${VERSION:-1.0}
sign_as=${SIGN_AS:--}
brew=$(brew --prefix)
system=$(sw_vers -productVersion | cut -d. -f1)
out=macos/out
app=$out/Fakturozaur.app
contents=$app/Contents
resources=$contents/Resources
libs=$contents/Frameworks

rm -rf "$out"
mkdir -p "$contents/MacOS" "$libs" "$resources/share/icons" "$resources/share/glib-2.0/schemas" "$resources/lib/gio/modules" "$resources/lib/loaders"
export MACOSX_DEPLOYMENT_TARGET=$system.0
# Room in the header for the new paths of the libraries.
./build.sh -ldflags '-s -w -extldflags "-Wl,-headerpad_max_install_names"' -o "$contents/MacOS/faktury" .

echo "Copying GTK's files"
cp "$brew"/share/glib-2.0/schemas/org.gtk.gtk4.*.xml "$resources/share/glib-2.0/schemas/"
cp "$brew"/share/glib-2.0/schemas/org.gnome.desktop.*.xml "$resources/share/glib-2.0/schemas/" 2>/dev/null || true
glib-compile-schemas "$resources/share/glib-2.0/schemas"
cp -RL "$brew/share/icons/Adwaita" "$brew/share/icons/hicolor" "$resources/share/icons/"
mkdir -p "$resources/share/icons/hicolor/scalable/apps"
cp data/local.pies.Faktury.svg "$resources/share/icons/hicolor/scalable/apps/"
find "$resources/share/icons" -name icon-theme.cache -delete

# The loaders of images, with a list that the app finishes when it starts.
for dir in "$brew"/lib/gdk-pixbuf-2.0/2.10.0/loaders; do
  for f in "$dir"/*svg*; do
    [ -f "$f" ] && cp -L "$f" "$resources/lib/loaders/"
  done
done
loaders=()
for f in "$resources"/lib/loaders/*; do [ -f "$f" ] && loaders+=("$f"); done
if [ ${#loaders[@]} -gt 0 ]; then
  full=$(cd "$resources" && pwd)
  for f in "${loaders[@]}"; do echo "$full/lib/loaders/$(basename "$f")"; done |
    xargs gdk-pixbuf-query-loaders | sed "s|$full|@RESOURCES@|g" > "$resources/loaders.cache.in"
  grep -q '@RESOURCES@' "$resources/loaders.cache.in" || { echo "the list of image loaders is empty" >&2; exit 1; }
fi

echo "Copying libraries"
# Print where a library is that a file asks for, or nothing if it belongs to macOS.
find_lib() {
  case $1 in
    /usr/lib/* | /System/* | @executable_path/*) ;;
    @*) echo "$brew/lib/$(basename "$1")" ;;
    *) echo "$1" ;;
  esac
}
todo=("$contents/MacOS/faktury")
[ ${#loaders[@]} -gt 0 ] && todo+=("${loaders[@]}")
at=0
while [ $at -lt ${#todo[@]} ]; do # it grows on the way
  file=${todo[$at]}
  at=$((at + 1))
  chmod u+w "$file"
  own=$(otool -D "$file" | tail -n +2) # a library's name for itself, also in its list
  while read -r wanted; do
    from=$(find_lib "$wanted")
    name=$(basename "$wanted")
    [ -z "$from" ] && continue
    [ "$wanted" = "$own" ] && continue
    if [ ! -f "$libs/$name" ]; then
      [ -f "$from" ] || { echo "$file needs $wanted, which is not there" >&2; exit 1; }
      cp -L "$from" "$libs/$name"
      todo+=("$libs/$name")
    fi
    install_name_tool -change "$wanted" "@executable_path/../Frameworks/$name" "$file" 2>/dev/null
  done < <(otool -L "$file" | tail -n +2 | awk '{print $1}')
  if [ -n "$own" ]; then
    install_name_tool -id "@executable_path/../Frameworks/$(basename "$file")" "$file" 2>/dev/null
  fi
done
left=$(find "$contents" -type f \( -name '*.dylib' -o -name '*.so' -o -name faktury \) -exec otool -L {} + | grep "^[[:space:]]*$brew" || true)
[ -z "$left" ] || { echo "Still needs Homebrew:"; echo "$left"; exit 1; } >&2

echo "Making the icon"
set=$out/Fakturozaur.iconset
mkdir "$set"
for size in 16 32 128 256 512; do
  rsvg-convert -w $size -h $size data/local.pies.Faktury.svg -o "$set/icon_${size}x$size.png"
  rsvg-convert -w $((size * 2)) -h $((size * 2)) data/local.pies.Faktury.svg -o "$set/icon_${size}x$size@2x.png"
done
iconutil -c icns "$set" -o "$resources/Fakturozaur.icns"
rm -r "$set"

cat > "$contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Fakturozaur</string>
  <key>CFBundleDisplayName</key><string>Fakturozaur</string>
  <key>CFBundleIdentifier</key><string>local.pies.Faktury</string>
  <key>CFBundleExecutable</key><string>faktury</string>
  <key>CFBundleIconFile</key><string>Fakturozaur</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>CFBundleDevelopmentRegion</key><string>pl</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.finance</string>
  <key>LSMinimumSystemVersion</key><string>$system.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
plutil -lint "$contents/Info.plist"

echo "Signing"
options=(--force --sign "$sign_as")
[ "$sign_as" = - ] || options+=(--options runtime --timestamp)
find "$libs" "$resources/lib" -type f \( -name '*.dylib' -o -name '*.so' \) -exec codesign "${options[@]}" {} +
codesign "${options[@]}" "$app"
codesign --verify --deep --strict "$app"

ditto -c -k --keepParent "$app" "$out/Fakturozaur-$version-macos$system-$(uname -m).zip"
du -sh "$app" "$out"/*.zip
