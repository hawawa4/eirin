// Command universe-sky generates the static sky data of the Universe view and
// the Sky Atlas, in galactic coordinates, into frontend/src/lib/universe/data/:
//
//   - sky.json: the stars down to magnitude 6;
//   - constellations.json: the stick figures, and the names with where to
//     write them;
//   - milkyway.png: a 2048×1024 greyscale equirectangular map of the Milky
//     Way band (l = 0 at the left edge, north galactic pole at the top);
//   - NOTICE: the licence of the source data.
//
// The source is d3-celestial (https://github.com/ofrohn/d3-celestial,
// BSD-3-Clause) at a pinned commit: data/stars.6.json,
// data/constellations.lines.json, data/constellations.json and data/mw.json.
// It is downloaded unless -src names a folder that already holds those files
// (and LICENSE).
//
// This is a dev-only tool, run by hand from the repo root
// (go run ./scripts/universe-sky); its output is committed and the app never
// runs it.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/vector"

	"github.com/hawawa4/eirin/internal/universe"
)

// d3-celestial commit the data is taken from.
const commit = "7e720a3de062059d4c5400a379146a601d9010e0"

const (
	starsFile  = "data/stars.6.json"
	linesFile  = "data/constellations.lines.json"
	namesFile  = "data/constellations.json"
	mwFile     = "data/mw.json"
	licenseSrc = "LICENSE"
)

// Milky Way texture.
const (
	texW      = 2048
	texH      = 1024
	blurSigma = 4.0  // pixels
	gamma     = 0.75 // < 1 lifts the faint outer levels
	maxStep   = 0.5  // degrees between densified ring points
)

func main() {
	src := flag.String("src", "", "folder holding the d3-celestial files (default: download them)")
	out := flag.String("out", "frontend/src/lib/universe/data", "output folder")
	debug := flag.String("debug", "", "also write a debug PNG (band + stars + lines) to this path")
	flag.Parse()

	dir := *src
	if dir == "" {
		tmp, err := os.MkdirTemp("", "universe-sky-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(tmp)
		for _, f := range []string{starsFile, linesFile, namesFile, mwFile, licenseSrc} {
			if err := download(f, tmp); err != nil {
				log.Fatal(err)
			}
		}
		dir = tmp
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, filepath.Base(name)))
		if err != nil {
			log.Fatal(err)
		}
		return b
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}

	stars, err := parseStars(read(starsFile))
	if err != nil {
		log.Fatalf("%s: %v", starsFile, err)
	}
	lines, err := parseLines(read(linesFile))
	if err != nil {
		log.Fatalf("%s: %v", linesFile, err)
	}
	names, err := parseNames(read(namesFile))
	if err != nil {
		log.Fatalf("%s: %v", namesFile, err)
	}
	skyJSON := encodeStars(stars)
	write(filepath.Join(*out, "sky.json"), skyJSON)
	fmt.Printf("sky.json: %d stars, %d bytes\n", len(stars), len(skyJSON))
	figures := encodeConstellations(lines, names)
	write(filepath.Join(*out, "constellations.json"), figures)
	fmt.Printf("constellations.json: %d polylines, %d names, %d bytes\n", len(lines), len(names), len(figures))

	levels, err := parseMilkyWay(read(mwFile))
	if err != nil {
		log.Fatalf("%s: %v", mwFile, err)
	}
	band := renderMilkyWay(levels)
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, band); err != nil {
		log.Fatal(err)
	}
	write(filepath.Join(*out, "milkyway.png"), buf.Bytes())
	fmt.Printf("milkyway.png: %d×%d, %d bytes\n", texW, texH, buf.Len())

	write(filepath.Join(*out, "NOTICE"), notice(read(licenseSrc)))

	if *debug != "" {
		writeDebug(*debug, band, stars, lines)
	}
}

func download(name, dir string) error {
	url := "https://raw.githubusercontent.com/ofrohn/d3-celestial/" + commit + "/" + name
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	f, err := os.Create(filepath.Join(dir, filepath.Base(name)))
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func write(path string, data []byte) {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		log.Fatal(err)
	}
}

// featureCollection is the GeoJSON shape of all three files. Longitudes are
// RA in degrees, in −180..180.
type featureCollection[P, C any] struct {
	Features []struct {
		Properties P `json:"properties"`
		Geometry   struct {
			Type        string `json:"type"`
			Coordinates C      `json:"coordinates"`
		} `json:"geometry"`
	} `json:"features"`
}

// galactic converts a d3-celestial [lon, lat] (lon = RA in −180..180) to l, b.
func galactic(p [2]float64) (l, b float64) {
	ra := p[0]
	if ra < 0 {
		ra += 360
	}
	return universe.Galactic(ra, p[1])
}

type star struct{ l, b, mag, bv float64 }

func parseStars(data []byte) ([]star, error) {
	var fc featureCollection[struct {
		Mag float64 `json:"mag"`
		BV  any     `json:"bv"` // a string ("0.911", sometimes "")
	}, [2]float64]
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, err
	}
	stars := make([]star, 0, len(fc.Features))
	for _, f := range fc.Features {
		if f.Geometry.Type != "Point" {
			return nil, fmt.Errorf("unexpected geometry %q", f.Geometry.Type)
		}
		bv := 0.6
		switch v := f.Properties.BV.(type) {
		case float64:
			bv = v
		case string:
			if x, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				bv = x
			}
		}
		l, b := galactic(f.Geometry.Coordinates)
		stars = append(stars, star{l, b, f.Properties.Mag, bv})
	}
	sort.SliceStable(stars, func(i, j int) bool { return stars[i].mag < stars[j].mag })
	return stars, nil
}

// parseLines returns each MultiLineString part as a flat [l, b, ...] list.
func parseLines(data []byte) ([][]float64, error) {
	var fc featureCollection[struct{}, [][][2]float64]
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, err
	}
	var lines [][]float64
	for _, f := range fc.Features {
		if f.Geometry.Type != "MultiLineString" {
			return nil, fmt.Errorf("unexpected geometry %q", f.Geometry.Type)
		}
		for _, part := range f.Geometry.Coordinates {
			line := make([]float64, 0, 2*len(part))
			for _, p := range part {
				l, b := galactic(p)
				line = append(line, l, b)
			}
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// name is a constellation's Latin name, where to write it, and its rank (1 =
// the best known … 3).
type name struct {
	text string
	l, b float64
	rank int
}

func parseNames(data []byte) ([]name, error) {
	var fc featureCollection[struct {
		Name string `json:"name"`
		Rank string `json:"rank"`
	}, [2]float64]
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, err
	}
	names := make([]name, 0, len(fc.Features))
	for _, f := range fc.Features {
		rank, err := strconv.Atoi(f.Properties.Rank)
		if err != nil || f.Properties.Name == "" || f.Geometry.Type != "Point" {
			return nil, fmt.Errorf("unexpected constellation %+v", f)
		}
		l, b := galactic(f.Geometry.Coordinates)
		names = append(names, name{f.Properties.Name, l, b, rank})
	}
	sort.SliceStable(names, func(i, j int) bool { return names[i].rank < names[j].rank })
	return names, nil
}

// num formats v with at most 2 decimals.
func num(v float64) string {
	v = math.Round(v*100) / 100
	if v == 0 {
		v = 0 // no "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// lon rounds a longitude to 2 decimals, keeping it in [0, 360).
func lon(l float64) string {
	if math.Round(l*100) >= 36000 {
		l -= 360
	}
	return num(l)
}

func encodeStars(stars []star) []byte {
	var b bytes.Buffer
	b.WriteString(`{"stars":[`)
	for i, s := range stars {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(lon(s.l) + "," + num(s.b) + "," + num(s.mag) + "," + num(s.bv))
	}
	b.WriteString("]}\n")
	return b.Bytes()
}

func encodeConstellations(lines [][]float64, names []name) []byte {
	var b bytes.Buffer
	b.WriteString(`{"lines":[`)
	for i, line := range lines {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteByte('[')
		for j := 0; j < len(line); j += 2 {
			if j > 0 {
				b.WriteByte(',')
			}
			b.WriteString(lon(line[j]) + "," + num(line[j+1]))
		}
		b.WriteByte(']')
	}
	b.WriteString("],\n\"names\":[")
	for i, n := range names {
		if i > 0 {
			b.WriteString(",\n")
		}
		fmt.Fprintf(&b, "[%q,%s,%s,%d]", n.text, lon(n.l), num(n.b), n.rank)
	}
	b.WriteString("]}\n")
	return b.Bytes()
}

// parseMilkyWay returns, per outline level (ol1…ol5, faintest first), all
// rings of its MultiPolygon in equatorial [lon, lat]. Ring orientation in
// mw.json is not meaningful (holes often wind like their outer ring), so
// the rings of a level are filled even-odd.
func parseMilkyWay(data []byte) ([][][][2]float64, error) {
	var fc featureCollection[struct{}, [][][][2]float64]
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, err
	}
	var levels [][][][2]float64
	for _, f := range fc.Features {
		if f.Geometry.Type != "MultiPolygon" {
			return nil, fmt.Errorf("unexpected geometry %q", f.Geometry.Type)
		}
		var rings [][][2]float64
		for _, poly := range f.Geometry.Coordinates {
			rings = append(rings, poly...)
		}
		levels = append(levels, rings)
	}
	if len(levels) == 0 {
		return nil, fmt.Errorf("no outline levels")
	}
	return levels, nil
}

// galacticRing densifies an equatorial ring, converts it to galactic and
// unwraps l so it is continuous (it may leave [0, 360)). turns is how many
// times it goes around in l: 0 for an ordinary ring, ±1 for a ring around a
// galactic pole (the edges of the band).
func galacticRing(ring [][2]float64) (pts [][2]float64, turns int) {
	if len(ring) < 3 {
		return nil, 0
	}
	if ring[0] != ring[len(ring)-1] {
		ring = append(ring, ring[0])
	}
	var prevL float64
	add := func(p [2]float64) {
		l, b := galactic(p)
		if len(pts) > 0 {
			d := l - math.Mod(prevL, 360)
			d -= 360 * math.Round(d/360)
			l = prevL + d
		}
		prevL = l
		pts = append(pts, [2]float64{l, b})
	}
	for i := 0; i+1 < len(ring); i++ {
		a, c := ring[i], ring[i+1]
		dRA := c[0] - a[0]
		dRA -= 360 * math.Round(dRA/360)
		dDec := c[1] - a[1]
		n := int(math.Ceil(math.Max(math.Abs(dRA), math.Abs(dDec)) / maxStep))
		if n < 1 {
			n = 1
		}
		for k := range n {
			t := float64(k) / float64(n)
			add([2]float64{a[0] + t*dRA, a[1] + t*dDec})
		}
	}
	add(ring[len(ring)-1])
	span := pts[len(pts)-1][0] - pts[0][0]
	return pts, int(math.Round(span / 360))
}

func px(l float64) float32 { return float32(l / 360 * texW) }
func py(b float64) float32 { return float32((90 - b) / 180 * texH) }

// ringMask rasterises one ring (galactic, unwrapped) into a coverage mask.
// A ring around a pole is closed along the top edge (the north galactic
// pole); closing every such ring of a level to the same pole keeps the
// even-odd result right as long as there is an even number of them. Copies
// shifted by ±360° cover a ring that crosses l = 0/360.
func ringMask(z *vector.Rasterizer, dst *image.Alpha, pts [][2]float64, wrap bool) {
	z.Reset(texW, texH)
	minL, maxL := math.Inf(1), math.Inf(-1)
	for _, p := range pts {
		minL, maxL = math.Min(minL, p[0]), math.Max(maxL, p[0])
	}
	for k := -1; k <= 1; k++ {
		shift := 360 * float64(k)
		if maxL+shift < 0 || minL+shift > 360 {
			continue
		}
		z.MoveTo(px(pts[0][0]+shift), py(pts[0][1]))
		for _, p := range pts[1:] {
			z.LineTo(px(p[0]+shift), py(p[1]))
		}
		if wrap {
			z.LineTo(px(pts[len(pts)-1][0]+shift), 0)
			z.LineTo(px(pts[0][0]+shift), 0)
		}
		z.ClosePath()
	}
	clear(dst.Pix)
	z.Draw(dst, dst.Bounds(), image.Opaque, image.Point{})
}

func renderMilkyWay(levels [][][][2]float64) *image.Gray {
	sum := make([]float64, texW*texH)
	level := make([]float64, texW*texH)
	mask := image.NewAlpha(image.Rect(0, 0, texW, texH))
	z := vector.NewRasterizer(texW, texH)
	for li, rings := range levels {
		clear(level)
		wrapping := 0
		for _, ring := range rings {
			pts, turns := galacticRing(ring)
			if pts == nil {
				continue
			}
			if turns < -1 || turns > 1 {
				log.Printf("level %d: skipping a ring that winds %d times", li+1, turns)
				continue
			}
			if turns != 0 {
				wrapping++
			}
			ringMask(z, mask, pts, turns != 0)
			for i, a := range mask.Pix {
				if a != 0 {
					c := float64(a) / 255
					level[i] += c - 2*level[i]*c // fuzzy XOR = even-odd
				}
			}
		}
		if wrapping%2 != 0 {
			log.Fatalf("level %d: %d rings go around a pole; expected an even number", li+1, wrapping)
		}
		for i, v := range level {
			sum[i] += v / float64(len(levels))
		}
	}
	blur(sum)
	img := image.NewGray(image.Rect(0, 0, texW, texH))
	for i, v := range sum {
		img.Pix[i] = uint8(math.Round(255 * math.Pow(math.Max(0, math.Min(1, v)), gamma)))
	}
	return img
}

// blur applies a separable Gaussian that wraps horizontally (l = 0/360) and
// clamps vertically (the poles).
func blur(img []float64) {
	r := int(math.Ceil(3 * blurSigma))
	k := make([]float64, 2*r+1)
	var ks float64
	for i := range k {
		x := float64(i - r)
		k[i] = math.Exp(-x * x / (2 * blurSigma * blurSigma))
		ks += k[i]
	}
	for i := range k {
		k[i] /= ks
	}
	tmp := make([]float64, len(img))
	for y := range texH {
		row := img[y*texW : (y+1)*texW]
		for x := range texW {
			var s float64
			for i, w := range k {
				s += w * row[((x+i-r)%texW+texW)%texW]
			}
			tmp[y*texW+x] = s
		}
	}
	for y := range texH {
		for x := range texW {
			var s float64
			for i, w := range k {
				yy := min(max(y+i-r, 0), texH-1)
				s += w * tmp[yy*texW+x]
			}
			img[y*texW+x] = s
		}
	}
}

func notice(license []byte) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `The files in this folder are derived from d3-celestial
(https://github.com/ofrohn/d3-celestial) at commit %s:

  sky.json             from data/stars.6.json
  constellations.json  from data/constellations.lines.json and
                       data/constellations.json
  milkyway.png         from data/mw.json (outline levels rasterised and blurred)

They were converted from J2000 equatorial to galactic coordinates by
scripts/universe-sky. d3-celestial is distributed under this licence:

`, commit)
	b.Write(bytes.TrimSpace(license))
	b.WriteByte('\n')
	return b.Bytes()
}

// writeDebug draws the stars (white) and constellation lines (red) over the
// band (blue) to check that they line up.
func writeDebug(path string, band *image.Gray, stars []star, lines [][]float64) {
	img := image.NewRGBA(band.Bounds())
	for i, v := range band.Pix {
		img.Pix[4*i+0] = v / 4
		img.Pix[4*i+1] = v / 3
		img.Pix[4*i+2] = v
		img.Pix[4*i+3] = 255
	}
	red := color.RGBA{255, 60, 60, 255}
	for _, line := range lines {
		for j := 2; j+1 < len(line); j += 2 {
			l0, b0, l1, b1 := line[j-2], line[j-1], line[j], line[j+1]
			if math.Abs(l1-l0) > 180 {
				continue
			}
			n := int(math.Max(math.Abs(float64(px(l1)-px(l0))), math.Abs(float64(py(b1)-py(b0))))) + 1
			for k := 0; k <= n; k++ {
				t := float64(k) / float64(n)
				img.Set(int(px(l0+t*(l1-l0))), int(py(b0+t*(b1-b0))), red)
			}
		}
	}
	for _, s := range stars {
		r := int(math.Max(0, 3-s.mag/2))
		x, y := int(px(s.l)), int(py(s.b))
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				img.Set(x+dx, y+dy, color.White)
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		log.Fatal(err)
	}
}
