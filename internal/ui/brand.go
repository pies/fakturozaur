package ui

import (
	_ "embed"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

//go:embed ninozaur.png
var ninozaur []byte

// branded puts the Ninozaur in the bottom right corner of a page. After a moment under the
// pointer it says something, and a click opens its website.
func (w *Window) branded(page gtk.Widgetter) gtk.Widgetter {
	logo := gtk.NewImage()
	logo.AddCSSClass("brand")
	logo.SetHAlign(gtk.AlignEnd)
	logo.SetVAlign(gtk.AlignEnd)
	if t, err := gdk.NewTextureFromBytes(glib.NewBytesWithGo(ninozaur)); err == nil {
		logo.SetFromPaintable(t)
	}
	logo.SetPixelSize(20)

	bubble := gtk.NewPopover()
	bubble.AddCSSClass("says")
	words := gtk.NewLabel("")
	words.SetMarkup(`<span foreground="#e01b24">♥</span> Ninkę`)
	bubble.SetChild(words)
	bubble.SetPosition(gtk.PosTop)
	bubble.SetAutohide(false) // it doesn't take the keyboard
	bubble.SetCanTarget(false)
	bubble.SetParent(logo)

	var wait glib.SourceHandle
	stop := func() {
		if wait != 0 {
			glib.SourceRemove(wait)
			wait = 0
		}
	}
	over := gtk.NewEventControllerMotion()
	over.ConnectEnter(func(_, _ float64) {
		stop()
		wait = glib.TimeoutAdd(1500, func() bool {
			wait = 0
			bubble.Popup()
			return false
		})
	})
	over.ConnectLeave(func() {
		stop()
		bubble.Popdown()
	})
	logo.AddController(over)
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(int, float64, float64) { w.launch("https://ninozaur.com") })
	logo.AddController(click)
	logo.SetCursorFromName("pointer")

	o := gtk.NewOverlay()
	o.SetChild(page)
	o.AddOverlay(logo)
	return o
}
