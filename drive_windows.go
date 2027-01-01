package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	awayWait  = 30 * time.Second
	longWait  = 5 * time.Minute

	mountTime = 3 * time.Minute
	backTime  = 20 * time.Second // the same, once the server has answered quickly
	quick     = 3 * time.Second  // how fast a lost server must answer to get its letter back

	// Explorer waits with a drive that does not answer, so these are short.
	lookEvery = 3 * time.Second
	slow      = 2 * time.Second  // an answer that takes longer makes the drive silent
	elsewhere = 4 * time.Second  // from here another address may take over
	silence   = 6 * time.Second  // after this a silent drive is taken down
	patience  = 30 * time.Second // the same, when its server still greets new callers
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
	via    route // the address in use

	// Only run and what it calls use these two.
	failed  map[string]bool      // addresses that let this round down, tried last
	strange map[string]time.Time // addresses where another machine answered
	stand   *standIn             // on the letter while the machine is away
	moving  bool                 // the last mount ended because another address is better
}

func newDrive(m Machine, sshfs string, changed func()) *drive {
	setting := sshfs
	if sshfs == "" {
		sshfs = filepath.Join(os.Getenv("ProgramFiles"), "SSHFS-Win", "bin", "sshfs-win.exe")
	}
	return &drive{
		m: m, sshfs: sshfs, sshfsSetting: setting,
		changed: changed, tell: func(string) {}, wake: make(chan struct{}, 1), ended: make(chan struct{}),
		failed: map[string]bool{}, strange: map[string]time.Time{},
	}
}

func (d *drive) root() string { return d.m.DriveLetter + `:\` }

func (d *drive) status() trouble {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now
}

func (d *drive) route() route {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.via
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
	nameLetter(d.m.DriveLetter, "")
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
	defer d.leave()
	wait := firstWait
	rest := func(most time.Duration) {
		if d.sleep(wait) {
			wait = firstWait
			clear(d.strange)
		} else {
			wait = min(wait*2, most)
		}
	}
	for !d.stopping() {
		held := d.held()
		if !held && letterTaken(d.m.DriveLetter) {
			d.set(trouble{
				stProblem, d.m.DriveLetter + ": is already used by another program or network drive.",
				"Free " + d.m.DriveLetter + ": or pick another letter for " + d.m.Name + ".",
			})
			d.sleep(firstWait)
			continue
		}
		started := time.Now()
		via, err := d.answers(d.hostsToTry(), held)
		if err != nil && (held || err != errNoGreeting) {
			if d.stopping() {
				return
			}
			logf("%s: no answer in %s: %v", d.m.Name, time.Since(started).Round(100*time.Millisecond), err)
			d.lose(noAnswer(d.m, err, d.strange))
			rest(awayWait)
			continue
		}
		via = d.nearer(via)
		if d.stopping() {
			return
		}
		d.mu.Lock()
		d.via = via
		d.mu.Unlock()
		d.leave()
		started, d.moving = time.Now(), false
		most := mountTime
		if held {
			most = backTime
		}
		nameLetter(d.m.DriveLetter, d.m.Name) // there when the drive appears
		err = d.mountOnce(via.host, most)
		if d.stopping() {
			return
		}
		lasted := time.Since(started).Round(time.Second)
		logf("%s: the mount ended after %s", d.m.Name, lasted)
		if err == nil { // it was up, so it is worth an early try
			wait = firstWait
			if d.moving {
				d.set(trouble{})
				continue
			}
			d.lose(trouble{stAway, d.m.Name + " has stopped answering.", "The drive comes back by itself."})
			if lasted < time.Minute && !d.failed[via.host] {
				d.sleep(wait)
			}
			continue
		}
		var t trouble
		if !errors.As(err, &t) {
			t = trouble{stProblem, "The drive could not be started: " + err.Error() + ".", "Tetherdrive tries again by itself."}
		}
		if t == strangeHost {
			logf("%s: %s did not prove to be this machine, so it is left out for a while", d.m.Name, via.host)
			d.strange[via.host] = time.Now()
			continue
		}
		d.failed[via.host] = true
		if slices.ContainsFunc(d.hostsToTry(), func(h string) bool { return !d.failed[h] }) {
			logf("%s: %s Trying another address.", d.m.Name, t.what)
			continue
		}
		clear(d.failed)
		d.lose(t)
		if t.state == stAway {
			rest(awayWait)
		} else {
			rest(longWait)
		}
	}
}

// hostsToTry leaves out the addresses where another machine answered lately, and
// puts those that just failed last.
func (d *drive) hostsToTry() (good []string) {
	var bad []string
	for _, h := range d.m.hosts() {
		if at, ok := d.strange[h]; ok && time.Since(at) < longWait {
			continue
		}
		delete(d.strange, h)
		if d.failed[h] {
			bad = append(bad, h)
		} else {
			good = append(good, h)
		}
	}
	return append(good, bad...)
}

// noAnswer puts a failed look at the server into words.
func noAnswer(m Machine, err error, strange map[string]time.Time) trouble {
	const fix = "Check that it is on and that your Wi-Fi, network or VPN works. Tetherdrive keeps trying."
	var dns *net.DNSError
	var each routeErrors
	if errors.As(err, &each) && m.OtherHosts != nil {
		var why []string
		for _, r := range each {
			w := "no answer"
			switch {
			case errors.As(r.err, &dns) && dns.IsNotFound:
				w = "Windows can't find it"
			case errors.Is(r.err, windows.WSAECONNREFUSED):
				w = "it is on, but SSH is not running"
			case errors.Is(r.err, windows.WSAENETUNREACH), errors.Is(r.err, windows.WSAEHOSTUNREACH):
				w = "no way there from this network"
			}
			why = append(why, r.host+": "+w+".")
		}
		for _, h := range m.OtherHosts {
			if _, ok := strange[h]; ok {
				why = append(why, h+": not confirmed as "+m.Name+", so not used.")
			}
		}
		return trouble{stAway, "No address of " + m.Name + " works now. " + strings.Join(why, " "), fix}
	}
	if errors.As(err, &dns) && dns.IsNotFound {
		return trouble{stAway, "Windows can't find the address " + m.Host + ".", "Check your network or VPN. Tetherdrive keeps trying."}
	}
	if errors.Is(err, windows.WSAECONNREFUSED) {
		return trouble{stAway, m.Name + " is on, but its SSH server is not running.", "Start SSH there. Tetherdrive keeps trying."}
	}
	return trouble{stAway, m.Name + " doesn't answer.", fix}
}

// strangeHost means that a further address belongs to another machine, or that
// this one's key is not known yet from its first address.
var strangeHost = trouble{state: stProblem, what: "another machine answered"}

// mountFailed puts what sshfs and ssh printed into words. The log has it all.
func mountFailed(m Machine, host, out string) trouble {
	has := func(s string) bool { return strings.Contains(out, s) }
	switch {
	case host != m.Host && (has("IDENTIFICATION HAS CHANGED") || has("Host key verification failed")):
		return strangeHost
	case has("IDENTIFICATION HAS CHANGED"), has("Host key verification failed"):
		return trouble{
			stProblem, m.Name + " doesn't look like the same computer as before, so nothing was sent to it.",
			"If you reinstalled it, run this once: ssh-keygen -R " + m.Host,
		}
	case has("Permission denied (") && has("no such identity"):
		return trouble{stProblem, "The key file for " + m.Name + " is not on this PC.", "Correct the key file in the settings of " + m.Name + "."}
	case has("Permission denied ("):
		return trouble{stProblem, m.Name + " refused the sign-in as " + m.User + ".", "Check the user and the key file in the settings of " + m.Name + "."}
	case has(m.Folder + ": No such file or directory"), has(m.Folder + ": Permission denied"), has(m.Folder + ": Not a directory"):
		return trouble{stProblem, "The folder " + m.Folder + " can't be opened on " + m.Name + ".", "Correct the folder in the settings of " + m.Name + "."}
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

// answers looks for the server at these addresses. A stop ends the look at once.
// With soon, only an SSH server that speaks quickly counts.
func (d *drive) answers(hosts []string, soon bool) (route, error) {
	most := dialTime
	if soon {
		most = quick
		if len(hosts) > 1 {
			most += headStart
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), most)
	defer cancel()
	d.mu.Lock()
	if d.gone {
		cancel()
	}
	d.hangUp = cancel
	d.mu.Unlock()
	return pickRoute(ctx, d.m.Port, hosts, soon || len(d.m.hosts()) > 1)
}

// nearer is for a way that goes beyond this PC's own networks. It asks the
// machine for an address on one of them, and gives that way if there is one.
func (d *drive) nearer(via route) route {
	local := localNetworks()
	if onNetworks(local, via.host) {
		return via
	}
	ctx, cancel := context.WithTimeout(context.Background(), dialTime)
	defer cancel()
	d.mu.Lock()
	if d.gone {
		d.mu.Unlock()
		return via
	}
	d.hangUp = cancel
	d.mu.Unlock()
	near := slices.DeleteFunc(learn(ctx, d.m, via.host), func(h string) bool { return d.failed[h] || !onNetworks(local, h) })
	if len(near) > 0 {
		if r, err := d.answers(near, true); err == nil {
			return r
		}
	}
	return via
}

// keepLearning asks the machine for its addresses when the drive connects and
// now and then after, so that one that changes or a VPN added later is known
// before it is needed.
func (d *drive) keepLearning(done chan struct{}, host string) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), dialTime)
		learn(ctx, d.m, host)
		cancel()
		select {
		case <-done:
			return
		case <-time.After(learnEvery):
		}
	}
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

func mountArgs(m Machine, host, knownHosts string) []string {
	alias, check := m.keyAlias(host), "accept-new"
	if alias != "" {
		check = "yes"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	opts := []string{
		"BatchMode=yes", "StrictHostKeyChecking=" + check, "UserKnownHostsFile=" + sshPath(knownHosts),
		"idmap=user", "volname=" + m.Name, "ServerAliveInterval=15", "ServerAliveCountMax=3", fmt.Sprintf("port=%d", m.Port),
	}
	if alias != "" {
		opts = append(opts, "HostKeyAlias="+alias)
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

// wholeDisks says whether WinFsp lets this program register a drive with the
// Windows Mount Manager. Such a drive is there for every program, also one run as
// administrator, which does not see the other kind. The installer turns it on.
func wholeDisks() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\WinFsp`, registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	on, _, err := k.GetIntegerValue("MountUseMountmgrFromFSD")
	return err == nil && on == 1
}

// wholeDisk turns the arguments into those for a Mount Manager drive. Other
// accounts of the PC see such a drive too, so the files are given to this user
// alone. The machine's own options come later and win.
func wholeDisk(args []string) []string {
	return slices.Concat(args[:2], []string{`\\.\` + args[2], "-o", "umask=077,uid=-1,gid=-1"}, args[3:])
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
func (d *drive) mountOnce(host string, most time.Duration) error {
	job, err := newJob()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	args := mountArgs(d.m, host, filepath.Join(home, ".ssh", "known_hosts"))
	if wholeDisks() {
		args = wholeDisk(args)
	}
	c := exec.Command(d.sshfs, args...)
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
	was := d.watch(done, most)
	d.mu.Lock()
	d.job, d.up = 0, false
	gone := d.gone
	d.mu.Unlock()
	windows.CloseHandle(job)
	if !gone {
		d.letterFree()
	}
	if gone || was {
		return nil
	}
	out.mu.Lock()
	defer out.mu.Unlock()
	return mountFailed(d.m, host, out.all)
}

// letterFree waits for Windows, which lets go of a letter a moment after the
// program that held it.
func (d *drive) letterFree() {
	for end := time.Now().Add(5 * time.Second); letterTaken(d.m.DriveLetter) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
}

// watch follows a mount until it ends and reports whether it was ever up. A
// drive that stays silent is taken down, since a dead drive makes Explorer hang.
func (d *drive) watch(done chan struct{}, most time.Duration) (up bool) {
	for end := time.Now().Add(most); time.Now().Before(end); {
		if up = mounted(d.root(), 3*time.Second); up {
			break
		}
		select {
		case <-done:
			return false
		case <-time.After(300 * time.Millisecond):
		}
	}
	if !up {
		d.unmount()
		<-done
		return false
	}
	clear(d.failed)
	via := d.route()
	logf("%s: connected through %s", d.m.Name, via)
	d.mu.Lock()
	d.up = true
	d.mu.Unlock()
	refreshExplorer(d.m.DriveLetter, d.m.Name)
	d.set(trouble{state: stConnected})
	go d.keepLearning(done, via.host)
	for {
		select {
		case <-done:
			return true
		case <-d.wake:
		case <-time.After(lookEvery):
		}
		if why := d.look(done, via.host); why != "" {
			logf("%s: %s", d.m.Name, why)
			d.unmount()
			<-done
			return true
		}
	}
}

// look asks the drive for its free space, which is what This PC does and what
// sshfs never answers from memory. It returns once the answer is there, or says
// why the drive must go. During a big copy the answer can take long too. The
// server then still greets a new caller, and that keeps the drive.
func (d *drive) look(done chan struct{}, host string) (why string) {
	answer := make(chan struct{})
	go func() {
		var free uint64
		for windows.GetDiskFreeSpaceEx(u16(d.root()), &free, nil, nil) != nil && !d.stopping() {
			time.Sleep(time.Second)
		}
		close(answer)
	}()
	started := time.Now()
	greeted := started // when the server was last known to be there
	over := make(chan struct{})
	defer close(over)
	greets := make(chan struct{})
	found := make(chan route, 1)
	var other *route
	asking := false
	for {
		select {
		case <-done:
			return ""
		case <-answer:
			d.set(trouble{state: stConnected})
			return ""
		case <-greets:
			greeted = time.Now()
		case r := <-found:
			other = &r
		case <-time.After(500 * time.Millisecond):
		}
		silent := time.Since(started)
		if d.stopping() {
			return ""
		}
		if silent < slow {
			continue
		}
		if !asking {
			asking = true
			go func() {
				if r, ok := d.better(host); ok {
					found <- r
				}
			}()
			go func() {
				for {
					if _, err := d.answers([]string{host}, true); err == nil {
						select {
						case greets <- struct{}{}:
						case <-over:
							return
						}
					}
					select {
					case <-over:
						return
					case <-time.After(time.Second):
					}
				}
			}()
		}
		away := time.Since(greeted)
		if away >= elsewhere || silent >= patience/2 {
			d.set(trouble{
				stSilent, d.m.Name + " has stopped answering.",
				"If it stays silent, " + d.m.DriveLetter + ": closes and comes back by itself.",
			})
		}
		switch {
		case other != nil && away >= elsewhere:
			d.failed[host], d.moving = true, true
			return host + " went silent, switching to " + other.String()
		case away >= silence, silent >= patience:
			return "taking the drive down until the server is back"
		}
	}
}

// better looks for another address of the machine whose SSH server answers now.
func (d *drive) better(than string) (route, bool) {
	others := slices.DeleteFunc(d.hostsToTry(), func(h string) bool { return h == than })
	if len(others) == 0 {
		return route{}, false
	}
	r, err := d.answers(others, true)
	return r, err == nil
}
