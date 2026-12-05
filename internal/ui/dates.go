package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// dateRow picks a day from three months, this one in the middle. With none, it shows empty.
func dateRow(title, empty string, now time.Time, value string, set func(string)) *adw.ActionRow {
	r := adw.NewActionRow()
	r.SetTitle(title)
	r.AddCSSClass("property")
	wipe := iconButton("edit-wipe-symbolic", "Wyczyść: "+strings.ToLower(empty), nil)
	wipe.SetVAlign(gtk.AlignCenter)
	wipe.AddCSSClass("flat")
	pop := gtk.NewPopover()
	pop.AddCSSClass("dates")
	pick := gtk.NewMenuButton()
	pick.SetIconName("x-office-calendar-symbolic")
	pick.SetTooltipText("Wybierz dzień")
	pick.SetVAlign(gtk.AlignCenter)
	pick.AddCSSClass("flat")
	pick.SetPopover(pop)
	r.AddSuffix(wipe)
	r.AddSuffix(pick)
	r.SetActivatableWidget(pick)
	show := func() {
		day, err := time.Parse(time.DateOnly, value)
		wipe.SetVisible(value != "")
		switch {
		case value == "":
			r.SetSubtitle(empty)
		case err != nil:
			r.SetSubtitle(value)
		default:
			r.SetSubtitle(strconv.Itoa(day.Day()) + " " + monthsOf[day.Month()-1] + " " + strconv.Itoa(day.Year()))
		}
	}
	show()
	choose := func(s string) {
		value = s
		show()
		set(s)
	}
	wipe.ConnectClicked(func() { choose("") })
	pop.ConnectShow(func() {
		pop.SetChild(months(now, value, func(s string) {
			pop.Popdown()
			choose(s)
		}))
	})
	return r
}

// months are the calendars of the month before now, of now and of the one after.
func months(now time.Time, value string, picked func(string)) *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 18)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	chosen, _ := time.ParseInLocation(time.DateOnly, value, time.Local)
	for i := -1; i <= 1; i++ {
		m := first.AddDate(0, i, 0)
		col := gtk.NewBox(gtk.OrientationVertical, 6)
		name := monthNames[m.Month()-1]
		head := gtk.NewLabel(strings.ToUpper(name[:1]) + name[1:] + " " + strconv.Itoa(m.Year()))
		head.AddCSSClass("heading")
		col.Append(head)
		c := gtk.NewCalendar()
		c.SetShowHeading(false)
		day := m
		if chosen.Year() == m.Year() && chosen.Month() == m.Month() {
			day = chosen
		} else {
			c.AddCSSClass("none") // a calendar always has a day; this one doesn't show it
		}
		c.SelectDay(glib.NewDateTimeLocal(day.Year(), int(day.Month()), day.Day(), 0, 0, 0))
		c.ConnectDaySelected(func() {
			d := c.Date()
			picked(time.Date(d.Year(), time.Month(d.Month()), d.DayOfMonth(), 0, 0, 0, 0, time.Local).Format(time.DateOnly))
		})
		col.Append(c)
		box.Append(col)
	}
	return box
}
