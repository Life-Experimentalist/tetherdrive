package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")

	pRegisterClassEx    = user32.NewProc("RegisterClassExW")
	pCreateWindowEx     = user32.NewProc("CreateWindowExW")
	pDefWindowProc      = user32.NewProc("DefWindowProcW")
	pGetMessage         = user32.NewProc("GetMessageW")
	pDestroyWindow      = user32.NewProc("DestroyWindow")
	pDispatchMessage    = user32.NewProc("DispatchMessageW")
	pPostMessage        = user32.NewProc("PostMessageW")
	pPostQuit           = user32.NewProc("PostQuitMessage")
	pFindWindow         = user32.NewProc("FindWindowW")
	pAllowForeground    = user32.NewProc("AllowSetForegroundWindow")
	pGetCursorPos       = user32.NewProc("GetCursorPos")
	pSetForeground      = user32.NewProc("SetForegroundWindow")
	pCreateIconIndirect = user32.NewProc("CreateIconIndirect")
	pRegisterWindowMsg  = user32.NewProc("RegisterWindowMessageW")
	pGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	pShellNotifyIcon    = shell32.NewProc("Shell_NotifyIconW")
	pCreateBitmap       = gdi32.NewProc("CreateBitmap")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
)

const (
	wmDestroy   = 0x0002
	wmLButtonUp = 0x0202
	wmRButtonUp = 0x0205
	wmTray      = 0x8001
	wmState     = 0x8002
	wmQuit      = 0x8003
	wmCall      = 0x8004
	wmShow      = 0x8005 // from a second start

	nimAdd, nimModify, nimDelete = 0, 1, 2
)

type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

type notifyIconData struct {
	Size                       uint32
	Wnd                        uintptr
	ID, Flags, CallbackMessage uint32
	Icon                       uintptr
	Tip                        [128]uint16
	State, StateMask           uint32
	Info                       [256]uint16
	Version                    uint32
	InfoTitle                  [64]uint16
	InfoFlags                  uint32
	GUID                       [16]byte
	BalloonIcon                uintptr
}

type point struct{ X, Y int32 }

type message struct {
	Wnd            uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             point
}

type iconInfo struct {
	IsIcon, XHot, YHot uint32
	Mask, Color        uintptr
}

type tray struct {
	pause      pause // every drive is disconnected; guarded by mu
	wnd        uintptr
	icons      [4]uintptr
	panel      *panel
	taskbarMsg uintptr
	configFile string
	stateDir   string

	mu     sync.Mutex
	cfg    Config
	queue  []func() // work for the thread of the message loop
	cfgErr error
	drives []*drive
	ending bool

	loading sync.Mutex // one reload at a time
	seen    time.Time  // the settings file that was read last
}

func u16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("?")
	}
	return p
}

var (
	logMu   sync.Mutex
	logPath string
)

func logf(format string, a ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	if st, err := os.Stat(logPath); err == nil && st.Size() > 200_000 {
		os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

func (t *tray) changed() { pPostMessage.Call(t.wnd, wmState, 0, 0) }

// follow applies the settings now and again each time the file changes. While
// the file is wrong, the drives that run stay as they are.
func (t *tray) follow() {
	for ; ; time.Sleep(3 * time.Second) {
		if t.paused().over(time.Now()) {
			t.post(func() { t.setPause(pause{}) })
		}
		t.reload("")
	}
}

// reload applies the settings file if it is new. asked names the machine that
// the person just changed in the menu, who is then told how it went.
func (t *tray) reload(asked string) {
	t.loading.Lock()
	defer t.loading.Unlock()
	st, err := os.Stat(t.configFile)
	if err == nil && asked == "" && st.ModTime().Equal(t.seen) {
		return
	}
	c, err := loadConfig(t.configFile)
	if st, serr := os.Stat(t.configFile); serr == nil {
		t.seen = st.ModTime()
	}
	t.mu.Lock()
	if t.cfgErr = err; err == nil {
		t.cfg = c
	}
	t.mu.Unlock()
	if err != nil {
		// No note pops up: the icon turns red and the panel says what is wrong.
		logf("the settings file has a mistake: %v", err)
	} else {
		t.apply(c, asked)
	}
	t.changed()
}

// apply stops the drives that changed or went, then starts the new ones. A
// change that only concerns agents leaves the drive alone.
func (t *tray) apply(c Config, asked string) {
	if t.paused().on {
		c.Machines = nil
	}
	want := map[string]Machine{}
	for _, m := range c.Machines {
		if m.DriveLetter != "" && !m.Off {
			m.Agents = Agents{}
			want[m.Name] = m
		}
	}
	t.mu.Lock()
	old := t.drives
	t.mu.Unlock()
	keep := map[string]*drive{}
	for _, d := range old {
		if m, ok := want[d.m.Name]; ok && reflect.DeepEqual(m, d.m) && d.sshfsSetting == c.SSHFSWin {
			keep[m.Name] = d
		} else {
			d.stop()
		}
	}
	var now, fresh []*drive
	for _, m := range c.Machines {
		if m.DriveLetter == "" || m.Off {
			continue
		}
		d := keep[m.Name]
		if d == nil {
			d = newDrive(want[m.Name], c.SSHFSWin, t.changed)
			d.tell, d.report = t.tell, m.Name == asked
			fresh = append(fresh, d)
		}
		now = append(now, d)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ending {
		return
	}
	t.drives = now
	for _, d := range fresh {
		go d.run()
	}
}

func (t *tray) paused() pause {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pause
}

// setPause disconnects every drive or brings them back.
func (t *tray) setPause(p pause) {
	if err := writePause(t.stateDir, p); err != nil {
		t.fail("disconnect all", err)
		return
	}
	t.mu.Lock()
	t.pause = p
	t.mu.Unlock()
	t.panel.failed = ""
	t.panel.refresh()
	go func() {
		t.loading.Lock()
		t.seen = time.Time{} // apply the settings again
		t.loading.Unlock()
		t.reload("")
	}()
}

func (t *tray) disconnectAll() {
	drives, _, _ := t.snapshot()
	var up []string
	for _, d := range drives {
		if d.mounted() {
			up = append(up, d.m.DriveLetter+":")
		}
	}
	do := func() { t.setPause(pause{on: true}) }
	if up == nil {
		do()
		return
	}
	names := strings.Join(up, " and ")
	t.panel.question("Disconnect all?", names+" will be gone until you reconnect.\n\n"+closeFirst+names+" first.", "Disconnect", do)
}

func (t *tray) snapshot() ([]*drive, Config, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.drives, t.cfg, t.cfgErr
}

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "Tetherdrive"
)

func autoStartOn() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValue)
	return err == nil
}

func setAutoStart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		return k.DeleteValue(runValue)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runValue, `"`+exe+`"`)
}

func shellOpen(path string) {
	if err := windows.ShellExecute(0, u16("open"), u16(path), nil, nil, windows.SW_SHOWNORMAL); err != nil {
		logf("open %s: %v", path, err)
		warn("Windows could not open " + path + ": " + err.Error())
	}
}

// editSettings always uses Notepad. Without a program set for .json files,
// Windows says it opened the file and shows nothing, or only asks which program
// to use.
func (t *tray) editSettings() {
	notepad := "notepad.exe"
	if dir, err := windows.GetSystemDirectory(); err == nil {
		notepad = filepath.Join(dir, notepad)
	}
	c := exec.Command(notepad, t.configFile)
	if err := c.Start(); err != nil {
		logf("open the settings: %v", err)
		warn("Windows could not open " + t.configFile + ": " + err.Error())
		return
	}
	go c.Wait() // lets go of the process once Notepad is closed
}

// confirmBox is for when there is no panel to ask in.
func confirmBox(text string) bool {
	const yes = 6
	r, _ := windows.MessageBox(0, u16(text), u16("Tetherdrive"),
		windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return r == yes
}

func warn(text string) {
	windows.MessageBox(0, u16(text), u16("Tetherdrive"),
		windows.MB_OK|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
}

// iconPixels draws the icon by the clock at n by n, as BGRA: a server as on the
// drives, with a badge that marks the state as the panel does. A server that is
// off is grey and has no badge.
func iconPixels(state, n int) []byte {
	const units = 16.0
	c := newCanvas(float64(n) / units)
	defer c.free()
	c.size(n, n)
	t := theme{card: 0xffffff, good: 0x1e9e43, warn: 0xd98a00, bad: 0xd2322d, track: 0x9a9a9a}
	body, edge, slot := rgb(0x3f6688), rgb(0xd5e6f5), rgb(0xffffff)
	if state == stOff {
		body, edge = 0x6e6e6e, 0xc8c8c8
	}
	c.fill(box{0, 0, units, units}, 0, edge) // so the smooth edge does not mix with black
	bars := []box{{0, 0.5, 16, 6.5}, {0, 9, 16, 6.5}}
	for _, b := range bars {
		c.fill(box{b.x + 1, b.y + 1, b.w - 2, b.h - 2}, 1, body)
		c.fill(box{b.x + 3, b.y + 2.5, 5, 1.5}, 0.75, slot)
	}
	badge := box{7, 7, 9, 9}
	top, bottom := c.rounded(bars[0], 2), c.rounded(bars[1], 2)
	shape := func(x, y float64) float64 { return min(top(x, y), bottom(x, y)) }
	if state != stOff {
		gap := c.rounded(box{badge.x - 1, badge.y - 1, badge.w + 2, badge.h + 2}, badge.w/2+1)
		dot, rest := c.rounded(badge, badge.w/2), shape
		shape = func(x, y float64) float64 { return min(dot(x, y), max(rest(x, y), -gap(x, y))) }
		// The marks are made for a circle of 14, so draw it at that size, smaller.
		full, small := c.scale, badge.w/14
		c.scale *= small
		status(c, t, box{badge.x / small, badge.y / small, 14, 14}, state)
		c.scale = full
	}
	pGdiFlush.Call()
	for y := range n {
		for x := range n {
			c.px[(y*n+x)*4+3] = byte(255 * min(max(0.5-shape(float64(x)+0.5, float64(y)+0.5), 0), 1))
		}
	}
	return slices.Clone(c.px[:n*n*4])
}

// makeIcon gives the icon of a state at the size of the icons by the clock.
func makeIcon(state int) uintptr {
	const smallIcon = 49
	got, _, _ := pGetSystemMetrics.Call(smallIcon)
	n := max(int(got), 16)
	px := iconPixels(state, n)
	mask := make([]byte, n*n/8+n*2)
	color, _, _ := pCreateBitmap.Call(uintptr(n), uintptr(n), 1, 32, uintptr(unsafe.Pointer(&px[0])))
	bits, _, _ := pCreateBitmap.Call(uintptr(n), uintptr(n), 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	ii := iconInfo{IsIcon: 1, Mask: bits, Color: color}
	h, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	pDeleteObject.Call(color)
	pDeleteObject.Call(bits)
	return h
}

// stateNames are the words for a state, the same in the panel and by the icon.
var stateNames = [...]string{"connecting...", "connected", "not answering", "can't reach it, trying again", "needs your attention"}

const (
	grey = iota
	amber
	green
	red
)

// colour is red when something needs the person, amber while a drive that is
// turned on isn't there, green when all are, and grey when none is turned on.
func colour(drives []*drive, bad bool) int {
	n := grey
	for _, d := range drives {
		switch d.status().state {
		case stProblem:
			bad = true
		case stConnected:
			if n == grey {
				n = green
			}
		default:
			n = amber
		}
	}
	if bad {
		return red
	}
	return n
}

func (t *tray) show(op uintptr) {
	drives, _, cfgErr := t.snapshot()
	tip := "Tetherdrive"
	if cfgErr != nil {
		tip += "\nThe settings file has a mistake"
	}
	for _, d := range drives {
		tip += "\n" + d.m.Name + " (" + d.m.DriveLetter + ":) " + stateNames[d.status().state]
	}
	if t.paused().on {
		tip += "\nAll drives are disconnected"
	} else if cfgErr == nil && len(drives) == 0 {
		tip += "\nNo drive is turned on"
	}
	if len(utf16.Encode([]rune(tip))) > 127 { // Windows cuts it there
		up := 0
		for _, d := range drives {
			if d.status().state == stConnected {
				up++
			}
		}
		tip = fmt.Sprintf("Tetherdrive\n%d of %d drives connected", up, len(drives))
	}
	nid := notifyIconData{Wnd: t.wnd, ID: 1, Flags: 0x7, CallbackMessage: wmTray, Icon: t.icons[colour(drives, cfgErr != nil)]}
	nid.Size = uint32(unsafe.Sizeof(nid))
	u, _ := windows.UTF16FromString(tip)
	copy(nid.Tip[:len(nid.Tip)-1], u)
	ok, _, _ := pShellNotifyIcon.Call(op, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 && op == nimModify { // the icon never came up, or was lost
		pShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}
}

// tell shows a note by the clock. It only answers something the person did.
func (t *tray) tell(text string) {
	logf("%s", text)
	const info, noSound = 0x1, 0x10
	nid := notifyIconData{Wnd: t.wnd, ID: 1, Flags: 0x10, InfoFlags: info | noSound}
	nid.Size = uint32(unsafe.Sizeof(nid))
	u, _ := windows.UTF16FromString(text)
	copy(nid.Info[:len(nid.Info)-1], u)
	u, _ = windows.UTF16FromString("Tetherdrive")
	copy(nid.InfoTitle[:], u)
	pShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// post has f run on the thread of the message loop, which owns the windows.
func (t *tray) post(f func()) {
	t.mu.Lock()
	t.queue = append(t.queue, f)
	t.mu.Unlock()
	pPostMessage.Call(t.wnd, wmCall, 0, 0)
}

func (t *tray) runPosted() {
	for {
		t.mu.Lock()
		if len(t.queue) == 0 {
			t.mu.Unlock()
			return
		}
		f := t.queue[0]
		t.queue = t.queue[1:]
		t.mu.Unlock()
		f()
	}
}

// capital starts a sentence.
func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func (t *tray) listData(p *panel) listData {
	drives, cfg, cfgErr := t.snapshot()
	d := listData{
		failed: p.failed, note: p.wifi, file: t.editSettings,
		add: func() {
			m := Machine{}
			free := letterChoices(cfg, m, letterTaken)
			if len(free) > 0 {
				m.DriveLetter = free[len(free)-1]
			}
			p.form = newForm(m, "")
			p.goTo(onForm)
		},
		settings: func() { p.goTo(onSettings) },

		pause:      t.paused(),
		disconnect: t.disconnectAll,
		reconnect:  func() { t.setPause(pause{}) },
		reconnectIn: func(after time.Duration) {
			next := pause{on: true}
			if after > 0 {
				next.until = time.Now().Add(after).Round(0) // the clock, also through sleep
			}
			t.setPause(next)
		},
	}
	if cfgErr != nil {
		d.problem = capital(cfgErr.Error()) + "."
	}
	for _, x := range cfg.Machines {
		d.rows = append(d.rows, t.row(p, cfg, x, drives))
	}
	return d
}

// row says how one machine stands and offers only what makes sense now.
func (t *tray) row(p *panel, cfg Config, x Machine, drives []*drive) row {
	r := row{m: x, toggle: func() { t.turnOff(x) }, edit: func() { t.edit(x.Name) }}
	letter := ""
	if x.DriveLetter != "" {
		letter = x.DriveLetter + ": · "
	}
	i := slices.IndexFunc(drives, func(d *drive) bool { return d.m.Name == x.Name })
	switch {
	case x.Off:
		r.state, r.line = stOff, letter+"Off"
		r.toggle = func() { t.turnOn(cfg, x) }
	case x.DriveLetter == "":
		r.state, r.line = stOff, "On, no drive letter"
		r.notes = []string{"Choose a letter to see its files in Explorer."}
	case t.paused().on:
		r.state, r.line = stOff, letter+"Disconnected"
	case i < 0: // between two settings
		r.state, r.line = stConnecting, letter+capital(stateNames[stConnecting])
	default:
		d := drives[i]
		now := d.status()
		r.state, r.line = now.state, letter+capital(stateNames[now.state])
		switch now.state {
		case stConnected:
			if x.ReadOnly {
				r.line += ", read only"
			}
			if x.OtherHosts != nil {
				r.line += " through " + d.route().String()
			}
		case stConnecting:
			r.notes = []string{"This can take a minute on a slow connection."}
		default:
			r.notes = []string{now.what, now.fix}
		}
		if d.mounted() {
			r.open = func() { p.close(); shellOpen(d.root()) }
		}
		if now.state == stAway || now.state == stProblem {
			r.retry = d.retry
		}
	}
	return r
}

func (t *tray) settingsData(p *panel) settingsData {
	_, cfg, _ := t.snapshot()
	auto := autoStartOn()
	d := settingsData{
		auto: auto, version: version, failed: p.failed, file: t.editSettings,
		back: p.back,
		logs: func() { p.close(); shellOpen(t.stateDir) },
		quit: t.quit,
		toggleAuto: func() {
			if err := setAutoStart(!auto); err != nil {
				logf("start with Windows: %v", err)
				p.failed = "Start with Windows: " + err.Error() + "."
			} else {
				p.failed = ""
			}
			p.refresh()
		},
	}
	for _, x := range cfg.Machines {
		if !x.Off && x.Agents.Enabled && len(x.Agents.Folders) > 0 {
			how := "read"
			if x.Agents.Write && !x.ReadOnly {
				how = "read and write"
			}
			d.agents = append(d.agents, "AI agents may "+how+" some folders on "+x.Name+".")
		}
	}
	return d
}

// edit opens the form with what the file says, without the usual values filled
// in, so that saving does not add them.
func (t *tray) edit(name string) {
	p := t.panel
	b, err := os.ReadFile(t.configFile)
	var c Config
	if err == nil {
		c, err = decodeConfig(b)
	}
	i := slices.IndexFunc(c.Machines, func(m Machine) bool { return m.Name == name })
	if err != nil || i < 0 {
		t.editSettings()
		return
	}
	m := c.Machines[i]
	m.DriveLetter = strings.TrimSuffix(strings.ToUpper(m.DriveLetter), ":")
	p.form = newForm(m, name)
	p.goTo(onForm)
}

func (t *tray) formData(p *panel) formData {
	f := p.form
	_, cfg, _ := t.snapshot()
	self := f.base
	self.Name = f.old
	return formData{
		f: f, letters: letterChoices(cfg, self, letterTaken),
		back:    p.back,
		pick:    func(l string) { f.letter = l; p.refresh() },
		setIcon: func(name string) { f.icon = name; p.refresh() },
		ownIcon: func() {
			file := p.pickFile("Choose an .ico file", "")
			if file == "" {
				return
			}
			kept, err := keepIcon(t.stateDir, file)
			if err != nil {
				f.failed = "That icon could not be used: " + err.Error() + "."
				p.scroll = 0
			} else {
				f.icon, f.failed = kept, ""
			}
			p.refresh()
		},
		flip: func(b *bool) { *b = !*b; p.refresh() },
		browse: func() {
			if file := p.pickFile("Choose the private key", f.text[fKey]); file != "" {
				f.text[fKey] = file
				if c := p.controls[fKey]; c != nil {
					pSetWindowText.Call(c.wnd, uintptr(unsafe.Pointer(u16(file))))
				}
			}
		},
		save:   t.saveForm,
		remove: func() { t.remove(f.old) },
	}
}

func (t *tray) saveForm() {
	p := t.panel
	f := p.form
	if f == nil {
		return
	}
	if f.splitsAFolder() {
		f.failed = "A shared folder has a ; in its name, so change this list in the settings file."
		p.scroll = 0
		p.refresh()
		return
	}
	m := f.machine()
	// An existing machine whose drive is in the way of a new letter is turned off
	// rather than refused.
	_, cfg, _ := t.snapshot()
	if h := letterHolder(cfg, m); !m.Off && h.Name != "" && h.Name != f.old {
		m.Off = true
	}
	do := func() {
		if err := saveMachine(t.configFile, f.old, f.base, m); err != nil {
			logf("save %s: %v", m.Name, err)
			f.failed = capital(err.Error()) + "."
			p.scroll = 0
			p.refresh()
			return
		}
		p.form = nil
		p.goTo(onList)
		said := ""
		if m.Off {
			said = m.Name + " is saved. It is off."
		}
		t.applyChange(m.Name, said)
	}
	if f.old != "" && t.isUp(f.old) && !sameMount(f.base, m) {
		p.question("Save "+m.Name+"?", f.base.DriveLetter+": closes and opens again with the new settings.\n\n"+closeFirst+f.base.DriveLetter+": first.", "Save", do)
		return
	}
	do()
}

func (t *tray) remove(name string) {
	p := t.panel
	text := "It goes from this list and its drive goes away. Nothing on " + name + " is deleted."
	if t.isUp(name) {
		text += "\n\n" + closeFirst + "its drive first."
	}
	p.question("Remove "+name+"?", text, "Remove", func() {
		if err := removeMachine(t.configFile, name); err != nil {
			t.fail(name, err)
			return
		}
		p.form = nil
		p.goTo(onList)
		t.applyChange(name, name+" is removed.")
	})
}

// applyChange takes up a change just written. Changes are written on the thread of the
// message loop, one at a time, and applied beside it since that can take long.
func (t *tray) applyChange(name, said string) {
	if c, err := loadConfig(t.configFile); err == nil {
		t.mu.Lock()
		t.cfg, t.cfgErr = c, nil
		t.mu.Unlock()
	}
	t.panel.refresh()
	go func() {
		t.reload(name)
		if said != "" {
			t.tell(said)
		}
	}()
}

func (t *tray) isUp(name string) bool {
	drives, _, _ := t.snapshot()
	return slices.ContainsFunc(drives, func(d *drive) bool { return d.m.Name == name && d.mounted() })
}

// closeFirst warns before a drive goes away: a WinFsp drive has no volume lock,
// so there is no way to tell whether a file on it is still open.
const closeFirst = "Save and close any files you have open on "

func (t *tray) fail(name string, err error) {
	logf("%s: %v", name, err)
	t.panel.failed = capital(err.Error()) + "."
	t.panel.refresh()
}

// save changes the settings and applies them. said is for a change that no drive
// will report on.
func (t *tray) save(name, said string, do func() error) {
	if err := do(); err != nil {
		t.fail(name, err)
		return
	}
	t.panel.failed = ""
	t.applyChange(name, said)
}

func (t *tray) turnOff(x Machine) {
	do := func() {
		t.save(x.Name, "", func() error { return switchMachine(t.configFile, x.Name, false) })
	}
	if t.isUp(x.Name) {
		t.panel.question("Turn "+x.Name+" off?", x.DriveLetter+": goes away until you turn it on again. Nothing on "+x.Name+" is deleted.\n\n"+closeFirst+x.DriveLetter+": first.", "Turn off", do)
		return
	}
	do()
}

// turnOn turns a machine on. When another machine has its letter, that one is
// turned off in the same step.
func (t *tray) turnOn(c Config, x Machine) {
	h := letterHolder(c, x)
	if h.Name == "" {
		t.save(x.Name, "", func() error { return switchMachine(t.configFile, x.Name, true) })
		return
	}
	ask := h.Name + " already uses " + h.DriveLetter + ":. Turn " + h.Name + " off and " + x.Name + " on instead?"
	if t.isUp(h.Name) {
		ask += "\n\n" + closeFirst + h.DriveLetter + ": first."
	}
	t.panel.question("Swap drives?", ask, "Swap", func() {
		t.save(x.Name, "", func() error { return swapMachines(t.configFile, h.Name, x.Name) })
	})
}

// turnOffEjected carries over what an older version kept in files of its own: a
// drive that was ejected is a machine that is off.
func (t *tray) turnOffEjected() {
	files, _ := filepath.Glob(filepath.Join(t.stateDir, "*.ejected"))
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".ejected")
		if err := switchMachine(t.configFile, name, false); err != nil {
			logf("%s was ejected before: %v", name, err)
		}
		os.Remove(f)
	}
}

func (t *tray) quit() {
	drives, _, _ := t.snapshot()
	var up []string
	for _, d := range drives {
		if d.mounted() {
			up = append(up, d.m.DriveLetter+":")
		}
	}
	do := func() { pPostMessage.Call(t.wnd, wmQuit, 0, 0) }
	if up == nil {
		do()
		return
	}
	names := strings.Join(up, " and ")
	t.panel.question("Quit Tetherdrive?", names+" will be gone until you start it again.\n\n"+closeFirst+names+" first.", "Quit", do)
}

func (t *tray) wndProc(h, m, w, l uintptr) uintptr {
	switch m {
	case wmTray:
		// w is the number of the icon and l what the mouse did on it, moving over
		// it included.
		if l == wmRButtonUp || l == wmLButtonUp {
			t.panel.toggleOpen()
		}
		return 0
	case wmShow:
		t.panel.open()
		return 0
	case wmState:
		t.show(nimModify)
		t.panel.refresh()
		return 0
	case wmCall:
		t.runPosted()
		return 0
	case wmQuit, wmDestroy:
		t.panel.close()
		t.show(nimDelete)
		pPostQuit.Call(0)
		return 0
	case t.taskbarMsg: // Explorer restarted and lost the icon
		t.show(nimAdd)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, m, w, l)
	return r
}

// runMounts is for Linux and macOS, where there is no tray icon.
func runMounts() error {
	return fmt.Errorf("\"mount\" is for Linux and macOS; here the tray icon makes the drives")
}

func runTray() error {
	runtime.LockOSThread()
	if pSetDpiAwareness.Find() == nil { // sharp on screens that enlarge things
		pSetDpiAwareness.Call(^uintptr(3)) // per monitor
	}
	config, state, err := paths()
	if err != nil {
		return err
	}
	logPath = filepath.Join(state, "tetherdrive.log")
	mutex := `Local\Tetherdrive`
	if os.Getenv("TETHERDRIVE_DIR") != "" {
		mutex += strings.Map(func(r rune) rune {
			if r == '\\' || r == '/' {
				return '_'
			}
			return r
		}, strings.ToLower(state))
	}
	class, title := u16("Tetherdrive"), u16(mutex)
	if only, err := windows.CreateMutex(nil, true, title); err != nil {
		if only == 0 {
			return err
		}
		// It is running already: open the menu of that copy. Without a window it is
		// just ending, so wait for that and start.
		if w, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title))); w != 0 {
			var pid uint32
			windows.GetWindowThreadProcessId(windows.HWND(w), &pid)
			pAllowForeground.Call(uintptr(pid))
			pPostMessage.Call(w, wmShow, 0, 0)
			return nil
		}
		if s, err := windows.WaitForSingleObject(only, 10_000); err != nil || s == uint32(windows.WAIT_TIMEOUT) {
			warn("Tetherdrive is running already, but it does not answer. End it in Task Manager, then start it again.")
			return nil
		}
	}
	t := &tray{configFile: config, stateDir: state}
	t.panel = &panel{t: t}
	t.icons = [4]uintptr{grey: makeIcon(stOff), amber: makeIcon(stConnecting), green: makeIcon(stConnected), red: makeIcon(stProblem)}
	t.taskbarMsg, _, _ = pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))

	wc := wndClassEx{WndProc: windows.NewCallback(t.wndProc), ClassName: class}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	t.wnd, _, err = pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if t.wnd == 0 {
		return err
	}
	t.show(nimAdd)
	logf("started, version %s", version)
	t.turnOffEjected()
	t.pause = readPause(state)
	go t.follow()

	var ms message
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&ms)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if !t.panel.message(&ms) {
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&ms)))
			pDispatchMessage.Call(uintptr(unsafe.Pointer(&ms)))
		}
	}
	pDestroyWindow.Call(t.wnd) // a new copy that finds no window waits for this one to end
	t.mu.Lock()
	t.ending = true
	drives := t.drives
	t.mu.Unlock()
	for _, d := range drives {
		d.stop()
	}
	logf("stopped")
	return nil
}
