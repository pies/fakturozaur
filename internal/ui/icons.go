package ui

import (
	"os"
	"path/filepath"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A chart, which GNOME's icons don't have.
const chartSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16">
<path fill="#2e3436" d="M1 14h14v1.5H1zM2.5 8.5a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1V13h-3zM6.5 4a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1v9h-3zM10.5 6.5a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1V13h-3z"/>
</svg>`

// chartIcon puts the chart where GTK finds icons, and gives its name.
func chartIcon() string {
	const name = "fakturozaur-chart-symbolic"
	dir, err := os.UserCacheDir()
	if err != nil {
		return "x-office-spreadsheet-symbolic"
	}
	dir = filepath.Join(dir, "fakturozaur", "icons")
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(filepath.Join(dir, name+".svg"), []byte(chartSVG), 0o600) != nil {
		return "x-office-spreadsheet-symbolic"
	}
	gtk.IconThemeGetForDisplay(gdk.DisplayGetDefault()).AddSearchPath(dir)
	return name
}
