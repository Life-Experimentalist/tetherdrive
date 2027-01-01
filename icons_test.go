package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestIconFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range iconNames {
		for _, off := range []bool{false, true} {
			file, err := iconFile(dir, name, off)
			if err != nil {
				t.Fatal(err)
			}
			b, err := readIcon(file)
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			for _, img := range iconImages(b) {
				p, err := png.Decode(bytes.NewReader(img))
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				mid := p.Bounds().Dx() / 2
				r, g, bl, _ := p.At(mid, p.Bounds().Dy()/4).RGBA()
				if off && (r != g || g != bl) {
					t.Fatalf("%s has colour left", file)
				}
			}
		}
	}
	// An icon of the user's own that has gone gives the usual one.
	file, err := iconFile(dir, filepath.Join(dir, "gone.ico"), false)
	if err != nil || filepath.Base(file) != "server.ico" {
		t.Fatal(file, err)
	}
}

func TestKeepIcon(t *testing.T) {
	dir := t.TempDir()
	// One 1 by 1 picture of 32 bits: header, pixel, mask.
	le := binary.LittleEndian
	img := make([]byte, 40+4+4)
	le.PutUint32(img, 40)
	le.PutUint32(img[4:], 1)
	le.PutUint32(img[8:], 2)
	le.PutUint16(img[14:], 32)
	copy(img[40:], []byte{255, 0, 0, 200})
	ico := []byte{0, 0, 1, 0, 1, 0, 1, 1, 0, 0, 1, 0, 32, 0, 48, 0, 0, 0, 22, 0, 0, 0}
	from := filepath.Join(dir, "mine.ico")
	if err := os.WriteFile(from, append(ico, img...), 0o600); err != nil {
		t.Fatal(err)
	}
	kept, err := keepIcon(dir, from)
	if err != nil || !validIcon(kept) {
		t.Fatal(kept, err)
	}
	os.Remove(from)
	file, err := iconFile(dir, kept, true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	px := b[22+40:]
	if px[0] != px[1] || px[1] != px[2] || px[3] != 200 {
		t.Fatalf("pixel %v", px[:4])
	}
	if err := os.WriteFile(from, []byte("not an icon"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := keepIcon(dir, from); err == nil {
		t.Fatal("kept a file that is no icon")
	}
	// Many entries over one picture.
	twice := []byte{0, 0, 1, 0, 2, 0}
	for range 2 {
		twice = append(twice, 1, 1, 0, 0, 1, 0, 32, 0, 48, 0, 0, 0, 38, 0, 0, 0)
	}
	if iconImages(append(twice, img...)) != nil {
		t.Fatal("took pictures that lie over each other")
	}
	if validIcon("cat") || validIcon("mine.ico") {
		t.Fatal("took a name that is no icon")
	}
}
