# Third-party software

Fakturozaur is under the MIT license (see `LICENSE`). It uses the following software, under its own licenses.

## Built into the program

| Part | License |
|---|---|
| [gotk4](https://github.com/diamondburned/gotk4), [gotk4-adwaita](https://github.com/diamondburned/gotk4-adwaita) | MPL-2.0, used without changes; source at the links |
| [go-pdf/fpdf](https://codeberg.org/go-pdf/fpdf) | MIT |
| [go-qrcode](https://github.com/skip2/go-qrcode) | MIT |
| [pkcs8](https://github.com/youmark/pkcs8) | MIT |
| [go-keyring](https://github.com/zalando/go-keyring), [wincred](https://github.com/danieljoos/wincred) | MIT |
| [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) and its modernc.org dependencies | BSD-3-Clause |
| [godbus/dbus](https://github.com/godbus/dbus), [google/uuid](https://github.com/google/uuid), [bigfft](https://github.com/remyoudompheng/bigfft), golang.org/x/crypto, x/sync, x/sys | BSD |
| [go-humanize](https://github.com/dustin/go-humanize), [go-isatty](https://github.com/mattn/go-isatty), [go-strftime](https://github.com/ncruces/go-strftime) | MIT |
| Liberation Sans fonts (`internal/pdf/fonts`) | SIL OFL 1.1, see `internal/pdf/fonts/OFL.txt` |

The full texts of the licenses are in each module, in the Go module cache after `go mod download`.

## Libraries of the system

GTK 4, libadwaita, GLib and their dependencies are under LGPL-2.1 or later. On Linux they are the system's libraries. The Mac package made by `macos/package.sh` puts Homebrew's builds of them, unchanged, in the app as separate libraries that can be replaced; their source is at https://gitlab.gnome.org/GNOME and in Homebrew's formulas.

## Not in the program

`internal/invoice/testdata` has the FA(3) schemas of the Polish Ministry of Finance, for the tests. They are official documents.
