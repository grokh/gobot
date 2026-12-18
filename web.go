package main

import (
	"database/sql"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Option is one choice in a list the TorilEQ form offers: what the form
// sends for it, and what the page calls it.
type Option struct{ Abbr, Disp string }

type Page struct {
	Date    string
	Results []string
	Link    string // to the search that found Results
	// the form's lists
	Zones, Attribs, Slots, Types, Effects, Resists, Flags, Supps []Option
}

// column reads a one-column query into a slice.
func column(db *sql.DB, query string) []string {
	rows, err := db.Query(query)
	ChkErr(err)
	var vals []string
	for rows.Next() {
		var v string
		ChkErr(rows.Scan(&v))
		vals = append(vals, v)
	}
	ChkRows(rows)
	return vals
}

// fillStructs gathers what the TorilEQ form offers: zones and item types
// from TorilDB.db, everything else from the tables in items.go.
func fillStructs() Page {
	var p Page

	db, err := OpenItemDB()
	ChkErr(err)
	defer db.Close()
	p.Date = itemsUpdated(db)

	for _, z := range zoneNames(column(db,
		"SELECT DISTINCT zone FROM eq WHERE zone != ''")) {
		p.Zones = append(p.Zones, Option{z, z})
	}
	for _, t := range column(db,
		"SELECT DISTINCT type FROM eq WHERE type != ''") {
		p.Types = append(p.Types, Option{t, typeName(t)})
	}
	sort.Slice(p.Types, func(a, b int) bool {
		return p.Types[a].Disp < p.Types[b].Disp
	})

	for _, s := range stats {
		p.Attribs = append(p.Attribs, Option{s.abbr, s.display})
	}
	for _, s := range slots {
		p.Slots = append(p.Slots, Option{s.abbr, s.display})
	}
	for _, e := range effects {
		p.Effects = append(p.Effects, Option{e.abbr, e.display})
	}
	for _, r := range resists {
		p.Resists = append(p.Resists, Option{r.abbr, r.display})
	}
	for _, f := range flags {
		p.Flags = append(p.Flags, Option{f.abbr, f.display})
	}
	for _, s := range supps {
		p.Supps = append(p.Supps, Option{s.abbr, s.display})
	}
	return p
}

// formOps maps the form's attribute comparisons to fstat's operators, as
// SQL. With any other value the attribute is searched for alone.
var formOps = map[string]string{
	"gt": ">",
	"lt": "<",
	"et": "=",
}

// orderSQL maps the form's Order By choices to eq columns.
var orderSQL = map[string]string{
	"name": "name",
	"zone": "zone",
	"type": "type",
}

// vals makes a ? argument list.
func vals(v ...interface{}) []interface{} {
	return v
}

// noMatch is the field for a value the form never offers, like an attribute
// it doesn't list: it matches nothing, rather than being left out.
var noMatch = fstatField{test: "0"}

// formValue is the search field called key: from the form for a POST, or
// from the address for a GET, never a mix. A box left unticked isn't sent,
// so a POST that read the address too could pick up one ticked in the link
// it was sent from.
func formValue(r *http.Request, key string) string {
	if r.Method == "POST" {
		return r.PostFormValue(key)
	}
	return r.FormValue(key)
}

// boxKey is the name of the form's checkbox for t, if it has one: a resist,
// effect or flag by its name, and who can use an item by theirs after a !.
func boxKey(t fstatThing) (string, bool) {
	switch t.kind {
	case "resist", "effect", "flag":
		return t.name, true
	case "usable":
		return "!" + t.name, true
	}
	return "", false
}

// formKeys are the names of the TorilEQ form's search fields: the ones
// parseForm reads, and searchLink puts in a link.
func formKeys() []string {
	keys := []string{"itemName", "zoneName", "attrib1", "compareAttrib1",
		"valueAttrib1", "attrib2", "compareAttrib2", "valueAttrib2", "worn",
		"type", "orderBy", "ascDesc", "format"}
	for _, t := range fstatThings {
		if k, ok := boxKey(t); ok {
			keys = append(keys, k)
		}
	}
	return keys
}

// formThing is the one thing of kind that name means, read as fstat reads a
// name (findThing): the name the form posts, or any other it goes by, like
// armor for ac, which links made when the form listed the Armor affect
// apart, or a copy of that form in a browser's cache, can still send.
func formThing(name, kind string) (fstatThing, bool) {
	if found := findThing(name, kind); len(found) == 1 {
		return found[0], true
	}
	return fstatThing{}, false
}

// formQuery reads the fields filled in on the TorilEQ form as the fstat
// search they come to, so the site and fstat test eq the same way, by the
// same fields (fstatThings, readFree). An attribute or slot the form doesn't
// list, or a value to compare that isn't a whole number, matches nothing.
func formQuery(r *http.Request) fstatQuery {
	var q fstatQuery
	add := func(f fstatField) {
		q = append(q, fstatPart{ok: true, field: f})
	}
	free := func(kind, key string) {
		if f, _, ok := readFree(kind, formValue(r, key)); ok {
			add(f)
		}
	}

	free("zone", "zoneName")
	for _, n := range []string{"1", "2"} {
		name := formValue(r, "attrib"+n)
		if name == "" {
			continue
		}
		t, ok := formThing(name, "stat")
		if !ok {
			add(noMatch)
			continue
		}
		op, compared := formOps[formValue(r, "compareAttrib"+n)]
		value := strings.TrimSpace(formValue(r, "valueAttrib"+n))
		switch num, err := strconv.Atoi(value); {
		case !compared || value == "":
			add(t.field()) // has the attribute at all
		case err != nil:
			add(noMatch)
		default:
			add(t.compare(op, num))
		}
	}
	if worn := formValue(r, "worn"); worn != "" {
		if t, ok := formThing(worn, "slot"); ok {
			add(t.field())
		} else {
			add(noMatch)
		}
	}
	free("type", "type")
	// the boxes: Usable By leaves out items with the restriction
	for _, t := range fstatThings {
		if k, ok := boxKey(t); ok && formValue(r, k) != "" {
			add(t.field())
		}
	}
	return q
}

// parseForm searches TorilDB.db for the items matching every field filled
// in on the TorilEQ form, sent by POST or, from a link, by GET.
func parseForm(r *http.Request) []string {
	length := "long_stats" // the form's default; also covers a missing value
	if formValue(r, "format") == "short" {
		length = "short_stats"
	}

	q := formQuery(r)
	names := formNames(formValue(r, "itemName"))
	if len(q) == 0 && len(names[0].args) == 0 {
		return nil
	}
	where, args, _ := q.sql()
	order, oargs := formOrder(r)

	db, err := OpenItemDB()
	ChkErr(err)
	defer db.Close()
	for _, m := range names {
		var all []string
		var allArgs []interface{}
		for _, arg := range m.args {
			all = append(all, "name "+m.op+" ?")
			allArgs = append(allArgs, arg)
		}
		if where != "" {
			all = append(all, where)
		}
		allArgs = append(allArgs, args...)
		query := "SELECT " + length + " FROM eq WHERE " +
			strings.Join(all, " AND ")
		if order != "" {
			query += " ORDER BY " + order
			allArgs = append(allArgs, oargs...)
		}
		results, _, err := queryStats(db, query, 0, allArgs...)
		ChkErr(err)
		if len(results) > 0 {
			return results
		}
	}
	return nil
}

// formNames are the ways parseForm tries the item name typed on the form,
// in turn, until one finds something: the ways stat tries a name (see
// nameMatches), so "isha cloak" finds the cloak on the site as it does in a
// tell. That's the name as typed, anywhere in an item's name, then its words
// in that order with anything between them, then every word in any order. A
// name that's found as typed gets just what it always got. stat's first
// way, the exact name, is left out: anywhere in the name finds that too. With
// no name typed, the one way is to test no name at all.
func formNames(name string) []nameMatch {
	if name == "" {
		return []nameMatch{{}}
	}
	var ways []nameMatch
	for _, m := range nameMatches(name) {
		if m.op == "LIKE" && len(m.args) > 0 {
			ways = append(ways, m)
		}
	}
	return ways
}

// wornOrder is the ORDER BY term for the form's Worn Slot choice, with its ?
// values: an item's place in slots, so results run in the order of the
// form's Worn Slot list. An item worn on several slots goes with the first
// of them in that list, and one with no slot gobot knows goes last.
func wornOrder() (string, []interface{}) {
	order := "CASE"
	var args []interface{}
	for n, s := range slots {
		test, targs := hasToken("worn", s.worn...)
		order += fmt.Sprintf(" WHEN %s THEN %d", test, n)
		args = append(args, targs...)
	}
	return order + fmt.Sprintf(" ELSE %d END", len(slots)), args
}

// formOrder is the ORDER BY for the form's Order By choice, then name, with
// its ? values: a column, or the stat chosen as Attribute 1 or 2 (name if
// that was left empty), or the worn slot. It's "" for a choice the form
// doesn't offer.
func formOrder(r *http.Request) (string, []interface{}) {
	by := formValue(r, "orderBy")
	order, ok := orderSQL[by]
	var args []interface{}
	switch by {
	case "attrib1", "attrib2":
		order, ok = "name", true
		if t, found := formThing(formValue(r, by), "stat"); found {
			order = t.sql
		}
	case "worn":
		order, args = wornOrder()
		ok = true
	}
	if !ok {
		return "", nil
	}
	switch formValue(r, "ascDesc") {
	case "up":
		order += " ASC"
	case "down":
		order += " DESC"
	}
	if !strings.HasPrefix(order, "name") {
		order += ", name"
	}
	return order, args
}

// searchLink is a link to the search r asked for, which the site runs by
// GET: the fields named in keys that were filled in. It's "" if none were.
func searchLink(r *http.Request, keys []string) string {
	v := url.Values{}
	for _, k := range keys {
		if val := formValue(r, k); val != "" {
			v.Set(k, val)
		}
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

// webFstat runs the fstat search in oper for the site, as the links fstat
// replies with ask it to: every item found, in fstat's order, in short
// stats unless format is long. A search with a field fstat can't read gets
// the line saying which.
func webFstat(oper string, format string) []string {
	length := "short_stats"
	if format == "long" {
		length = "long_stats"
	}
	q := readFstat(oper)
	if len(q.unread()) > 0 {
		log.Printf("web: fstat can't read: %s\n", oper)
		return []string{q.cantRead()}
	}
	if len(q) == 0 {
		return []string{NotFound("item(s)", oper)}
	}
	where, args, order := q.sql()

	db, err := OpenItemDB()
	ChkErr(err)
	defer db.Close()
	results, _, err := queryStats(db, "SELECT "+length+" FROM eq WHERE "+
		where+" ORDER BY "+order, 0, args...)
	ChkErr(err)
	if len(results) == 0 {
		return []string{NotFound("item(s)", oper)}
	}
	return results
}

// exactItem returns long stats for the item with exactly the name given,
// or, failing that, for the first of its variants, as in "a sunrod 1", or
// for the name as a shop shows it (see pastedItem).
func exactItem(db *sql.DB, name string) string {
	found, err := pastedItem(db, name)
	ChkErr(err)
	if found == "" {
		return NotFound("item", name)
	}
	var text sql.NullString
	ChkErr(db.QueryRow("SELECT long_stats FROM eq WHERE name = ?", found).
		Scan(&text))
	return text.String
}

// ParseList returns long stats for each item in a pasted list (see
// listNames in paste.go).
func ParseList(txt string) []string {
	db, err := OpenItemDB()
	ChkErr(err)
	defer db.Close()

	var results []string
	for _, name := range listNames(txt) {
		results = append(results, exactItem(db, name))
	}
	return results
}

// tmpl is the TorilEQ page. Only the web server (-port) uses it, so main
// loads it there with loadPage, with the build designer's (buildTmpl), and
// the bot's commands don't need html/.
var tmpl *template.Template

func loadPage() {
	tmpl = template.Must(template.ParseFiles("html/index.html"))
	buildTmpl = template.Must(template.ParseFiles("html/build.html"))
}

// siteMux is the TorilEQ site as gobot -port serves it: its two pages, the
// names the designer's script asks for, and the files the pages load. A new
// file the site serves needs a line here.
func siteMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/", eqHandler)
	mux.HandleFunc("/build", buildHandler)
	mux.HandleFunc("/build/names", namesHandler)
	for _, f := range []string{"/style.css", "/form.js", "/build.js",
		"/favicon.ico"} {
		mux.Handle(f, http.FileServer(http.Dir("html")))
	}
	return mux
}

// sitePrefix is the path grokh.com's nginx serves the site under. It takes
// the prefix off before it hands a request to gobot, so the site's own
// handlers never see it, but the pages name their stylesheet and scripts
// with it.
const sitePrefix = "/torileq"

// nginxMaxBody is nginx's client_max_body_size for grokh.com. A request that
// says it carries more is refused there, before gobot sees it.
const nginxMaxBody = 50 << 10

// siteHeaders are the headers grokh.com's nginx adds to every answer, all
// but Strict-Transport-Security, which means nothing without HTTPS. The
// policy is the one that bites: it blocks inline script and style, and
// anything loaded from another site.
var siteHeaders = [][2]string{
	{"X-Frame-Options", "SAMEORIGIN"},
	{"X-Content-Type-Options", "nosniff"},
	{"Referrer-Policy", "strict-origin-when-cross-origin"},
	{"Content-Security-Policy", "default-src 'self';"},
}

// preview makes the site answer as it does on grokh.com, for gobot -port N
// -preview: a way to look at a change in a browser before it's live. A bare
// gobot -port shows the pages unstyled, since their files are asked for
// under /torileq/, and lets through what nginx and the site's policy would
// stop. So this stands in for nginx: the site is under sitePrefix, each
// answer carries siteHeaders, and what nginx turns away is turned away. An
// address outside the prefix isn't gobot's on grokh.com, so it gets a 404
// and a line on stderr: that is how a link that forgets the prefix shows.
// Two things differ from nginx on purpose. The answers say never to keep a
// copy, so a browser can't go on showing a page from before an edit, and
// the bare address goes to the site, to save typing the prefix.
func preview(site http.Handler) http.Handler {
	under := http.StripPrefix(sitePrefix, site)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		for _, kv := range siteHeaders {
			h.Set(kv[0], kv[1])
		}
		h.Set("Cache-Control", "no-store")
		switch {
		case r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST":
			http.Error(w, "405 Not Allowed", http.StatusMethodNotAllowed)
		case r.ContentLength > nginxMaxBody:
			http.Error(w, "413 Request Entity Too Large",
				http.StatusRequestEntityTooLarge)
		case r.URL.Path == "/":
			http.Redirect(w, r, sitePrefix+"/", http.StatusFound)
		case r.URL.Path == sitePrefix:
			http.Redirect(w, r, sitePrefix+"/", http.StatusMovedPermanently)
		case strings.HasPrefix(r.URL.Path, sitePrefix+"/"):
			under.ServeHTTP(w, r)
		default:
			// a browser asks for /favicon.ico by itself, whatever a page
			// links, so that one says nothing about the pages
			if r.URL.Path != "/favicon.ico" {
				fmt.Fprintf(os.Stderr, "preview: %s %s is outside %s/, so "+
					"grokh.com wouldn't send it to gobot\n", r.Method,
					r.URL.Path, sitePrefix)
			}
			http.NotFound(w, r)
		}
	})
}

func eqHandler(w http.ResponseWriter, r *http.Request) {
	// Errors while serving a request panic (see fatal)
	defer webRecover(w, r, "Sorry, that search failed. Please try again.")
	if _, err := os.Stat(itemDBFile); err != nil {
		log.Printf("web: %s: %v", itemDBFile, err)
		http.Error(w, itemsDown, http.StatusServiceUnavailable)
		return
	}
	p := fillStructs()
	switch {
	case r.Method == "POST" && r.PostFormValue("list") != "":
		p.Results = ParseList(r.PostFormValue("list"))
	case formValue(r, "fstat") != "":
		// the link an fstat reply ends with: the form has no fstat field
		p.Results = webFstat(formValue(r, "fstat"), formValue(r, "format"))
		p.Link = searchLink(r, []string{"fstat", "format"})
	case r.Method == "POST" || r.URL.RawQuery != "":
		p.Results = parseForm(r)
		if p.Results != nil {
			p.Link = searchLink(r, formKeys())
		}
	}
	err := tmpl.Execute(w, p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
