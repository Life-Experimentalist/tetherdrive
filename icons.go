package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed icons/*.ico
var builtinIcons embed.FS

// iconNames are the icons that come with the program. The first is the one a
// machine gets when none is set.
var iconNames = []string{"server", "board", "desktop", "laptop"}

const mostIcon = 1 << 20 // bytes of an .ico file of the user's own

// validIcon says whether s can stand in a machine's "icon".
func validIcon(s string) bool {
	return s == "" || slices.Contains(iconNames, s) ||
		filepath.IsAbs(s) && strings.EqualFold(filepath.Ext(s), ".ico")
}

// iconFile gives the file Explorer is to show for a drive, written under dir. A
// drive that is off the line gets a grey copy. An icon of the user's own that
// has gone is replaced by the usual one.
func iconFile(dir, icon string, grey bool) (string, error) {
	var b []byte
	name := icon
	if filepath.IsAbs(icon) {
		b, _ = readIcon(icon)
		name = fmt.Sprintf("own-%.8x", sha256.Sum256(b))
	}
	if b == nil {
		if !slices.Contains(iconNames, name) {
			name = iconNames[0]
		}
		var err error
		if b, err = builtinIcons.ReadFile("icons/" + name + ".ico"); err != nil {
			return "", err
		}
	}
	if grey {
		name, b = name+"-off", greyIcon(b)
	}
	file := filepath.Join(dir, "icons", name+".ico")
	if old, err := os.ReadFile(file); err == nil && bytes.Equal(old, b) {
		return file, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	return file, os.WriteFile(file, b, 0o600)
}

// keepIcon copies an icon the user picked, so that moving the original does not
// break the drive's, and gives the place of the copy.
func keepIcon(dir, from string) (string, error) {
	b, err := readIcon(from)
	if err != nil {
		return "", err
	}
	file, err := filepath.Abs(filepath.Join(dir, "icons", fmt.Sprintf("kept-%.8x.ico", sha256.Sum256(b))))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	return file, os.WriteFile(file, b, 0o600)
}

func readIcon(file string) ([]byte, error) {
	if s, err := os.Stat(file); err != nil {
		return nil, err
	} else if s.Size() > mostIcon {
		return nil, errors.New("the icon is over 1 MB")
	}
	b, err := os.ReadFile(file)
	if err == nil && len(iconImages(b)) == 0 {
		err = errors.New("it is not an .ico file")
	}
	return b, err
}

// iconImages gives the pictures inside an .ico file, as parts of b. It gives
// none if b is not one, or if its pictures are many or lie over each other, which
// would make the grey copy far larger than the file.
func iconImages(b []byte) (out [][]byte) {
	le := binary.LittleEndian
	if len(b) < 6 || le.Uint16(b) != 0 || le.Uint16(b[2:]) != 1 {
		return nil
	}
	n, all := int(le.Uint16(b[4:])), uint64(0)
	if n > 64 {
		return nil
	}
	for i := range n {
		e := 6 + 16*i
		if e+16 > len(b) {
			return nil
		}
		size, at := uint64(le.Uint32(b[e+8:])), uint64(le.Uint32(b[e+12:]))
		if all += size; size < 40 || at+size > uint64(len(b)) || all > uint64(len(b)) {
			return nil
		}
		out = append(out, b[at:at+size])
	}
	return out
}

// greyIcon takes the colour out of an .ico file. A picture in a form it does not
// know stays as it is.
func greyIcon(b []byte) []byte {
	images := iconImages(b)
	out := slices.Clone(b[:6+16*len(images)])
	le := binary.LittleEndian
	at := len(out)
	for i, img := range images {
		img = greyImage(img)
		le.PutUint32(out[6+16*i+8:], uint32(len(img)))
		le.PutUint32(out[6+16*i+12:], uint32(at))
		out = append(out, img...)
		at += len(img)
	}
	return out
}

// dim gives the brightness of a colour, lifted a little so that it reads as
// switched off.
func dim(r, g, b byte) byte {
	return byte((299*int(r)+587*int(g)+114*int(b))/1000*3/4 + 48)
}

func greyImage(img []byte) []byte {
	if bytes.HasPrefix(img, []byte("\x89PNG")) {
		c, err := png.DecodeConfig(bytes.NewReader(img))
		if err != nil || c.Width > 512 || c.Height > 512 {
			return img
		}
		src, err := png.Decode(bytes.NewReader(img))
		if err != nil {
			return img
		}
		dst := image.NewNRGBA(src.Bounds())
		for y := src.Bounds().Min.Y; y < src.Bounds().Max.Y; y++ {
			for x := src.Bounds().Min.X; x < src.Bounds().Max.X; x++ {
				c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
				v := dim(c.R, c.G, c.B)
				dst.SetNRGBA(x, y, color.NRGBA{v, v, v, c.A})
			}
		}
		var out bytes.Buffer
		if png.Encode(&out, dst) != nil {
			return img
		}
		return out.Bytes()
	}
	// A bitmap: a header, then a palette or the pixels, then the mask.
	le := binary.LittleEndian
	out := slices.Clone(img)
	head, width, height := int(le.Uint32(img)), int(int32(le.Uint32(img[4:]))), int(int32(le.Uint32(img[8:])))/2
	bits := int(le.Uint16(img[14:]))
	if head < 40 || head > len(img) || width < 1 || width > 512 || height < 1 || height > 512 {
		return img
	}
	step, from, count := 4, head, 0
	switch {
	case bits == 32:
		count = width * height
	case bits == 24:
		step = 3
	case bits <= 8:
		if count = int(le.Uint32(img[32:])); count == 0 || count > 1<<bits {
			count = 1 << bits
		}
	default:
		return img
	}
	paint := func(i int) {
		if i+3 <= len(out) {
			v := dim(out[i+2], out[i+1], out[i])
			out[i], out[i+1], out[i+2] = v, v, v
		}
	}
	if bits == 24 { // each row ends on a multiple of four bytes
		row := (width*3 + 3) &^ 3
		for y := range height {
			for x := range width {
				paint(from + y*row + x*3)
			}
		}
	}
	for i := range count {
		paint(from + i*step)
	}
	return out
}
