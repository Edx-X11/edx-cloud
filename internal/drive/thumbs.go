package drive

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"time"
)

const thumbSize = 360

var errNoThumb = errors.New("no preview")

// thumb makes a small picture of a picture, and keeps it for next time.
func (a *App) thumb(ctx context.Context, loc string, s Store, p string) (string, error) {
	e, err := s.Stat(ctx, p)
	if err != nil {
		return "", err
	}
	if e.Dir || e.Size > 40<<20 {
		return "", errNoThumb
	}
	dir := filepath.Join(a.dir, "thumbs")
	file := filepath.Join(dir, hashed(fmt.Sprintf("%s\x00%s\x00%d\x00%d", loc, p, e.Size, e.Mod.UnixNano()))+".jpg")
	if _, err := os.Stat(file); err == nil {
		return file, nil
	}
	select {
	case a.thumbs <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-a.thumbs }()
	in, err := s.Read(ctx, p)
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(in, 40<<20))
	in.Close()
	if err != nil {
		return "", err
	}
	out, err := shrink(b)
	if err != nil {
		return "", errNoThumb
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return file, writePrivate(file, out)
}

func shrink(b []byte) ([]byte, error) {
	c, kind, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width < 1 || c.Height < 1 || c.Width > 30_000 || c.Height > 30_000 || c.Width*c.Height > 50_000_000 {
		return nil, errNoThumb // a small file can claim to be an enormous picture
	}
	if kind != "jpeg" && c.Width*c.Height > 24_000_000 {
		return nil, errNoThumb // these take four times the memory
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r := m.Bounds()
	w, h := r.Dx(), r.Dy()
	big := max(w, h)
	tw, th := w, h
	if big > thumbSize {
		tw, th = max(1, w*thumbSize/big), max(1, h*thumbSize/big)
	}
	small := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := range th {
		y0, y1 := y*h/th, max(y*h/th+1, (y+1)*h/th)
		sy := max(1, (y1-y0)/4)
		for x := range tw {
			x0, x1 := x*w/tw, max(x*w/tw+1, (x+1)*w/tw)
			sx := max(1, (x1-x0)/4)
			var R, G, B, n uint32
			for j := y0; j < y1; j += sy {
				for i := x0; i < x1; i += sx {
					pr, pg, pb, pa := m.At(r.Min.X+i, r.Min.Y+j).RGBA()
					back := (0xffff - pa) // see-through shows as white
					R, G, B, n = R+(pr+back)>>8, G+(pg+back)>>8, B+(pb+back)>>8, n+1
				}
			}
			small.SetRGBA(x, y, color.RGBA{uint8(R / n), uint8(G / n), uint8(B / n), 255})
		}
	}
	var out bytes.Buffer
	err = jpeg.Encode(&out, turn(small, orientation(b)), &jpeg.Options{Quality: 80})
	return out.Bytes(), err
}

// orientation reads which way up a camera was held, from a JPEG's Exif: 1 to 8, or 1 if it doesn't say.
func orientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) || b[i+1] == 0xda {
			return 1
		}
		if seg := b[i+4 : i+2+n]; b[i+1] == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			t := seg[6:]
			var o binary.ByteOrder = binary.BigEndian
			if t[0] == 'I' {
				o = binary.LittleEndian
			}
			at := int(o.Uint32(t[4:]))
			if at < 0 || at > len(t)-2 {
				return 1
			}
			for k := range int(o.Uint16(t[at:])) {
				e := at + 2 + k*12
				if e+12 > len(t) {
					return 1
				}
				if o.Uint16(t[e:]) == 0x0112 {
					if v := int(o.Uint16(t[e+8:])); v >= 1 && v <= 8 {
						return v
					}
				}
			}
			return 1
		}
		i += 2 + n
	}
	return 1
}

func turn(m *image.RGBA, o int) image.Image {
	if o < 2 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	r := image.Rect(0, 0, w, h)
	if o >= 5 {
		r = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(r)
	for y := range h {
		for x := range w {
			i, j := x, y
			switch o {
			case 2:
				i = w - 1 - x
			case 3:
				i, j = w-1-x, h-1-y
			case 4:
				j = h - 1 - y
			case 5:
				i, j = y, x
			case 6:
				i, j = h-1-y, x
			case 7:
				i, j = h-1-y, w-1-x
			case 8:
				i, j = y, w-1-x
			}
			out.SetRGBA(i, j, m.RGBAAt(x, y))
		}
	}
	return out
}

// sweepThumbs drops small pictures made over two months ago: they're quick to make again.
func (a *App) sweepThumbs() {
	dir := filepath.Join(a.dir, "thumbs")
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 60*24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
