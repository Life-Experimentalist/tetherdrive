package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// placeholder is the small drive that stands on a letter while its machine
// can't be reached. It holds one note, answers at once and refuses every write,
// so nothing saved there can be lost. It runs as a program of its own, in a job
// like sshfs, so that a fault in it can't take the tray along.
type placeholder struct {
	fuse.FileSystemBase
	file string // the note, as "/NAME is disconnected.txt"
	mu   sync.Mutex
	text []byte
	at   fuse.Timespec
	ask  func(path string) // somebody opened a path that is on the machine
}

// These are looked for by Windows on every drive and say nothing about a person.
var windowsLooksFor = map[string]bool{
	"desktop.ini": true, "autorun.inf": true, "thumbs.db": true, "folder.jpg": true, "folder.gif": true,
	"$recycle.bin": true, "system volume information": true, "recycler": true, "found.000": true,
}

func (p *placeholder) say(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.text, p.at = []byte(strings.ReplaceAll(text, "\n", "\r\n")), fuse.Now()
}

func (p *placeholder) Getattr(path string, st *fuse.Stat_t, _ uint64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	st.Nlink, st.Mtim, st.Atim, st.Ctim, st.Birthtim = 1, p.at, p.at, p.at, p.at
	switch {
	case path == "/":
		st.Mode = fuse.S_IFDIR | 0o555
	case path == p.file:
		st.Mode, st.Size, st.Flags = fuse.S_IFREG|0o444, int64(len(p.text)), fuse.UF_READONLY
	default:
		return p.missing(path)
	}
	return 0
}

// missing makes Windows say that the machine can't be reached instead of that
// the file does not exist.
func (p *placeholder) missing(path string) int {
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if windowsLooksFor[strings.ToLower(first)] || windowsLooksFor[strings.ToLower(filepath.Base(path))] {
		return -fuse.ENOENT
	}
	if _, _, pid := fuse.Getcontext(); byExplorer(pid) {
		p.ask(path)
	}
	return -fuse.EHOSTUNREACH
}

func (p *placeholder) Readdir(path string, fill func(string, *fuse.Stat_t, int64) bool, _ int64, _ uint64) int {
	if path != "/" {
		return -fuse.ENOTDIR
	}
	fill(".", nil, 0)
	fill("..", nil, 0)
	fill(p.file[1:], nil, 0)
	return 0
}

func (p *placeholder) Open(path string, flags int) (int, uint64) {
	switch {
	case path != p.file:
		return p.missing(path), ^uint64(0)
	case flags&fuse.O_ACCMODE != fuse.O_RDONLY:
		return -fuse.EROFS, ^uint64(0)
	}
	return 0, 0
}

func (p *placeholder) Read(_ string, b []byte, at int64, _ uint64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if at >= int64(len(p.text)) {
		return 0
	}
	return copy(b, p.text[at:])
}

func (p *placeholder) Statfs(_ string, st *fuse.Statfs_t) int {
	st.Bsize, st.Frsize, st.Blocks, st.Namemax = 4096, 4096, 1, 255
	return 0
}

func (p *placeholder) Mknod(string, uint32, uint64) int         { return -fuse.EROFS }
func (p *placeholder) Mkdir(string, uint32) int                 { return -fuse.EROFS }
func (p *placeholder) Unlink(string) int                        { return -fuse.EROFS }
func (p *placeholder) Rmdir(string) int                         { return -fuse.EROFS }
func (p *placeholder) Link(string, string) int                  { return -fuse.EROFS }
func (p *placeholder) Symlink(string, string) int               { return -fuse.EROFS }
func (p *placeholder) Rename(string, string) int                { return -fuse.EROFS }
func (p *placeholder) Chmod(string, uint32) int                 { return -fuse.EROFS }
func (p *placeholder) Chown(string, uint32, uint32) int         { return -fuse.EROFS }
func (p *placeholder) Utimens(string, []fuse.Timespec) int      { return -fuse.EROFS }
func (p *placeholder) Create(string, int, uint32) (int, uint64) { return -fuse.EROFS, ^uint64(0) }
func (p *placeholder) Truncate(string, int64, uint64) int       { return -fuse.EROFS }
func (p *placeholder) Write(string, []byte, int64, uint64) int  { return -fuse.EROFS }
func (p *placeholder) Setxattr(string, string, []byte, int) int { return -fuse.EROFS }

func byExplorer(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return false
	}
	return strings.EqualFold(filepath.Base(windows.UTF16ToString(b[:n])), "explorer.exe")
}

// servePlaceholder holds the letter until in ends. Each text that comes in,
// closed by a zero byte, becomes the note. A path that a person opened in
// Explorer goes out as a line.
func servePlaceholder(letter, name string, in io.Reader, out io.Writer) (err error) {
	defer func() { // cgofuse panics where WinFsp is missing
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	asked := make(chan string, 1)
	p := &placeholder{file: "/" + name + " is disconnected.txt", ask: func(path string) {
		select {
		case asked <- path:
		default:
		}
	}}
	notes := bufio.NewReader(in)
	first, err := notes.ReadString(0)
	if err != nil {
		return err
	}
	p.say(strings.TrimSuffix(first, "\x00"))
	go func() {
		for path := range asked {
			fmt.Fprintln(out, path)
		}
	}()
	go func() {
		for {
			s, err := notes.ReadString(0)
			if err != nil {
				os.Exit(0) // Windows frees the letter with the program
			}
			p.say(strings.TrimSuffix(s, "\x00"))
		}
	}()
	h := fuse.NewFileSystemHost(p)
	if !h.Mount(letter+":", []string{"-o", "volname=" + name + " (disconnected)", "-o", "uid=-1,gid=-1,FileInfoTimeout=1000"}) {
		return errors.New("WinFsp could not make the drive")
	}
	return nil
}

// standIn is the placeholder as the tray sees it.
type standIn struct {
	job  windows.Handle
	in   io.WriteCloser
	said string
	done chan struct{}
}

// held reports whether the placeholder is on the letter.
func (d *drive) held() bool {
	if d.stand == nil {
		return false
	}
	select {
	case <-d.stand.done: // it ended by itself
		d.leave()
		return false
	default:
		return true
	}
}

// lose shows what is wrong and puts the placeholder on the letter, so that no
// program waits for the machine and Explorer says why the files are gone.
func (d *drive) lose(t trouble) {
	d.set(t)
	if d.stopping() {
		return
	}
	note := d.m.Name + " is disconnected.\n\n" + t.what + "\n" + t.fix + "\n\n" +
		"Your files are safe on " + d.m.Name + ". Nothing can be saved here until it is back.\n"
	if !d.held() {
		if letterTaken(d.m.DriveLetter) {
			return
		}
		s, err := d.startStandIn(note)
		if err != nil {
			logf("%s: no placeholder: %v", d.m.Name, err)
			return
		}
		d.stand = s
	}
	if d.stand.said != note {
		d.stand.said = note
		io.WriteString(d.stand.in, note+"\x00")
	}
}

// leave takes the placeholder away and waits until the letter is free.
func (d *drive) leave() {
	if d.stand == nil {
		return
	}
	d.stand.in.Close()
	windows.TerminateJobObject(d.stand.job, 1)
	<-d.stand.done
	windows.CloseHandle(d.stand.job)
	d.stand = nil
	d.letterFree()
	refreshExplorer(d.m.DriveLetter, "", "")
}

func (d *drive) startStandIn(note string) (*standIn, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	job, err := newJob()
	if err != nil {
		return nil, err
	}
	c := exec.Command(exe, "placeholder", d.m.DriveLetter, d.m.Name)
	hideWindow(c)
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	asked, w := io.Pipe()
	c.Stdout, c.Stderr = w, &said{name: d.m.Name + " placeholder"}
	if err := startInJob(c, job); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	s := &standIn{job: job, in: in, said: note, done: make(chan struct{})}
	go func() { c.Wait(); w.Close(); close(s.done) }()
	// What asks for files is read and let go. Nothing pops up for it: any program
	// may look at a drive, at any moment.
	go io.Copy(io.Discard, asked)
	if _, err := io.WriteString(in, note+"\x00"); err != nil {
		return nil, err
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		select {
		case <-s.done:
			windows.CloseHandle(job)
			return nil, errors.New("it ended at once")
		default:
		}
		if letterTaken(d.m.DriveLetter) {
			break
		}
	}
	refreshExplorer(d.m.DriveLetter, d.m.Name+" (disconnected)", d.icon(true))
	return s, nil
}

var pSHChangeNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

// nameLetter gives Windows the name and the icon of the drive at a letter, or
// takes them back with "". Without a name, the sidebar of Explorer can say
// "Local Disk" although This PC shows the drive's own name.
func nameLetter(letter, name, icon string) {
	key := `Software\Microsoft\Windows\CurrentVersion\Explorer\DriveIcons\` + letter
	for sub, value := range map[string]string{`\DefaultLabel`: name, `\DefaultIcon`: icon} {
		if value == "" {
			if err := registry.DeleteKey(registry.CURRENT_USER, key+sub); err != nil && !errors.Is(err, registry.ErrNotExist) {
				logf("%s: could not take back the name or icon: %v", letter, err)
			}
			continue
		}
		k, _, err := registry.CreateKey(registry.CURRENT_USER, key+sub, registry.SET_VALUE)
		if err == nil {
			err = k.SetStringValue("", value)
			k.Close()
		}
		if err != nil {
			logf("%s: could not set the name or icon: %v", letter, err)
		}
	}
}

// icon gives the value for DefaultIcon of this drive, grey when it is off the
// line.
func (d *drive) icon(grey bool) string {
	_, state, err := paths()
	if err == nil {
		var file string
		if file, err = iconFile(state, d.m.Icon, grey); err == nil {
			return file + ",0"
		}
	}
	logf("%s: no icon: %v", d.m.Name, err)
	return ""
}

// refreshExplorer names the drive and makes open windows show it as it is now.
func refreshExplorer(letter, name, icon string) {
	nameLetter(letter, name, icon)
	const removed, added, updated, pathW = 0x80, 0x100, 0x2000, 0x5
	root := u16(letter + `:\`)
	if name == "" {
		pSHChangeNotify.Call(removed, pathW, uintptr(unsafe.Pointer(root)), 0)
		return
	}
	pSHChangeNotify.Call(added, pathW, uintptr(unsafe.Pointer(root)), 0)
	pSHChangeNotify.Call(updated, pathW, uintptr(unsafe.Pointer(root)), 0)
}
