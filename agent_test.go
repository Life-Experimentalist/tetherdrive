package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tests talk to a real OpenSSH sftp-server over pipes, with the same
// arguments a machine would get, so links and -R behave as they do in use.
type bench struct {
	t    *testing.T
	root string
	cfg  Config
	log  string
	cs   *mcp.ClientSession
}

func newBench(t *testing.T) *bench {
	t.Helper()
	server := os.Getenv("SFTP_SERVER")
	if server == "" {
		server = defaultSFTPServer
	}
	if !fileExists(server) {
		t.Skip("no sftp-server here, set SFTP_SERVER to its path")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, root: root, log: filepath.Join(t.TempDir(), "agents.log")}
	for _, d := range []string{"open/sub", "openly", "secret"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.put("open/a.txt", "hello")
	b.put("open/sub/note.md", "a note")
	b.put("open/bin", "a\x00b")
	b.put("openly/near.txt", "SECRET")
	b.put("secret/key.txt", "SECRET")
	for link, to := range map[string]string{"open/out": "../secret", "open/outfile": "../secret/key.txt", "open/in": "sub"} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	b.cfg = Config{Machines: []Machine{{
		Name: "box", Host: "h", User: "u", SFTPServer: server,
		Agents: Agents{Enabled: true, Folders: []string{root + "/open"}},
	}}}
	a := &agentServer{
		config:  func() (Config, error) { return b.cfg, nil },
		logFile: b.log,
		dial: func(ctx context.Context, m Machine) (*session, error) {
			args := sshArgs(m, m.Host)
			f := strings.Fields(args[len(args)-1])
			return startSFTP(ctx, exec.Command(f[0], f[1:]...))
		},
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := a.server().Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}
	b.cs, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b.cs.Close()
		for _, o := range a.open {
			o.s.close()
		}
	})
	return b
}

func (b *bench) put(name, text string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.root, name), []byte(text), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) call(tool string, args map[string]any) (string, error) {
	b.t.Helper()
	if tool != "list_machines" {
		args["machine"] = "box"
	}
	r, err := b.cs.CallTool(b.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return "", err
	}
	text := ""
	for _, c := range r.Content {
		text += c.(*mcp.TextContent).Text
	}
	if r.IsError {
		return "", errors.New(text)
	}
	return text, nil
}

func (b *bench) want(part, tool string, args map[string]any) {
	b.t.Helper()
	if got, err := b.call(tool, args); err != nil || !strings.Contains(got, part) {
		b.t.Errorf("%s %v = %q, %v; want %q in it", tool, args, got, err, part)
	}
}

func (b *bench) refuse(part, tool string, args map[string]any) {
	b.t.Helper()
	got, err := b.call(tool, args)
	if err == nil || !strings.Contains(err.Error(), part) {
		b.t.Errorf("%s %v = %q, %v; want a refusal with %q", tool, args, got, err, part)
	}
}

func TestAgentReads(t *testing.T) {
	b := newBench(t)
	open := b.root + "/open"
	b.want("sub", "list_folder", map[string]any{"path": open})
	b.want("hello", "read_file", map[string]any{"path": open + "/a.txt"})
	b.want("offset 3", "read_file", map[string]any{"path": open + "/a.txt", "offset": 1, "limit": 2})
	b.want("a note", "read_file", map[string]any{"path": open + "/in/note.md"})
	b.want("sub/note.md", "find_files", map[string]any{"path": open, "name": "NOTE"})
	b.want("nothing found", "find_files", map[string]any{"path": open, "name": "key"})
	b.refuse("not a text file", "read_file", map[string]any{"path": open + "/bin"})
	b.refuse("not a regular file", "read_file", map[string]any{"path": open + "/sub"})
}

func TestAgentStaysInItsFolders(t *testing.T) {
	b := newBench(t)
	b.cfg.Machines[0].Agents.Write = true
	open := b.root + "/open"
	for _, p := range []string{
		b.root + "/secret/key.txt", open + "/../secret/key.txt", open + "/out/key.txt",
		open + "/outfile", b.root + "/openly/near.txt", "/etc/passwd",
	} {
		b.refuse("outside", "read_file", map[string]any{"path": p})
	}
	b.refuse("absolute", "read_file", map[string]any{"path": "open/a.txt"})
	b.refuse("outside", "list_folder", map[string]any{"path": open + "/out"})
	b.refuse("outside", "find_files", map[string]any{"path": open + "/out", "name": "key"})
	b.refuse("outside", "write_file", map[string]any{"path": open + "/out/new.txt", "text": "x"})
	b.refuse("outside", "write_file", map[string]any{"path": open + "/..", "text": "x"})
	b.refuse("regular file", "write_file", map[string]any{"path": open + "/outfile", "text": "x", "overwrite": true})
	if got, _ := os.ReadFile(b.root + "/secret/key.txt"); string(got) != "SECRET" {
		t.Errorf("the file outside changed: %q", got)
	}
}

func TestAgentWritesOnlyWhenSwitchedOn(t *testing.T) {
	b := newBench(t)
	p := b.root + "/open/new.txt"
	b.refuse("read only", "write_file", map[string]any{"path": p, "text": "x"})
	b.cfg.Machines[0].Agents.Write = true
	b.cfg.Machines[0].ReadOnly = true
	b.refuse("read only", "write_file", map[string]any{"path": p, "text": "x"})
	b.cfg.Machines[0].ReadOnly = false
	b.want("wrote 1", "write_file", map[string]any{"path": p, "text": "x"})
	b.refuse("overwrite", "write_file", map[string]any{"path": p, "text": "yy"})
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	b.want("wrote 2", "write_file", map[string]any{"path": p, "text": "yy", "overwrite": true})
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode became %v", st.Mode())
	}
	if left, _ := filepath.Glob(b.root + "/open/*.tetherdrive-*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// The server's own -R must hold even if the check in this program were missed.
func TestReadOnlyIsHeldByTheServer(t *testing.T) {
	b := newBench(t)
	m := b.cfg.Machines[0]
	args := sshArgs(m, m.Host)
	f := strings.Fields(args[len(args)-1])
	s, err := startSFTP(t.Context(), exec.Command(f[0], f[1:]...))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if _, err := writeFile(s, m, b.root+"/open/new.txt", "x", false); err == nil {
		t.Error("the server took a write on a read only connection")
	}
}

func TestAgentsAreOffUnlessOpened(t *testing.T) {
	b := newBench(t)
	p := map[string]any{"path": b.root + "/open/a.txt"}
	b.want("box", "list_machines", map[string]any{})
	b.want("hello", "read_file", p)
	b.cfg.Machines[0].Agents.Enabled = false // takes effect on an open connection too
	b.refuse("opened to agents", "read_file", p)
	b.want("No machine", "list_machines", map[string]any{})
	b.cfg.Machines[0].Agents.Enabled, b.cfg.Machines[0].Off = true, true
	b.refuse("opened to agents", "read_file", p)
	b.want("No machine", "list_machines", map[string]any{})
	b.cfg.Machines[0].Off = false
	b.want("hello", "read_file", p)
	b.cfg.Machines[0].Agents = Agents{Enabled: true}
	b.refuse("opened to agents", "read_file", p)
}

func TestEveryActionIsLogged(t *testing.T) {
	b := newBench(t)
	b.want("hello", "read_file", map[string]any{"path": b.root + "/open/a.txt"})
	b.refuse("outside", "read_file", map[string]any{"path": b.root + "/secret/key.txt"})
	got, _ := os.ReadFile(b.log)
	if n := strings.Count(string(got), "\n"); n != 4 {
		t.Errorf("%d log lines, want 4:\n%s", n, got)
	}
	if strings.Contains(string(got), "hello") || !strings.Contains(string(got), "secret/key.txt") {
		t.Errorf("the log should hold paths and no contents:\n%s", got)
	}
	if err := os.Remove(b.log); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b.log, 0o755); err != nil {
		t.Fatal(err)
	}
	b.refuse("action log", "read_file", map[string]any{"path": b.root + "/open/a.txt"})
	b.refuse("action log", "list_machines", map[string]any{})
}
