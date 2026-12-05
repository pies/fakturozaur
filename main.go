// Fakturozaur makes invoices and sends them to KSeF.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"faktury/internal/office"
	"faktury/internal/platform"
	"faktury/internal/store"
	"faktury/internal/ui"
)

func main() {
	if err := platform.Prepare(); err != nil {
		fmt.Fprintln(os.Stderr, "faktury:", err)
	}
	data, err := platform.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "faktury:", err)
		os.Exit(1)
	}
	app := adw.NewApplication("local.pies.Faktury", gio.ApplicationDefaultFlags)
	var w *ui.Window
	app.ConnectActivate(func() { // only in the first instance, others wake it up
		if w == nil {
			s, err := store.Open(filepath.Join(data, "faktury.db"))
			if err != nil {
				fmt.Fprintln(os.Stderr, "faktury:", err)
				os.Exit(1)
			}
			w = ui.New(app, office.New(s))
		}
		w.Present()
	})
	code := app.Run(os.Args)
	if w != nil {
		w.Office.Close()
	}
	os.Exit(code)
}
