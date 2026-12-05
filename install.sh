#!/bin/sh
# Build Fakturozaur (unless this is a downloaded build) and add it to the current user's apps.
# It runs from this folder.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
data="${XDG_DATA_HOME:-$HOME/.local/share}"
if [ -f "$here/main.go" ]; then
  "$here/build.sh" -o "$here/faktury" .
fi
mkdir -p "$data/applications" "$data/icons/hicolor/scalable/apps"
cp "$here/data/local.pies.Faktury.svg" "$data/icons/hicolor/scalable/apps/"
cat > "$data/applications/local.pies.Faktury.desktop" <<DESKTOP
[Desktop Entry]
Name=Fakturozaur
Comment=Faktury i wysyłka do KSeF
Keywords=faktury;faktura;ksef;vat;invoice;
Exec="$here/faktury"
Icon=local.pies.Faktury
Type=Application
Categories=GNOME;GTK;Office;Finance;
StartupNotify=true
DESKTOP
gtk-update-icon-cache -f -t -q "$data/icons/hicolor" 2>/dev/null || true
update-desktop-database -q "$data/applications" 2>/dev/null || true
echo "Installed. Start Fakturozaur from the app grid."
