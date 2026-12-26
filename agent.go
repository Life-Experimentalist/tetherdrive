package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkg/sftp"
)

const (
	maxRead    = 256 << 10
	maxWrite   = 1 << 20
	maxEntries = 1000
	maxVisited = 20000
	maxFound   = 200
	callLimit  = 60 * time.Second
	logLimit   = 5 << 20
)

// session is one open SFTP connection.
type session struct {
	*sftp.Client
	close func()
}

type dialer func(ctx context.Context, m Machine) (*session, error)

type agentServer struct {
	config  func() (Config, error) // read on every call, so a change in the settings counts at once
	dial    dialer
	logFile string

	mu   sync.Mutex // one call at a time
	open map[string]openSession
}

type openSession struct {
	m Machine
	s *session
}

// record writes one line to the action log. The caller refuses the action when
// this fails: nothing runs unlogged.
func (a *agentServer) record(fields map[string]any) error {
	fields["time"] = time.Now().Format(time.RFC3339)
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if st, err := os.Stat(a.logFile); err == nil && st.Size() > logLimit {
		os.Rename(a.logFile, a.logFile+".1")
	}
	f, err := os.OpenFile(a.logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

func within(p, folder string) bool {
	return folder == "/" || p == folder || strings.HasPrefix(p, folder+"/")
}

// realPath asks the server for the true path, then checks that no part of it is
// still a link, because some SFTP servers only tidy the text of a path.
func realPath(s *session, p string) (string, error) {
	r, err := s.RealPath(p)
	if err != nil {
		return "", err
	}
	r = path.Clean(r)
	if !path.IsAbs(r) {
		return "", errors.New("the server gave no absolute path")
	}
	for q := r; q != "/"; q = path.Dir(q) {
		st, err := s.Lstat(q)
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("the path goes through a link the server does not resolve")
		}
	}
	return r, nil
}

var errOutside = errors.New("that path is outside the folders opened to agents")

// resolve turns a path from an agent into a true path inside an opened folder.
func resolve(s *session, m Machine, p string) (string, error) {
	if !path.IsAbs(p) || strings.ContainsRune(p, 0) {
		return "", errors.New("give an absolute path")
	}
	p = path.Clean(p)
	asked := false
	for _, f := range m.Agents.Folders {
		asked = asked || within(p, path.Clean(f))
	}
	if !asked {
		return "", errOutside
	}
	r, err := realPath(s, p)
	if err != nil {
		return "", err
	}
	for _, f := range m.Agents.Folders {
		if root, err := realPath(s, path.Clean(f)); err == nil && within(r, root) {
			return r, nil
		}
	}
	return "", errOutside
}

func (a *agentServer) machine(name string) (Machine, error) {
	c, err := a.config()
	if err != nil {
		return Machine{}, err
	}
	for _, m := range c.Machines {
		if strings.EqualFold(m.Name, name) && !m.Off && m.Agents.Enabled && len(m.Agents.Folders) > 0 {
			return m, nil
		}
	}
	return Machine{}, fmt.Errorf("no machine called %q is opened to agents", name)
}

func (a *agentServer) session(ctx context.Context, m Machine) (*session, error) {
	key := strings.ToLower(m.Name)
	if o, ok := a.open[key]; ok {
		if _, err := o.s.Getwd(); err == nil && reflect.DeepEqual(o.m, m) {
			return o.s, nil
		}
		o.s.close()
		delete(a.open, key)
	}
	s, err := a.dial(ctx, m)
	if err != nil {
		return nil, err
	}
	if a.open == nil {
		a.open = map[string]openSession{}
	}
	a.open[key] = openSession{m, s}
	return s, nil
}

// run is the one way to a machine: it checks the settings, logs the request,
// does the work inside a time limit and logs how it ended.
func (a *agentServer) run(ctx context.Context, tool, name, p string, write bool, work func(*session, Machine) (string, error)) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := func(step string) map[string]any {
		return map[string]any{"tool": tool, "machine": name, "path": p, "step": step}
	}
	if err := a.record(entry("asked")); err != nil {
		return nil, nil, fmt.Errorf("refused, the action log cannot be written: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	text, err := func() (string, error) {
		m, err := a.machine(name)
		if err != nil {
			return "", err
		}
		if write && (m.ReadOnly || !m.Agents.Write) {
			return "", fmt.Errorf("%s is read only for agents", m.Name)
		}
		s, err := a.session(ctx, m)
		if err != nil {
			return "", fmt.Errorf("cannot connect to %s: %w", m.Name, err)
		}
		stop := context.AfterFunc(ctx, s.close) // a stalled server ends the call
		defer stop()
		return work(s, m)
	}()
	end := entry("done")
	if err != nil {
		end["step"], end["error"] = "refused or failed", err.Error()
	}
	if lerr := a.record(end); lerr != nil && err == nil {
		err = fmt.Errorf("done, but the action log cannot be written: %w", lerr)
	}
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
}

func describe(name string, st os.FileInfo) string {
	kind := "file"
	switch {
	case st.IsDir():
		kind = "folder"
	case st.Mode()&os.ModeSymlink != 0:
		kind = "link"
	case !st.Mode().IsRegular():
		kind = "special"
	}
	return fmt.Sprintf("%s\t%d\t%s\t%s", kind, st.Size(), st.ModTime().UTC().Format(time.RFC3339), name)
}

func listFolder(s *session, m Machine, p string) (string, error) {
	r, err := resolve(s, m, p)
	if err != nil {
		return "", err
	}
	items, err := s.ReadDir(r)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("kind\tbytes\tmodified (UTC)\tname\n")
	for i, st := range items {
		if i == maxEntries {
			fmt.Fprintf(&b, "... %d more\n", len(items)-i)
			break
		}
		b.WriteString(describe(st.Name(), st) + "\n")
	}
	return b.String(), nil
}

func readFile(s *session, m Machine, p string, offset int64, limit int) (string, error) {
	if offset < 0 {
		return "", errors.New("offset cannot be negative")
	}
	if limit <= 0 || limit > maxRead {
		limit = maxRead
	}
	r, err := resolve(s, m, p)
	if err != nil {
		return "", err
	}
	st, err := s.Lstat(r)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	f, err := s.Open(r)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.NewSectionReader(f, offset, int64(limit)))
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(string(b), 0) {
		return "", errors.New("not a text file")
	}
	text := strings.ToValidUTF8(string(b), "\uFFFD")
	if end := offset + int64(len(b)); end < st.Size() {
		text += fmt.Sprintf("\n[stopped at byte %d of %d, read on with offset %d]", end, st.Size(), end)
	}
	return text, nil
}

func findFiles(ctx context.Context, s *session, m Machine, p, part string) (string, error) {
	if part == "" {
		return "", errors.New("say what the name should contain")
	}
	r, err := resolve(s, m, p)
	if err != nil {
		return "", err
	}
	part = strings.ToLower(part)
	var b strings.Builder
	found, seen, queue := 0, 0, []string{r}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		dir := queue[0]
		queue = queue[1:]
		items, err := s.ReadDir(dir)
		if err != nil {
			if dir == r {
				return "", err
			}
			continue // a folder this user may not read
		}
		for _, st := range items {
			full := path.Join(dir, st.Name())
			if st.IsDir() { // links are not followed
				queue = append(queue, full)
			}
			if strings.Contains(strings.ToLower(st.Name()), part) {
				b.WriteString(describe(full, st) + "\n")
				found++
			}
			if seen++; found == maxFound || seen == maxVisited {
				return b.String() + "[stopped early, search a smaller folder for more]", nil
			}
		}
	}
	if found == 0 {
		return "nothing found", nil
	}
	return b.String(), nil
}

// writeFile puts the text in a new file beside the target and renames it into
// place, so a dropped connection never leaves half a file.
func writeFile(s *session, m Machine, p, text string, overwrite bool) (string, error) {
	if len(text) > maxWrite {
		return "", errors.New("the text is over 1 MB")
	}
	dir, err := resolve(s, m, path.Dir(path.Clean(p)))
	if err != nil {
		return "", err
	}
	target := path.Join(dir, path.Base(path.Clean(p)))
	mode := os.FileMode(0o644)
	switch st, err := s.Lstat(target); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return "", err
	case !st.Mode().IsRegular():
		return "", errors.New("only a regular file can be replaced")
	case !overwrite:
		return "", errors.New("the file exists, set overwrite to replace it")
	default:
		mode = st.Mode().Perm()
	}
	tmp := fmt.Sprintf("%s.tetherdrive-%d", target, time.Now().UnixNano())
	f, err := s.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return "", err
	}
	_, err = f.Write([]byte(text))
	err = errors.Join(err, f.Close())
	if err == nil {
		err = s.Chmod(tmp, mode)
	}
	if err == nil {
		err = s.PosixRename(tmp, target)
	}
	if err != nil {
		s.Remove(tmp)
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(text), target), nil
}

type listIn struct {
	Machine string `json:"machine" jsonschema:"name from list_machines"`
	Path    string `json:"path" jsonschema:"absolute path of the folder"`
}

type readIn struct {
	Machine string `json:"machine" jsonschema:"name from list_machines"`
	Path    string `json:"path" jsonschema:"absolute path of the file"`
	Offset  int64  `json:"offset,omitempty" jsonschema:"byte to start at"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most bytes to return, at most 262144"`
}

type findIn struct {
	Machine string `json:"machine" jsonschema:"name from list_machines"`
	Path    string `json:"path" jsonschema:"absolute path of the folder to search under"`
	Name    string `json:"name" jsonschema:"part of the file or folder name, any case"`
}

type writeIn struct {
	Machine   string `json:"machine" jsonschema:"name from list_machines"`
	Path      string `json:"path" jsonschema:"absolute path of the file"`
	Text      string `json:"text" jsonschema:"the whole new content"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"must be true to replace a file that exists"`
}

func (a *agentServer) server() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "tetherdrive", Version: version}, nil)
	read := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(srv, &mcp.Tool{Name: "list_machines", Annotations: read, Description: "List the machines and folders the user has opened to agents."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			if err := a.record(map[string]any{"tool": "list_machines", "step": "asked"}); err != nil {
				return nil, nil, fmt.Errorf("refused, the action log cannot be written: %w", err)
			}
			c, err := a.config()
			if err != nil {
				return nil, nil, err
			}
			var b strings.Builder
			for _, m := range c.Machines {
				if !m.Off && m.Agents.Enabled && len(m.Agents.Folders) > 0 {
					access := "read only"
					if m.Agents.Write && !m.ReadOnly {
						access = "read and write"
					}
					fmt.Fprintf(&b, "%s\t%s\t%s\n", m.Name, access, strings.Join(m.Agents.Folders, ", "))
				}
			}
			if b.Len() == 0 {
				b.WriteString("No machine is opened to agents. The user can open one in Tetherdrive's settings.")
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: b.String()}}}, nil, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "list_folder", Annotations: read, Description: "List a folder on a machine."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, "list_folder", in.Machine, in.Path, false, func(s *session, m Machine) (string, error) { return listFolder(s, m, in.Path) })
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "read_file", Annotations: read, Description: "Read a text file on a machine, up to 256 KB at a time."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, "read_file", in.Machine, in.Path, false, func(s *session, m Machine) (string, error) {
				return readFile(s, m, in.Path, in.Offset, in.Limit)
			})
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "find_files", Annotations: read, Description: "Find files and folders by part of their name, under a folder."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in findIn) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, "find_files", in.Machine, in.Path, false, func(s *session, m Machine) (string, error) {
				return findFiles(ctx, s, m, in.Path, in.Name)
			})
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "write_file", Description: "Create or replace a text file, on machines where the user has switched writing on."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, "write_file", in.Machine, in.Path, true, func(s *session, m Machine) (string, error) {
				return writeFile(s, m, in.Path, in.Text, in.Overwrite)
			})
		})
	return srv
}
