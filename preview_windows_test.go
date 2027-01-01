package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Set TETHERDRIVE_PREVIEW to a folder to get pictures of the panel's pages.
func TestPreview(t *testing.T) {
	dir := os.Getenv("TETHERDRIVE_PREVIEW")
	if dir == "" {
		t.Skip("TETHERDRIVE_PREVIEW is not set")
	}
	nothing := func() {}
	spark := Machine{Name: "Server", Host: "server.local", User: "me", DriveLetter: "S"}
	rows := []row{
		{m: spark, state: stConnected, line: "S: · Connected through server.local", open: nothing, toggle: nothing, edit: nothing},
		{m: Machine{Name: "Pi box", DriveLetter: "R"}, state: stAway, line: "R: · Can't reach it, trying again",
			notes: []string{"No answer from pi.local.", "Check that it is on and on the same network."}, retry: nothing},
		{m: Machine{Name: "Old laptop", Off: true}, state: stOff, line: "T: · Off"},
	}
	f := newForm(spark, "Server")
	f.agents = true
	pages := map[string]func(*page){
		"list": func(p *page) { p.list(listData{rows: rows, note: "This PC's Wi-Fi signal is weak (31%)."}) },
		"disconnected": func(p *page) {
			p.list(listData{rows: rows, pause: pause{on: true, until: time.Now().Add(time.Hour)}})
		},
		"empty": func(p *page) { p.list(listData{}) },
		"settings": func(p *page) {
			p.settings(settingsData{auto: true, version: version, agents: []string{"AI agents may read some folders on Server."}})
		},
		"form": func(p *page) {
			p.form(formData{f: f, letters: []string{"D", "E", "F", "G", "H", "I", "J", "K", "M", "N", "S", "T"}})
		},
		"ask": func(p *page) {
			p.ask(question{title: "Turn Server off?", text: "S: goes away until you turn it on again.\n\n" + closeFirst + "S: first.", yes: "Turn off"})
		},
	}
	for _, look_ := range []struct {
		name  string
		th    theme
		scale float64
	}{{"light", light, 1}, {"dark", dark, 1.5}} {
		c := newCanvas(look_.scale)
		for name, build := range pages {
			p := &page{c: c}
			build(p)
			c.size(int(c.n(panelWidth)), int(c.n(p.y)))
			paint(c, p.parts, look{t: look_.th, noEdits: true})
			out, err := os.Create(filepath.Join(dir, name+"-"+look_.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(out, c.image()); err != nil {
				t.Fatal(err)
			}
			out.Close()
		}
		c.free()
	}
}

func TestFormKeepsFolders(t *testing.T) {
	m := Machine{Name: "Box", Agents: Agents{Folders: []string{"/srv/a;/etc"}}}
	f := newForm(m, "Box")
	if got := f.machine().Agents.Folders; len(got) != 1 || got[0] != "/srv/a;/etc" || f.splitsAFolder() {
		t.Fatalf("an untouched list became %q", got)
	}
	f.text[fShared] += "; /srv/b"
	if !f.splitsAFolder() {
		t.Fatal("the edited list would cut a folder in two")
	}
}
