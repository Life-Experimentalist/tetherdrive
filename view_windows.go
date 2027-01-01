package main

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// What the panel shows. Each page is a list of parts, made from plain data, so
// that it can be drawn without a window.

type theme struct {
	back, card, cardHover, edge, text, dim, accent, onAccent, field, track, good, warn, bad rgb
}

var (
	light = theme{
		back: 0xf3f3f3, card: 0xfdfdfd, cardHover: 0xf0f0f0, edge: 0xe2e2e2, text: 0x1b1b1b, dim: 0x5f5f5f,
		accent: 0x005fb8, onAccent: 0xffffff, field: 0xffffff, track: 0x8a8a8a, good: 0x0f7b0f, warn: 0x9d5d00, bad: 0xc42b1c,
	}
	dark = theme{
		back: 0x202020, card: 0x2b2b2b, cardHover: 0x353535, edge: 0x3b3b3b, text: 0xffffff, dim: 0xc3c3c3,
		accent: 0x60cdff, onAccent: 0x00233d, field: 0x1c1c1c, track: 0x9a9a9a, good: 0x6ccb5f, warn: 0xfce100, bad: 0xff99a4,
	}
)

type kind int

const (
	kText kind = iota
	kCard      // a background
	kStatus
	kButton
	kPrimary
	kIcon
	kTitle // a machine's name and state, which opens it
	kToggle
	kChip
	kField
)

func (k kind) clickable() bool { return k >= kButton && k <= kChip }

type part struct {
	id     string
	kind   kind
	b      box
	text   string // shown, or for icons and toggles read out by screen readers
	sub    string
	glyph  rune
	font   font
	on     bool
	state  int // for kStatus; stOff is a machine that is off
	danger bool
	faint  bool
	fixed  bool // does not scroll
	act    func()
}

const stOff = -1

// Glyphs that both icon fonts of Windows have.
const (
	gAdd      = '\uE710'
	gSettings = '\uE713'
	gBack     = '\uE72B'
	gClose    = '\uE711'
)

const (
	panelWidth = 372
	margin     = 16
	inner      = panelWidth - 2*margin
	headHeight = 56
)

// page collects the parts of one page from the top down.
type page struct {
	c     *canvas
	parts []part
	y     float64
	close func() // what the × does
}

func (p *page) add(x part) { p.parts = append(p.parts, x) }

// para adds wrapped text and moves down past it.
func (p *page) para(x, w float64, s string, f font, faint bool) {
	h := p.c.height(s, f, w)
	p.add(part{kind: kText, b: box{x, p.y, w, h}, text: s, font: f, faint: faint})
	p.y += h
}

func (p *page) head(title string, back func()) {
	x := float64(margin)
	if back != nil {
		p.add(part{id: "back", kind: kIcon, b: box{8, 12, 32, 32}, text: "Back", glyph: gBack, fixed: true, act: back})
		x = 48
	}
	p.add(part{kind: kText, b: box{x, 16, 240, 24}, text: title, font: fTitle, fixed: true})
	p.add(part{id: "close", kind: kIcon, b: box{panelWidth - 44, 12, 32, 32}, text: "Close", glyph: gClose, fixed: true, act: p.close})
	p.y = headHeight
}

// toggle adds a line with a switch at its end.
func (p *page) toggle(id, title, note string, on bool, act func()) {
	y := p.y
	p.add(part{kind: kText, b: box{margin, y + 2, inner - 56, 20}, text: title, font: fBody})
	p.y += 22
	if note != "" {
		p.para(margin, inner-56, note, fSmall, true)
	}
	p.add(part{id: id, kind: kToggle, b: box{panelWidth - margin - 40, y + 2, 40, 20}, text: title, on: on, act: act})
	p.y += 14
}

func (p *page) button(id, text string, k kind, x, w float64, act func()) {
	p.add(part{id: id, kind: k, b: box{x, p.y, w, 32}, text: text, font: fBody, act: act})
}

// row is one machine as the list shows it.
type row struct {
	m      Machine
	state  int
	line   string   // below the name
	notes  []string // what is wrong and what to do
	open   func()   // nil while the drive isn't there
	retry  func()
	edit   func()
	toggle func()
}

type listData struct {
	rows     []row
	problem  string // the settings file has a mistake
	note     string // such as a weak Wi-Fi
	failed   string // what could not be done
	add      func()
	settings func()
	file     func()

	pause                 pause
	disconnect, reconnect func()
	reconnectIn           func(time.Duration) // 0 for never by itself
}

func (p *page) list(d listData) {
	p.head("Tetherdrive", nil)
	if d.problem == "" {
		p.add(part{id: "add", kind: kIcon, b: box{panelWidth - 124, 12, 32, 32}, text: "Add a machine", glyph: gAdd, fixed: true, act: d.add})
	}
	p.add(part{id: "settings", kind: kIcon, b: box{panelWidth - 84, 12, 32, 32}, text: "Settings", glyph: gSettings, fixed: true, act: d.settings})

	if d.problem != "" {
		p.notice("The settings file has a mistake", d.problem, "Until it is corrected, nothing changes.")
		p.button("file", "Open the settings file", kPrimary, margin, inner, d.file)
		p.y += 44
	}
	if d.failed != "" {
		p.notice("That was not changed", d.failed)
	}
	if len(d.rows) == 0 && d.problem == "" {
		p.y += 24
		p.para(margin, inner, "No machines yet.", fStrong, false)
		p.y += 6
		p.para(margin, inner, "Add one to see a folder of it as a drive in Explorer. You need an SSH key that signs in to it without a password.", fBody, true)
		p.y += 16
		p.button("first", "Add a machine", kPrimary, margin, inner, d.add)
		p.y += 44
	}
	if d.pause.on {
		p.disconnected(d)
	}
	for _, r := range d.rows {
		p.machine(r)
	}
	if !d.pause.on && len(d.rows) > 0 {
		p.button("disconnect", "Disconnect all", kButton, margin, inner, d.disconnect)
		p.y += 40
	}
	if d.note != "" {
		p.para(margin+4, inner-8, d.note, fSmall, true)
		p.y += 8
	}
	p.y += 8
}

// disconnected is what the list shows after "Disconnect all".
func (p *page) disconnected(d listData) {
	p.para(margin+4, inner-8, "All drives are disconnected", fStrong, false)
	p.y += 6
	when := "They stay that way until you reconnect."
	if !d.pause.until.IsZero() {
		when = "They come back by themselves at " + d.pause.until.Local().Format("15:04") + "."
	}
	p.para(margin+4, inner-8, when, fSmall, true)
	p.y += 10
	p.button("reconnect", "Reconnect now", kPrimary, margin, inner, d.reconnect)
	p.y += 44
	p.para(margin+4, inner-8, "Or reconnect by itself after", fSmall, true)
	p.y += 8
	choices := []struct {
		text  string
		after time.Duration
	}{{"30 min", 30 * time.Minute}, {"1 hour", time.Hour}, {"3 hours", 3 * time.Hour}, {"Never", 0}}
	cell := float64(inner) / float64(len(choices))
	for i, c := range choices {
		p.add(part{
			id: "after " + c.text, kind: kChip, text: c.text, font: fSmall, on: c.after == 0 && d.pause.until.IsZero(),
			b:   box{margin + float64(i)*cell, p.y, cell - 4, 30},
			act: func() { d.reconnectIn(c.after) },
		})
	}
	p.y += 46
}

func (p *page) notice(title string, text ...string) {
	card := len(p.parts)
	p.add(part{kind: kCard})
	top := p.y
	p.y += 12
	p.add(part{kind: kStatus, b: box{margin + 14, p.y + 3, 14, 14}, state: stProblem})
	p.para(margin+38, inner-52, title, fStrong, false)
	for _, t := range text {
		p.y += 6
		p.para(margin+38, inner-52, t, fSmall, true)
	}
	p.y += 14
	p.parts[card].b = box{margin, top, inner, p.y - top}
	p.y += 8
}

func (p *page) machine(r row) {
	name := r.m.Name
	card := len(p.parts)
	p.add(part{kind: kCard})
	top := p.y
	p.add(part{kind: kStatus, b: box{margin + 14, top + 21, 14, 14}, state: r.state})
	p.add(part{id: "edit " + name, kind: kTitle, b: box{margin + 36, top + 8, inner - 100, 42}, text: name, sub: r.line, act: r.edit})
	p.add(part{id: "on " + name, kind: kToggle, b: box{margin + inner - 52, top + 19, 40, 20}, text: name + " on", on: !r.m.Off, act: r.toggle})
	p.y = top + 58
	for _, n := range r.notes {
		p.para(margin+38, inner-52, n, fSmall, true)
		p.y += 6
	}
	x := float64(margin + 38)
	if r.open != nil {
		p.button("open "+name, "Open "+r.m.DriveLetter+":", kButton, x, 92, r.open)
		x += 100
	}
	if r.retry != nil {
		p.button("retry "+name, "Try again", kButton, x, 92, r.retry)
		x += 100
	}
	if x > margin+38 {
		p.y += 40
	}
	p.y += 4
	p.parts[card].b = box{margin, top, inner, p.y - top}
	p.y += 8
}

type settingsData struct {
	auto                   bool
	agents                 []string
	version                string
	failed                 string
	back, toggleAuto, file func()
	logs, quit             func()
}

func (p *page) settings(d settingsData) {
	p.head("Settings", d.back)
	if d.failed != "" {
		p.notice("That was not changed", d.failed)
	}
	p.y += 4
	p.toggle("auto", "Start with Windows", "Connects your drives when you sign in.", d.auto, d.toggleAuto)
	for _, a := range d.agents {
		p.para(margin, inner, a, fSmall, true)
		p.y += 8
	}
	p.y += 4
	p.button("file", "Open the settings file", kButton, margin, inner, d.file)
	p.y += 40
	p.button("logs", "Open the log folder", kButton, margin, inner, d.logs)
	p.y += 40
	p.button("quit", "Quit Tetherdrive", kButton, margin, inner, d.quit)
	p.y += 48
	p.para(margin, inner, "Version "+d.version, fSmall, true)
	p.y += 14
}

// form holds what is typed on the page that adds or changes a machine.
type form struct {
	old    string // the machine's name before, empty for a new one
	base   Machine
	text   map[string]string
	letter string
	icon   string // "" is the usual one

	readOnly, agents, write bool
	failed                  string
}

const (
	fName, fHost, fOthers, fPort = "name", "host", "others", "port"
	fUser, fKey, fFolder         = "user", "key", "folder"
	fShared                      = "shared"
)

func newForm(m Machine, old string) *form {
	f := &form{old: old, base: m, letter: m.DriveLetter, icon: m.Icon, readOnly: m.ReadOnly, agents: m.Agents.Enabled, write: m.Agents.Write}
	port := ""
	if m.Port != 0 && m.Port != 22 {
		port = strconv.Itoa(m.Port)
	}
	f.text = map[string]string{
		fName: m.Name, fHost: m.Host, fOthers: strings.Join(m.OtherHosts, ", "), fPort: port,
		fUser: m.User, fKey: m.KeyFile, fFolder: m.Folder, fShared: shared(m),
	}
	return f
}

// shared is the agent folders as the form shows them.
func shared(m Machine) string { return strings.Join(m.Agents.Folders, "; ") }

// splitsAFolder says whether reading the edited list would cut a folder in two,
// which would open a folder to agents that was never listed.
func (f *form) splitsAFolder() bool {
	return f.text[fShared] != shared(f.base) &&
		slices.ContainsFunc(f.base.Agents.Folders, func(x string) bool { return strings.Contains(x, ";") })
}

func split(s, at string) (out []string) {
	for _, x := range strings.Split(s, at) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// machine gives what the form describes. Settings the form does not show are kept.
func (f *form) machine() Machine {
	m := f.base
	at := func(id string) string { return strings.TrimSpace(f.text[id]) }
	m.Name, m.Host, m.User, m.KeyFile, m.Folder = at(fName), at(fHost), at(fUser), at(fKey), at(fFolder)
	m.OtherHosts = split(strings.ReplaceAll(at(fOthers), " ", ","), ",")
	m.Port = 0
	if s := at(fPort); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			n = -1 // parseConfig says that it is out of range
		}
		m.Port = n
	}
	m.DriveLetter, m.ReadOnly, m.Icon = f.letter, f.readOnly, f.icon
	folders := f.base.Agents.Folders // kept as they are unless the text was changed
	if f.text[fShared] != shared(f.base) {
		folders = split(at(fShared), ";")
	}
	m.Agents = Agents{Enabled: f.agents, Folders: folders, Write: f.write}
	return m
}

type formData struct {
	f       *form
	letters []string
	back    func()
	save    func()
	remove  func()
	browse  func()
	pick    func(letter string)
	setIcon func(icon string)
	ownIcon func()
	flip    func(*bool)
}

func (p *page) field(id, label string, x, w float64, value string) {
	p.add(part{kind: kText, b: box{x, p.y, w, 18}, text: label, font: fSmall, faint: true})
	p.add(part{id: id, kind: kField, b: box{x, p.y + 20, w, 32}, text: value})
}

func (p *page) form(d formData) {
	f := d.f
	title := "Add a machine"
	if f.old != "" {
		title = f.old
	}
	p.head(title, d.back)
	if f.failed != "" {
		p.notice("That was not saved", f.failed)
	}
	full := func(id, label string) {
		p.field(id, label, margin, inner, f.text[id])
		p.y += 62
	}
	full(fName, "Name")
	p.field(fHost, "Address", margin, inner-84, f.text[fHost])
	p.field(fPort, "Port (22)", margin+inner-76, 76, f.text[fPort])
	p.y += 62
	full(fOthers, "Other addresses of it, with commas between")
	full(fUser, "User")
	p.field(fKey, "Key file (empty: SSH's own keys)", margin, inner-84, f.text[fKey])
	p.y += 20
	p.button("browse", "Browse", kButton, margin+inner-76, 76, d.browse)
	p.y += 42
	full(fFolder, "Folder on the machine (empty: /)")

	p.add(part{kind: kText, b: box{margin, p.y, inner, 18}, text: "Drive letter", font: fSmall, faint: true})
	p.y += 22
	const across, cell = 8, inner / 8.0
	choices := append([]string{""}, d.letters...)
	for i, l := range choices {
		text := l + ":"
		if l == "" {
			text = "None"
		}
		p.add(part{
			id: "letter " + l, kind: kChip, text: text, font: fSmall, on: l == f.letter,
			b:   box{margin + float64(i%across)*cell, p.y + float64(i/across)*34, cell - 4, 30},
			act: func() { d.pick(l) },
		})
	}
	p.y += float64((len(choices)+across-1)/across)*34 + 16

	if f.letter != "" {
		p.add(part{kind: kText, b: box{margin, p.y, inner, 18}, text: "Icon of the drive", font: fSmall, faint: true})
		p.y += 22
		own := !slices.Contains(iconNames, f.icon) && f.icon != ""
		for i, name := range append(slices.Clone(iconNames), "own") {
			on, act := name == f.icon || i == 0 && f.icon == "", func() { d.setIcon(name) }
			text := capital(name)
			if name == "own" {
				on, act, text = own, d.ownIcon, "Own..."
			}
			const wide = (inner + 4) / 5
			p.add(part{
				id: "icon " + name, kind: kChip, text: text, font: fSmall, on: on,
				b: box{margin + float64(i)*wide, p.y, wide - 4, 30}, act: act,
			})
		}
		p.y += 34 + 16
	}

	p.toggle("readonly", "Read only", "The server refuses every write.", f.readOnly, func() { d.flip(&f.readOnly) })
	p.toggle("agents", "AI agents may read", "Only the folders you list below.", f.agents, func() { d.flip(&f.agents) })
	if f.agents {
		full(fShared, "Folders for agents, with ; between")
		p.toggle("write", "AI agents may write", "Never on a read only machine.", f.write, func() { d.flip(&f.write) })
	}
	p.y += 4
	p.button("save", "Save", kPrimary, margin, inner, d.save)
	p.y += 40
	if f.old != "" {
		p.add(part{id: "remove", kind: kButton, b: box{margin, p.y, inner, 32}, text: "Remove this machine", font: fBody, danger: true, act: d.remove})
		p.y += 40
	}
	p.y += 8
}

type question struct {
	title, text, yes string
	do, cancel       func()
}

func (p *page) ask(q question) {
	p.head(q.title, q.cancel)
	p.y += 4
	for _, t := range strings.Split(q.text, "\n\n") {
		p.para(margin, inner, t, fBody, false)
		p.y += 10
	}
	p.y += 10
	const half = (inner - 8) / 2
	p.button("yes", q.yes, kPrimary, margin, half, q.do)
	p.button("no", "Cancel", kButton, margin+half+8, half, q.cancel)
	p.y += 48
}

// letterChoices gives the letters that may be picked in the form.
func letterChoices(c Config, m Machine, taken func(string) bool) (free []string) {
	for l := 'D'; l <= 'Z'; l++ {
		s := string(l)
		other := slices.ContainsFunc(c.Machines, func(x Machine) bool {
			return x.Name != m.Name && !x.Off && x.DriveLetter == s
		})
		if s == m.DriveLetter || !other && !taken(s) {
			free = append(free, s)
		}
	}
	return free
}

// look is what changes while a page is up.
type look struct {
	t            theme
	hover, focus string
	scroll       float64
	noEdits      bool // draw what the fields hold, for pictures
}

// place gives where a part is after scrolling.
func place(x part, scroll float64) box {
	if !x.fixed {
		x.b.y -= scroll
	}
	return x.b
}

func paint(c *canvas, parts []part, l look) {
	t := l.t
	c.fill(box{0, 0, float64(c.w) / c.scale, float64(c.h) / c.scale}, 0, t.back)
	draw := func(x part) {
		b := place(x, l.scroll)
		hover, focus := x.id != "" && x.id == l.hover, x.id != "" && x.id == l.focus
		switch x.kind {
		case kCard:
			c.fill(b, 8, t.card)
			c.stroke(b, 8, 1, t.edge)
		case kText:
			col := t.text
			if x.faint {
				col = t.dim
			}
			c.text(x.text, x.font, col, b, dtWordBreak)
		case kStatus:
			status(c, t, b, x.state)
		case kButton, kPrimary:
			back, fore := t.card, t.text
			if hover {
				back = t.cardHover
			}
			if x.danger {
				fore = t.bad
			}
			if x.kind == kPrimary {
				back, fore = t.accent, t.onAccent
				if hover {
					back = mix(t.accent, t.back, 0.12)
				}
			}
			c.fill(b, 5, back)
			if x.kind == kButton {
				c.stroke(b, 5, 1, t.edge)
			}
			c.text(x.text, x.font, fore, b, dtCenter|dtVCenter|dtSingle)
		case kIcon:
			if hover {
				c.fill(b, 5, t.cardHover)
			}
			c.text(string(x.glyph), fIcon, t.text, b, dtCenter|dtVCenter|dtSingle)
		case kTitle:
			if hover {
				c.fill(b, 5, t.cardHover)
			}
			c.text(x.text, fStrong, t.text, box{b.x + 4, b.y + 2, b.w - 8, 20}, dtSingle|dtEndEllipsis)
			c.text(x.sub, fSmall, t.dim, box{b.x + 4, b.y + 22, b.w - 8, 18}, dtSingle|dtEndEllipsis)
		case kToggle:
			knob := 6.0
			if hover {
				knob = 7
			}
			if x.on {
				c.fill(b, b.h/2, t.accent)
				c.fill(box{b.x + b.w - 10 - knob, b.y + 10 - knob, 2 * knob, 2 * knob}, knob, t.onAccent)
			} else {
				c.stroke(b, b.h/2, 1.5, t.track)
				c.fill(box{b.x + 10 - knob, b.y + 10 - knob, 2 * knob, 2 * knob}, knob, t.track)
			}
		case kChip:
			back, fore := t.card, t.text
			if hover {
				back = t.cardHover
			}
			if x.on {
				back, fore = t.accent, t.onAccent
			}
			c.fill(b, 5, back)
			c.stroke(b, 5, 1, t.edge)
			c.text(x.text, x.font, fore, b, dtCenter|dtVCenter|dtSingle)
		case kField:
			c.fill(b, 5, t.field)
			c.stroke(b, 5, 1, t.edge)
			under := t.track
			if focus {
				under = t.accent
			}
			c.line(b.x+4, b.y+b.h-1, b.x+b.w-4, b.y+b.h-1, 1.5, under)
			if l.noEdits || x.on { // no control is over it
				c.text(x.text, fBody, t.text, box{b.x + 10, b.y, b.w - 20, b.h}, dtVCenter|dtSingle|dtEndEllipsis)
			}
		}
		if focus && x.kind.clickable() {
			r := 5.0
			if x.kind == kToggle {
				r = b.h/2 + 3
			}
			c.stroke(box{b.x - 2, b.y - 2, b.w + 4, b.h + 4}, r, 2, t.text)
		}
	}
	for _, x := range parts {
		if !x.fixed {
			draw(x)
		}
	}
	c.fill(box{0, 0, panelWidth, headHeight - 4}, 0, t.back) // the head covers what scrolls under it
	for _, x := range parts {
		if x.fixed {
			draw(x)
		}
	}
}

func mix(a, b rgb, part float64) (out rgb) {
	for s := 0; s < 24; s += 8 {
		v := float64(a>>s&0xff)*(1-part) + float64(b>>s&0xff)*part
		out |= rgb(v+0.5) << s
	}
	return out
}

// status marks a state by its shape as well as its colour.
func status(c *canvas, t theme, b box, state int) {
	cx, cy := b.x+b.w/2, b.y+b.h/2
	switch state {
	case stConnected:
		c.fill(b, b.w/2, t.good)
		c.line(cx-3, cy, cx-1, cy+2.4, 1.6, t.card)
		c.line(cx-1, cy+2.4, cx+3.4, cy-2.4, 1.6, t.card)
	case stProblem:
		c.fill(b, b.w/2, t.bad)
		c.line(cx, cy-3.2, cx, cy+0.6, 1.8, t.card)
		c.line(cx, cy+3.4, cx, cy+3.4, 2, t.card)
	case stOff:
		c.stroke(b, b.w/2, 1.6, t.track)
	default: // on its way, or not answering
		c.fill(b, b.w/2, t.warn)
		for _, dx := range []float64{-3.4, 0, 3.4} {
			c.line(cx+dx, cy, cx+dx, cy, 2.2, t.card)
		}
	}
}
