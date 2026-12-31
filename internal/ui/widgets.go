package ui

import (
	"context"
	"errors"
	"html"
	"os"
	"runtime"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func button(label string, f func(), classes ...string) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.SetVAlign(gtk.AlignCenter)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	if f != nil { // else the caller connects it
		b.ConnectClicked(f)
	}
	return b
}

func iconButton(icon, tip string, f func()) *gtk.Button {
	b := gtk.NewButtonFromIconName(icon)
	b.SetTooltipText(tip)
	b.SetVAlign(gtk.AlignCenter)
	b.AddCSSClass("flat")
	if f != nil { // else the caller connects it
		b.ConnectClicked(f)
	}
	return b
}

func row(title, subtitle string) *adw.ActionRow {
	r := adw.NewActionRow()
	r.SetUseMarkup(false)
	r.SetTitle(title)
	r.SetSubtitle(subtitle)
	return r
}

// property is a row with a value under a small name: the value is what matters.
func property(name, value string) *adw.ActionRow {
	r := row(name, value)
	r.AddCSSClass("property")
	r.SetSubtitleSelectable(true)
	return r
}

// link is a row to click.
func link(title, subtitle string, f func()) *adw.ActionRow {
	r := row(title, subtitle)
	r.SetActivatable(true)
	r.ConnectActivated(f)
	r.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic"))
	return r
}

func group(title string) *adw.PreferencesGroup {
	g := adw.NewPreferencesGroup()
	g.SetTitle(html.EscapeString(title))
	return g
}

func entry(title, text string, f func(string)) *adw.EntryRow {
	e := adw.NewEntryRow()
	e.SetUseMarkup(false)
	e.SetTitle(title)
	e.SetText(text)
	e.ConnectChanged(func() { f(strings.TrimSpace(e.Text())) })
	return e
}

func toggle(title, subtitle string, on bool, f func(bool)) *adw.SwitchRow {
	s := adw.NewSwitchRow()
	s.SetUseMarkup(false)
	s.SetTitle(title)
	s.SetSubtitle(subtitle)
	s.SetActive(on)
	s.NotifyProperty("active", func() { f(s.Active()) })
	return s
}

func choice(title string, labels []string, selected int, f func(int)) *adw.ComboRow {
	c := adw.NewComboRow()
	c.SetTitle(title)
	c.SetModel(gtk.NewStringList(labels))
	c.SetSelected(uint(max(selected, 0)))
	c.NotifyProperty("selected", func() { f(int(c.Selected())) })
	return c
}

func spin(title string, low, high, value int, f func(int)) *adw.SpinRow {
	s := adw.NewSpinRowWithRange(float64(low), float64(high), 1)
	s.SetTitle(title)
	s.SetValue(float64(value))
	s.NotifyProperty("value", func() { f(int(s.Value())) })
	return s
}

// wide is for pages: they fill the window, except on a very large screen.
const wide = 1800

// column puts groups under each other, up to a width.
func column(width int, children ...gtk.Widgetter) *gtk.ScrolledWindow {
	box := gtk.NewBox(gtk.OrientationVertical, 24)
	for _, c := range children {
		box.Append(c)
	}
	clamp := adw.NewClamp()
	clamp.SetMaximumSize(width)
	clamp.SetTighteningThreshold(width) // all of the width until then
	clamp.SetChild(box)
	clamp.SetMarginTop(18)
	clamp.SetMarginBottom(40) // the end of the page stays clear of the brand
	clamp.SetMarginStart(12)
	clamp.SetMarginEnd(12)
	s := gtk.NewScrolledWindow()
	s.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	s.SetVExpand(true)
	s.SetChild(clamp)
	return s
}

func textOf(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Przekroczono czas oczekiwania. " + err.Error()
	}
	return err.Error()
}

func (w *Window) toast(text string) { w.toastUndo(text, nil) }

// toastUndo shows a text, with a button to take back what it says if there is an undo. It
// replaces the last one, so the button is always for the last change.
func (w *Window) toastUndo(text string, undo func()) {
	w.dropToast()
	t := adw.NewToast(html.EscapeString(text))
	if undo != nil {
		t.SetButtonLabel("Cofnij")
		t.SetTimeout(10)
		t.ConnectButtonClicked(undo)
	}
	t.ConnectDismissed(func() {
		if w.last == t {
			w.last = nil
		}
	})
	w.last = t
	w.toasts.AddToast(t)
	// A closing dialog can leave the focus on the toast, which then never goes away.
	glib.TimeoutAdd(500, func() {
		if f := w.Focus(); f != nil && gtk.BaseWidget(f).IsAncestor(w.toasts) && !gtk.BaseWidget(f).IsAncestor(w.nav) {
			w.nav.ChildFocus(gtk.DirTabForward)
		}
	})
}

func (w *Window) dropToast() {
	if t := w.last; t != nil {
		w.last = nil
		t.Dismiss()
	}
}

// do changes something that can be undone, and offers that.
func (w *Window) do(label string, f func() error) error {
	err := w.Office.Record(label, f)
	if err == nil {
		w.toastUndo(label, w.undo)
	}
	w.showUndo()
	return err
}

// undo takes back the last change outside of the editor.
func (w *Window) undo() {
	if len(w.dialogs) > 0 || w.Office.Last() == "" {
		return
	}
	w.nav.PopToTag("home") // an open page may show what goes away
	label, err := w.Office.Undo()
	w.reload()
	w.showUndo()
	if !w.fail("Nie udało się cofnąć: "+label, err) {
		w.toast("Cofnięto: " + label)
	}
}

func (w *Window) showUndo() {
	last := w.Office.Last()
	w.back.SetSensitive(last != "")
	w.back.SetTooltipText(strings.TrimSuffix("Cofnij ("+undoKey+"): "+last, ": "))
}

// The Command key of a Mac is Meta in GTK.
var undoKey, commandMask = "Ctrl+Z", gdk.ControlMask

func init() {
	if runtime.GOOS == "darwin" {
		undoKey, commandMask = "⌘Z", gdk.MetaMask
	}
}

// onUndoKey does f on Ctrl+Z (or ⌘Z) inside the widget. First is for doing it before a text field
// undoes its own typing.
func onUndoKey(x gtk.Widgetter, first bool, f func()) {
	keys := gtk.NewEventControllerKey()
	if first {
		keys.SetPropagationPhase(gtk.PhaseCapture)
	}
	keys.ConnectKeyPressed(func(key, _ uint, state gdk.ModifierType) bool {
		if state&commandMask == 0 || state&gdk.ShiftMask != 0 || key != gdk.KEY_z && key != gdk.KEY_Z {
			return false
		}
		f()
		return true
	})
	gtk.BaseWidget(x).AddController(keys)
}

// fail shows an error, unless there is none. It returns if there was one.
func (w *Window) fail(title string, err error) bool {
	if err == nil {
		return false
	}
	d := adw.NewAlertDialog(title, textOf(err))
	d.AddResponse("ok", "OK")
	d.Present(w.over())
	return true
}

// ask is only for what is too big to do at once, or can't be undone. Its button is always red.
func (w *Window) ask(title, text, action string, extra gtk.Widgetter, f func()) {
	d := adw.NewAlertDialog(title, text)
	if extra != nil {
		d.SetExtraChild(extra)
	}
	d.AddResponse("no", "Anuluj")
	d.AddResponse("yes", action)
	d.SetResponseAppearance("yes", adw.ResponseDestructive)
	d.SetCloseResponse("no")
	d.ConnectResponse(func(r string) {
		if r == "yes" {
			f()
		}
	})
	d.Present(w.over())
}

// busy does work in the background behind a dialog that can't be closed.
func (w *Window) busy(text string, work func() error, done func(error)) {
	w.progress(text, nil, func(func(string)) error { return work() }, done)
}

// progress is busy with a text that changes, and a button to stop if there is a cancel.
func (w *Window) progress(text string, cancel func(), work func(say func(string)) error, done func(error)) {
	box := gtk.NewBox(gtk.OrientationVertical, 18)
	box.SetMarginTop(36)
	box.SetMarginBottom(36)
	box.SetMarginStart(36)
	box.SetMarginEnd(36)
	s := adw.NewSpinner()
	s.SetSizeRequest(48, 48)
	box.Append(s)
	label := gtk.NewLabel(text)
	box.Append(label)
	if cancel != nil {
		box.Append(button("Przerwij", cancel, "pill"))
	}
	d := adw.NewDialog()
	d.SetCanClose(false)
	d.SetChild(box)
	d.Present(w.over())
	go func() {
		err := work(func(s string) { glib.IdleAdd(func() { label.SetText(s) }) })
		glib.IdleAdd(func() {
			d.ForceClose()
			done(err)
		})
	}()
}

// form is a dialog with groups and a button that saves.
func (w *Window) form(title, action string, save func() error, groups ...gtk.Widgetter) *adw.Dialog {
	return w.kept(title, action, nil, save, groups...)
}

// kept is a form with a backup of what it changes. Closing it with changes asks about them.
func (w *Window) kept(title, action string, b *backup, save func() error, groups ...gtk.Widgetter) *adw.Dialog {
	d := adw.NewDialog()
	d.SetTitle(title)
	d.SetContentWidth(720)
	d.SetContentHeight(680)
	head := adw.NewHeaderBar()
	head.SetShowEndTitleButtons(false)
	closeLabel := "Anuluj"
	if save == nil { // only to read
		closeLabel = "Zamknij"
	}
	head.PackStart(button(closeLabel, func() { d.Close() }))
	saves := func() bool {
		err := save()
		ok := err != errStay && !w.fail("Popraw dane", err)
		if ok && b != nil {
			b.drop()
		}
		return ok
	}
	if save != nil {
		head.PackEnd(button(action, func() {
			if saves() {
				d.Close()
			}
		}, "suggested-action"))
	}
	if b != nil {
		b.settle()
		glib.IdleAdd(b.settle) // and after the fields have set themselves up
		d.SetCanClose(false)
		d.ConnectCloseAttempt(func() {
			if !b.changed() {
				b.drop()
				d.ForceClose()
				return
			}
			w.askToSave("Zmiany w formularzu „"+title+"” nie są zapisane.", saves, func() { b.drop(); d.ForceClose() })
		})
	}
	view := adw.NewToolbarView()
	view.AddTopBar(head)
	view.SetContent(column(680, groups...))
	d.SetChild(view)
	w.dialogs = append(w.dialogs, d)
	d.ConnectClosed(func() {
		if b != nil {
			b.stop() // closed with the app: the copy stays
		}
		for i, x := range w.dialogs {
			if x == d {
				w.dialogs = append(w.dialogs[:i], w.dialogs[i+1:]...)
				break
			}
		}
	})
	d.Present(w)
	return d
}

// over is where a new dialog goes: on the top one, or on the window.
func (w *Window) over() gtk.Widgetter {
	if n := len(w.dialogs); n > 0 {
		return w.dialogs[n-1]
	}
	return w
}

func (w *Window) saveFile(name string, data []byte) {
	d := gtk.NewFileDialog()
	d.SetInitialName(strings.NewReplacer("/", "-", "\\", "-").Replace(name))
	d.Save(context.Background(), &w.ApplicationWindow.Window, func(res gio.AsyncResulter) {
		f, err := d.SaveFinish(res)
		if err != nil || f == nil { // closed
			return
		}
		if !w.fail("Nie udało się zapisać pliku", os.WriteFile(f.Path(), data, 0o644)) {
			w.toast("Zapisano " + f.Path())
		}
	})
}

func (w *Window) readFile(title string, f func(name string, data []byte)) {
	d := gtk.NewFileDialog()
	d.SetTitle(title)
	d.Open(context.Background(), &w.ApplicationWindow.Window, func(res gio.AsyncResulter) {
		file, err := d.OpenFinish(res)
		if err != nil || file == nil {
			return
		}
		data, err := os.ReadFile(file.Path())
		if !w.fail("Nie udało się otworzyć pliku", err) {
			f(file.Path(), data)
		}
	})
}

func style() {
	p := gtk.NewCSSProvider()
	p.LoadFromString(`.brand { margin: 0 10px 8px 0; -gtk-icon-filter: opacity(0.55); }
.brand:hover { -gtk-icon-filter: none; }
popover.says > contents { padding: 6px 12px; border-radius: 14px; }
row.archive > box > list > row { opacity: 0.8; }
dialog.alert button.destructive, dialog.alert button.destructive-action { color: var(--destructive-color); }
menubutton.product > button { font-weight: normal; padding: 7px 9px; }
popover.products > contents { padding: 8px; }
box.stat { padding: 14px 16px; }
box.chart { padding: 14px 16px 10px 12px; }
box.key-now { min-width: 12px; min-height: 12px; border-radius: 3px; background: var(--accent-bg-color); }
box.key-before { min-width: 8px; min-height: 8px; border-radius: 99px; background: alpha(currentColor, 0.6); margin: 0 2px; }
popover.chart-tip > contents { padding: 10px 12px; }
image.ksef { color: alpha(currentColor, 0.4); }
image.ksef.connected { color: @success_color; }
image.ksef.connected.test { color: @warning_color; }
label.badge { font-size: 0.8em; font-weight: bold; padding: 1px 8px; border-radius: 99px; color: alpha(currentColor, 0.6); background: alpha(currentColor, 0.1); }
label.badge.red { color: @error_color; background: alpha(@error_color, 0.15); }
label.badge.orange { color: #e66100; background: alpha(#e66100, 0.15); }
label.badge.yellow { color: #b88a00; background: alpha(#e5a50a, 0.2); }
.paid { opacity: 0.55; }
columnview.table { background: none; }
columnview.table > listview > row > cell { padding: 8px 10px; }
columnview.table > header > button { padding: 6px 10px; }
columnview.table label.main, list.big > row label.title { font-size: 1.1em; }
image.ksef.refused { color: @error_color; }
box.tabs > button { padding: 4px 14px; }
label.planned { font-style: italic; opacity: 0.6; }
popover.dates > contents { padding: 12px; }
popover.dates calendar { border: none; background: none; }
popover.dates calendar > grid > label.day-number.other-month { color: transparent; }
popover.dates calendar.none > grid > label.day-number:selected { background: none; color: inherit; }
label.tag { font-size: smaller; padding: 3px 10px; border-radius: 99px; background: alpha(var(--accent-bg-color), 0.15); color: var(--accent-color); }`)
	gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), p, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
}
