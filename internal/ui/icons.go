package ui

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Icons that GNOME's icon theme doesn't have. GTK colours them as text, as they are symbolic.
var ownIcons = map[string]string{
	// a chart
	"chart": `<path fill="#2e3436" d="M1 14h14v1.5H1zM2.5 8.5a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1V13h-3zM6.5 4a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1v9h-3zM10.5 6.5a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1V13h-3z"/>`,
	// a box with an arrow into it, and out of it
	"archive":   `<path fill="#2e3436" fill-rule="evenodd" d="M2.5 1.5h11a1 1 0 0 1 1 1V5h-13V2.5a1 1 0 0 1 1-1zM2.25 6h11.5v7a1.5 1.5 0 0 1-1.5 1.5h-8.5a1.5 1.5 0 0 1-1.5-1.5zM7.2 7.5h1.6v2.4h1.9L8 12.9 5.3 9.9h1.9z"/>`,
	"unarchive": `<path fill="#2e3436" fill-rule="evenodd" d="M2.5 1.5h11a1 1 0 0 1 1 1V5h-13V2.5a1 1 0 0 1 1-1zM2.25 6h11.5v7a1.5 1.5 0 0 1-1.5 1.5h-8.5a1.5 1.5 0 0 1-1.5-1.5zM7.2 12.9h1.6v-2.4h1.9L8 7.5 5.3 10.5h1.9z"/>`,
	// a cloud with a tick: in KSeF, or with access to it; with a cross: refused
	"ksef":         `<path fill="#2e3436" fill-rule="evenodd" d="M4.25 13.5a3.75 3.75 0 0 1-.6-7.45 4.75 4.75 0 0 1 9.1.55A3.5 3.5 0 0 1 12 13.5zM5 9.3l1.1-1.1 1.4 1.4 3-3 1.1 1.1-4.1 4.1z"/>`,
	"ksef-refused": `<path fill="#2e3436" fill-rule="evenodd" d="M4.25 13.5a3.75 3.75 0 0 1-.6-7.45 4.75 4.75 0 0 1 9.1.55A3.5 3.5 0 0 1 12 13.5zM5.9 7.8l1.1-1.1 1.3 1.3 1.3-1.3 1.1 1.1-1.3 1.3 1.3 1.3-1.1 1.1-1.3-1.3-1.3 1.3-1.1-1.1 1.3-1.3z"/>`,
}

var iconsOnce sync.Once

// icon gives the name of one of ownIcons, put where GTK finds icons. Without a cache folder,
// it is fallback.
func icon(name, fallback string) string {
	ok := false
	iconsOnce.Do(func() {
		dir, err := os.UserCacheDir()
		if err != nil {
			return
		}
		dir = filepath.Join(dir, "fakturozaur", "icons")
		if os.MkdirAll(dir, 0o700) != nil {
			return
		}
		for n, svg := range ownIcons {
			svg = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16">` + svg + `</svg>`
			if os.WriteFile(filepath.Join(dir, "fakturozaur-"+n+"-symbolic.svg"), []byte(svg), 0o600) != nil {
				return
			}
		}
		gtk.IconThemeGetForDisplay(gdk.DisplayGetDefault()).AddSearchPath(dir)
		ok = true
	})
	if !ok && !gtk.IconThemeGetForDisplay(gdk.DisplayGetDefault()).HasIcon("fakturozaur-"+name+"-symbolic") {
		return fallback
	}
	return "fakturozaur-" + name + "-symbolic"
}
