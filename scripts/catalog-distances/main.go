// Command catalog-distances fills the distance column (6th, light years) of
// internal/catalog/data/catalog.tsv from SIMBAD.
//
// It is a dev-only tool: the app never runs it and never needs the network
// for distances. It maps each catalog name to a SIMBAD identifier, asks
// SIMBAD's TAP service (in a few batched requests) for the object's distance
// measurements (mesDistance), parallax and redshift, and picks per object:
//
//  1. a hand-reviewed value from the overrides map below, else
//  2. the median of the mesDistance values, else
//  3. 1000/parallax(mas) pc when the parallax is positive, else
//  4. cz/H0 (H0 = 70 km/s/Mpc) for galaxies.
//
// It also writes the 7th column, the object's kind (galaxy | nebula | cluster
// | star | other), from SIMBAD's object type, with hand fixes in
// kindOverrides.
//
// It prints a review table and rewrites the TSV in place (comments, order
// and the other columns unchanged; 3 significant figures), unless -dry-run.
// It also flags catalog entries whose position is far from SIMBAD's.
//
// Run from the repository root:
//
//	go run ./scripts/catalog-distances -dry-run
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	lyPerPc   = 3.26156
	h0        = 70.0       // km/s/Mpc
	cKmS      = 299792.458 // km/s
	userAgent = "catalog-distances/1.0 (dev tool)"
)

// override is a hand-reviewed distance replacing what SIMBAD gives.
type override struct {
	ly     float64
	reason string
}

// overrides are keyed by SIMBAD main identifier (or, failing that, the
// identifier we queried), compared without spaces, case-insensitively. Every
// value corrected by hand in catalog.tsv must be here, so that a rerun
// reproduces the committed file.
var overrides = map[string]override{
	// Stars: SIMBAD's few mesDistance values beat Hipparcos parallaxes
	// only when they are good; these weren't.
	"ALFORI": {548, "Betelgeuse: Joyce et al. 2020, 168 pc; Hipparcos radio-corrected plx too small"},
	"ALFCYG": {2620, "Deneb: 802 pc (Schiller & Przybilla 2008); Hipparcos plx unreliable at this range"},
	"GAMORI": {250, "Bellatrix: Hipparcos 12.9 mas; single mesDistance (395) is an outlier"},
	"ZETORI": {1260, "Alnitak: Ori OB1b membership (~387 pc); Hipparcos plx of the bright multiple too large"},
	"DELORI": {1200, "Mintaka: Ori OB1b membership (~380 pc); Hipparcos plx of the bright multiple too large"},
	"BETUMA": {79.7, "Merak: Hipparcos 40.9 mas; median of two discrepant values"},
	"ETATAU": {444, "Alcyone: Pleiades member, cluster VLBI distance (136 pc)"},
	"KAPORI": {650, "Saiph: Hipparcos 5.0 mas; single mesDistance too large"},
	"DELSCO": {490, "Dschubba: Hipparcos 6.6 mas; single mesDistance too large"},
	"ZETOPH": {366, "Han: Hipparcos 8.9 mas; median of two discrepant values"},
	"ALFAQR": {524, "Sadalmelik: Hipparcos 6.2 mas; median of two discrepant values"},

	// Globular clusters: Baumgardt & Vasiliev 2021 where SIMBAD has only a
	// Gaia parallax (biased at > 5 kpc) or a single value > 10% off.
	"M9":  {27100, "Baumgardt & Vasiliev 2021, 8.3 kpc; Gaia plx unreliable"},
	"M10": {16500, "Baumgardt & Vasiliev 2021, 5.07 kpc; single mesDistance"},
	"M13": {24200, "Baumgardt & Vasiliev 2021, 7.42 kpc; single mesDistance 8 kpc"},
	"M14": {29800, "Baumgardt & Vasiliev 2021, 9.14 kpc; Gaia plx unreliable"},
	"M19": {27200, "Baumgardt & Vasiliev 2021, 8.34 kpc; Gaia plx unreliable"},
	"M30": {27600, "Baumgardt & Vasiliev 2021, 8.46 kpc; single mesDistance"},
	"M53": {60300, "Baumgardt & Vasiliev 2021, 18.5 kpc; Gaia plx unreliable"},
	"M72": {54300, "Baumgardt & Vasiliev 2021, ~16.7 kpc; Gaia plx unreliable"},

	// Nebulae and clusters.
	"M24":             {10000, "Sagittarius Star Cloud, ~3 kpc (Sagittarius arm); SIMBAD has none"},
	"M27":             {1260, "Gaia parallax of the central star (~387 pc); old median 861"},
	"M42":             {1344, "VLBA parallax, 414 pc (Menten et al. 2007)"},
	"M43":             {1344, "part of the Orion Nebula (M42)"},
	"M45":             {444, "Pleiades VLBI, 136.2 pc (Melis et al. 2014)"},
	"CLMELOTTE22":     {444, "Pleiades VLBI, 136.2 pc (Melis et al. 2014)"},
	"M76":             {2500, "Little Dumbbell ~780 pc; median of two discrepant values"},
	"M78":             {1350, "Orion B cloud, ~414 pc; SIMBAD has none"},
	"IC434":           {1350, "Horsehead / Orion B cloud, ~414 pc; SIMBAD has none"},
	"NGC2024":         {1350, "Flame Nebula / Orion B cloud, ~414 pc; SIMBAD has none"},
	"NGC1999":         {1344, "Orion A cloud near M42; SIMBAD has none"},
	"NGC1499":         {1000, "California Nebula, ionized by xi Per; SIMBAD has none"},
	"IC410":           {12000, "around NGC 1893, ~3.7 kpc; SIMBAD has none"},
	"IC405":           {1500, "Flaming Star, lit by AE Aur; SIMBAD has none"},
	"NGC2237":         {4820, "Rosette Nebula, same as its cluster NGC 2244; SIMBAD has none"},
	"NGC2359":         {12000, "Thor's Helmet around WR 7, ~3.7 kpc; SIMBAD has none"},
	"NGC2174":         {6400, "Monkey Head, ~2 kpc; SIMBAD has none"},
	"NGC7000":         {2590, "North America/Pelican complex, Gaia 795 pc (Kuhn et al. 2020)"},
	"IC5070":          {2590, "North America/Pelican complex, Gaia 795 pc (Kuhn et al. 2020)"},
	"NGC6992":         {2400, "Cygnus Loop, 725 pc (Fesen et al. 2021); SIMBAD has none"},
	"NGC6960":         {2400, "Cygnus Loop, 725 pc (Fesen et al. 2021); SIMBAD has none"},
	"NGC3603":         {22800, "~7 kpc (Gaia, Drew et al. 2019); SIMBAD values look like a foreground object"},
	"NGC2736":         {800, "Pencil Nebula, part of the Vela SNR (~250 pc); SIMBAD has none"},
	"NGC7293":         {655, "Helix: Gaia parallax of the central star (~200 pc); old median 522"},
	"NAME30DORNEBULA": {163000, "Tarantula Nebula, in the LMC"},

	// Galaxies: medians pulled up by Tully-Fisher outliers.
	"M88":  {53800000, "Virgo cluster member (16.5 Mpc); median 63 Mly skewed by outliers"},
	"M104": {31100000, "TRGB 9.55 Mpc (McQuinn et al. 2016); median skewed by 70 Mly outliers"},
}

// kindOverrides are hand-reviewed kinds, keyed by catalog name first, then
// by SIMBAD main identifier (same comparison as overrides).
var kindOverrides = map[string]string{
	"NGC1432/1435PLEIADESNEB.": "nebula", // the reflection nebula, not the cluster
	"M8":                       "nebula", // Lagoon: SIMBAD's main object is the cluster NGC 6530
	"M16":                      "nebula",
	"M20":                      "nebula",
	"NGC6618":                  "nebula", // M17
	"NGC2024":                  "nebula",
	"NGC1977":                  "nebula", // Running Man
	"IC410":                    "nebula",
	"IC405":                    "nebula", // SIMBAD: radio source
	"NGC2237":                  "nebula",
	"NGC2264":                  "nebula", // Cone Nebula / Christmas Tree: imaged for the nebula
	"NGC6357":                  "nebula",
	"NGC7000":                  "nebula",
	"NGC6992":                  "nebula", // SIMBAD: shell
	"IC5146":                   "nebula", // Cocoon Nebula
	"NGC7023":                  "nebula", // Iris Nebula
	"HD192163":                 "nebula", // NGC 6888 resolves to its Wolf-Rayet star
	"NGC3603":                  "nebula",
	"IC1805":                   "nebula",  // Heart Nebula
	"IC1848":                   "nebula",  // Soul Nebula
	"NGC6994":                  "cluster", // M73, an asterism
}

// bigObjects are main identifiers (normID) whose catalog position may be
// more than 0.5° from SIMBAD's.
var bigObjects = map[string]bool{
	"NAMELMC": true, "NAMESMC": true, "M31": true, "M24": true, "M33": true, "NGC1499": true,
	"NGC7000": true, "IC5070": true, "NGC6992": true, "NGC6960": true, "NGC3372": true,
	"IC1805": true, "IC1848": true, "CLMELOTTE22": true, "IC443": true, "M44": true, "M7": true,
}

// idOverrides maps catalog names that the generic rule can't turn into a
// SIMBAD identifier.
var idOverrides = map[string]string{
	"NGC 1432/1435 Pleiades Neb.": "M 45",
	"30 Dor Tarantula Nebula":     "NAME 30 Dor Nebula",
	"Sh2-106":                     "Sh 2-106",
	"SMC Small Magellanic Cloud":  "NAME SMC",
	"LMC Large Magellanic Cloud":  "NAME LMC",
}

// starIDs maps the catalog's star names to Bayer designations (SIMBAD
// knows few traditional names as "NAME ..." identifiers).
var starIDs = map[string]string{
	"Betelgeuse": "* alf Ori", "Rigel": "* bet Ori", "Sirius": "* alf CMa",
	"Canopus": "* alf Car", "Alpha Centauri": "* alf Cen A", "Arcturus": "* alf Boo",
	"Vega": "* alf Lyr", "Procyon": "* alf CMi", "Altair": "* alf Aql",
	"Capella": "* alf Aur", "Deneb": "* alf Cyg", "Antares": "* alf Sco",
	"Acrux": "* alf Cru", "Hadar": "* bet Cen", "Mimosa": "* bet Cru",
	"Aldebaran": "* alf Tau", "Regulus": "* alf Leo", "Pollux": "* bet Gem",
	"Achernar": "* alf Eri", "Fomalhaut": "* alf PsA", "Castor": "* alf Gem",
	"Bellatrix": "* gam Ori", "Elnath": "* bet Tau", "Alnilam": "* eps Ori",
	"Alnitak": "* zet Ori", "Mintaka": "* del Ori", "Naos": "* zet Pup",
	"Mizar": "* zet UMa", "Alioth": "* eps UMa", "Dubhe": "* alf UMa",
	"Merak": "* bet UMa", "Shaula": "* lam Sco", "Kaus Australis": "* eps Sgr",
	"Sargas": "* tet Sco", "Alnair": "* alf Gru", "Atria": "* alf TrA",
	"Avior": "* eps Car", "Miaplacidus": "* bet Car", "Alphard": "* alf Hya",
	"Denebola": "* bet Leo", "Gienah": "* gam Crv", "Menkent": "* tet Cen",
	"Rasalhague": "* alf Oph", "Nunki": "* sig Sgr", "Eltanin": "* gam Dra",
	"Peacock": "* alf Pav", "Mirfak": "* alf Per", "Schedar": "* alf Cas",
	"Gamma Cas": "* gam Cas", "Caph": "* bet Cas", "Alpheratz": "* alf And",
	"Mirach": "* bet And", "Alcyone": "* eta Tau", "Saiph": "* kap Ori",
	"Dschubba": "* del Sco", "Han": "* zet Oph", "Cursa": "* bet Eri",
	"Zubenelgenubi": "* alf02 Lib", "Al Na'ir": "* alf Gru", "Sadalsuud": "* bet Aqr",
	"Sadalmelik": "* alf Aqr", "Phecda": "* gam UMa", "Megrez": "* del UMa",
	"Ruchbah": "* del Cas",
}

var (
	messierRe = regexp.MustCompile(`^M(\d+)$`)
	designRe  = regexp.MustCompile(`^(NGC|IC)$`)
	numberRe  = regexp.MustCompile(`^\d+$`)
)

// simbadID turns a catalog name into the identifier queried on SIMBAD:
// the Messier number if the name has one, else its NGC/IC designation.
// "area" entries name the object they are near and take its distance.
func simbadID(name, typ string) string {
	if id, ok := idOverrides[name]; ok {
		return id
	}
	if typ == "star" {
		return starIDs[name]
	}
	words := strings.Fields(name)
	for _, w := range words {
		if m := messierRe.FindStringSubmatch(w); m != nil {
			return "M " + m[1]
		}
	}
	if len(words) >= 2 && designRe.MatchString(words[0]) && numberRe.MatchString(words[1]) {
		return words[0] + " " + words[1]
	}
	return ""
}

// normID makes identifiers comparable: SIMBAD pads them with spaces
// ("M  13") and may drop a leading "*".
func normID(s string) string {
	s = strings.ToUpper(s)
	return strings.NewReplacer(" ", "", "*", "").Replace(s)
}

// line is one catalog.tsv line; data lines keep their original fields.
type line struct {
	raw    string
	fields []string // nil for comments/blank lines
	id     string
}

type measurement struct {
	ly     float64
	method string
	bib    string
}

type object struct {
	mainID   string
	otype    string
	ra, dec  float64
	plx      float64
	redshift float64
	hasZ     bool
	meas     []measurement
}

type result struct {
	ly       float64
	method   string
	n        int
	min, max float64
	median   float64
	note     string
}

func main() {
	path := flag.String("catalog", "internal/catalog/data/catalog.tsv", "catalog file to read and rewrite")
	endpoint := flag.String("endpoint", "https://simbad.harvard.edu/simbad/sim-tap/sync", "SIMBAD TAP sync endpoint")
	dryRun := flag.Bool("dry-run", false, "only print the review table, don't rewrite the catalog")
	fixPositions := flag.Bool("fix-positions", false, "also replace RA/Dec of rows far from SIMBAD's position with SIMBAD's")
	batch := flag.Int("batch", 100, "identifiers per TAP request")
	flag.Parse()

	lines, err := readCatalog(*path)
	if err != nil {
		fatal(err)
	}

	var ids []string
	seen := map[string]bool{}
	for _, l := range lines {
		if l.fields == nil || l.id == "" || seen[normID(l.id)] {
			continue
		}
		seen[normID(l.id)] = true
		ids = append(ids, l.id)
	}

	objects := map[string]*object{} // by normID of the queried id
	client := &http.Client{Timeout: 2 * time.Minute}
	for start := 0; start < len(ids); start += *batch {
		end := min(start+*batch, len(ids))
		if err := query(client, *endpoint, ids[start:end], objects); err != nil {
			fatal(err)
		}
		if end < len(ids) {
			time.Sleep(2 * time.Second)
		}
	}

	out := make([]string, 0, len(lines))
	fmt.Printf("%-32s %-22s %-5s %-7s %4s %12s %12s %12s  %-10s %s\n", "name", "simbad", "otype", "kind", "n", "min", "median", "max", "method", "ly")
	var far []string
	for _, l := range lines {
		if l.fields == nil {
			out = append(out, l.raw)
			continue
		}
		name := strings.TrimSpace(l.fields[2])
		obj := objects[normID(l.id)]
		r := pick(l.id, obj)
		dist := ""
		if r.ly > 0 {
			dist = formatSig(r.ly)
		}
		kind := pickKind(name, strings.TrimSpace(l.fields[4]), obj)
		fields := append(append([]string{}, l.fields[:5]...), dist, kind)

		main, otype := l.id, ""
		if obj != nil {
			main, otype = obj.mainID, obj.otype
		}
		fmt.Printf("%-32s %-22s %-5s %-7s %4d %12s %12s %12s  %-10s %s%s\n", trunc(name, 32), trunc(main, 22), otype, kind, r.n,
			fmtOpt(r.min), fmtOpt(r.median), fmtOpt(r.max), r.method, dist, r.note)

		if obj != nil {
			ra, _ := strconv.ParseFloat(strings.TrimSpace(fields[0]), 64)
			dec, _ := strconv.ParseFloat(strings.TrimSpace(fields[1]), 64)
			limit := 0.5
			if bigObjects[normID(obj.mainID)] {
				limit = 1
			}
			if sep := separation(ra, dec, obj.ra, obj.dec); sep > limit {
				far = append(far, fmt.Sprintf("  %-32s catalog %.3f %+.3f, SIMBAD %s %.3f %+.3f (%.1f°)",
					name, ra, dec, obj.mainID, obj.ra, obj.dec, sep))
				if *fixPositions {
					fields[0], fields[1] = fmt.Sprintf("%.3f", obj.ra), fmt.Sprintf("%.3f", obj.dec)
				}
			}
		}
		out = append(out, strings.Join(fields, "\t"))
	}
	if len(far) > 0 {
		fmt.Println("\nCatalog positions far from SIMBAD's (> 0.5°, > 1° for big objects; names were used for distances):")
		for _, f := range far {
			fmt.Println(f)
		}
	}

	if *dryRun {
		return
	}
	if err := os.WriteFile(*path, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		fatal(err)
	}
	fmt.Fprintf(os.Stderr, "wrote %s\n", *path)
}

func readCatalog(path string) ([]line, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var lines []line
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		raw := sc.Text()
		t := strings.TrimSpace(raw)
		if t == "" || strings.HasPrefix(t, "#") {
			lines = append(lines, line{raw: raw})
			continue
		}
		fields := strings.Split(raw, "\t")
		if len(fields) < 5 {
			lines = append(lines, line{raw: raw})
			continue
		}
		name := strings.TrimSpace(fields[2])
		id := simbadID(name, strings.TrimSpace(fields[4]))
		if id == "" {
			fmt.Fprintf(os.Stderr, "no SIMBAD identifier for %q\n", name)
		}
		lines = append(lines, line{raw: raw, fields: fields, id: id})
	}
	return lines, sc.Err()
}

// query asks SIMBAD for the objects behind ids and adds them to objects.
func query(client *http.Client, endpoint string, ids []string, objects map[string]*object) error {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = "'" + strings.ReplaceAll(id, "'", "''") + "'"
	}
	adql := "SELECT i.id, b.main_id, b.otype, b.ra, b.dec, b.plx_value, b.rvz_redshift, " +
		"m.dist, m.unit, m.method, m.bibcode " +
		"FROM ident i JOIN basic b ON b.oid=i.oidref " +
		"LEFT JOIN mesDistance m ON m.oidref=b.oid " +
		"WHERE i.id IN (" + strings.Join(quoted, ",") + ")"
	form := url.Values{
		"REQUEST": {"doQuery"},
		"LANG":    {"ADQL"},
		"FORMAT":  {"tsv"},
		"QUERY":   {adql},
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("SIMBAD: %s: %s", resp.Status, trunc(string(body), 500))
	}

	// Map SIMBAD's spelling of each identifier back to ours.
	want := map[string]bool{}
	for _, id := range ids {
		want[normID(id)] = true
	}
	rows := strings.Split(strings.TrimRight(string(body), "\n"), "\n")
	for _, row := range rows[1:] {
		c := strings.Split(row, "\t")
		if len(c) < 11 {
			continue
		}
		for i := range c {
			c[i] = strings.TrimSpace(strings.Trim(c[i], `"`))
		}
		key := normID(c[0])
		if !want[key] {
			fmt.Fprintf(os.Stderr, "unexpected identifier in reply: %q\n", c[0])
			continue
		}
		obj := objects[key]
		if obj == nil {
			obj = &object{mainID: c[1], otype: c[2]}
			obj.ra, _ = strconv.ParseFloat(c[3], 64)
			obj.dec, _ = strconv.ParseFloat(c[4], 64)
			obj.plx, _ = strconv.ParseFloat(c[5], 64)
			if z, err := strconv.ParseFloat(c[6], 64); err == nil {
				obj.redshift, obj.hasZ = z, true
			}
			objects[key] = obj
		}
		if c[7] == "" {
			continue
		}
		d, err := strconv.ParseFloat(c[7], 64)
		if err != nil || d <= 0 {
			continue
		}
		var pc float64
		switch strings.TrimSpace(c[8]) {
		case "pc":
			pc = d
		case "kpc":
			pc = d * 1e3
		case "Mpc":
			pc = d * 1e6
		default:
			continue
		}
		obj.meas = append(obj.meas, measurement{ly: pc * lyPerPc, method: c[9], bib: c[10]})
	}
	return nil
}

// pick applies the distance rule to one object.
func pick(id string, obj *object) result {
	var r result
	if obj != nil && len(obj.meas) > 0 {
		v := make([]float64, len(obj.meas))
		for i, m := range obj.meas {
			v[i] = m.ly
		}
		sort.Float64s(v)
		r.n, r.min, r.max = len(v), v[0], v[len(v)-1]
		if len(v)%2 == 1 {
			r.median = v[len(v)/2]
		} else {
			r.median = (v[len(v)/2-1] + v[len(v)/2]) / 2
		}
	}
	keys := []string{normID(id)}
	if obj != nil {
		keys = append([]string{normID(obj.mainID)}, keys...)
	}
	for _, k := range keys {
		if o, ok := overrides[k]; ok {
			r.ly, r.method, r.note = o.ly, "override", "  ("+o.reason+")"
			return r
		}
	}
	switch {
	case obj == nil:
		r.method = "not found"
	case r.n > 0:
		r.ly, r.method = r.median, "median"
	case obj.plx > 0:
		r.ly, r.method = 1000/obj.plx*lyPerPc, "parallax"
	case obj.hasZ && obj.redshift > 0 && isGalaxy(obj.otype):
		r.ly, r.method = obj.redshift*cKmS/h0*1e6*lyPerPc, "redshift"
	default:
		r.method = "unknown"
	}
	return r
}

// pickKind gives the kind column for a catalog row: a hand fix, else
// "star" for star rows, else derived from SIMBAD's object type.
func pickKind(name, typ string, obj *object) string {
	keys := []string{normID(name)}
	if obj != nil {
		keys = append(keys, normID(obj.mainID))
	}
	for _, k := range keys {
		if kind, ok := kindOverrides[k]; ok {
			return kind
		}
	}
	if typ == "star" {
		return "star"
	}
	if obj == nil {
		return "other"
	}
	return kindOf(obj.otype)
}

// kindOf maps a SIMBAD object type to galaxy | nebula | cluster | other.
func kindOf(otype string) string {
	if isGalaxy(otype) {
		return "galaxy"
	}
	switch otype {
	case "HII", "RNe", "PN", "SNR", "ISM", "DNe", "MoC", "Cld", "GNe", "EmO", "bub", "SFR", "cor", "glb", "CGb", "HH", "SR?", "PN?":
		return "nebula"
	case "OpC", "GlC", "Cl*", "As*", "C?*", "Gl?", "MGr":
		return "cluster"
	}
	return "other"
}

// isGalaxy tells whether a SIMBAD object type is a galaxy of some kind.
func isGalaxy(otype string) bool {
	switch otype {
	case "G", "GiG", "GiP", "GiC", "BiC", "IG", "PaG", "LSB", "bCG", "SBG", "H2G", "EmG",
		"AGN", "SyG", "Sy1", "Sy2", "LIN", "rG", "Bla", "BLL", "QSO", "GrG", "ClG", "CGG", "SCG":
		return true
	}
	return false
}

// formatSig rounds to 3 significant figures without exponent notation.
func formatSig(v float64) string {
	if v <= 0 {
		return ""
	}
	exp := math.Floor(math.Log10(v))
	scale := math.Pow(10, exp-2)
	r := math.Round(v/scale) * scale
	if exp >= 2 {
		return strconv.FormatFloat(math.Round(r), 'f', 0, 64)
	}
	return strconv.FormatFloat(r, 'f', int(2-exp), 64)
}

func fmtOpt(v float64) string {
	if v == 0 {
		return "-"
	}
	return formatSig(v)
}

// separation is the angle between two positions, in degrees.
func separation(ra1, dec1, ra2, dec2 float64) float64 {
	rad := math.Pi / 180
	c := math.Sin(dec1*rad)*math.Sin(dec2*rad) + math.Cos(dec1*rad)*math.Cos(dec2*rad)*math.Cos((ra1-ra2)*rad)
	return math.Acos(math.Max(-1, math.Min(1, c))) / rad
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "catalog-distances:", err)
	os.Exit(1)
}
