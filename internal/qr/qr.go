// Package qr makes QR codes: byte mode, versions 1 to 20, medium error correction. Enough for any link.
package qr

import (
	"errors"
	"fmt"
	"strings"
)

// Blocks for level M by version: error correction bytes in each block, then {blocks, data bytes} for up to two groups.
var levelM = [][5]int{{10, 1, 16, 0, 0}, {16, 1, 28, 0, 0}, {26, 1, 44, 0, 0}, {18, 2, 32, 0, 0}, {24, 2, 43, 0, 0}, {16, 4, 27, 0, 0}, {18, 4, 31, 0, 0},
	{22, 2, 38, 2, 39}, {22, 3, 36, 2, 37}, {26, 4, 43, 1, 44}, {30, 1, 50, 4, 51}, {22, 6, 36, 2, 37}, {22, 8, 37, 1, 38}, {24, 4, 40, 5, 41}, {24, 5, 41, 5, 42},
	{28, 7, 45, 3, 46}, {28, 10, 46, 1, 47}, {26, 9, 43, 4, 44}, {26, 3, 44, 11, 45}, {26, 3, 41, 13, 42}}

var align = [][]int{{}, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}, {6, 30, 54}, {6, 32, 58}, {6, 34, 62},
	{6, 26, 46, 66}, {6, 26, 48, 70}, {6, 26, 50, 74}, {6, 30, 54, 78}, {6, 30, 56, 82}, {6, 30, 58, 86}, {6, 34, 62, 90}}

var exp, log [256]int

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		exp[i], log[x] = x, i
		x <<= 1
		if x > 255 {
			x ^= 0x11d
		}
	}
	exp[255] = 1
}

func mul(a, b int) int {
	if a == 0 || b == 0 {
		return 0
	}
	return exp[(log[a]+log[b])%255]
}

func correction(data []byte, n int) []byte {
	gen := []int{1}
	for i := 0; i < n; i++ {
		next := make([]int, len(gen)+1)
		for j, g := range gen {
			next[j] ^= g
			next[j+1] ^= mul(g, exp[i])
		}
		gen = next
	}
	rem := make([]int, n)
	for _, d := range data {
		f := int(d) ^ rem[0]
		copy(rem, rem[1:])
		rem[n-1] = 0
		for j := 0; j < n; j++ {
			rem[j] ^= mul(gen[j+1], f)
		}
	}
	out := make([]byte, n)
	for i, r := range rem {
		out[i] = byte(r)
	}
	return out
}

// Encode returns the code's squares, true for dark, without the quiet border.
func Encode(text string) ([][]bool, error) {
	version := 0
	var spec [5]int
	for v, s := range levelM {
		count := 8
		if v+1 >= 10 {
			count = 16
		}
		if (4+count+8*len(text)+7)/8 <= s[1]*s[2]+s[3]*s[4] {
			version, spec = v+1, s
			break
		}
	}
	if version == 0 {
		return nil, errors.New("too long for a QR code")
	}
	total := spec[1]*spec[2] + spec[3]*spec[4]
	// the bits: mode, length, bytes, an end, then padding
	var bits []bool
	put := func(v, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, v>>i&1 == 1)
		}
	}
	put(4, 4)
	if version >= 10 {
		put(len(text), 16)
	} else {
		put(len(text), 8)
	}
	for i := 0; i < len(text); i++ {
		put(int(text[i]), 8)
	}
	for i := 0; i < 4 && len(bits) < total*8; i++ {
		bits = append(bits, false)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, false)
	}
	for pad := 0xEC; len(bits) < total*8; pad ^= 0xEC ^ 0x11 {
		put(pad, 8)
	}
	data := make([]byte, total)
	for i, b := range bits {
		if b {
			data[i/8] |= 1 << (7 - i%8)
		}
	}
	// split into blocks and weave them together
	var blocks, checks [][]byte
	at := 0
	for g := 0; g < 2; g++ {
		for i := 0; i < spec[1+2*g]; i++ {
			b := data[at : at+spec[2+2*g]]
			at += len(b)
			blocks, checks = append(blocks, b), append(checks, correction(b, spec[0]))
		}
	}
	var woven []byte
	for i := 0; i < max(spec[2], spec[4]); i++ {
		for _, b := range blocks {
			if i < len(b) {
				woven = append(woven, b[i])
			}
		}
	}
	for i := 0; i < spec[0]; i++ {
		for _, c := range checks {
			woven = append(woven, c[i])
		}
	}

	size := 17 + 4*version
	m := make([][]bool, size)
	fixed := make([][]bool, size)
	for i := range m {
		m[i], fixed[i] = make([]bool, size), make([]bool, size)
	}
	set := func(r, c int, dark bool) {
		if r >= 0 && c >= 0 && r < size && c < size {
			m[r][c], fixed[r][c] = dark, true
		}
	}
	for _, f := range [][2]int{{0, 0}, {0, size - 7}, {size - 7, 0}} {
		for r := -1; r <= 7; r++ {
			for c := -1; c <= 7; c++ {
				ring := max(abs(r-3), abs(c-3))
				set(f[0]+r, f[1]+c, ring != 2 && ring != 4)
			}
		}
	}
	for i := 8; i < size-8; i++ {
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	a := align[version-1]
	for i, r := range a {
		for j, c := range a {
			if i == 0 && j == 0 || i == 0 && j == len(a)-1 || i == len(a)-1 && j == 0 {
				continue // the finder squares are there
			}
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					set(r+dr, c+dc, max(abs(dr), abs(dc)) != 1)
				}
			}
		}
	}
	format := func(mask int) {
		v := mask // level M is 00
		rem := v
		for i := 0; i < 10; i++ {
			rem = rem<<1 ^ (rem>>9)*0x537
		}
		f := (v<<10 | rem) ^ 0x5412
		bit := func(i int) bool { return f>>i&1 == 1 }
		for i := 0; i <= 5; i++ {
			set(i, 8, bit(i))
		}
		set(7, 8, bit(6))
		set(8, 8, bit(7))
		set(8, 7, bit(8))
		for i := 9; i < 15; i++ {
			set(8, 14-i, bit(i))
		}
		for i := 0; i < 8; i++ {
			set(8, size-1-i, bit(i))
		}
		for i := 8; i < 15; i++ {
			set(size-15+i, 8, bit(i))
		}
		set(size-8, 8, true)
	}
	format(0) // keeps the places taken
	if version >= 7 {
		rem := version
		for i := 0; i < 12; i++ {
			rem = rem<<1 ^ (rem>>11)*0x1F25
		}
		v := version<<12 | rem
		for i := 0; i < 18; i++ {
			dark := v>>i&1 == 1
			set(size-11+i%3, i/3, dark)
			set(i/3, size-11+i%3, dark)
		}
	}
	i := 0
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for v := 0; v < size; v++ {
			r := v
			if (right+1)&2 == 0 {
				r = size - 1 - v
			}
			for _, c := range []int{right, right - 1} {
				if !fixed[r][c] {
					if i < len(woven)*8 {
						m[r][c] = woven[i/8]>>(7-i%8)&1 == 1
					}
					i++
				}
			}
		}
	}
	best, least := 0, 1<<30
	for mask := 0; mask < 8; mask++ {
		apply(m, fixed, mask)
		format(mask)
		if p := penalty(m); p < least {
			best, least = mask, p
		}
		apply(m, fixed, mask) // and off again
	}
	apply(m, fixed, best)
	format(best)
	return m, nil
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

func apply(m, fixed [][]bool, mask int) {
	for r := range m {
		for c := range m {
			if fixed[r][c] {
				continue
			}
			var on bool
			switch mask {
			case 0:
				on = (r+c)%2 == 0
			case 1:
				on = r%2 == 0
			case 2:
				on = c%3 == 0
			case 3:
				on = (r+c)%3 == 0
			case 4:
				on = (r/2+c/3)%2 == 0
			case 5:
				on = r*c%2+r*c%3 == 0
			case 6:
				on = (r*c%2+r*c%3)%2 == 0
			case 7:
				on = ((r+c)%2+r*c%3)%2 == 0
			}
			m[r][c] = m[r][c] != on
		}
	}
}

func penalty(m [][]bool) int {
	n, score, dark := len(m), 0, 0
	line := func(at func(i int) bool) {
		run := 1
		for i := 1; i <= n; i++ {
			if i < n && at(i) == at(i-1) {
				run++
				continue
			}
			if run >= 5 {
				score += run - 2
			}
			run = 1
		}
		for i := 0; i+11 <= n; i++ {
			a, b := true, true
			for k, want := range []bool{true, false, true, true, true, false, true, false, false, false, false} {
				a = a && at(i+k) == want
				b = b && at(i+10-k) == want
			}
			if a || b {
				score += 40
			}
		}
	}
	for r := 0; r < n; r++ {
		line(func(i int) bool { return m[r][i] })
		line(func(i int) bool { return m[i][r] })
		for c := 0; c < n; c++ {
			if m[r][c] {
				dark++
			}
			if r+1 < n && c+1 < n && m[r][c] == m[r+1][c] && m[r][c] == m[r][c+1] && m[r][c] == m[r+1][c+1] {
				score += 3
			}
		}
	}
	return score + abs(dark*20-n*n*10)/(n*n)*10
}

// SVG draws the code as a picture, dark on white with its quiet border, so any camera reads it on any background.
func SVG(text string) (string, error) {
	m, err := Encode(text)
	if err != nil {
		return "", err
	}
	n := len(m) + 8
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR code"><path fill="#fff" d="M0 0h%dv%dH0z"/><path fill="#160c12" d="`, n, n, n, n)
	for r := range m {
		for c := 0; c < len(m); c++ {
			if m[r][c] {
				run := 1
				for c+run < len(m) && m[r][c+run] {
					run++
				}
				fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", c+4, r+4, run, run)
				c += run - 1
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

// Text draws the code with block characters, for a terminal with light text on dark.
func Text(text string) (string, error) {
	m, err := Encode(text)
	if err != nil {
		return "", err
	}
	at := func(r, c int) bool { return r >= 0 && c >= 0 && r < len(m) && c < len(m) && m[r][c] }
	var b strings.Builder
	for r := -2; r < len(m)+2; r += 2 {
		for c := -2; c < len(m)+2; c++ {
			switch up, down := !at(r, c), !at(r+1, c); {
			case up && down:
				b.WriteString("█")
			case up:
				b.WriteString("▀")
			case down:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
