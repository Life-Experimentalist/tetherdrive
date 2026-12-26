package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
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
	pDispatchMessage    = user32.NewProc("DispatchMessageW")
	pPostMessage        = user32.NewProc("PostMessageW")
	pPostQuit           = user32.NewProc("PostQuitMessage")
	pCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	pAppendMenu         = user32.NewProc("AppendMenuW")
	pTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	pDestroyMenu        = user32.NewProc("DestroyMenu")
	pGetCursorPos       = user32.NewProc("GetCursorPos")
	pSetForeground      = user32.NewProc("SetForegroundWindow")
	pCreateIconIndirect = user32.NewProc("CreateIconIndirect")
	pRegisterWindowMsg  = user32.NewProc("RegisterWindowMessageW")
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

	nimAdd, nimModify, nimDelete = 0, 1, 2

	mfGrey, mfChecked, mfPopup, mfSeparator = 0x1, 0x8, 0x10, 0x800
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
	wnd        uintptr
	icons      [3]uintptr
	taskbarMsg uintptr
	configFile string
	stateDir   string

	mu     sync.Mutex
	cfg    Config
	cfgErr error
	drives []*drive
	ending bool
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
	var seen time.Time
	for ; ; time.Sleep(3 * time.Second) {
		st, err := os.Stat(t.configFile)
		if err == nil && st.ModTime().Equal(seen) {
			continue
		}
		c, err := loadConfig(t.configFile)
		if st, serr := os.Stat(t.configFile); serr == nil {
			seen = st.ModTime()
		}
		t.mu.Lock()
		if t.cfgErr = err; err == nil {
			t.cfg = c
		}
		t.mu.Unlock()
		if err != nil {
			logf("%v", err)
		} else {
			t.apply(c)
		}
		t.changed()
	}
}

// apply stops the drives that changed or went, then starts the new ones. A
// change that only concerns agents leaves the drive alone.
func (t *tray) apply(c Config) {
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
			d = newDrive(want[m.Name], c.SSHFSWin, t.stateDir, t.changed)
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
	windows.ShellExecute(0, u16("open"), u16(path), nil, nil, windows.SW_SHOWNORMAL)
}

func confirm(text string) bool {
	const yes = 6
	r, _ := windows.MessageBox(0, u16(text), u16("Tetherdrive"),
		windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return r == yes
}

func warn(text string) {
	windows.MessageBox(0, u16(text), u16("Tetherdrive"),
		windows.MB_OK|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
}

// makeIcon draws a filled circle.
func makeIcon(r, g, b byte) uintptr {
	const n = 32
	px := make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			dx, dy := float64(x)-15.5, float64(y)-15.5
			if dx*dx+dy*dy <= 14*14 {
				copy(px[(y*n+x)*4:], []byte{b, g, r, 255})
			}
		}
	}
	mask := make([]byte, n*n/8)
	color, _, _ := pCreateBitmap.Call(n, n, 1, 32, uintptr(unsafe.Pointer(&px[0])))
	bits, _, _ := pCreateBitmap.Call(n, n, 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	ii := iconInfo{IsIcon: 1, Mask: bits, Color: color}
	h, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	pDeleteObject.Call(color)
	pDeleteObject.Call(bits)
	return h
}

var stateNames = [...]string{"off", "connecting", "connected"}

func (t *tray) show(op uintptr) {
	drives, _, cfgErr := t.snapshot()
	tip, icon := "Tetherdrive", stOff
	if cfgErr != nil {
		tip += "\nthe settings file has a mistake"
	}
	for _, d := range drives {
		s, _, _ := d.status()
		tip += "\n" + d.m.Name + ": " + stateNames[s]
		if icon != stConnecting && s != stOff {
			icon = s // amber while any drive is on its way, green when all that are wanted are up
		}
	}
	nid := notifyIconData{Wnd: t.wnd, ID: 1, Flags: 0x7, CallbackMessage: wmTray, Icon: t.icons[icon]}
	nid.Size = uint32(unsafe.Sizeof(nid))
	u, _ := windows.UTF16FromString(tip)
	copy(nid.Tip[:len(nid.Tip)-1], u)
	pShellNotifyIcon.Call(op, uintptr(unsafe.Pointer(&nid)))
}

func short(s string) string {
	if r := []rune(s); len(r) > 90 {
		return string(r[:90]) + "..."
	}
	return s
}

func (t *tray) menu() {
	drives, cfg, cfgErr := t.snapshot()
	var acts []func()
	add := func(menu, flags uintptr, text string, act func()) {
		if act == nil {
			flags |= mfGrey
		}
		acts = append(acts, act)
		pAppendMenu.Call(menu, flags, uintptr(len(acts)), uintptr(unsafe.Pointer(u16(strings.ReplaceAll(text, "&", "&&")))))
	}
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m) // takes the submenus with it
	line := func() { pAppendMenu.Call(m, mfSeparator, 0, 0) }

	if cfgErr != nil {
		add(m, 0, short(cfgErr.Error()), nil)
		line()
	}
	if len(cfg.Machines) == 0 {
		add(m, 0, "No machines yet, add one in the settings", nil)
	}
	for _, x := range cfg.Machines {
		sub, _, _ := pCreatePopupMenu.Call()
		title, on := x.Name+" ", uintptr(mfChecked)
		if x.DriveLetter != "" {
			title += "(" + x.DriveLetter + ":) "
		}
		i := slices.IndexFunc(drives, func(d *drive) bool { return d.m.Name == x.Name })
		switch {
		case x.Off:
			title, on = title+"switched off", 0
		case i < 0:
			title += "no drive"
		default:
			d := drives[i]
			s, note, ejected := d.status()
			title += stateNames[s]
			if note != "" {
				add(sub, 0, short(note), nil)
			}
			open, connect, eject := func() { shellOpen(d.root()) }, d.connect, func() { t.eject(d) }
			if s != stConnected {
				open = nil
			}
			if ejected {
				eject = nil
			} else if s == stConnected {
				connect = nil
			}
			add(sub, 0, "Open", open)
			add(sub, 0, "Connect", connect)
			add(sub, 0, "Eject", eject)
			pAppendMenu.Call(sub, mfSeparator, 0, 0)
		}
		add(sub, on, "Switched on", func() {
			t.change(x, "Switch it off", func() error { return switchMachine(t.configFile, t.stateDir, x.Name, x.Off) })
		})
		letters, _, _ := pCreatePopupMenu.Call()
		for _, l := range append([]string{""}, freeLetters(cfg, x)...) {
			text, flags := l+":", uintptr(0)
			if l == "" {
				text = "No drive"
			}
			if l == x.DriveLetter {
				flags = mfChecked
			}
			add(letters, flags, text, func() {
				if l != x.DriveLetter {
					t.change(x, "Change it", func() error {
						return changeMachine(t.configFile, x.Name, func(m *Machine) { m.DriveLetter = l })
					})
				}
			})
		}
		pAppendMenu.Call(sub, mfPopup, letters, uintptr(unsafe.Pointer(u16("Drive letter"))))
		pAppendMenu.Call(m, mfPopup, sub, uintptr(unsafe.Pointer(u16(title))))
	}
	line()
	var opened []string
	for _, x := range cfg.Machines {
		if !x.Off && x.Agents.Enabled && len(x.Agents.Folders) > 0 {
			how := " (read)"
			if x.Agents.Write && !x.ReadOnly {
				how = " (write)"
			}
			opened = append(opened, x.Name+how)
		}
	}
	if opened == nil {
		opened = []string{"none"}
	}
	add(m, 0, short("Opened to agents: "+strings.Join(opened, ", ")), nil)
	line()
	auto, checked := autoStartOn(), uintptr(0)
	if auto {
		checked = mfChecked
	}
	add(m, checked, "Start with Windows", func() {
		if err := setAutoStart(!auto); err != nil {
			logf("start with Windows: %v", err)
		}
	})
	add(m, 0, "Edit settings", func() { shellOpen(t.configFile) })
	add(m, 0, "Open logs", func() { shellOpen(t.stateDir) })
	add(m, 0, "Quit", t.quit)

	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForeground.Call(t.wnd)
	const returnChoice, bottom, noNotify = 0x100, 0x20, 0x80
	n, _, _ := pTrackPopupMenu.Call(m, returnChoice|bottom|noNotify, uintptr(pt.X), uintptr(pt.Y), 0, t.wnd, 0)
	if n > 0 && acts[n-1] != nil {
		go acts[n-1]()
	}
}

// freeLetters gives the letters a machine can have: its own, and those that
// neither Windows nor another machine that is switched on uses.
func freeLetters(c Config, m Machine) (free []string) {
	for l := 'D'; l <= 'Z'; l++ {
		s := string(l)
		other := slices.ContainsFunc(c.Machines, func(x Machine) bool {
			return x.Name != m.Name && !x.Off && x.DriveLetter == s
		})
		if s == m.DriveLetter || !other && !letterTaken(s) {
			free = append(free, s)
		}
	}
	return free
}

// change runs a change to the settings, and asks first when it takes a drive
// down that is up.
func (t *tray) change(m Machine, what string, do func() error) {
	drives, _, _ := t.snapshot()
	for _, d := range drives {
		if s, _, _ := d.status(); d.m.Name == m.Name && s == stConnected &&
			!confirm("Close any files that are open on "+d.m.DriveLetter+": first. "+what+" now?") {
			return
		}
	}
	if err := do(); err != nil {
		logf("%s: %v", m.Name, err)
		warn(err.Error())
	}
}

// eject always asks first while a drive is up: a WinFsp drive has no volume lock,
// so there is no way to tell whether a file on it is still open.
func (t *tray) eject(d *drive) {
	if s, _, _ := d.status(); s != stConnected || confirm("Close any files that are open on "+d.m.DriveLetter+": first. Eject it now?") {
		d.eject()
	}
}

func (t *tray) quit() {
	drives, _, _ := t.snapshot()
	var up []string
	for _, d := range drives {
		if s, _, _ := d.status(); s == stConnected {
			up = append(up, d.m.DriveLetter+":")
		}
	}
	if up == nil || confirm("Close any files that are open on "+strings.Join(up, ", ")+" first. Quit now?") {
		pPostMessage.Call(t.wnd, wmQuit, 0, 0)
	}
}

func (t *tray) wndProc(h, m, w, l uintptr) uintptr {
	switch m {
	case wmTray:
		if l == wmRButtonUp || l == wmLButtonUp {
			t.menu()
		}
		return 0
	case wmState:
		t.show(nimModify)
		return 0
	case wmQuit, wmDestroy:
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

func runTray() error {
	runtime.LockOSThread()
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
	if _, err := windows.CreateMutex(nil, true, u16(mutex)); err != nil {
		return nil // it is already running
	}
	t := &tray{configFile: config, stateDir: state}
	t.icons = [3]uintptr{makeIcon(130, 130, 130), makeIcon(230, 160, 20), makeIcon(40, 170, 80)}
	t.taskbarMsg, _, _ = pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))

	class := u16("Tetherdrive")
	wc := wndClassEx{WndProc: windows.NewCallback(t.wndProc), ClassName: class}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	t.wnd, _, err = pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if t.wnd == 0 {
		return err
	}
	t.show(nimAdd)
	logf("started, version %s", version)
	go t.follow()

	var ms message
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&ms)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&ms)))
	}
	t.mu.Lock()
	t.ending = true
	drives := t.drives
	t.mu.Unlock()
	for _, d := range drives {
		d.stop()
	}
	return nil
}
