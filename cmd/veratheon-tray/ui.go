package main

import (
	"runtime"
	"sync"

	"fyne.io/systray"
)

var slotKeys = [4][]string{
	{"state", "session0", "session1", "session2", "session3", "session4", "session5", "session6", "session7", "more"},
	{"open", "server"},
	{"address", "copy", "reach", "why", "next", "copycmd", "link", "start", "restart", "nocommand"},
	{"notify", "login", "version", "quit"},
}

var checkKeys = map[string]bool{"notify": true, "login": true}

type slot struct {
	item  *systray.MenuItem
	shown bool
	last  Item
	fresh bool
}

type trayUI struct {
	mu      sync.Mutex
	slots   map[string]*slot
	current map[string]Item
	icon    string
	title   string
	tooltip string
}

func (u *trayUI) build(onClick func(Item)) {
	u.slots = map[string]*slot{}
	u.current = map[string]Item{}
	for gi, group := range slotKeys {
		if gi > 0 {
			systray.AddSeparator()
		}
		for _, key := range group {
			var mi *systray.MenuItem
			if checkKeys[key] {
				mi = systray.AddMenuItemCheckbox(key, "", false)
			} else {
				mi = systray.AddMenuItem(key, "")
			}
			mi.Hide()
			u.slots[key] = &slot{item: mi, fresh: true}
			go func(key string, mi *systray.MenuItem) {
				for range mi.ClickedCh {
					u.mu.Lock()
					it, ok := u.current[key]
					u.mu.Unlock()
					if ok && it.Enabled {
						onClick(it)
					}
				}
			}(key, mi)
		}
	}
}

func (u *trayUI) reapplyIconTooltip() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.icon != "" {
		tpl, reg := iconBytes(runtime.GOOS, u.icon)
		if tpl != nil {
			systray.SetTemplateIcon(tpl, reg)
		} else {
			systray.SetIcon(reg)
		}
	}
	if u.tooltip != "" {
		systray.SetTooltip(u.tooltip)
	}
}

func (u *trayUI) apply(m Model) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if m.Icon != u.icon {
		u.icon = m.Icon
		tpl, reg := iconBytes(runtime.GOOS, m.Icon)
		if tpl != nil {
			systray.SetTemplateIcon(tpl, reg)
		} else {
			systray.SetIcon(reg)
		}
	}
	if runtime.GOOS == "darwin" && m.Title != u.title {
		u.title = m.Title
		systray.SetTitle(m.Title)
	}
	if m.Tooltip != u.tooltip {
		u.tooltip = m.Tooltip
		systray.SetTooltip(m.Tooltip)
	}
	want := map[string]Item{}
	for _, g := range m.Groups {
		for _, it := range g {
			want[it.Key] = it
		}
	}
	u.current = want
	for key, s := range u.slots {
		it, ok := want[key]
		if !ok {
			if s.shown {
				s.item.Hide()
				s.shown = false
			}
			continue
		}
		if s.fresh || it.Label != s.last.Label {
			s.item.SetTitle(it.Label)
		}
		if s.fresh || it.Tip != s.last.Tip {
			s.item.SetTooltip(it.Tip)
		}
		if s.fresh || it.Enabled != s.last.Enabled {
			if it.Enabled {
				s.item.Enable()
			} else {
				s.item.Disable()
			}
		}
		if it.Check && (s.fresh || it.Checked != s.last.Checked) {
			if it.Checked {
				s.item.Check()
			} else {
				s.item.Uncheck()
			}
		}
		if !s.shown {
			s.item.Show()
			s.shown = true
		}
		s.last, s.fresh = it, false
	}
}
