package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	stOff = iota
	stConnecting
	stConnected

	firstWait = 10 * time.Second
	longWait  = 5 * time.Minute
)

// drive keeps one machine mounted. The fields under mu are shared with the menu.
type drive struct {
	m            Machine
	sshfs        string
	sshfsSetting string
	stateFile    string // there while the drive is ejected, so it stays so after a restart
	changed      func()
	wake         chan struct{}

	mu      sync.Mutex
	state   int
	note    string // what is wrong, for the menu
	ejected bool
	up      bool               // mounted, even while the server is silent
	report  bool               // the person asked for something and has not been told how it went
	hangUp  context.CancelFunc // ends the look at the server that is under way
	tell    func(string)
	gone    bool // taken out of the settings, or the program is ending
	job     windows.Handle
	ended   chan struct{}
}

func newDrive(m Machine, sshfs, stateDir string, changed func()) *drive {
	setting := sshfs
	if sshfs == "" {
		sshfs = filepath.Join(os.Getenv("ProgramFiles"), "SSHFS-Win", "bin", "sshfs-win.exe")
	}
	d := &drive{
		m: m, sshfs: sshfs, sshfsSetting: setting, stateFile: ejectedFile(stateDir, m.Name),
		changed: changed, tell: func(string) {}, wake: make(chan struct{}, 1), ended: make(chan struct{}),
	}
	d.ejected = fileExists(d.stateFile)
	return d
}

func (d *drive) root() string { return d.m.DriveLetter + `:\` }

func (d *drive) status() (state int, note string, ejected bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state, d.note, d.ejected
}

func (d *drive) mounted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.up
}

// asked reports whether the person wants the drive down.
func (d *drive) asked() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ejected || d.gone
}

func (d *drive) set(state int, note string) {
	d.mu.Lock()
	report := d.report && (state != stConnecting || note != "")
	if report {
		d.report = false
	}
	same := d.state == state && d.note == note
	d.state, d.note = state, note
	d.mu.Unlock()
	if report {
		switch {
		case note != "":
			d.tell(d.m.Name + " is not connected: " + note + ".")
		case state == stConnected:
			d.tell(d.m.Name + " is connected as " + d.m.DriveLetter + ":")
		default:
			d.tell(d.m.Name + " is ejected.")
		}
	}
	if same {
		return
	}
	if note != "" {
		logf("%s: %s", d.m.Name, note)
	}
	d.changed()
}

func (d *drive) kick() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// sleep reports whether it was woken before its time.
func (d *drive) sleep(t time.Duration) bool {
	select {
	case <-d.wake:
		return true
	case <-time.After(t):
		return false
	}
}

func (d *drive) connect() {
	d.mu.Lock()
	d.ejected, d.report = false, true
	d.mu.Unlock()
	os.Remove(d.stateFile)
	d.kick()
}

func (d *drive) eject() {
	d.mu.Lock()
	d.ejected, d.report = true, true
	d.mu.Unlock()
	os.WriteFile(d.stateFile, nil, 0o600)
	logf("%s: ejected", d.m.Name)
	d.unmount()
	d.kick()
}

// stop ends the drive for good and waits until its letter is free again.
func (d *drive) stop() {
	d.mu.Lock()
	d.gone = true
	d.mu.Unlock()
	d.unmount()
	d.kick()
	<-d.ended
}

func (d *drive) unmount() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hangUp != nil {
		d.hangUp()
	}
	if d.job != 0 {
		windows.TerminateJobObject(d.job, 1)
	}
}

func (d *drive) run() {
	defer close(d.ended)
	wait := firstWait
	rest := func() {
		if d.sleep(wait) {
			wait = firstWait
		} else {
			wait = min(wait*2, longWait)
		}
	}
	for {
		d.mu.Lock()
		gone, off := d.gone, d.ejected
		d.mu.Unlock()
		switch {
		case gone:
			return
		case off:
			d.set(stOff, "")
			<-d.wake
			wait = firstWait
			continue
		case letterTaken(d.m.DriveLetter):
			d.set(stConnecting, "drive "+d.m.DriveLetter+": is in use by something else")
			d.sleep(firstWait)
			continue
		}
		d.set(stConnecting, "")
		if !d.answers() {
			if d.asked() {
				continue
			}
			d.set(stConnecting, "the server does not answer")
			rest()
			continue
		}
		started := time.Now()
		err := d.mountOnce()
		lasted := time.Since(started).Round(time.Second)
		logf("%s: the mount ended after %s", d.m.Name, lasted)
		if err != nil {
			d.set(stConnecting, err.Error())
		}
		if d.asked() {
			continue
		}
		if lasted > time.Minute {
			wait = firstWait
		} else {
			rest()
		}
	}
}

// letterTaken looks at the letters in use and at the network drives Windows
// remembers, so a share that is only disconnected keeps its letter.
func letterTaken(letter string) bool {
	if used, err := windows.GetLogicalDrives(); err != nil || used&(1<<(letter[0]-'A')) != 0 {
		return true
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Network\`+letter, registry.QUERY_VALUE)
	if err == nil {
		k.Close()
	}
	return err == nil
}

// answers looks for the server for at most 5 seconds. An eject or a stop ends it
// at once.
func (d *drive) answers() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d.mu.Lock()
	if d.ejected || d.gone {
		cancel()
	}
	d.hangUp = cancel
	d.mu.Unlock()
	return reachable(ctx, d.m)
}

func reachable(ctx context.Context, m Machine) bool {
	c, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(m.Host, fmt.Sprint(m.Port)))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// mounted never waits more than 3 seconds, since a stalled mount can hang a
// plain look at the drive.
func mounted(root string) bool {
	ch := make(chan bool, 1)
	go func() { _, err := os.Stat(root); ch <- err == nil }()
	select {
	case ok := <-ch:
		return ok
	case <-time.After(3 * time.Second):
		return false
	}
}

func mountArgs(m Machine, knownHosts string) []string {
	host := m.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	opts := []string{
		"BatchMode=yes", "StrictHostKeyChecking=accept-new", "UserKnownHostsFile=" + sshPath(knownHosts),
		"idmap=user", "reconnect", "ServerAliveInterval=15", "ServerAliveCountMax=3", fmt.Sprintf("port=%d", m.Port),
	}
	if m.KeyFile != "" {
		opts = append(opts, "IdentityFile="+sshPath(m.KeyFile))
	}
	if m.ReadOnly {
		// sshfs-win ignores "ro", so the server itself is told to refuse every write.
		opts = append(opts, "sftp_server="+m.SFTPServer+" -R")
	}
	args := []string{"cmd", m.User + "@" + host + ":" + m.Folder, m.DriveLetter + ":"}
	for _, o := range append(opts, m.Options...) {
		args = append(args, "-o", o)
	}
	return append(args, "-f")
}

// sshPath writes a Windows path the way ssh reads it in an option.
func sshPath(p string) string {
	p = filepath.ToSlash(p)
	if strings.Contains(p, " ") {
		p = `"` + p + `"`
	}
	return p
}

// said keeps the last thing the mount program printed, for the log and the menu.
type said struct {
	name string
	mu   sync.Mutex
	last string
}

func (s *said) Write(b []byte) (int, error) {
	for _, t := range strings.Split(string(b), "\n") {
		if t = strings.TrimSpace(t); t != "" && t != "The service sshfs has been started." {
			logf("%s: %s", s.name, t)
			s.mu.Lock()
			s.last = t
			s.mu.Unlock()
		}
	}
	return len(b), nil
}

func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// newJob makes a job that takes its processes with it when it is closed, so a
// mount can never outlive this program.
func newJob() (windows.Handle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

// startInJob starts the command stopped, puts it in the job and lets it run, so
// nothing it starts can be outside the job.
func startInJob(c *exec.Cmd, job windows.Handle) error {
	c.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if err := c.Start(); err != nil {
		return err
	}
	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.PROCESS_SUSPEND_RESUME
	h, err := windows.OpenProcess(access, false, uint32(c.Process.Pid))
	if err == nil {
		defer windows.CloseHandle(h)
		if err = windows.AssignProcessToJobObject(job, h); err == nil {
			if r, _, _ := ntResumeProcess.Call(uintptr(h)); r != 0 {
				err = fmt.Errorf("the mount program could not be started (%x)", r)
			}
		}
	}
	if err != nil {
		c.Process.Kill()
		c.Wait()
	}
	return err
}

// mountOnce mounts the drive and returns when the mount has ended.
func (d *drive) mountOnce() error {
	job, err := newJob()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	c := exec.Command(d.sshfs, mountArgs(d.m, filepath.Join(home, ".ssh", "known_hosts"))...)
	hideWindow(c)
	out := &said{name: d.m.Name}
	c.Stderr = out
	c.WaitDelay = 5 * time.Second
	if err := startInJob(c, job); err != nil {
		windows.CloseHandle(job)
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("SSHFS-Win is not installed, or sshfs_win_path is wrong")
		}
		return err
	}
	d.mu.Lock()
	d.job = job
	if d.ejected || d.gone { // asked while it was starting
		windows.TerminateJobObject(job, 1)
	}
	d.mu.Unlock()
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	was := d.watch(done)
	d.mu.Lock()
	d.job, d.up = 0, false
	asked := d.ejected || d.gone
	d.mu.Unlock()
	windows.CloseHandle(job)
	out.mu.Lock()
	defer out.mu.Unlock()
	if asked || was {
		return nil
	}
	if out.last == "" {
		out.last = "the drive did not come up"
	}
	return errors.New(out.last)
}

// watch follows a mount until it ends and reports whether it was ever up. When
// the server stays away for about a minute the drive is taken down, since a
// dead drive makes Explorer hang.
func (d *drive) watch(done chan struct{}) (up bool) {
	for range 60 {
		if up = mounted(d.root()); up {
			break
		}
		select {
		case <-done:
			return false
		case <-time.After(time.Second):
		}
	}
	if !up {
		d.unmount()
		<-done
		return false
	}
	logf("%s: connected", d.m.Name)
	d.mu.Lock()
	d.up = true
	d.mu.Unlock()
	d.set(stConnected, "")
	missed := 0
	for {
		select {
		case <-done:
			return true
		case <-d.wake: // Connect was chosen, so look now
		case <-time.After(15 * time.Second):
		}
		if d.answers() {
			missed = 0
			d.set(stConnected, "")
			continue
		}
		if d.asked() {
			<-done
			return true
		}
		d.set(stConnecting, "the server does not answer")
		if missed++; missed == 4 {
			logf("%s: taking the drive down until the server is back", d.m.Name)
			d.unmount()
		}
	}
}
