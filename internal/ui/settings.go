package ui

import (
	"slices"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
)

var themes = []string{"", "light", "dark"}

func setTheme(name string) {
	scheme := adw.ColorSchemeDefault
	switch name {
	case "light":
		scheme = adw.ColorSchemeForceLight
	case "dark":
		scheme = adw.ColorSchemeForceDark
	}
	adw.StyleManagerGetDefault().SetColorScheme(scheme)
}

// settings are for the app, not for a company. They work at once.
func (w *Window) settings() {
	now, err := w.Office.Setting("theme")
	if w.fail("Nie udało się odczytać ustawień", err) {
		return
	}
	g := adw.NewPreferencesGroup()
	g.SetTitle("Wygląd")
	g.Add(choice("Motyw", []string{"Jak w systemie", "Jasny", "Ciemny"}, max(0, slices.Index(themes, now)), func(i int) {
		setTheme(themes[i])
		w.fail("Nie udało się zapisać ustawień", w.Office.SaveSetting("theme", themes[i]))
	}))
	page := adw.NewPreferencesPage()
	page.Add(g)
	d := adw.NewPreferencesDialog()
	d.SetTitle("Ustawienia")
	d.Add(page)
	d.Present(w)
}
