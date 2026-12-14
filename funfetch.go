// zebrapig - spinning ASCII zebrapig, a demo of loading zebrapig.obj in plain Go.
// No dependencies. The OBJ is embedded, so the binary is self-contained.
//
//	go run .                 spin forever (truecolor)
//	go run . -mono           grayscale ASCII only (no ANSI colour)
//	go run . -w 60 -h 28     set output size in characters
//	go run . -still 0.6      print one frame at 0.6 rad and exit
package main

import (
	"bufio"
	_ "embed"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed zebrapig.obj
var objData string

type vec struct{ x, y, z float64 }

type mesh struct {
	v   []vec // positions
	c   []vec // per-vertex colour 0..1
	n   []vec // per-vertex normals
	tri [][3]int
}

// loadOBJ understands: v x y z [r g b], vn x y z, f a b c / a//n / a/t/n.
func loadOBJ(s string) *mesh {
	m := &mesh{}
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch f[0] {
		case "v":
			p := floats(f[1:])
			m.v = append(m.v, vec{p[0], p[1], p[2]})
			if len(p) >= 6 {
				m.c = append(m.c, vec{p[3], p[4], p[5]})
			} else {
				m.c = append(m.c, vec{1, 1, 1})
			}
		case "vn":
			p := floats(f[1:])
			m.n = append(m.n, vec{p[0], p[1], p[2]})
		case "f":
			var idx [3]int
			for i := 0; i < 3; i++ {
				a, _ := strconv.Atoi(strings.Split(f[i+1], "/")[0])
				idx[i] = a - 1
			}
			m.tri = append(m.tri, idx)
		}
	}
	return m
}

func floats(s []string) []float64 {
	out := make([]float64, len(s))
	for i, x := range s {
		out[i], _ = strconv.ParseFloat(x, 64)
	}
	return out
}

// rotY rotates around the vertical axis (the "spin").
func rotY(p vec, a float64) vec {
	s, c := math.Sin(a), math.Cos(a)
	return vec{p.x*c + p.z*s, p.y, -p.x*s + p.z*c}
}

const ramp = " .:-=+*#%@"

func render(m *mesh, angle float64, cols, rows int, mono bool) string {
	// terminal cells are ~2x taller than wide
	const aspect = 0.5
	depth := make([]float64, cols*rows)
	for i := range depth {
		depth[i] = math.Inf(-1)
	}
	type cell struct {
		shade float64
		col   vec
		on    bool
	}
	buf := make([]cell, cols*rows)

	light := vec{0.4, 0.6, 0.7}
	ll := math.Sqrt(light.x*light.x + light.y*light.y + light.z*light.z)
	light = vec{light.x / ll, light.y / ll, light.z / ll}

	scale := float64(rows) / 2.2 // model is ~2 tall
	type pv struct {
		sx, sy, z float64
		n, c      vec
	}
	pts := make([]pv, len(m.v))
	for i, p := range m.v {
		r := rotY(p, angle)
		pts[i] = pv{
			sx: float64(cols)/2 + r.x*scale/aspect,
			sy: float64(rows)/2 - r.y*scale,
			z:  r.z,
			n:  rotY(m.n[i], angle),
			c:  m.c[i],
		}
	}

	for _, t := range m.tri {
		a, b, c := pts[t[0]], pts[t[1]], pts[t[2]]
		minx := int(math.Floor(math.Min(a.sx, math.Min(b.sx, c.sx))))
		maxx := int(math.Ceil(math.Max(a.sx, math.Max(b.sx, c.sx))))
		miny := int(math.Floor(math.Min(a.sy, math.Min(b.sy, c.sy))))
		maxy := int(math.Ceil(math.Max(a.sy, math.Max(b.sy, c.sy))))
		if minx < 0 {
			minx = 0
		}
		if miny < 0 {
			miny = 0
		}
		if maxx >= cols {
			maxx = cols - 1
		}
		if maxy >= rows {
			maxy = rows - 1
		}
		den := (b.sy-c.sy)*(a.sx-c.sx) + (c.sx-b.sx)*(a.sy-c.sy)
		if math.Abs(den) < 1e-12 {
			continue
		}
		for y := miny; y <= maxy; y++ {
			for x := minx; x <= maxx; x++ {
				px, py := float64(x)+0.5, float64(y)+0.5
				w0 := ((b.sy-c.sy)*(px-c.sx) + (c.sx-b.sx)*(py-c.sy)) / den
				w1 := ((c.sy-a.sy)*(px-c.sx) + (a.sx-c.sx)*(py-c.sy)) / den
				w2 := 1 - w0 - w1
				if w0 < 0 || w1 < 0 || w2 < 0 {
					continue
				}
				z := w0*a.z + w1*b.z + w2*c.z
				i := y*cols + x
				if z <= depth[i] {
					continue
				}
				depth[i] = z
				n := vec{
					w0*a.n.x + w1*b.n.x + w2*c.n.x,
					w0*a.n.y + w1*b.n.y + w2*c.n.y,
					w0*a.n.z + w1*b.n.z + w2*c.n.z,
				}
				nl := math.Sqrt(n.x*n.x+n.y*n.y+n.z*n.z) + 1e-9
				lam := (n.x*light.x + n.y*light.y + n.z*light.z) / nl
				buf[i] = cell{
					shade: math.Max(0, lam)*0.75 + 0.25,
					col: vec{
						w0*a.c.x + w1*b.c.x + w2*c.c.x,
						w0*a.c.y + w1*b.c.y + w2*c.c.y,
						w0*a.c.z + w1*b.c.z + w2*c.c.z,
					},
					on: true,
				}
			}
		}
	}

	var sb strings.Builder
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			c := buf[y*cols+x]
			if !c.on {
				sb.WriteByte(' ')
				continue
			}
			// brightness = texture luminance * lighting, so the stripes show up
			lum := (0.299*c.col.x + 0.587*c.col.y + 0.114*c.col.z) * c.shade
			ch := ramp[int(math.Min(0.999, lum)*float64(len(ramp)))]
			if mono {
				sb.WriteByte(ch)
			} else {
				fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm%c",
					int(math.Min(255, c.col.x*c.shade*255)),
					int(math.Min(255, c.col.y*c.shade*255)),
					int(math.Min(255, c.col.z*c.shade*255)), ch)
			}
		}
		if !mono {
			sb.WriteString("\x1b[0m")
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// 5x7 pixel glyphs for the banner (Pixelify-Sans-ish blocky look).
var glyphs = map[rune][7]string{
	'M': {"X...X", "XX.XX", "X.X.X", "X.X.X", "X...X", "X...X", "X...X"},
	'o': {".....", ".....", ".XXX.", "X...X", "X...X", "X...X", ".XXX."},
	'?': {".XXX.", "X...X", "....X", "...X.", "..X..", ".....", "..X.."},
}

// banner draws text as big blocky pixels, centred in `width` columns.
// Each pixel is two characters wide so it comes out square.
func banner(text string, width int, mono bool) string {
	runes := []rune(text)
	pxW := len(runes)*5 + (len(runes)-1)*1
	pad := (width - pxW*2) / 2
	if pad < 0 {
		pad = 0
	}
	var sb strings.Builder
	for row := 0; row < 7; row++ {
		sb.WriteString(strings.Repeat(" ", pad))
		if !mono {
			sb.WriteString("\x1b[38;2;255;150;170m") // zebrapig snout pink
		}
		for i, r := range runes {
			if i > 0 {
				sb.WriteString("  ")
			}
			for _, c := range glyphs[r][row] {
				if c == 'X' {
					sb.WriteString("\u2588\u2588")
				} else {
					sb.WriteString("  ")
				}
			}
		}
		if !mono {
			sb.WriteString("\x1b[0m")
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func main() {
	cols := flag.Int("w", 64, "width in characters")
	rows := flag.Int("h", 30, "height in characters")
	mono := flag.Bool("mono", false, "no ANSI colour")
	still := flag.Float64("still", math.NaN(), "print one frame at this angle (radians) and exit")
	flag.Parse()

	m := loadOBJ(objData)
	moo := banner("Moo?", *cols, *mono)

	if !math.IsNaN(*still) {
		fmt.Print(render(m, *still, *cols, *rows, *mono), moo)
		return
	}

	fmt.Print("\x1b[?25l\x1b[2J") // hide cursor, clear
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	start := time.Now()
	tick := time.NewTicker(33 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-quit:
			fmt.Print("\x1b[?25h\x1b[0m\n")
			return
		case <-tick.C:
			a := time.Since(start).Seconds() * 1.2
			fmt.Print("\x1b[H", render(m, a, *cols, *rows, *mono), moo)
		}
	}
}
