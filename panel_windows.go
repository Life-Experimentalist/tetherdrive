package main

import (
	"reflect"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The panel is the window by the clock. It draws itself. The things in it that
// can be pressed or typed into are Windows controls, so that the keyboard and
// screen readers work with them. Only the thread of the message loop may use it,
// and it exists only while it is open.

var (
	shcore   = windows.NewLazySystemDLL("shcore.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")

	pGetDpiForMonitor    = shcore.NewProc("GetDpiForMonitor")
	pDwmSetAttribute     = dwmapi.NewProc("DwmSetWindowAttribute")
	pGetOpenFileName     = comdlg32.NewProc("GetOpenFileNameW")
	pSetDpiAwareness     = user32.NewProc("SetProcessDpiAwarenessContext")
	pMonitorFromPoint    = user32.NewProc("MonitorFromPoint")
	pGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pSetWindowText       = user32.NewProc("SetWindowTextW")
	pGetWindowText       = user32.NewProc("GetWindowTextW")
	pSetFocus            = user32.NewProc("SetFocus")
	pGetFocus            = user32.NewProc("GetFocus")
	pInvalidateRect      = user32.NewProc("InvalidateRect")
	pBeginPaint          = user32.NewProc("BeginPaint")
	pEndPaint            = user32.NewProc("EndPaint")
	pSendMessage         = user32.NewProc("SendMessageW")
	pSetTimer            = user32.NewProc("SetTimer")
	pGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	pGetWindowRect       = user32.NewProc("GetWindowRect")
	pSetWindowLongPtr    = user32.NewProc("SetWindowLongPtrW")
	pCallWindowProc      = user32.NewProc("CallWindowProcW")
	pTrackMouseEvent     = user32.NewProc("TrackMouseEvent")
	pIsDialogMessage     = user32.NewProc("IsDialogMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pLoadCursor          = user32.NewProc("LoadCursorW")
	pBitBlt              = gdi32.NewProc("BitBlt")
	pSetBkColor          = gdi32.NewProc("SetBkColor")
	pCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	pRtlMoveMemory       = windows.NewLazySystemDLL("kernel32.dll").NewProc("RtlMoveMemory")
	errNoPanelWindow     = "Tetherdrive could not open its window."
	panelClass, editText = "TetherdrivePanel", 4096
)

const (
	wmActivate, wmSetFocus, wmKillFocus, wmPaint, wmEraseBkgnd = 0x6, 0x7, 0x8, 0xf, 0x14
	wmDrawItem, wmSetFont, wmKeyDown, wmCommand                = 0x2b, 0x30, 0x100, 0x111
	wmCtlColorEdit, wmMouseMove, wmLButtonDown, wmMouseWheel   = 0x133, 0x200, 0x201, 0x20a
	wmMouseLeave, wmDpiChanged                                 = 0x2a3, 0x2e0
)

type pageID int

const (
	onList pageID = iota
	onSettings
	onForm
	onAsk
)

type control struct {
	wnd, proc uintptr // proc is the control's own, which ours hands on to
	at        rect
	label     string
	act       func()
}

type panel struct {
	t *tray

	// Kept while the panel is closed, so a half filled form is still there.
	page pageID
	form *form

	ask    question
	failed string // what could not be done
	wifi   string

	wnd                     uintptr
	c                       *canvas
	brush                   uintptr
	th                      theme
	anchor                  point
	parts                   []part
	controls                map[string]*control
	names                   map[uintptr]string
	hover, focus            string
	keys, modal             bool
	scroll, content, height float64
	shut                    time.Time // when it last closed
	ownProc, controlProc    uintptr
}

// darkMode says whether the person set Windows apps to dark.
func darkMode() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// accented gives a theme the accent colour chosen in Windows: a lighter shade of
// it on dark, a darker one on light, as Windows' own panels do.
func accented(th theme, dark bool) theme {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Accent`, registry.QUERY_VALUE)
	if err != nil {
		return th
	}
	defer k.Close()
	// Seven shades, lightest first, each as red, green, blue and one spare byte.
	shades, _, err := k.GetBinaryValue("AccentPalette")
	if err != nil || len(shades) < 28 {
		return th
	}
	i := 4 * 4
	if dark {
		i = 1 * 4
	}
	r, g, b := int(shades[i]), int(shades[i+1]), int(shades[i+2])
	th.accent, th.onAccent = rgb(r<<16|g<<8|b), 0xffffff
	if 299*r+587*g+114*b > 140_000 { // too bright for white on it
		th.onAccent = 0x000000
	}
	return th
}

// toggleOpen answers a click on the icon.
func (p *panel) toggleOpen() {
	switch {
	case p.wnd != 0:
		p.close()
	case time.Since(p.shut) > 300*time.Millisecond: // the same click closed it, by taking the focus
		p.open()
	}
}

func (p *panel) open() {
	if p.wnd != 0 {
		pSetForeground.Call(p.wnd)
		return
	}
	if p.ownProc == 0 {
		p.ownProc, p.controlProc = windows.NewCallback(p.proc), windows.NewCallback(p.fromControl)
		arrow, _, _ := pLoadCursor.Call(0, 32512)
		const dropShadow = 0x20000
		wc := wndClassEx{Style: dropShadow, WndProc: p.ownProc, ClassName: u16(panelClass), Cursor: arrow}
		wc.Size = uint32(unsafe.Sizeof(wc))
		pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	}
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p.anchor)))
	_, _, scale := p.screen()

	const topmost, toolWindow, popup, clipChildren = 0x8, 0x80, 0x80000000, 0x02000000
	wnd, _, err := pCreateWindowEx.Call(topmost|toolWindow, uintptr(unsafe.Pointer(u16(panelClass))),
		uintptr(unsafe.Pointer(u16("Tetherdrive"))), popup|clipChildren, 0, 0, 0, 0, 0, 0, 0, 0)
	if wnd == 0 {
		logf("open the panel: %v", err)
		if confirmBox(errNoPanelWindow + " Quit it?") {
			pPostMessage.Call(p.t.wnd, wmQuit, 0, 0)
		}
		return
	}
	p.wnd, p.c, p.th = wnd, newCanvas(scale), light
	isDark := uint32(0)
	if darkMode() {
		p.th, isDark = dark, 1
	}
	p.th = accented(p.th, isDark == 1)
	// Dark window frame and rounded corners. Windows 10 knows neither.
	const useDark, corners, round = 20, 33, 2
	roundIt := uint32(round)
	pDwmSetAttribute.Call(wnd, useDark, uintptr(unsafe.Pointer(&isDark)), 4)
	pDwmSetAttribute.Call(wnd, corners, uintptr(unsafe.Pointer(&roundIt)), 4)
	p.brush, _, _ = pCreateSolidBrush.Call(p.th.field.ref())
	p.controls, p.names = map[string]*control{}, map[uintptr]string{}
	p.hover, p.focus, p.keys, p.scroll, p.failed = "", "", false, 0, ""
	if p.page != onForm {
		p.page = onList
	}
	p.refresh()
	pShowWindow.Call(wnd, 5)
	pSetForeground.Call(wnd)
	pSetFocus.Call(wnd)
	// Windows does not always give the panel the focus, and then never says that
	// it lost it. So while it is open, look for a click somewhere else.
	clicked() // forgets the click that opened it
	pSetTimer.Call(wnd, 1, 100, 0)
	go func() {
		note := wifiNote(wifiSignal())
		p.t.post(func() {
			p.wifi = note
			p.refresh()
		})
	}()
}

func (p *panel) close() {
	if p.wnd == 0 {
		return
	}
	wnd := p.wnd
	p.wnd, p.shut = 0, time.Now()
	pDestroyWindow.Call(wnd)
	p.c.free()
	pDeleteObject.Call(p.brush)
	p.c, p.parts, p.controls, p.names = nil, nil, nil, nil
}

// clicked says whether a mouse button is down, or was pressed since the last
// time this asked.
func clicked() (yes bool) {
	for _, button := range []uintptr{1, 2, 4} { // left, right, middle
		state, _, _ := pGetAsyncKeyState.Call(button)
		yes = yes || state&0x8001 != 0
	}
	return yes
}

// pointedAt says whether the pointer is over the panel.
func (p *panel) pointedAt() bool {
	var at point
	var r rect
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	pGetWindowRect.Call(p.wnd, uintptr(unsafe.Pointer(&r)))
	return at.X >= r.L && at.X < r.R && at.Y >= r.T && at.Y < r.B
}

// screen gives the part of the screen under the anchor that windows may use, and
// how much larger than usual things are drawn there.
func (p *panel) screen() (work rect, mon uintptr, scale float64) {
	const nearest = 2
	mon, _, _ = pMonitorFromPoint.Call(uintptr(uint32(p.anchor.X))|uintptr(uint32(p.anchor.Y))<<32, nearest)
	info := struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}{}
	info.Size = uint32(unsafe.Sizeof(info))
	pGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&info)))
	dpi := uint32(96)
	if pGetDpiForMonitor.Find() == nil {
		var x, y uint32
		if r, _, _ := pGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); r == 0 {
			dpi = x
		}
	}
	return info.Work, mon, float64(dpi) / 96
}

// build lays out the page that is up.
func (p *panel) build() ([]part, float64) {
	pg := &page{c: p.c, close: p.close}
	switch p.page {
	case onList:
		pg.list(p.t.listData(p))
	case onSettings:
		pg.settings(p.t.settingsData(p))
	case onForm:
		pg.form(p.t.formData(p))
	case onAsk:
		pg.ask(p.ask)
	}
	return pg.parts, pg.y
}

func (p *panel) refresh() {
	if p.wnd == 0 {
		return
	}
	p.parts, p.content = p.build()
	work, _, _ := p.screen()
	gap := int32(p.c.n(12))
	p.height = min(p.content, float64(work.B-work.T-2*gap)/p.c.scale)
	p.scroll = min(max(p.scroll, 0), p.content-p.height)
	w, h := int32(p.c.n(panelWidth)), int32(p.c.n(p.height))
	p.c.size(int(w), int(h))
	// Above or below the pointer, whichever side the taskbar is not on.
	x := min(max(p.anchor.X-w/2, work.L+gap), work.R-w-gap)
	y := work.T + gap
	if p.anchor.Y > (work.T+work.B)/2 {
		y = work.B - h - gap
	}
	const noZOrder, noActivate = 0x4, 0x10
	pSetWindowPos.Call(p.wnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), noZOrder|noActivate)
	p.sync()
	p.render()
}

// render draws the page again and has the window and its controls show it.
func (p *panel) render() {
	if p.wnd == 0 || p.c.bmp == 0 {
		return
	}
	paint(p.c, p.parts, look{t: p.th, hover: p.hover, focus: p.focus, scroll: p.scroll})
	pInvalidateRect.Call(p.wnd, 0, 0)
	for _, c := range p.controls {
		pInvalidateRect.Call(c.wnd, 0, 0)
	}
}

// label is what a screen reader says for a part.
func label(x part) string {
	switch x.kind {
	case kTitle:
		return "Change " + x.text + ", " + x.sub
	case kToggle:
		if x.on {
			return x.text + ", on"
		}
		return x.text + ", off"
	case kChip:
		if x.on {
			return "Drive letter " + x.text + ", chosen"
		}
		return "Drive letter " + x.text
	}
	return x.text
}

// sync makes the controls match the parts. A control keeps its window while its
// part stays, so the focus and what is typed survive.
func (p *panel) sync() {
	want := map[string]bool{}
	for _, x := range p.parts {
		if x.kind == kField || x.kind.clickable() {
			want[x.id] = true
		}
	}
	for id, c := range p.controls {
		if !want[id] {
			delete(p.controls, id)
			delete(p.names, c.wnd)
			pDestroyWindow.Call(c.wnd)
			if p.focus == id {
				p.focus = ""
				pSetFocus.Call(p.wnd)
			}
		}
	}
	for i, x := range p.parts {
		if !want[x.id] {
			continue
		}
		b := place(x, p.scroll)
		if x.kind == kField {
			b = box{b.x + 10, b.y + 7, b.w - 20, 19}
		}
		r := rect{int32(p.c.n(b.x)), int32(p.c.n(b.y)), int32(p.c.n(b.x + b.w)), int32(p.c.n(b.y + b.h))}
		// What has scrolled out keeps its place in the Tab order with no height.
		top, bottom := int32(0), int32(p.c.n(p.height))
		if !x.fixed {
			top = int32(p.c.n(headHeight - 4))
		}
		if x.kind == kField && (r.T < top || r.B > bottom) {
			r.B = r.T
		}
		r.T, r.B = max(r.T, top), min(r.B, bottom)
		r.B = max(r.B, r.T)
		if x.kind == kField { // while its control is out of sight, paint what it holds
			p.parts[i].on, p.parts[i].text = r.B == r.T, p.form.text[x.id]
		}

		c := p.controls[x.id]
		if c == nil {
			c = p.newControl(x)
			if c == nil {
				continue
			}
		}
		c.at, c.act = r, x.act
		if l := label(x); x.kind != kField && l != c.label {
			c.label = l
			pSetWindowText.Call(c.wnd, uintptr(unsafe.Pointer(u16(l))))
		}
		// Each goes below the one before it, which is the order Tab follows.
		const bottomMost, noActivate, show = 1, 0x10, 0x40
		pSetWindowPos.Call(c.wnd, bottomMost, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), noActivate|show)
	}
}

func (p *panel) newControl(x part) *control {
	const child, visible, tabStop, clipSiblings = 0x40000000, 0x10000000, 0x10000, 0x04000000
	const ownerDraw, autoScroll = 0xb, 0x80
	class, style, text := "BUTTON", uintptr(child|visible|tabStop|clipSiblings|ownerDraw), label(x)
	if x.kind == kField {
		class, style, text = "EDIT", child|visible|tabStop|clipSiblings|autoScroll, x.text
	}
	wnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(text))),
		style, 0, 0, 0, 0, p.wnd, 0, 0, 0)
	if wnd == 0 {
		logf("the panel's %q: %v", x.id, err)
		return nil
	}
	c := &control{wnd: wnd, label: text}
	p.controls[x.id], p.names[wnd] = c, x.id
	if x.kind == kField {
		pSendMessage.Call(wnd, wmSetFont, p.c.fonts[fBody], 0)
	}
	c.proc, _, _ = pSetWindowLongPtr.Call(wnd, ^uintptr(3), p.controlProc) // -4: the window procedure
	return c
}

// fromControl watches the pointer and the focus on a control.
func (p *panel) fromControl(wnd, msg, w, l uintptr) uintptr {
	id := p.names[wnd]
	c := p.controls[id]
	if c == nil {
		r, _, _ := pDefWindowProc.Call(wnd, msg, w, l)
		return r
	}
	edit := !slices.ContainsFunc(p.parts, func(x part) bool { return x.id == id && x.kind != kField })
	switch msg {
	case wmEraseBkgnd:
		if !edit {
			return 1
		}
	case wmMouseMove:
		if p.hover != id && !edit {
			p.hover = id
			const leave = 0x2
			e := struct {
				Size, Flags uint32
				Wnd         uintptr
				Time        uint32
			}{Flags: leave, Wnd: wnd}
			e.Size = uint32(unsafe.Sizeof(e))
			pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&e)))
			p.render()
		}
	case wmMouseLeave:
		if p.hover == id {
			p.hover = ""
			p.render()
		}
	}
	r, _, _ := pCallWindowProc.Call(c.proc, wnd, msg, w, l)
	switch msg {
	case wmSetFocus:
		if p.keys || edit {
			p.focus = id
			p.reveal(id)
		}
	case wmKillFocus:
		if p.focus == id {
			p.focus = ""
			p.render()
		}
	}
	return r
}

// reveal scrolls until the part with the focus can be seen.
func (p *panel) reveal(id string) {
	i := slices.IndexFunc(p.parts, func(x part) bool { return x.id == id })
	if i < 0 || p.parts[i].fixed {
		p.render()
		return
	}
	b := p.parts[i].b
	s := p.scroll
	if b.y-24-s < headHeight {
		s = b.y - 24 - headHeight
	}
	if b.y+b.h+8-s > p.height {
		s = b.y + b.h + 8 - p.height
	}
	s = min(max(s, 0), p.content-p.height)
	if s == p.scroll {
		p.render()
		return
	}
	p.scroll = s
	p.sync()
	p.render()
}

// press does what a control is for, after its own message has been dealt with.
func (p *panel) press(id string) {
	if c := p.controls[id]; c != nil && c.act != nil {
		p.t.post(c.act)
	}
}

func (p *panel) goTo(to pageID) {
	p.page, p.scroll, p.hover, p.failed = to, 0, "", ""
	// The controls of the old page go, also those with the same name.
	for id, c := range p.controls {
		delete(p.controls, id)
		delete(p.names, c.wnd)
		pDestroyWindow.Call(c.wnd)
	}
	p.focus = ""
	pSetFocus.Call(p.wnd)
	p.refresh()
	if c := p.controls[fName]; to == onForm && c != nil && p.form.old == "" {
		pSetFocus.Call(c.wnd)
	}
}

// back is what Esc does.
func (p *panel) back() {
	switch p.page {
	case onList:
		p.close()
	case onAsk:
		p.ask.cancel()
	default:
		p.form = nil
		p.goTo(onList)
	}
}

// question asks in the panel, and goes back to the page it was asked from.
func (p *panel) question(title, text, yes string, do func()) {
	from := p.page
	p.ask = question{
		title: title, text: text, yes: yes,
		do:     func() { p.goTo(from); do() },
		cancel: func() { p.goTo(from) },
	}
	p.goTo(onAsk)
}

func (p *panel) proc(wnd, msg, w, l uintptr) uintptr {
	if wnd != p.wnd { // still being made, or already closed
		r, _, _ := pDefWindowProc.Call(wnd, msg, w, l)
		return r
	}
	switch msg {
	case wmPaint:
		var paintInfo [96]byte
		dc, _, _ := pBeginPaint.Call(wnd, uintptr(unsafe.Pointer(&paintInfo[0])))
		p.blit(dc, rect{R: int32(p.c.w), B: int32(p.c.h)})
		pEndPaint.Call(wnd, uintptr(unsafe.Pointer(&paintInfo[0])))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmDrawItem:
		var item struct {
			Type, ID, Item, Action, State uint32
			Wnd, DC                       uintptr
		}
		pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&item)), l, unsafe.Sizeof(item))
		if c := p.controls[p.names[item.Wnd]]; c != nil {
			p.blit(item.DC, c.at)
		}
		return 1
	case wmCtlColorEdit:
		pSetTextColor.Call(w, p.th.text.ref())
		pSetBkColor.Call(w, p.th.field.ref())
		return p.brush
	case wmCommand:
		p.command(w, l)
		return 0
	case wmMouseWheel:
		p.scroll -= float64(int16(w>>16)) / 120 * 48
		p.refresh()
		return 0
	case 0x113: // WM_TIMER
		if clicked() && !p.modal && !p.pointedAt() {
			p.t.post(p.close)
		}
		return 0
	case wmActivate:
		if w&0xffff == 0 && !p.modal {
			p.t.post(p.close)
		}
	case wmDpiChanged:
		p.t.post(func() { p.close(); p.open() })
		return 0
	case 0x10: // WM_CLOSE, such as Alt+F4
		p.t.post(p.close)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(wnd, msg, w, l)
	return r
}

func (p *panel) blit(dc uintptr, at rect) {
	const copySource = 0x00cc0020
	pGdiFlush.Call()
	pBitBlt.Call(dc, 0, 0, uintptr(at.R-at.L), uintptr(at.B-at.T), p.c.dc, uintptr(at.L), uintptr(at.T), copySource)
}

func (p *panel) command(w, l uintptr) {
	const enChange, ok, cancel = 0x300, 1, 2
	code := w >> 16 & 0xffff
	if l == 0 {
		switch w & 0xffff {
		case cancel:
			p.t.post(p.back)
		case ok: // Enter: press what has the focus, or save the form
			focus, _, _ := pGetFocus.Call()
			id := p.names[focus]
			if c := p.controls[id]; c != nil && c.act != nil {
				p.press(id)
			} else if p.page == onForm {
				p.press("save")
			}
		}
		return
	}
	id, known := p.names[l]
	if !known {
		return
	}
	if code == enChange {
		if p.form != nil {
			p.form.text[id] = windowText(l)
		}
		return
	}
	if code == 0 || code == 5 { // clicked, or clicked again at once
		p.press(id)
	}
}

func windowText(wnd uintptr) string {
	b := make([]uint16, editText)
	pGetWindowText.Call(wnd, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return windows.UTF16ToString(b)
}

// message lets the panel have the keys that move between controls.
func (p *panel) message(ms *message) bool {
	if p.wnd == 0 {
		return false
	}
	switch ms.Message {
	case wmKeyDown:
		if k := ms.WParam; k == 0x9 || k >= 0x25 && k <= 0x28 { // Tab and the arrows
			p.keys = true
		}
	case wmLButtonDown:
		p.keys = false
		if p.focus != "" && !slices.ContainsFunc(p.parts, func(x part) bool { return x.id == p.focus && x.kind == kField }) {
			p.focus = ""
			p.render()
		}
	}
	r, _, _ := pIsDialogMessage.Call(p.wnd, uintptr(unsafe.Pointer(ms)))
	return r != 0
}

// pickFile asks for a file and gives an empty string if none was picked.
func (p *panel) pickFile(title, start string) string {
	file := make([]uint16, editText)
	copy(file[:len(file)-1], windows.StringToUTF16(start))
	type openFileName struct {
		Size                uint32
		Owner, Instance     uintptr
		Filter, Custom      *uint16
		MaxCustom, Index    uint32
		File                *uint16
		MaxFile             uint32
		FileTitle           *uint16
		MaxFileTitle        uint32
		InitialDir, Title   *uint16
		Flags               uint32
		FileOffset, FileExt uint16
		DefExt              *uint16
		CustData, Hook      uintptr
		Template            *uint16
		Reserved            uintptr
		Reserved2, FlagsEx  uint32
	}
	const hideReadOnly, noChangeDir, mustExist, explorer = 0x4, 0x8, 0x1000, 0x80000
	o := openFileName{Owner: p.wnd, File: &file[0], MaxFile: uint32(len(file)), Title: u16(title),
		Flags: hideReadOnly | noChangeDir | mustExist | explorer}
	o.Size = uint32(unsafe.Sizeof(o))
	p.modal = true
	r, _, _ := pGetOpenFileName.Call(uintptr(unsafe.Pointer(&o)))
	p.modal = false
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(file)
}

// sameMount says whether two settings lead to the same drive.
func sameMount(a, b Machine) bool {
	a.Agents, b.Agents = Agents{}, Agents{}
	a.Off, b.Off = false, false
	if len(a.OtherHosts) == 0 && len(b.OtherHosts) == 0 {
		a.OtherHosts, b.OtherHosts = nil, nil
	}
	if a.Port == 22 {
		a.Port = 0
	}
	if b.Port == 22 {
		b.Port = 0
	}
	if a.Folder == "/" {
		a.Folder = ""
	}
	if b.Folder == "/" {
		b.Folder = ""
	}
	a.Name, b.Name = strings.ToLower(a.Name), strings.ToLower(b.Name)
	return reflect.DeepEqual(a, b)
}
