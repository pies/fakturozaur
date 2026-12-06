package ui

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"faktury/internal/invoice"
)

// A backup keeps a copy of what a form or the editor changes, while it changes. The copy is
// apart from what is saved, which changes only when the user says so. After a crash, or when
// the app was closed, the next start opens the form again with it.
type backup struct {
	w        *Window
	key      string
	value    func() any // what is edited now
	start    string     // as it is saved
	last     string     // as it was kept
	timer    glib.SourceHandle
	done     bool
	restored bool // from an older copy
}

// keep starts a backup. If an older one is there, put gets it, to edit it again.
func (w *Window) keep(key string, value func() any, put func([]byte) error) *backup {
	b := &backup{w: w, key: key, value: value}
	b.start = b.now()
	b.last = b.start
	all, err := w.Office.Unsaved()
	if old := all[key]; err == nil && old != "" && old != b.start && put([]byte(old)) == nil {
		b.last = old
		b.restored = true
		w.toast("Przywrócono niezapisane zmiany")
	}
	b.timer = glib.TimeoutAdd(700, func() bool { b.check(); return true })
	return b
}

func (b *backup) now() string {
	j, _ := json.Marshal(b.value())
	return string(j)
}

// settle takes what is edited as the start, once the form shows it: its fields may tidy what
// they show (a price, a rate), which is not a change.
func (b *backup) settle() {
	if !b.restored && !b.done {
		b.start = b.now()
		b.last = b.start
	}
}

// changed is whether what is edited differs from what is saved.
func (b *backup) changed() bool {
	return !b.done && b.now() != b.start
}

// check keeps the copy up to date.
func (b *backup) check() {
	if b.done {
		return
	}
	now := b.now()
	if now == b.last {
		return
	}
	b.last = now
	if now == b.start {
		now = "" // nothing to keep
	}
	b.w.Office.KeepUnsaved(b.key, now) // at worst, there is no copy
}

// saved says that the copy is not needed, also when the changes are dropped.
func (b *backup) saved(start string) {
	b.start = start
	b.last = start
	b.w.Office.KeepUnsaved(b.key, "")
}

// drop ends the backup and its copy.
func (b *backup) drop() {
	if b.done {
		return
	}
	b.done = true
	glib.SourceRemove(b.timer)
	b.w.Office.KeepUnsaved(b.key, "")
}

// stop ends the backup, but leaves the copy.
func (b *backup) stop() {
	if !b.done {
		b.check()
		b.done = true
		glib.SourceRemove(b.timer)
	}
}

// askToSave asks what to do with the changes, then saves or drops them and goes.
func (w *Window) askToSave(text string, save func() bool, goes func()) {
	d := adw.NewAlertDialog("Zapisać zmiany?", text)
	d.AddResponse("ignore", "Pomiń") // closing it, with Esc, is to go on editing
	d.AddResponse("save", "Zapisz")
	d.SetResponseAppearance("ignore", adw.ResponseDestructive)
	d.SetResponseAppearance("save", adw.ResponseSuggested)
	d.SetDefaultResponse("save")
	d.SetCloseResponse("cancel")
	d.ConnectResponse(func(r string) {
		if r == "ignore" || r == "save" && save() {
			goes()
		}
	})
	d.Present(w.over())
}

// key of a thing in the backups: its kind and its id, or "new".
func key(kind string, id int64) string {
	if id == 0 {
		return kind + ":new"
	}
	return kind + ":" + strconv.FormatInt(id, 10)
}

// restore opens again what was edited when the app ended.
func (w *Window) restore() {
	all, err := w.Office.Unsaved()
	if err != nil || len(all) == 0 {
		return
	}
	for k := range all {
		kind, id, _ := strings.Cut(k, ":")
		n, _ := strconv.ParseInt(id, 10, 64)
		drop := func() { w.Office.KeepUnsaved(k, "") }
		switch kind {
		case "draft": // draft:12 or draft:new:3, with the company
			if c, ok := strings.CutPrefix(id, "new:"); ok {
				n, _ = strconv.ParseInt(c, 10, 64)
				i := w.companyIndex(n)
				if i < 0 || w.companies[i].Hidden {
					drop()
					continue
				}
				w.setCompany(w.companies[i])
				w.edit(w.blank(), nil)
				continue
			}
			inv, err := w.Office.Invoice(n)
			if err != nil || inv.Status != invoice.Draft {
				drop()
				continue
			}
			if i := w.companyIndex(inv.CompanyID); i >= 0 && !w.companies[i].Hidden {
				w.setCompany(w.companies[i])
			}
			w.edit(inv, nil)
		}
	}
	for k := range all { // forms go over the editor
		kind, id, _ := strings.Cut(k, ":")
		n, _ := strconv.ParseInt(id, 10, 64)
		switch kind {
		case "client":
			c := &invoice.Client{IDKind: invoice.IDNIP, Country: "PL", Language: "pl"}
			if n != 0 {
				if c = w.client(n); c == nil {
					w.Office.KeepUnsaved(k, "")
					continue
				}
			}
			w.editClient(c, nil)
		case "product":
			if w.company == nil {
				continue
			}
			p := w.blankProduct(nil)
			if n != 0 {
				if p = w.product(n); p == nil {
					w.Office.KeepUnsaved(k, "")
					continue
				}
			}
			w.editProduct(p, nil)
		case "company":
			var c *invoice.Company
			if n != 0 {
				if i := w.companyIndex(n); i >= 0 {
					c = w.companies[i]
				} else {
					w.Office.KeepUnsaved(k, "")
					continue
				}
			}
			w.editCompany(c)
		}
	}
}

func (w *Window) companyIndex(id int64) int {
	for i, c := range w.companies {
		if c.ID == id {
			return i
		}
	}
	return -1
}

func (w *Window) client(id int64) *invoice.Client {
	all, _ := w.Office.Clients()
	for _, c := range all {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (w *Window) product(id int64) *invoice.Product {
	all, _ := w.Office.Products()
	for _, p := range all {
		if p.ID == id {
			return p
		}
	}
	return nil
}
