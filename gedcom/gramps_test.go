package gedcom

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// dumpDoc describes what a document says about its people and families,
// whatever form the file had: for comparing a Gramps file with a GEDCOM
// file. Change dates are left out, and the type of a primary name, which
// Gramps always gives.
func dumpDoc(doc *Document) string {
	var b strings.Builder
	for _, ind := range doc.Individuals {
		fmt.Fprintf(&b, "%s %s\n", ind.ID, ind.Sex)
		for i, n := range ind.Names {
			typ := n.Type
			if i == 0 {
				typ = ""
			}
			fmt.Fprintf(&b, "  name %q %q %q call %q nick %q\n", n.String(), n.SortSurname(), typ, n.CallName, n.Nickname)
		}
		for _, e := range ind.Events {
			dumpEvent(&b, e)
		}
		for _, l := range ind.FamiliesAsChild() {
			fmt.Fprintf(&b, "  child of %s (%s/%s)\n", l.Family.ID, l.Of(l.Family.Husband), l.Of(l.Family.Wife))
		}
		for _, f := range ind.FamiliesAsSpouse() {
			fmt.Fprintf(&b, "  partner in %s\n", f.ID)
		}
		for _, n := range ind.Notes() {
			fmt.Fprintf(&b, "  note %q\n", n)
		}
		for _, c := range ind.Citations() {
			fmt.Fprintf(&b, "  source %q %q %q\n", c.Text, c.Page, c.Quote)
		}
	}
	for _, f := range doc.Families {
		var kids []string
		for _, c := range f.Children {
			kids = append(kids, c.ID)
		}
		fmt.Fprintf(&b, "%s %s\n", f.ID, strings.Join(kids, ","))
		for _, e := range f.Events {
			dumpEvent(&b, e)
		}
	}
	for _, a := range doc.Associations {
		fmt.Fprintf(&b, "association %s → %s %q\n", a.From.ID, a.To.ID, a.Relation)
	}
	return b.String()
}

func dumpEvent(b *strings.Builder, e *Event) {
	coords := ""
	if e.Place.HasCoords {
		coords = fmt.Sprintf(" %.4f,%.4f", e.Place.Lat, e.Place.Lon)
	}
	fmt.Fprintf(b, "  %s %q %q %q%s %q %v\n", e.Label(), e.Detail(), e.Date.String(), e.Place.String(), coords, e.Restriction, e.Notes)
}

func loadGramps(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "family.gramps"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// family.gramps holds what family.ged does, written as Gramps writes it.
func TestGrampsSample(t *testing.T) {
	ged := loadSample(t)
	gr, err := ParseBytes(loadGramps(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(gr.Warnings) != 0 || gr.Format != "Gramps XML 1.8.0" || gr.SourceSoftware() != "Gramps 5.2.4" || gr.Encoding != EncodingUTF8 {
		t.Errorf("warnings %v, format %q, program %q, encoding %s", gr.Warnings, gr.Format, gr.SourceSoftware(), gr.Encoding)
	}
	want, got := strings.Split(dumpDoc(ged), "\n"), strings.Split(dumpDoc(gr), "\n")
	if !slices.Equal(got, want) {
		for i := range max(len(got), len(want)) {
			if i >= len(got) || i >= len(want) || got[i] != want[i] {
				t.Fatalf("first difference at line %d:\n got %q\nwant %q", i+1, got[min(i, len(got)-1)], want[min(i, len(want)-1)])
			}
		}
	}

	// The places are records with their superior places and coordinates.
	leeds := gr.Location("P4")
	if leeds == nil || leeds.Name() != "Leeds" || leeds.Type != "City" || !leeds.HasCoords ||
		len(leeds.Parents) != 1 || leeds.Parents[0].Location.Name() != "Yorkshire" {
		t.Errorf("Leeds: %+v", leeds)
	}
	// The change dates of Gramps are the records' change dates.
	if ch := gr.Individual("I1").Changed(); ch != "10 Dec 2026 00:00:00" {
		t.Errorf("changed %q", ch)
	}
}

// Gramps files are gzip-compressed, and a Gramps package is a compressed
// tar archive with the media and data.gramps, compressed once more.
func TestGrampsCompressed(t *testing.T) {
	plain := loadGramps(t)
	gz := func(data []byte) []byte {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = w.Write(data)
		_ = w.Close()
		return b.Bytes()
	}
	tarball := func(files ...string) []byte {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for i := 0; i+1 < len(files); i += 2 {
			_ = tw.WriteHeader(&tar.Header{Name: files[i], Mode: 0o644, Size: int64(len(files[i+1]))})
			_, _ = tw.Write([]byte(files[i+1]))
		}
		_ = tw.Close()
		return gz(b.Bytes())
	}
	want, _ := ParseBytes(plain)
	for name, data := range map[string][]byte{
		"family.gramps":            gz(plain),
		"family.gpkg":              tarball("img/portrait.jpg", "\xff\xd8 not a picture", "data.gramps", string(gz(plain))),
		"package of plain XML":     tarball("data.gramps", string(plain)),
		"package with another one": tarball("export/family.gramps", string(plain)),
	} {
		doc, err := ParseBytes(data)
		if err != nil || dumpDoc(doc) != dumpDoc(want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// GEDCOM compressed with gzip is read too.
	ged, _ := os.ReadFile(filepath.Join("..", "testdata", "family.ged"))
	if doc, err := ParseBytes(gz(ged)); err != nil || len(doc.Individuals) != 24 || doc.Format != "" {
		t.Errorf("gzipped GEDCOM: %v", err)
	}

	for name, tt := range map[string]struct {
		data []byte
		err  string
	}{
		"broken gzip":         {gz(plain)[:100], "unexpected EOF"},
		"package without XML": {tarball("img/a.jpg", "x"), "Gramps package without data.gramps"},
		"broken XML":          {[]byte(`<?xml version="1.0"?><database xmlns="http://gramps-project.org/xml/1.8.0/"><people>`), "Gramps XML"},
		"no records":          {[]byte(`<database xmlns="http://gramps-project.org/xml/1.8.0/"><header><created date="2024-01-01" version="5.2.0"/></header></database>`), "no records"},
		"other XML":           {[]byte(`<?xml version="1.0"?><database xmlns="http://example.org/"/>`), "no records"},
	} {
		if _, err := ParseBytes(tt.data); err == nil || !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseBytes([]byte(`<database xmlns="http://gramps-project.org/xml/1.8.0/"/>`)); !errors.Is(err, ErrNoRecords) {
		t.Errorf("empty database: %v", err)
	}
}

func TestGrampsDates(t *testing.T) {
	val := func(v, typ, quality, cal string) gxDate {
		return gxDate{Val: &gxDateVal{Val: v, Type: typ, Quality: quality, Calendar: cal}}
	}
	rng := func(start, stop string) gxDate { return gxDate{Range: &gxDateRange{Start: start, Stop: stop}} }
	span := func(start, stop string) gxDate { return gxDate{Span: &gxDateRange{Start: start, Stop: stop}} }
	for _, tt := range []struct {
		in   gxDate
		want string
	}{
		{val("1850-03-05", "", "", ""), "5 MAR 1850"},
		{val("1850-03", "", "", ""), "MAR 1850"},
		{val("1850", "", "", ""), "1850"},
		{val("1850-??-05", "", "", ""), "1850"},
		{val("1850", "before", "", ""), "BEF 1850"},
		{val("1850", "after", "", ""), "AFT 1850"},
		{val("1850", "about", "estimated", ""), "ABT 1850"},
		{val("1850", "from", "", ""), "FROM 1850"},
		{val("1850", "to", "", ""), "TO 1850"},
		{val("1850", "", "estimated", ""), "EST 1850"},
		{val("1850", "", "calculated", ""), "CAL 1850"},
		{val("1700-03-05", "", "", "Julian"), "@#DJULIAN@ 5 MAR 1700"},
		{val("5600-07-15", "", "", "Hebrew"), "@#DHEBREW@ 15 ADS 5600"},
		{val("12-13-03", "", "", "French Republican"), "@#DFRENCH R@ 3 COMP 12"},
		{val("1850-03-05", "", "", "Gregorian"), "5 MAR 1850"},
		{val("1300-01-01", "", "", "Persian"), "(1300-01-01 Persian)"},
		{val("????-03-05", "", "", ""), "(????-03-05)"},
		{rng("1850", "1860"), "BET 1850 AND 1860"},
		{rng("", "1860"), "BEF 1860"},
		{rng("1850", ""), "AFT 1850"},
		{span("1835", "1870-06"), "FROM 1835 TO JUN 1870"},
		{span("", "1870"), "TO 1870"},
		{span("1835", ""), "FROM 1835"},
		{gxDate{Str: &gxDateVal{Val: "spring (1841)"}}, "(spring [1841])"},
		{gxDate{}, ""},
	} {
		got := grampsDate(tt.in)
		if got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.in, got, tt.want)
		}
		if d := ParseDate(got); got != "" && d.Modifier == DateInvalid {
			t.Errorf("%q is not a date", got)
		}
	}
}

func TestGrampsCoordinates(t *testing.T) {
	for _, tt := range []struct {
		in, want string
		pos, neg byte
		limit    float64
	}{
		{"53.7997", "N53.7997", 'N', 'S', 90},
		{"-1.5492", "W1.5492", 'E', 'W', 180},
		{"N53.7997", "N53.7997", 'N', 'S', 90},
		{`52°9'30"N`, "N52.158333", 'N', 'S', 90},
		{"4°29'E", "E4.483333", 'E', 'W', 180},
		{"S 33:52:12", "S33.87", 'N', 'S', 90},
		{"91", "", 'N', 'S', 90},
		{"rain", "", 'N', 'S', 90},
		{"52°N", "", 'E', 'W', 180},
	} {
		got, ok := grampsCoordinate(tt.in, tt.pos, tt.neg, tt.limit)
		if tt.want == "" {
			if ok {
				t.Errorf("%q: %q accepted", tt.in, got)
			}
			continue
		}
		v, _ := ParseCoordinate(got, tt.pos, tt.neg, tt.limit)
		w, _ := ParseCoordinate(tt.want, tt.pos, tt.neg, tt.limit)
		if !ok || math.Abs(v-w) > 1e-5 {
			t.Errorf("%q: %q, want %q", tt.in, got, tt.want)
		}
	}
}

// The parts of Gramps that GEDCOM says otherwise.
const grampsDetails = `<?xml version="1.0" encoding="UTF-8"?>
<database xmlns="http://gramps-project.org/xml/1.7.1/">
<header><created date="2024-05-01" version="5.1.6"/></header>
<events>
  <event handle="_bap" change="1" id="E1"><type>Baptism</type><dateval val="1700-03-05" cformat="Julian"/>
    <place hlink="_kirk"/><description>Baptism of Berg, Jan Pieter</description>
    <attribute type="Agency" value="Parish clerk"/><attribute type="Witness" value="Peter Pan"/>
    <attribute type="Weather" value="rain"/><citationref hlink="_cit"/></event>
  <event handle="_wed" change="1" id="E2"><type>Marriage</type><daterange start="1720" stop="1722" quality="estimated"/></event>
  <event handle="_cen" change="1" id="E3"><type>Census</type><datestr val="spring (1841)"/></event>
  <event handle="_hair" change="1" id="E4"><type>Hair colour</type><description>red</description></event>
  <event handle="_bur" change="1" id="E5"><type>Burial</type><dateval val="1750"/><place hlink="_delft"/>
    <description>in the family vault</description></event>
  <event handle="_secret" change="1" id="E6" priv="1"><type>Death</type><dateval val="1760" type="before"/></event>
  <event handle="_job" change="1" id="E7"><type>Occupation</type><description>Printer</description>
    <attribute type="Age" value="30"/></event>
</events>
<people>
  <person handle="_jan" change="1" id="I1"><gender>M</gender>
    <name type="Birth Name"><first>Jan Pieter</first><call>Pieter</call><surname prefix="van der">Berg</surname>
      <suffix>Jr.</suffix><title>Dr.</title><nick>Piet</nick></name>
    <name alt="1" type="Also Known As"><first>Juan</first><surname prefix="de" connector="y">García</surname>
      <surname prim="0">López</surname></name>
    <name alt="1" type="Taufname"><first>Johannes</first></name>
    <eventref hlink="_bap" role="Primary"/>
    <eventref hlink="_hair" role="Primary"/>
    <eventref hlink="_bur" role="Primary"/>
    <eventref hlink="_secret" role="Primary"/>
    <eventref hlink="_cen" role="Primary" priv="1"/>
    <eventref hlink="_job" role="Primary"/>
    <objref hlink="_img"/>
    <address><dateval val="1730"/><street>Kerkstraat 1</street><city>Leiden</city><country>Nederland</country></address>
    <attribute type="Caste" value="Burgher"/><attribute type="Shoe size" value="44"/>
    <childof hlink="_fam1"/>
    <personref hlink="_piet" rel="Godfather"/>
  </person>
  <person handle="_piet" change="1" id="I2"><gender>M</gender><name type="Birth Name"><first>Piet</first><surname>Smit</surname></name>
    <eventref hlink="_bap" role="Godparent"/>
    <eventref hlink="_wed" role="Witness"/>
  </person>
  <person handle="_vader" change="1" id="I3"><gender>M</gender><name type="Birth Name"><first>Klaas</first><surname>Berg</surname></name>
    <eventref hlink="_bap" role="Father"/>
    <parentin hlink="_fam1"/>
  </person>
  <person handle="_moeder" change="1" id="I3" priv="1"><gender>F</gender><name type="Birth Name"><first>Anna</first></name>
    <parentin hlink="_fam1"/>
  </person>
  <person handle="_sam" change="1" id="I9"><gender>X</gender><name type="Birth Name"><first>Sam</first></name>
    <eventref hlink="_missing" role="Primary"/><childof hlink="_nofam"/>
  </person>
</people>
<families>
  <family handle="_fam1" change="1" id="F1"><rel type="Civil Union"/><father hlink="_vader"/><mother hlink="_moeder"/>
    <childref hlink="_jan" mrel="Adopted"/></family>
</families>
<citations>
  <citation handle="_cit" change="1" id="C1"><dateval val="1999"/><page>p. 7</page><confidence>2</confidence>
    <noteref hlink="_transcript"/><sourceref hlink="_src"/></citation>
</citations>
<sources>
  <source handle="_src" change="1" id="S1"><stitle>Doopboek</stitle><reporef hlink="_repo" callno="DTB 12"/></source>
</sources>
<places>
  <placeobj handle="_kirk" change="1" id="P1" type="Church"><pname value="Pieterskerk"/><pname value="St Peter's" lang="en"/>
    <coord long="4°29'E" lat="52°9'30&quot;N"/><placeref hlink="_leiden"><dateval val="1600" type="after"/></placeref></placeobj>
  <placeobj handle="_leiden" change="1" id="P2" type="City"><pname value="Leiden"/><coord long="garbage" lat="1"/></placeobj>
  <placeobj handle="_delft" change="1" id="P3" type="City"><ptitle>Delft, Holland, Nederland</ptitle><pname value="Delft"/></placeobj>
</places>
<objects>
  <object handle="_img" change="1" id="O1"><file src="img/jan.jpg" mime="image/jpeg" description="Portrait"/></object>
</objects>
<repositories>
  <repository handle="_repo" change="1" id="R1"><rname>Erfgoed Leiden</rname><type>Archive</type></repository>
</repositories>
<notes>
  <note handle="_transcript" change="1" id="N1" type="Source text"><text>Jan, zoon van Klaas</text></note>
</notes>
</database>
`

func TestGrampsDetails(t *testing.T) {
	doc, err := ParseString(grampsDetails)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Format != "Gramps XML 1.7.1" || doc.SourceSoftware() != "Gramps 5.1.6" {
		t.Errorf("format %q, program %q", doc.Format, doc.SourceSoftware())
	}
	event := func(ind *Individual, label string) *Event {
		t.Helper()
		for _, e := range ind.Events {
			if e.Label() == label {
				return e
			}
		}
		t.Fatalf("%s has no %s among %v", ind.ID, label, ind.Events)
		return nil
	}

	// Names: the title, the call name and the nickname, a surname prefix,
	// several surnames, the types.
	jan := doc.Individual("I1")
	names := jan.Names
	if len(names) != 3 || names[0].String() != "Dr. Jan Pieter van der Berg Jr." || names[0].SortSurname() != "Berg" ||
		names[0].CallName != "Pieter" || names[0].Nickname != "Piet" || names[0].Type != "birth" ||
		names[1].String() != "Juan de García y López" || names[1].Type != "aka" || names[2].Type != "Taufname" {
		t.Errorf("names %+v", names)
	}

	// A shared baptism: Jan's, with his godparent associated and his
	// father, whose relation the family already says, left out.
	bap := event(jan, "Baptism")
	if bap.Date.String() != "5 Mar 1700 (Julian)" || bap.Place.String() != "Pieterskerk, Leiden" || bap.Detail() != "" {
		t.Errorf("baptism: %q at %q, %q", bap.Date.String(), bap.Place.String(), bap.Detail())
	}
	if !bap.Place.HasCoords || math.Abs(bap.Place.Lat-52.158333) > 1e-5 || math.Abs(bap.Place.Lon-4.483333) > 1e-5 {
		t.Errorf("coordinates %v %v", bap.Place.Lat, bap.Place.Lon)
	}
	loc := bap.Place.Location
	if loc == nil || len(loc.Names) != 2 || loc.Names[1].Lang != "en" || len(loc.Parents) != 1 ||
		loc.Parents[0].Location.Name() != "Leiden" || loc.Parents[0].Date.String() != "after 1600" {
		t.Errorf("place record %+v", loc)
	}
	if fmt.Sprint(bap.Facts()) != "[{agency Parish clerk} {witnesses Peter Pan}]" || fmt.Sprint(bap.Notes) != "[Weather: rain]" {
		t.Errorf("facts %v, notes %v", bap.Facts(), bap.Notes)
	}
	var assoc []string
	for _, a := range doc.Associations {
		assoc = append(assoc, fmt.Sprintf("%s→%s %s %v", a.From.ID, a.To.ID, a.Relation, a.Event != nil))
	}
	if fmt.Sprint(assoc) != "[I1→I2 Godfather false I1→I2 Godparent true]" {
		t.Errorf("associations %v", assoc)
	}
	cits := jan.Citations()
	if len(cits) != 1 || cits[0].Text != "Doopboek" || cits[0].Page != "p. 7" || cits[0].Quote != "Jan, zoon van Klaas" {
		t.Errorf("citations %+v", cits)
	}
	if src := doc.Record("S1"); src.Path("REPO", "CALN").valueOrEmpty() != "DTB 12" || doc.Record("R1").Val("NAME") != "Erfgoed Leiden" {
		t.Errorf("source %v", src)
	}

	// Other events, attributes and the address.
	for _, tt := range []struct{ label, detail, date, place string }{
		{"Hair colour", "red", "", ""},
		{"Burial", "in the family vault", "1750", "Delft, Holland, Nederland"},
		{"Death", "", "before 1760", ""},
		{"Census", "", "spring [1841]", ""},
		{"Occupation", "Printer", "", ""},
		{"Residence", "", "1730", ""},
		{"Caste", "Burgher", "", ""},
		{"Shoe size", "44", "", ""},
	} {
		e := event(jan, tt.label)
		if e.Detail() != tt.detail || e.Date.String() != tt.date || e.Place.String() != tt.place {
			t.Errorf("%s: %q, %q, %q", tt.label, e.Detail(), e.Date.String(), e.Place.String())
		}
	}
	if e := event(jan, "Occupation"); e.Age != "30" {
		t.Errorf("age %q", e.Age)
	}
	if e := event(jan, "Residence"); e.Address != "Kerkstraat 1, Leiden, Nederland" {
		t.Errorf("address %q", e.Address)
	}
	if doc.Record("O1").Path("FILE", "TITL").valueOrEmpty() != "Portrait" || jan.Node.Val("OBJE") != "@O1@" {
		t.Error("media")
	}

	// A witness of a marriage of people who are not in the file has it as
	// an event of another kind; the godparent no baptism of their own.
	piet := doc.Individual("I2")
	if len(piet.Events) != 1 || piet.Events[0].Label() != "Marriage (witness)" || piet.Events[0].Date.String() != "between 1720 and 1722" {
		t.Errorf("Piet's events %v", piet.Events)
	}

	// Adopted by the mother only; the mother's ID is taken, so she is known
	// by her handle; a civil union.
	links := jan.FamiliesAsChild()
	f := doc.Family("F1")
	if len(links) != 1 || links[0].Of(f.Husband) != PedigreeBirth || links[0].Of(f.Wife) != PedigreeAdopted {
		t.Errorf("links %+v", links)
	}
	if f.Wife == nil || f.Wife.ID != "Hmoeder" || f.Node.Val("_STAT") != "Civil Union" {
		t.Errorf("family %v", f.Node)
	}
	if sam := doc.Individual("I9"); sam.Sex != SexIntersex {
		t.Errorf("Sam is %s", sam.Sex)
	}

	// What is private is withheld.
	if e := event(jan, "Death"); e.Restriction != "privacy" || event(jan, "Census").Restriction != "privacy" {
		t.Error("private events are not marked")
	}
	red := doc.Redacted()
	for _, e := range red.Individual("I1").Events {
		if e.Label() == "Death" || e.Label() == "Census" {
			t.Errorf("%s not withheld", e.Label())
		}
	}
	if red.Individual("Hmoeder").Node.First("RESN") == nil || red.Redactions == 0 {
		t.Error("the private person is not restricted")
	}

	// What is missing is reported.
	var warnings []string
	for _, w := range doc.Warnings {
		warnings = append(warnings, w.String())
	}
	for _, want := range []string{
		"person I9 refers to a missing event (_missing)",
		"person I9 refers to a missing family (_nofam)",
		`place P2: coordinates "1", "garbage" cannot be read`,
	} {
		if !slices.Contains(warnings, want) {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}
