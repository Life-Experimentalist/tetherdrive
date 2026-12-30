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
	stConnecting = iota // the first try since the person or Windows asked for it
	stConnected
	stSilent  // mounted, but the server says nothing just now
	stAway    // the server can't be reached, which mends itself
	stProblem // it can't work until somebody changes something

	firstWait = 10 * time.Second
	awayWait  = time.Minute
	longWait  = 5 * time.Minute

	dialTime  = 15 * time.Second // a slow line can need several seconds to answer
	mountTime = 3 * time.Minute
	silence   = 75 * time.Second // after this a silent drive is taken down
)

// trouble says what is wrong and what to do about it, each in one sentence.
type trouble struct {
	state     int
	what, fix string
}

func (t trouble) Error() string { return t.what }

// drive keeps one machine mounted. The fields under mu are shared with the menu.
type drive struct {
	m            Machine
	sshfs        string
	sshfsSetting string
	changed      func()
	wake         chan struct{}

	mu     sync.Mutex
	now    trouble            // the state, and what is wrong if anything is
	up     bool               // mounted, even while the server is silent
	report bool               // the person asked for something and has not been told how it went
	hangUp context.CancelFunc // ends the look at the server that is under way
	tell   func(string)
	gone   bool // switched off, taken out of the settings, or the program is ending
	job    windows.Handle
	ended  chan struct{}
}

func newDrive(m Machine, sshfs string, changed func()) *drive {
	setting := sshfs
	if sshfs == "" {
		sshfs = filepath.Join(os.Getenv("ProgramFiles"), "SSHFS-Win", "bin", "sshfs-win.exe")
	}
	return &drive{
		m: m, sshfs: sshfs, sshfsSetting: setting,
		changed: changed, tell: func(string) {}, wake: make(chan struct{}, 1), ended: make(chan struct{}),
	}
}

func (d *drive) root() string { return d.m.DriveLetter + `:\` }

func (d *drive) status() trouble {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now
}

func (d *drive) mounted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.up
}

func (d *drive) stopping() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.gone
}

func (d *drive) set(now trouble) {
	d.mu.Lock()
	report := d.report && now.state != stConnecting && !d.gone
	if report {
		d.report = false
	}
	same := d.now == now
	d.now = now
	d.mu.Unlock()
	if report {
		if now.state == stConnected {
			d.tell(d.m.Name + " is connected. Its files are on " + d.m.DriveLetter + ":")
		} else {
			d.tell(now.what + " " + now.fix)
		}
	}
	if same {
		return
	}
	if now.what != "" {
		logf("%s: %s", d.m.Name, now.what)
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

// retry looks again at once and tells the person how it went.
func (d *drive) retry() {
	d.mu.Lock()
	d.report = true
	d.mu.Unlock()
	d.set(trouble{})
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
	rest := func(most time.Duration) {
		if d.sleep(wait) {
			wait = firstWait
		} else {
			wait = min(wait*2, most)
		}
	}
	for !d.stopping() {
		if letterTaken(d.m.DriveLetter) {
			d.set(trouble{
				stProblem, d.m.DriveLetter + ": is already used by another program or network drive.",
				"Free " + d.m.DriveLetter + ": or pick another letter for " + d.m.Name + ".",
			})
			d.sleep(firstWait)
			continue
		}
		started := time.Now()
		if err := d.answers(); err != nil {
			if d.stopping() {
				return
			}
			logf("%s: no answer in %s: %v", d.m.Name, time.Since(started).Round(100*time.Millisecond), err)
			d.set(noAnswer(d.m, err))
			rest(awayWait)
			continue
		}
		started = time.Now()
		err := d.mountOnce()
		if d.stopping() {
			return
		}
		lasted := time.Since(started).Round(time.Second)
		logf("%s: the mount ended after %s", d.m.Name, lasted)
		if err == nil { // it was up, so it is worth an early try
			d.set(trouble{})
			wait = firstWait
			if lasted < time.Minute {
				d.sleep(wait)
			}
			continue
		}
		var t trouble
		if !errors.As(err, &t) {
			t = trouble{stProblem, "The drive could not be started: " + err.Error() + ".", "Tetherdrive tries again by itself."}
		}
		d.set(t)
		if t.state == stAway {
			rest(awayWait)
		} else {
			rest(longWait)
		}
	}
}

// noAnswer puts a failed look at the server into words.
func noAnswer(m Machine, err error) trouble {
	var dns *net.DNSError
	if errors.As(err, &dns) && dns.IsNotFound {
		return trouble{stAway, "Windows can't find the address " + m.Host + ".", "Check your network or VPN. Tetherdrive keeps trying."}
	}
	if errors.Is(err, windows.WSAECONNREFUSED) {
		return trouble{stAway, m.Name + " is on, but its SSH server is not running.", "Start SSH there. Tetherdrive keeps trying."}
	}
	return trouble{stAway, m.Name + " doesn't answer.", "Check that it is on and that your network or VPN is up. Tetherdrive keeps trying."}
}

// mountFailed puts what sshfs and ssh printed into words. The log has it all.
func mountFailed(m Machine, out string) trouble {
	has := func(s string) bool { return strings.Contains(out, s) }
	switch {
	case has("IDENTIFICATION HAS CHANGED"), has("Host key verification failed"):
		return trouble{
			stProblem, m.Name + " doesn't look like the same computer as before, so nothing was sent to it.",
			"If you reinstalled it, run this once: ssh-keygen -R " + m.Host,
		}
	case has("Permission denied (") && has("no such identity"):
		return trouble{stProblem, "The key file for " + m.Name + " is not on this PC.", "Correct key_file in the settings file."}
	case has("Permission denied ("):
		return trouble{stProblem, m.Name + " refused the sign-in as " + m.User + ".", "Check user and key_file in the settings file."}
	case has(m.Folder + ": No such file or directory"), has(m.Folder + ": Permission denied"), has(m.Folder + ": Not a directory"):
		return trouble{stProblem, "The folder " + m.Folder + " can't be opened on " + m.Name + ".", "Correct folder in the settings file."}
	}
	return trouble{stAway, "The connection to " + m.Name + " broke off before the drive was ready.", "Tetherdrive keeps trying."}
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

// answers looks for the server. A stop ends the look at once.
func (d *drive) answers() error {
	ctx, cancel := context.WithTimeout(context.Background(), dialTime)
	defer cancel()
	d.mu.Lock()
	if d.gone {
		cancel()
	}
	d.hangUp = cancel
	d.mu.Unlock()
	return reachable(ctx, d.m)
}

func reachable(ctx context.Context, m Machine) error {
	c, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(m.Host, fmt.Sprint(m.Port)))
	if err == nil {
		c.Close()
	}
	return err
}

// mounted never waits longer than limit, since a stalled mount can hang a plain
// look at the drive.
func mounted(root string, limit time.Duration) bool {
	ch := make(chan bool, 1)
	go func() { _, err := os.Stat(root); ch <- err == nil }()
	select {
	case ok := <-ch:
		return ok
	case <-time.After(limit):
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

// said keeps what the mount program printed, for the log and for mountFailed.
type said struct {
	name string
	mu   sync.Mutex
	all  string
}

func (s *said) Write(b []byte) (int, error) {
	for _, t := range strings.Split(string(b), "\n") {
		if t = strings.TrimSpace(t); t != "" && t != "The service sshfs has been started." {
			logf("%s: %s", s.name, t)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.all) < 10_000 {
		s.all += string(b)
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
			return trouble{stProblem, "SSHFS-Win, which makes the drives, is not installed.", "Install it: winget install SSHFS-Win.SSHFS-Win"}
		}
		return err
	}
	d.mu.Lock()
	d.job = job
	if d.gone { // asked while it was starting
		windows.TerminateJobObject(job, 1)
	}
	d.mu.Unlock()
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	was := d.watch(done)
	d.mu.Lock()
	d.job, d.up = 0, false
	gone := d.gone
	d.mu.Unlock()
	windows.CloseHandle(job)
	if gone || was {
		return nil
	}
	out.mu.Lock()
	defer out.mu.Unlock()
	return mountFailed(d.m, out.all)
}

// watch follows a mount until it ends and reports whether it was ever up. A
// drive that stays silent is taken down, since a dead drive makes Explorer hang.
func (d *drive) watch(done chan struct{}) (up bool) {
	for end := time.Now().Add(mountTime); time.Now().Before(end); {
		if up = mounted(d.root(), 3*time.Second); up {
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
	d.set(trouble{state: stConnected})
	last := time.Now()
	for {
		select {
		case <-done:
			return true
		case <-d.wake:
		case <-time.After(15 * time.Second):
		}
		err := d.alive()
		switch {
		case d.stopping():
			<-done
			return true
		case err == nil:
			last = time.Now()
			d.set(trouble{state: stConnected})
		case time.Since(last) < silence:
			d.set(trouble{
				stSilent, d.m.Name + " has stopped answering.",
				"If it stays silent, " + d.m.DriveLetter + ": closes and comes back by itself later.",
			})
		default:
			logf("%s: taking the drive down until the server is back: %v", d.m.Name, err)
			d.unmount()
			<-done
			return true
		}
	}
}

// alive asks the server and the drive itself. On a slow line either can be the
// first to answer, and one is enough.
func (d *drive) alive() error {
	dial, look := make(chan error, 1), make(chan bool, 1)
	go func() { dial <- d.answers() }()
	go func() { look <- mounted(d.root(), dialTime) }()
	select {
	case err := <-dial:
		if err != nil && !d.stopping() && <-look {
			return nil
		}
		return err
	case ok := <-look:
		if ok {
			return nil
		}
		return <-dial
	}
}
