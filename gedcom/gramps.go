package gedcom

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Gramps XML (.gramps), the native exchange format of the Gramps program,
// is read by turning it into the GEDCOM records it would be written as, so
// that everything built on the records works for it alike. Most of it maps
// directly: people with their names, families with the relation of each
// child to each parent (CHIL._FREL/_MREL), places as GEDCOM-L place records
// (_LOC) with their dated names and superior places, sources, citations,
// notes, media and private flags (RESN privacy). Gramps shares an event
// among the people it involves, each with a role: the principal people and
// the family get a copy each, and the others, such as witnesses and
// godparents, are associated with those copies (ASSO with the role).
//
// A .gramps file is usually gzip-compressed; a Gramps package (.gpkg) is a
// gzip-compressed tar archive with the media and data.gramps.

// grampsXML reports whether data is Gramps XML.
func grampsXML(data []byte) bool {
	head := data[:min(len(data), 4096)]
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(head, []byte("<")) && bytes.Contains(head, []byte("<database")) &&
		bytes.Contains(head, []byte("gramps-project.org"))
}

// unpack returns the data within gzip compression and a tar archive (a
// Gramps package), as far as there are any.
func unpack(data []byte) ([]byte, error) {
	for range 3 {
		switch {
		case len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b:
			r, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			if data, err = io.ReadAll(r); err != nil {
				return nil, fmt.Errorf("gedcom: gzip: %w", err)
			}
		case len(data) > 262 && string(data[257:262]) == "ustar":
			inner, err := grampsInTar(data)
			if err != nil {
				return nil, err
			}
			data = inner
		default:
			return data, nil
		}
	}
	return data, nil
}

// grampsInTar returns data.gramps, or else another .gramps file, from a
// Gramps package.
func grampsInTar(data []byte) ([]byte, error) {
	tr := tar.NewReader(bytes.NewReader(data))
	var found []byte
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("gedcom: Gramps package: %w", err)
		}
		if name := path.Base(h.Name); name == "data.gramps" || found == nil && path.Ext(name) == ".gramps" {
			if found, err = io.ReadAll(tr); err != nil {
				return nil, fmt.Errorf("gedcom: Gramps package: %w", err)
			}
			if name == "data.gramps" {
				break
			}
		}
	}
	if found == nil {
		return nil, errors.New("gedcom: Gramps package without data.gramps")
	}
	return found, nil
}

// The parts of Gramps XML that are read. Element names are matched in any
// namespace, as the namespace carries the version.

type gxRef struct {
	Hlink string `xml:"hlink,attr"`
}

type gxDate struct {
	Val   *gxDateVal   `xml:"dateval"`
	Range *gxDateRange `xml:"daterange"`
	Span  *gxDateRange `xml:"datespan"`
	Str   *gxDateVal   `xml:"datestr"`
}

type gxDateVal struct {
	Val      string `xml:"val,attr"`
	Type     string `xml:"type,attr"`
	Quality  string `xml:"quality,attr"`
	Calendar string `xml:"cformat,attr"`
}

type gxDateRange struct {
	Start    string `xml:"start,attr"`
	Stop     string `xml:"stop,attr"`
	Quality  string `xml:"quality,attr"`
	Calendar string `xml:"cformat,attr"`
}

type gxAttribute struct {
	Priv      string  `xml:"priv,attr"`
	Type      string  `xml:"type,attr"`
	Value     string  `xml:"value,attr"`
	Notes     []gxRef `xml:"noteref"`
	Citations []gxRef `xml:"citationref"`
}

type gxSurname struct {
	Prefix    string `xml:"prefix,attr"`
	Prim      string `xml:"prim,attr"`
	Connector string `xml:"connector,attr"`
	Value     string `xml:",chardata"`
}

type gxName struct {
	Alt      string      `xml:"alt,attr"`
	Type     string      `xml:"type,attr"`
	Priv     string      `xml:"priv,attr"`
	First    string      `xml:"first"`
	Call     string      `xml:"call"`
	Surnames []gxSurname `xml:"surname"`
	Suffix   string      `xml:"suffix"`
	Title    string      `xml:"title"`
	Nick     string      `xml:"nick"`
	gxDate
	Notes     []gxRef `xml:"noteref"`
	Citations []gxRef `xml:"citationref"`
}

type gxEventRef struct {
	Hlink      string        `xml:"hlink,attr"`
	Priv       string        `xml:"priv,attr"`
	Role       string        `xml:"role,attr"`
	Attributes []gxAttribute `xml:"attribute"`
	Notes      []gxRef       `xml:"noteref"`
	Citations  []gxRef       `xml:"citationref"`
}

type gxAddress struct {
	Priv string `xml:"priv,attr"`
	gxDate
	Street    string  `xml:"street"`
	Locality  string  `xml:"locality"`
	City      string  `xml:"city"`
	County    string  `xml:"county"`
	State     string  `xml:"state"`
	Country   string  `xml:"country"`
	Postal    string  `xml:"postal"`
	Phone     string  `xml:"phone"`
	Notes     []gxRef `xml:"noteref"`
	Citations []gxRef `xml:"citationref"`
}

type gxLDS struct {
	Priv string `xml:"priv,attr"`
	Type string `xml:"type,attr"`
	gxDate
	Temple struct {
		Val string `xml:"val,attr"`
	} `xml:"temple"`
	Place     *gxRef  `xml:"place"`
	Notes     []gxRef `xml:"noteref"`
	Citations []gxRef `xml:"citationref"`
}

type gxPersonRef struct {
	Hlink     string  `xml:"hlink,attr"`
	Priv      string  `xml:"priv,attr"`
	Rel       string  `xml:"rel,attr"`
	Notes     []gxRef `xml:"noteref"`
	Citations []gxRef `xml:"citationref"`
}

type gxPrimary struct {
	ID     string `xml:"id,attr"`
	Handle string `xml:"handle,attr"`
	Priv   string `xml:"priv,attr"`
	Change string `xml:"change,attr"`
}

type gxPerson struct {
	gxPrimary
	Gender     string        `xml:"gender"`
	Names      []gxName      `xml:"name"`
	EventRefs  []gxEventRef  `xml:"eventref"`
	LDS        []gxLDS       `xml:"lds_ord"`
	Objects    []gxRef       `xml:"objref"`
	Addresses  []gxAddress   `xml:"address"`
	Attributes []gxAttribute `xml:"attribute"`
	ChildOf    []gxRef       `xml:"childof"`
	ParentIn   []gxRef       `xml:"parentin"`
	PersonRefs []gxPersonRef `xml:"personref"`
	Notes      []gxRef       `xml:"noteref"`
	Citations  []gxRef       `xml:"citationref"`
}

type gxChildRef struct {
	Hlink     string  `xml:"hlink,attr"`
	Priv      string  `xml:"priv,attr"`
	Mrel      string  `xml:"mrel,attr"`
	Frel      string  `xml:"frel,attr"`
	Notes     []gxRef `xml:"noteref"`
	Citations []gxRef `xml:"citationref"`
}

type gxFamily struct {
	gxPrimary
	Rel struct {
		Type string `xml:"type,attr"`
	} `xml:"rel"`
	Father     *gxRef        `xml:"father"`
	Mother     *gxRef        `xml:"mother"`
	EventRefs  []gxEventRef  `xml:"eventref"`
	LDS        []gxLDS       `xml:"lds_ord"`
	Objects    []gxRef       `xml:"objref"`
	Children   []gxChildRef  `xml:"childref"`
	Attributes []gxAttribute `xml:"attribute"`
	Notes      []gxRef       `xml:"noteref"`
	Citations  []gxRef       `xml:"citationref"`
}

type gxEvent struct {
	gxPrimary
	Type string `xml:"type"`
	gxDate
	Place       *gxRef        `xml:"place"`
	Cause       string        `xml:"cause"`
	Description string        `xml:"description"`
	Attributes  []gxAttribute `xml:"attribute"`
	Notes       []gxRef       `xml:"noteref"`
	Citations   []gxRef       `xml:"citationref"`
	Objects     []gxRef       `xml:"objref"`
}

type gxPlaceName struct {
	Value string `xml:"value,attr"`
	Lang  string `xml:"lang,attr"`
	gxDate
}

type gxPlaceRef struct {
	Hlink string `xml:"hlink,attr"`
	gxDate
}

type gxPlace struct {
	gxPrimary
	Type  string        `xml:"type,attr"`
	Title string        `xml:"ptitle"`
	Names []gxPlaceName `xml:"pname"`
	Coord *struct {
		Long string `xml:"long,attr"`
		Lat  string `xml:"lat,attr"`
	} `xml:"coord"`
	Parents   []gxPlaceRef `xml:"placeref"`
	Notes     []gxRef      `xml:"noteref"`
	Citations []gxRef      `xml:"citationref"`
}

type gxCitation struct {
	gxPrimary
	gxDate
	Page   string  `xml:"page"`
	Notes  []gxRef `xml:"noteref"`
	Source gxRef   `xml:"sourceref"`
}

type gxSource struct {
	gxPrimary
	Title       string  `xml:"stitle"`
	Author      string  `xml:"sauthor"`
	Publication string  `xml:"spubinfo"`
	Abbrev      string  `xml:"sabbrev"`
	Notes       []gxRef `xml:"noteref"`
	Repos       []struct {
		Hlink  string `xml:"hlink,attr"`
		CallNo string `xml:"callno,attr"`
	} `xml:"reporef"`
}

type gxRepository struct {
	gxPrimary
	Name  string  `xml:"rname"`
	Notes []gxRef `xml:"noteref"`
}

type gxNote struct {
	gxPrimary
	Type string `xml:"type,attr"`
	Text string `xml:"text"`
}

type gxObject struct {
	gxPrimary
	File struct {
		Src         string `xml:"src,attr"`
		Mime        string `xml:"mime,attr"`
		Description string `xml:"description,attr"`
	} `xml:"file"`
}

type gxDatabase struct {
	XMLName xml.Name
	Header  struct {
		Created struct {
			Date    string `xml:"date,attr"`
			Version string `xml:"version,attr"`
		} `xml:"created"`
	} `xml:"header"`
	Events       []gxEvent      `xml:"events>event"`
	People       []gxPerson     `xml:"people>person"`
	Families     []gxFamily     `xml:"families>family"`
	Citations    []gxCitation   `xml:"citations>citation"`
	Sources      []gxSource     `xml:"sources>source"`
	Places       []gxPlace      `xml:"places>placeobj"`
	Objects      []gxObject     `xml:"objects>object"`
	Repositories []gxRepository `xml:"repositories>repository"`
	Notes        []gxNote       `xml:"notes>note"`
}

// grampsReader turns a Gramps database into GEDCOM records.
type grampsReader struct {
	db       *gxDatabase
	records  []*Node
	warnings []Warning

	xrefs     map[string]string // handle → "@ID@"
	used      map[string]bool   // IDs given out
	events    map[string]*gxEvent
	places    map[string]*gxPlace
	citations map[string]*gxCitation
	notes     map[string]*gxNote
	people    map[string]*gxPerson
	families  map[string]*gxFamily
	// refs are the people and families that refer to each event.
	refs map[string][]eventRef
}

// eventRef is a reference to an event by a person (or a family).
type eventRef struct {
	person *gxPerson
	family *gxFamily
	ref    gxEventRef
}

// parseGramps reads Gramps XML.
func parseGramps(data []byte) (*Document, error) {
	var db gxDatabase
	if err := xml.Unmarshal(data, &db); err != nil {
		return nil, fmt.Errorf("gedcom: Gramps XML: %w", err)
	}
	g := &grampsReader{db: &db, xrefs: map[string]string{}, used: map[string]bool{},
		events: map[string]*gxEvent{}, places: map[string]*gxPlace{}, citations: map[string]*gxCitation{},
		notes: map[string]*gxNote{}, people: map[string]*gxPerson{}, families: map[string]*gxFamily{},
		refs: map[string][]eventRef{}}
	g.index()
	g.header()
	for i := range db.People {
		g.person(&db.People[i])
	}
	for i := range db.Families {
		g.family(&db.Families[i])
	}
	for i := range db.Places {
		g.place(&db.Places[i])
	}
	for i := range db.Sources {
		g.source(&db.Sources[i])
	}
	for _, r := range db.Repositories {
		rec := g.record("REPO", r.gxPrimary, "")
		rec.addIf("NAME", r.Name)
		g.noteRefs(rec, r.Notes)
	}
	for _, o := range db.Objects {
		rec := g.record("OBJE", o.gxPrimary, "")
		if file := rec.addIf("FILE", o.File.Src); file != nil {
			file.addIf("FORM", o.File.Mime)
			file.addIf("TITL", o.File.Description)
		}
	}
	for _, n := range db.Notes {
		g.record("NOTE", n.gxPrimary, strings.TrimSpace(n.Text))
	}
	if len(g.records) <= 1 {
		return nil, ErrNoRecords
	}
	doc := newDocument(g.records, g.warnings)
	doc.Encoding = EncodingUTF8
	doc.Format = "Gramps XML"
	if v := path.Base(strings.TrimSuffix(db.XMLName.Space, "/")); strings.Count(v, ".") == 2 {
		doc.Format += " " + v
	}
	return doc, nil
}

func (g *grampsReader) warn(format string, args ...any) {
	g.warnings = append(g.warnings, Warning{Msg: fmt.Sprintf(format, args...)})
}

// index gives every object an identifier and collects who refers to each
// event.
func (g *grampsReader) index() {
	db := g.db
	ids := func(p gxPrimary) { g.xref(p) }
	for i := range db.People {
		p := &db.People[i]
		ids(p.gxPrimary)
		g.people[p.Handle] = p
		for _, r := range p.EventRefs {
			g.refs[r.Hlink] = append(g.refs[r.Hlink], eventRef{person: p, ref: r})
		}
	}
	for i := range db.Families {
		f := &db.Families[i]
		ids(f.gxPrimary)
		g.families[f.Handle] = f
		for _, r := range f.EventRefs {
			g.refs[r.Hlink] = append(g.refs[r.Hlink], eventRef{family: f, ref: r})
		}
	}
	for i := range db.Events {
		g.events[db.Events[i].Handle] = &db.Events[i]
	}
	for i := range db.Places {
		ids(db.Places[i].gxPrimary)
		g.places[db.Places[i].Handle] = &db.Places[i]
	}
	for i := range db.Citations {
		g.citations[db.Citations[i].Handle] = &db.Citations[i]
	}
	for _, s := range db.Sources {
		ids(s.gxPrimary)
	}
	for _, r := range db.Repositories {
		ids(r.gxPrimary)
	}
	for _, o := range db.Objects {
		ids(o.gxPrimary)
	}
	for i := range db.Notes {
		ids(db.Notes[i].gxPrimary)
		g.notes[db.Notes[i].Handle] = &db.Notes[i]
	}
}

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9_\-.]`)

// xref returns the cross-reference identifier of an object: its Gramps ID,
// or its handle if that is missing or taken.
func (g *grampsReader) xref(p gxPrimary) string {
	if x, ok := g.xrefs[p.Handle]; ok {
		return x
	}
	id := unsafeID.ReplaceAllString(strings.TrimSpace(p.ID), "_")
	if id == "" || g.used[id] {
		id = "H" + unsafeID.ReplaceAllString(strings.TrimLeft(p.Handle, "_"), "_")
		for base, n := id, 2; g.used[id]; n++ {
			id = base + "_" + strconv.Itoa(n)
		}
	}
	g.used[id] = true
	g.xrefs[p.Handle] = "@" + id + "@"
	return g.xrefs[p.Handle]
}

// pointer returns the identifier an object of kind is referred to by, or
// "" with a warning if there is no such object.
func (g *grampsReader) pointer(handle, kind, from string) string {
	if x, ok := g.xrefs[handle]; ok {
		return x
	}
	g.warn("%s refers to a missing %s (%s)", from, kind, handle)
	return ""
}

// record starts a record of an object.
func (g *grampsReader) record(tag string, p gxPrimary, value string) *Node {
	n := &Node{Xref: g.xref(p), Tag: tag, Value: value}
	g.records = append(g.records, n)
	if p.Priv == "1" {
		n.add("RESN", "privacy")
	}
	return n
}

// changed adds when a record was last changed, from Gramps's Unix time.
func changedAt(n *Node, change string) {
	secs, err := strconv.ParseInt(change, 10, 64)
	if err != nil || secs <= 0 {
		return
	}
	t := time.Unix(secs, 0).UTC()
	d := n.add("CHAN", "").add("DATE", strings.ToUpper(t.Format("2 Jan 2006")))
	d.add("TIME", t.Format("15:04:05"))
}

func (n *Node) add(tag, value string) *Node {
	c := &Node{Level: n.Level + 1, Tag: tag, Value: value, Parent: n}
	n.Children = append(n.Children, c)
	return c
}

// addIf adds a child with a value, unless the value is empty.
func (n *Node) addIf(tag, value string) *Node {
	if value = strings.TrimSpace(value); value == "" {
		return nil
	}
	return n.add(tag, value)
}

func (g *grampsReader) header() {
	h := &Node{Tag: "HEAD"}
	sour := h.add("SOUR", "Gramps")
	sour.add("NAME", strings.TrimSpace("Gramps "+g.db.Header.Created.Version))
	if d := grampsDate(gxDate{Val: &gxDateVal{Val: g.db.Header.Created.Date}}); d != "" {
		h.add("DATE", d)
	}
	h.add("CHAR", "UTF-8")
	g.records = append(g.records, h)
}

// owner names the record a structure belongs to, for warnings: "person
// I3".
func owner(n *Node) string {
	for n.Parent != nil {
		n = n.Parent
	}
	kind := map[string]string{"INDI": "person", "FAM": "family", "SOUR": "source", "REPO": "repository",
		"_LOC": "place", "OBJE": "media object", "NOTE": "note"}[n.Tag]
	return strings.TrimSpace(kind + " " + StripXref(n.Xref))
}

// noteRefs adds the notes referred to.
func (g *grampsReader) noteRefs(n *Node, refs []gxRef) {
	for _, r := range refs {
		if x := g.pointer(r.Hlink, "note", owner(n)); x != "" {
			n.add("NOTE", x)
		}
	}
}

// citationRefs adds the citations referred to as source citations, with
// the page, date, notes and a transcript ("Source text" notes) as the
// citation's text.
func (g *grampsReader) citationRefs(n *Node, refs []gxRef) {
	for _, r := range refs {
		c := g.citations[r.Hlink]
		if c == nil {
			g.warn("%s refers to a missing citation (%s)", owner(n), r.Hlink)
			continue
		}
		src := g.pointer(c.Source.Hlink, "source", "a citation of "+owner(n))
		if src == "" {
			continue
		}
		s := n.add("SOUR", src)
		s.addIf("PAGE", c.Page)
		var data *Node
		if d := grampsDate(c.gxDate); d != "" {
			data = s.add("DATA", "")
			data.add("DATE", d)
		}
		for _, ref := range c.Notes {
			note := g.notes[ref.Hlink]
			switch {
			case note == nil:
				g.warn("a citation of %s refers to a missing note (%s)", owner(n), ref.Hlink)
			case strings.EqualFold(note.Type, "Source text") || strings.EqualFold(note.Type, "Transcript"):
				if data == nil {
					data = s.add("DATA", "")
				}
				data.addIf("TEXT", note.Text)
			default:
				s.add("NOTE", g.xrefs[ref.Hlink])
			}
		}
		if c.Priv == "1" {
			s.add("RESN", "privacy")
		}
	}
}

func private(n *Node, priv string) {
	if priv == "1" {
		n.add("RESN", "privacy")
	}
}

// person writes an INDI record.
func (g *grampsReader) person(p *gxPerson) {
	rec := g.record("INDI", p.gxPrimary, "")
	for _, name := range p.Names {
		g.name(rec, name)
	}
	if sex := strings.TrimSpace(p.Gender); sex != "" {
		rec.add("SEX", sex)
	}
	for _, r := range p.EventRefs {
		g.eventCopy(rec, r, p, nil)
	}
	for _, a := range p.Addresses {
		g.address(rec, a)
	}
	for _, a := range p.Attributes {
		g.attribute(rec, a)
	}
	for _, l := range p.LDS {
		g.lds(rec, l)
	}
	for _, r := range p.ChildOf {
		f := g.families[r.Hlink]
		x := g.pointer(r.Hlink, "family", owner(rec))
		if x == "" || f == nil {
			continue
		}
		famc := rec.add("FAMC", x)
		for _, c := range f.Children {
			if c.Hlink == p.Handle && strings.EqualFold(c.Frel, c.Mrel) && !childBirth(c.Frel) {
				famc.add("PEDI", pedigreeWord(c.Frel))
			}
		}
	}
	for _, r := range p.ParentIn {
		if x := g.pointer(r.Hlink, "family", owner(rec)); x != "" {
			rec.add("FAMS", x)
		}
	}
	for _, r := range p.PersonRefs {
		if x := g.pointer(r.Hlink, "person", owner(rec)); x != "" {
			a := rec.add("ASSO", x)
			a.addIf("RELA", r.Rel)
			g.noteRefs(a, r.Notes)
			g.citationRefs(a, r.Citations)
			private(a, r.Priv)
		}
	}
	g.objects(rec, p.Objects)
	g.noteRefs(rec, p.Notes)
	g.citationRefs(rec, p.Citations)
	changedAt(rec, p.Change)
}

// name writes a NAME structure: the surnames joined, the title as NPFX,
// the call name as _RUFNAME.
func (g *grampsReader) name(rec *Node, n gxName) {
	surname, prefix := grampsSurname(n.Surnames)
	value := strings.TrimSpace(n.First)
	if surname != "" {
		value += " /" + surname + "/"
	}
	value = strings.TrimSpace(value + " " + strings.TrimSpace(n.Suffix))
	if value == "" {
		return
	}
	nn := rec.add("NAME", value)
	switch t := strings.TrimSpace(n.Type); t {
	case "", "Unknown":
	case "Birth Name":
		nn.add("TYPE", "birth")
	case "Married Name":
		nn.add("TYPE", "married")
	case "Also Known As":
		nn.add("TYPE", "aka")
	default:
		nn.add("TYPE", t)
	}
	nn.addIf("NPFX", n.Title)
	nn.addIf("SPFX", prefix)
	nn.addIf("NICK", n.Nick)
	nn.addIf("_RUFNAME", n.Call)
	g.noteRefs(nn, n.Notes)
	g.citationRefs(nn, n.Citations)
	private(nn, n.Priv)
}

// grampsSurname joins the surnames of a name, each with its prefix and
// joined to the next by its connector ("García y López"). The prefix is
// returned on its own if there is a single surname, to be written as SPFX.
func grampsSurname(ss []gxSurname) (surname, prefix string) {
	var b strings.Builder
	for i, s := range ss {
		part := strings.TrimSpace(strings.TrimSpace(s.Prefix) + " " + strings.TrimSpace(s.Value))
		if part == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
			if c := strings.TrimSpace(ss[i-1].Connector); c != "" {
				b.WriteString(c + " ")
			}
		}
		b.WriteString(part)
	}
	if len(ss) == 1 && strings.TrimSpace(ss[0].Value) != "" {
		prefix = strings.TrimSpace(ss[0].Prefix)
	}
	return b.String(), prefix
}

// childBirth reports whether a child's relation to a parent is by birth,
// as it is when Gramps leaves it out.
func childBirth(rel string) bool { return rel == "" || strings.EqualFold(rel, "Birth") }

// pedigreeWord turns a Gramps child relation into a PEDI value.
func pedigreeWord(rel string) string {
	switch strings.ToLower(rel) {
	case "adopted":
		return "adopted"
	case "foster":
		return "foster"
	case "stepchild":
		return "step"
	case "unknown":
		return "unknown"
	}
	return rel
}

// family writes a FAM record.
func (g *grampsReader) family(f *gxFamily) {
	rec := g.record("FAM", f.gxPrimary, "")
	from := owner(rec)
	if f.Father != nil {
		if x := g.pointer(f.Father.Hlink, "person", from); x != "" {
			rec.add("HUSB", x)
		}
	}
	if f.Mother != nil {
		if x := g.pointer(f.Mother.Hlink, "person", from); x != "" {
			rec.add("WIFE", x)
		}
	}
	switch t := strings.TrimSpace(f.Rel.Type); t {
	case "", "Married", "Unknown":
	default:
		rec.add("_STAT", t)
	}
	for _, r := range f.EventRefs {
		g.eventCopy(rec, r, nil, f)
	}
	for _, c := range f.Children {
		x := g.pointer(c.Hlink, "person", from)
		if x == "" {
			continue
		}
		chil := rec.add("CHIL", x)
		if !childBirth(c.Frel) || !childBirth(c.Mrel) {
			chil.add("_FREL", firstOf(c.Frel, "Birth"))
			chil.add("_MREL", firstOf(c.Mrel, "Birth"))
		}
		g.noteRefs(chil, c.Notes)
		g.citationRefs(chil, c.Citations)
		private(chil, c.Priv)
	}
	for _, a := range f.Attributes {
		g.attribute(rec, a)
	}
	for _, l := range f.LDS {
		g.lds(rec, l)
	}
	g.objects(rec, f.Objects)
	g.noteRefs(rec, f.Notes)
	g.citationRefs(rec, f.Citations)
	changedAt(rec, f.Change)
}

func firstOf(s, otherwise string) string {
	if strings.TrimSpace(s) == "" {
		return otherwise
	}
	return s
}

func (g *grampsReader) objects(rec *Node, refs []gxRef) {
	for _, r := range refs {
		if x := g.pointer(r.Hlink, "media object", owner(rec)); x != "" {
			rec.add("OBJE", x)
		}
	}
}

// grampsEventTags maps Gramps's event types to GEDCOM tags. Other types,
// and custom ones, become EVEN with the type.
var grampsEventTags = map[string]string{
	"Marriage": "MARR", "Marriage Settlement": "MARS", "Marriage License": "MARL", "Marriage Contract": "MARC",
	"Marriage Banns": "MARB", "Engagement": "ENGA", "Divorce": "DIV", "Divorce Filing": "DIVF", "Annulment": "ANUL",
	"Adopted": "ADOP", "Birth": "BIRT", "Death": "DEAT", "Adult Christening": "CHRA", "Baptism": "BAPM",
	"Bar Mitzvah": "BARM", "Bas Mitzvah": "BASM", "Blessing": "BLES", "Burial": "BURI", "Census": "CENS",
	"Christening": "CHR", "Confirmation": "CONF", "Cremation": "CREM", "Degree": "_DEG", "Education": "EDUC",
	"Elected": "_ELEC", "Emigration": "EMIG", "First Communion": "FCOM", "Immigration": "IMMI", "Graduation": "GRAD",
	"Medical Information": "_MDCL", "Military Service": "_MILT", "Naturalization": "NATU", "Nobility Title": "TITL",
	"Number of Marriages": "NMR", "Occupation": "OCCU", "Ordination": "ORDN", "Probate": "PROB", "Property": "PROP",
	"Religion": "RELI", "Residence": "RESI", "Retirement": "RETI", "Will": "WILL",
}

// grampsAttributeTags maps Gramps's attribute types to GEDCOM attributes of
// people and families; others become FACT with the type.
var grampsAttributeTags = map[string]string{
	"Caste": "CAST", "Description": "DSCR", "Identification Number": "IDNO", "National Origin": "NATI",
	"Number of Children": "NCHI", "Social Security Number": "SSN", "Occupation": "OCCU",
}

// eventCopy writes the copy of an event that a person or a family refers
// to, if they are among its principals; the others are associated with
// the principals' copies.
func (g *grampsReader) eventCopy(rec *Node, r gxEventRef, p *gxPerson, f *gxFamily) {
	e := g.events[r.Hlink]
	if e == nil {
		g.warn("%s refers to a missing event (%s)", owner(rec), r.Hlink)
		return
	}
	principal := f != nil || isPrincipal(r.Role)
	if !principal && g.hasPrincipal(e.Handle) {
		return // associated with the principals' copies
	}
	typ := strings.TrimSpace(e.Type)
	tag, ok := grampsEventTags[typ]
	if !ok || !principal {
		// Someone who only took part, such as a godparent, gets the event
		// as one of another kind: their own baptism it is not.
		tag = "EVEN"
	}
	desc := strings.TrimSpace(e.Description)
	if strings.HasPrefix(strings.ToLower(desc), strings.ToLower(typ)+" of ") {
		desc = "" // generated by Gramps: "Birth of Smith, John"
	}
	value := ""
	switch {
	case tag == "EVEN":
		value = desc
	case eventTags[tag].class == ClassAttribute:
		value, desc = desc, ""
	}
	n := rec.add(tag, value)
	switch {
	case tag == "EVEN":
		if !principal && r.Role != "" && r.Role != "Unknown" {
			typ += " (" + strings.ToLower(r.Role) + ")"
		}
		n.addIf("TYPE", typ)
	case desc != "":
		n.add("TYPE", desc)
	}
	if d := grampsDate(e.gxDate); d != "" {
		n.add("DATE", d)
	}
	if e.Place != nil {
		g.placeRef(n, e.Place.Hlink, "event "+e.ID)
	}
	n.addIf("CAUS", e.Cause)
	for _, a := range append(append([]gxAttribute(nil), e.Attributes...), r.Attributes...) {
		g.eventAttribute(n, a)
	}
	if principal {
		for _, other := range g.refs[e.Handle] {
			if other.person == nil || other.person == p || isPrincipal(other.ref.Role) || familyRole(other.ref.Role) {
				continue
			}
			a := n.add("ASSO", g.xrefs[other.person.Handle])
			a.addIf("RELA", other.ref.Role)
			private(a, other.ref.Priv)
		}
	}
	g.objects(n, e.Objects)
	g.noteRefs(n, e.Notes)
	g.noteRefs(n, r.Notes)
	g.citationRefs(n, e.Citations)
	g.citationRefs(n, r.Citations)
	if e.Priv == "1" || r.Priv == "1" {
		n.add("RESN", "privacy")
	}
}

// isPrincipal reports whether a role makes a person a principal of an
// event: Gramps's default role, and a bride or groom.
func isPrincipal(role string) bool {
	switch role {
	case "", "Primary", "Bride", "Groom", "Family":
		return true
	}
	return false
}

// familyRole reports whether a role repeats a family relation already in
// the families, as when a father refers to his child's birth.
func familyRole(role string) bool {
	switch role {
	case "Father", "Mother", "Parent", "Child":
		return true
	}
	return false
}

// hasPrincipal reports whether an event has a principal person or family.
func (g *grampsReader) hasPrincipal(handle string) bool {
	for _, r := range g.refs[handle] {
		if r.family != nil || isPrincipal(r.ref.Role) {
			return true
		}
	}
	return false
}

// eventAttribute writes an attribute of an event: the cause, the agency,
// the age and witnesses named in text as GEDCOM has them; others as a
// note.
func (g *grampsReader) eventAttribute(n *Node, a gxAttribute) {
	var c *Node
	switch a.Type {
	case "Cause":
		c = n.addIf("CAUS", a.Value)
	case "Agency":
		c = n.addIf("AGNC", a.Value)
	case "Age":
		c = n.addIf("AGE", a.Value)
	case "Witness":
		c = n.addIf("_WITN", a.Value)
	default:
		c = n.addIf("NOTE", strings.TrimSpace(a.Type+": "+a.Value))
	}
	if c != nil {
		private(c, a.Priv)
	}
}

// attribute writes an attribute of a person or family.
func (g *grampsReader) attribute(rec *Node, a gxAttribute) {
	tag, ok := grampsAttributeTags[a.Type]
	if !ok {
		tag = "FACT"
	}
	n := rec.addIf(tag, a.Value)
	if n == nil {
		return
	}
	if tag == "FACT" {
		n.addIf("TYPE", a.Type)
	}
	g.noteRefs(n, a.Notes)
	g.citationRefs(n, a.Citations)
	private(n, a.Priv)
}

// address writes an address as a residence.
func (g *grampsReader) address(rec *Node, a gxAddress) {
	n := rec.add("RESI", "")
	if d := grampsDate(a.gxDate); d != "" {
		n.add("DATE", d)
	}
	var lines []string
	for _, l := range []string{a.Street, a.Locality, a.County} {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	addr := n.add("ADDR", strings.Join(lines, "\n"))
	addr.addIf("CITY", a.City)
	addr.addIf("STAE", a.State)
	addr.addIf("POST", a.Postal)
	addr.addIf("CTRY", a.Country)
	n.addIf("PHON", a.Phone)
	g.noteRefs(n, a.Notes)
	g.citationRefs(n, a.Citations)
	private(n, a.Priv)
}

var ldsTags = map[string]string{
	"baptism": "BAPL", "endowment": "ENDL", "sealed_to_parents": "SLGC", "sealed_to_spouse": "SLGS", "confirmation": "CONL",
	"initiatory": "INIL",
}

// lds writes a Latter-day Saint ordinance.
func (g *grampsReader) lds(rec *Node, l gxLDS) {
	tag, ok := ldsTags[l.Type]
	if !ok {
		return
	}
	n := rec.add(tag, "")
	if d := grampsDate(l.gxDate); d != "" {
		n.add("DATE", d)
	}
	n.addIf("TEMP", l.Temple.Val)
	if l.Place != nil {
		g.placeRef(n, l.Place.Hlink, owner(rec))
	}
	g.noteRefs(n, l.Notes)
	g.citationRefs(n, l.Citations)
	private(n, l.Priv)
}

// placeRef writes the place of an event: its full name, from the place up
// through its superior places, and a pointer to its place record.
func (g *grampsReader) placeRef(n *Node, handle, from string) {
	x := g.pointer(handle, "place", from)
	if x == "" {
		return
	}
	n.add("PLAC", g.placeName(handle)).add("_LOC", x)
}

// placeName returns the full name of a place: "Leeds, Yorkshire, England".
// A place without superior places is named by its title, if it has one,
// as Gramps before version 5 kept the whole name there.
func (g *grampsReader) placeName(handle string) string {
	p := g.places[handle]
	if p == nil {
		return ""
	}
	if len(p.Parents) == 0 && strings.TrimSpace(p.Title) != "" {
		return strings.TrimSpace(p.Title)
	}
	var parts []string
	seen := map[string]bool{}
	for p != nil && !seen[p.Handle] {
		seen[p.Handle] = true
		if len(p.Names) > 0 {
			if name := strings.TrimSpace(p.Names[0].Value); name != "" {
				parts = append(parts, name)
			}
		}
		if len(p.Parents) == 0 {
			break
		}
		p = g.places[p.Parents[0].Hlink]
	}
	return strings.Join(parts, ", ")
}

// place writes a place record (_LOC).
func (g *grampsReader) place(p *gxPlace) {
	rec := g.record("_LOC", p.gxPrimary, "")
	for _, name := range p.Names {
		n := rec.addIf("NAME", name.Value)
		if n == nil {
			continue
		}
		n.addIf("LANG", name.Lang)
		if d := grampsDate(name.gxDate); d != "" {
			n.add("DATE", d)
		}
	}
	rec.addIf("TYPE", p.Type)
	if p.Coord != nil {
		lat, okLat := grampsCoordinate(p.Coord.Lat, 'N', 'S', 90)
		lon, okLon := grampsCoordinate(p.Coord.Long, 'E', 'W', 180)
		if okLat && okLon {
			m := rec.add("MAP", "")
			m.add("LATI", lat)
			m.add("LONG", lon)
		} else if p.Coord.Lat != "" || p.Coord.Long != "" {
			g.warn("place %s: coordinates %q, %q cannot be read", p.ID, p.Coord.Lat, p.Coord.Long)
		}
	}
	for _, sup := range p.Parents {
		if x := g.pointer(sup.Hlink, "place", owner(rec)); x != "" {
			l := rec.add("_LOC", x)
			if d := grampsDate(sup.gxDate); d != "" {
				l.add("DATE", d)
			}
		}
	}
	g.noteRefs(rec, p.Notes)
	g.citationRefs(rec, p.Citations)
}

// dms reads coordinates in degrees, minutes and seconds, such as
// 50°47'12.5"N or N 50:47:12.
var dms = regexp.MustCompile(`^\s*([NSEWnsew])?\s*(-?\d+(?:[.,]\d+)?)\s*[°:d\s]\s*(?:(\d+(?:[.,]\d+)?)\s*['′:m]?\s*)?(?:(\d+(?:[.,]\d+)?)\s*(?:["″]|'')?\s*)?([NSEWnsew])?\s*$`)

// grampsCoordinate turns a coordinate as Gramps keeps it, as typed, into
// GEDCOM's form: "N53.7997". Decimals with or without a sign or a
// hemisphere letter and degrees, minutes and seconds are read.
func grampsCoordinate(s string, pos, neg byte, limit float64) (string, bool) {
	s = strings.TrimSpace(s)
	if v, ok := ParseCoordinate(s, pos, neg, limit); ok {
		return hemisphere(v, pos, neg), true
	}
	m := dms.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	num := func(t string) float64 {
		v, _ := strconv.ParseFloat(strings.ReplaceAll(t, ",", "."), 64)
		return v
	}
	v := math.Abs(num(m[2])) + num(m[3])/60 + num(m[4])/3600
	letter := strings.ToUpper(m[1] + m[5])
	switch {
	case v > limit:
		return "", false
	case strings.HasPrefix(m[2], "-"), letter == string(neg):
		v = -v
	case letter != "" && letter != string(pos):
		return "", false
	}
	return hemisphere(v, pos, neg), true
}

func hemisphere(v float64, pos, neg byte) string {
	letter := pos
	if v < 0 {
		letter, v = neg, -v
	}
	return string(letter) + strconv.FormatFloat(v, 'f', -1, 64)
}

// source writes a SOUR record.
func (g *grampsReader) source(s *gxSource) {
	rec := g.record("SOUR", s.gxPrimary, "")
	rec.addIf("TITL", s.Title)
	rec.addIf("AUTH", s.Author)
	rec.addIf("PUBL", s.Publication)
	rec.addIf("ABBR", s.Abbrev)
	for _, r := range s.Repos {
		if x := g.pointer(r.Hlink, "repository", owner(rec)); x != "" {
			rec.add("REPO", x).addIf("CALN", r.CallNo)
		}
	}
	g.noteRefs(rec, s.Notes)
}

// GEDCOM's month names for the calendars Gramps shares with it.
var calendarMonths = map[string][]string{
	"":                  {"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"},
	"Hebrew":            {"TSH", "CSH", "KSL", "TVT", "SHV", "ADR", "ADS", "NSN", "IYR", "SVN", "TMZ", "AAV", "ELL"},
	"French Republican": {"VEND", "BRUM", "FRIM", "NIVO", "PLUV", "VENT", "GERM", "FLOR", "PRAI", "MESS", "THER", "FRUC", "COMP"},
}

var calendarEscapes = map[string]string{
	"Julian": "@#DJULIAN@ ", "Hebrew": "@#DHEBREW@ ", "French Republican": "@#DFRENCH R@ ",
}

// grampsDate turns a Gramps date into a GEDCOM date: "ABT 1795", "BET
// 1850 AND 1860", "FROM 1835 TO 1870", "@#DJULIAN@ 5 MAR 1700". Text dates,
// and dates in calendars GEDCOM lacks, become date phrases.
func grampsDate(d gxDate) string {
	switch {
	case d.Val != nil && d.Val.Val != "":
		v := d.Val
		date, ok := isoDate(v.Val, v.Calendar)
		if !ok {
			return phrase(strings.TrimSpace(v.Val + " " + v.Calendar))
		}
		switch v.Type {
		case "before":
			return "BEF " + date
		case "after":
			return "AFT " + date
		case "about":
			return "ABT " + date
		case "from":
			return "FROM " + date
		case "to":
			return "TO " + date
		}
		switch v.Quality {
		case "estimated":
			return "EST " + date
		case "calculated":
			return "CAL " + date
		}
		return date
	case d.Range != nil || d.Span != nil:
		r, first, second := d.Range, "BET ", " AND "
		if r == nil {
			r, first, second = d.Span, "FROM ", " TO "
		}
		start, okStart := isoDate(r.Start, r.Calendar)
		stop, okStop := isoDate(r.Stop, r.Calendar)
		switch {
		case okStart && okStop:
			return first + start + second + stop
		case okStart && r == d.Range:
			return "AFT " + start
		case okStart:
			return "FROM " + start
		case okStop && r == d.Range:
			return "BEF " + stop
		case okStop:
			return "TO " + stop
		}
		if text := strings.TrimSpace(r.Start + " – " + r.Stop); text != "–" {
			return phrase(text)
		}
	case d.Str != nil:
		return phrase(d.Str.Val)
	}
	return ""
}

func phrase(s string) string {
	s = strings.NewReplacer("(", "[", ")", "]").Replace(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

// isoDate turns Gramps's "1850-03-05", "1850-03" or "1850" into GEDCOM's
// "5 MAR 1850", with the calendar's escape; an unknown month leaves just
// the year. Without a year, or in a calendar GEDCOM lacks, it fails.
func isoDate(s, calendar string) (string, bool) {
	months, ok := calendarMonths[calendar]
	if calendar == "Julian" || calendar == "Gregorian" {
		months, ok = calendarMonths[""], true
	}
	parts := strings.Split(strings.TrimSpace(s), "-")
	if !ok || s == "" || len(parts) > 3 || strings.Contains(parts[0], "?") {
		return "", false
	}
	year, err := strconv.Atoi(parts[0])
	if err != nil || year <= 0 {
		return "", false
	}
	out := strconv.Itoa(year)
	if len(parts) >= 2 && !strings.Contains(parts[1], "?") {
		month, err := strconv.Atoi(parts[1])
		if err != nil || month < 1 || month > len(months) {
			return "", false
		}
		out = months[month-1] + " " + out
		if len(parts) == 3 && !strings.Contains(parts[2], "?") {
			day, err := strconv.Atoi(parts[2])
			if err != nil || day < 1 || day > 31 {
				return "", false
			}
			out = strconv.Itoa(day) + " " + out
		}
	}
	return calendarEscapes[calendar] + out, true
}
