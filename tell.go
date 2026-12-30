package main

import (
	"database/sql"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func NotFound(four string, oper string) string {
	log.Printf("404: %s: %s\n", four, oper)
	return "404 " + four + " not found: " + oper
}

// nameMatch is one way of matching a requested name: the name column, of eq
// or of mobs, has to match every arg using op.
type nameMatch struct {
	op   string
	args []string
}

// sql is the match as a test of the name column, with its ? values. Every
// search by name tests the column with it: stat, mstat, the site's form and
// a designer slot. It's "" for a match with nothing to test.
func (m nameMatch) sql() (string, []interface{}) {
	var tests []string
	args := make([]interface{}, len(m.args))
	for n, arg := range m.args {
		tests = append(tests, "name "+m.op+" ?")
		args[n] = arg
	}
	return strings.Join(tests, " AND "), args
}

// looseMatches are the ways of nameMatches after the exact name, best match
// first: what a search tries that has its own way with the exact name
// (mstat), or wants everything a name could mean (the site's form, a
// designer slot).
func looseMatches(oper string) []nameMatch {
	var ways []nameMatch
	for _, m := range nameMatches(oper) {
		if m.op == "LIKE" && len(m.args) > 0 {
			ways = append(ways, m)
		}
	}
	return ways
}

// nameMatches lists the ways FindItem matches a name, best match first.
func nameMatches(oper string) []nameMatch {
	var words []string
	for _, word := range strings.Fields(oper) {
		words = append(words, "%"+word+"%")
	}
	return []nameMatch{
		// exact item name
		{"=", []string{oper}},
		// LIKE, anywhere in the name
		{"LIKE", []string{"%" + oper + "%"}},
		// LIKE with %'s in place of spaces
		{"LIKE", []string{strings.Replace(" "+oper+" ", " ", "%", -1)}},
		// every word, in any order
		{"LIKE", words},
	}
}

// foundItem is an item a name match found: its name in eq, and its stats
// readied for the MUD.
type foundItem struct{ name, stats string }

// findStats runs one name match against eq, returning the item found, with
// its stats in the length asked for (short_stats or long_stats). ok is false
// if nothing matched. name is eq's key, so the exact match finds one item at
// most, and a loose match takes the closest.
func findStats(db *sql.DB, m nameMatch, length string) (
	item foundItem, ok bool, err error) {
	if len(m.args) == 0 {
		return foundItem{}, false, nil
	}
	// a row without stats isn't an answer; of loose matches, the shortest
	// name is the one closest to what was asked for
	test, args := m.sql()
	query := "SELECT name, " + length + " FROM eq WHERE " + test + " AND " +
		length + " != '' ORDER BY length(name), name LIMIT 1"
	var name, text sql.NullString
	switch err := db.QueryRow(query, args...).Scan(&name, &text); err {
	case nil:
		return foundItem{name.String, tintinSafe(text.String)}, true, nil
	case sql.ErrNoRows:
		return foundItem{}, false, nil
	default:
		return foundItem{}, false, err
	}
}

// queryStats runs a query for one column of stats text, returning the first
// limit rows, or every row if limit is 0, and how many more there were.
func queryStats(db *sql.DB, query string, limit int, args ...interface{}) (
	[]string, int, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var res []string
	more := 0
	for rows.Next() {
		if limit > 0 && len(res) == limit {
			more++
			continue
		}
		var text sql.NullString
		if err := rows.Scan(&text); err != nil {
			return nil, 0, err
		}
		res = append(res, text.String)
	}
	return res, more, rows.Err()
}

// tintinChars are the characters tintin++ treats specially. katumi.tin
// runs every line gobot prints as a tintin command, and drops a line with
// a double quote in it at its #if check, so that becomes a single quote,
// as shellsafe does for the shell. The rest are neutralized because a
// reply can carry text gobot didn't write: a player's own words, or
// TorilDB.db, which is someone else's file, refreshed daily.
var tintinChars = strings.NewReplacer(
	`"`, `'`,
	`;`, `,`,
	`{`, `(`,
	`}`, `)`,
	`\`, ``,
	`$`, ``,
)

// tellSafe readies a line for katumi.tin. It also turns control characters
// into spaces: a newline would end the tell, and katumi.tin would run
// whatever followed it as a command of its own. It leaves @ alone, since
// replies show accounts as @name: @ only calls a tintin function when a {
// follows the name, and tellSafe lets no { through.
func tellSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, tintinChars.Replace(s))
}

// tintinSafe readies TorilDB.db text for katumi.tin: tellSafe, with any @
// taken out as well.
func tintinSafe(s string) string {
	return tellSafe(strings.ReplaceAll(s, "@", ""))
}

// FindItem is -item's answer: the stats of the item named in oper from
// TorilDB.db, in the length asked for (short_stats or long_stats). It's the
// closest match alone, without the items that share its name, because
// torilmud.tin's ASSOC stat passes on only the last line gobot prints.
func FindItem(oper string, length string) []string {
	return findItem(oper, length, false, false)
}

// Stat is stat's reply: the short stats for the item named in oper, then
// for the items that share its name, or for a name that finds nothing, the
// 404 and a guess at what was meant.
func Stat(oper string) []string {
	return findItem(oper, "short_stats", true, false)
}

// Astat is astat's reply: the long stats for the item named in oper, then
// for the items that share its name, each followed by a line naming the mobs
// Kegor lists as carrying it, if any.
func Astat(oper string) []string {
	return findItem(oper, "long_stats", true, true)
}

// itemLimit is the most items that share a name stat and astat list.
const itemLimit = 10

// findItem looks up the item named in oper and returns its stats, in the
// length asked for. For a tell, the items that share its name follow (see
// sameName), unless oper ends in a number, which names just one of them, as
// in stat longsword 2, and a name that finds nothing gets a guess at what
// was meant (noName). -item gets neither, as it passes on one line. With
// loads, each item's stats are followed by its Loads on line.
func findItem(oper string, length string, tell, loads bool) []string {
	db, err := OpenItemDB()
	if err != nil {
		log.Printf("%s: %v\n", itemDBFile, err)
		return []string{itemsDown}
	}
	defer db.Close()

	items, more, err := lookUpItem(db, oper, length,
		tell && !endsInNumber(oper))
	if err != nil {
		// not a database, no eq table, a column gone: say so, rather than
		// that the item doesn't exist
		log.Printf("%s: %s: %v\n", itemDBFile, oper, err)
		return []string{itemsDown}
	}
	switch {
	case len(items) == 0 && tell:
		return noName(db, "eq", "item", oper)
	case len(items) == 0:
		return []string{NotFound("item", oper)}
	}
	var res []string
	for _, it := range items {
		res = append(res, it.stats)
		if !loads {
			continue
		}
		if line := loadsOn(db, it.name); line != "" {
			res = append(res, line)
		}
	}
	if more > 0 {
		res = append(res, "...and "+countMore(more, "item")+" by that name.")
	}
	return res
}

// lookUpItem finds the item named in oper by the first of nameMatches that
// finds anything, from exact to loosest. With namesakes, the items that
// share its name come after it, up to itemLimit in all, and more is how many
// more there were.
func lookUpItem(db *sql.DB, oper, length string, namesakes bool) (
	items []foundItem, more int, err error) {
	for _, m := range nameMatches(oper) {
		item, ok, err := findStats(db, m, length)
		switch {
		case err != nil:
			return nil, 0, err
		case !ok:
			continue
		case namesakes:
			return sameName(db, item.name, length)
		}
		return []foundItem{item}, 0, nil
	}
	return nil, 0, nil
}

// sameName returns the items whose names are name's but for the number
// Kegor gives items that share one, in any case: a longsword 1, 2 and 3, or
// a black dagger and a black dagger 2. The item called name comes first,
// then the others, shortest name first, so a longsword 2 comes before a
// longsword 10. It returns up to itemLimit of them, and how many more there
// are.
func sameName(db *sql.DB, name, length string) ([]foundItem, int, error) {
	rows, err := db.Query("SELECT name, "+length+" FROM eq WHERE "+baseName+
		" = ? COLLATE NOCASE AND "+length+" != '' "+
		"ORDER BY name = ? DESC, length(name), name", baseOf(name), name)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var res []foundItem
	count := 0
	for rows.Next() {
		if count++; count > itemLimit {
			continue
		}
		var item, text sql.NullString
		if err := rows.Scan(&item, &text); err != nil {
			return nil, 0, err
		}
		res = append(res, foundItem{item.String, tintinSafe(text.String)})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if count <= itemLimit {
		return res, 0, nil
	}
	return res, count - itemLimit, nil
}

// endsInNumber is whether a player's words end in a number, as when they
// name one of the items Kegor numbers: stat longsword 2.
func endsInNumber(oper string) bool {
	oper = strings.TrimSpace(oper)
	return oper != "" && oper[len(oper)-1] >= '0' && oper[len(oper)-1] <= '9'
}

// Help is help's reply for the command named in oper: the help on its entry
// in tellCommands. The word is read as a tell's first word is, so hidden?
// gets hidden's. ? is no command of its own (ReplyTo answers it as help
// alone), so its help is written here.
func Help(oper string) []string {
	oper = strings.ToLower(oper)
	if oper == "?" {
		return []string{"Syntax: tell katumi ? -- " +
			"Katumi provides a full listing of valid commands."}
	}
	if c, ok := findCommand(oper); ok {
		return c.help
	}
	txt := []string{NotFound("help file", oper)}
	if guess := guessCommand(oper); guess != "" {
		txt = append(txt, "Did you mean 'tell katumi help "+guess+"'?")
	}
	return txt
}

// upTo is how a help file gives a limit, from the constant the command
// counts with, so the two can't come to differ.
func upTo(limit int) string {
	return "up to " + strconv.Itoa(limit)
}

// fstatHelp is help fstat: how a search is written, then a list of each kind
// of thing a field can name, taken from fstatThings, so the help can't fall
// behind what fstat accepts.
func fstatHelp() []string {
	txt := []string{"Syntax: tell katumi fstat <field>[, <field>...] -- " +
		"Example: tell katumi fstat maxagi > 0, resist fire, slot ear -- " +
		"Lists " + upTo(fstatLimit) + " items matching every field, the " +
		"most of the " +
		"first stat first (the least, for < and <=), then a TorilEQ " +
		"link to the rest. Separate fields " +
		"with commas. A field is <stat> <op> <num>, where " +
		"<op> is > < = >= <= != or gt lt eq ge le ne, or one of: " +
		"resist <resist> (above 0, or compared like a stat: resist fire " +
		"< 0), slot <slot>, effect <effect>, flag <flag>, usable <who> " +
		"(leaves out items flagged against them), type <type>, " +
		"weapon <weapon type>, zone <zone>. A stat, resist, slot, " +
		"effect or flag can be named alone: fstat maxagi, ear lists the " +
		"ear items with any max agility, the most first. Stats go by " +
		"their full names too (max strength). ac is the AC that stat " +
		"shows, any Armor affect included, and armor means the same. " +
		"Type, weapon and zone take Kegor's names: type worn, weapon " +
		"short sword, zone jotunheim."}
	for _, list := range []struct{ title, kind string }{
		{"Stats", "stat"}, {"Resists", "resist"}, {"Slots", "slot"},
		{"Effects", "effect"}, {"Flags", "flag"}, {"Usable", "usable"},
	} {
		var names []string
		for _, t := range fstatThings {
			if t.kind == list.kind {
				names = append(names, t.name)
			}
		}
		txt = append(txt, list.title+": "+fstatList(names))
	}
	return txt
}

// fstatList is the sorted, comma-separated list of one kind of field fstat
// accepts, taken from the table that defines them, so help fstat can't fall
// behind.
func fstatList(names []string) string {
	var list []string
	for _, n := range names {
		list = append(list, strings.ToLower(n))
	}
	sort.Strings(list)
	return strings.Join(list, ", ")
}

// ofAccount is the SQL test for a row of the account a name means: the
// account of the visible char of that name, or the account of that name
// itself. It takes the name twice. who, clist, find and name all look an
// account up this way.
const ofAccount = "(account_name = " +
	"(SELECT account_name FROM chars " +
	"WHERE LOWER(char_name) = LOWER(?) AND vis = 't') " +
	"OR LOWER(account_name) = LOWER(?))"

// findAlts is the visible alts oper asks who or clist for, highest level
// first: those of the account it names, by its name or one of its chars',
// that fit the class or level after the name, or both (see parseAlts). A
// name that is one account's and another's char finds both accounts' alts.
// If there are none, miss is the reply that says why.
func findAlts(db *sql.DB, oper string) (alts []Char, miss []string) {
	name, f, noClass := parseAlts(db, oper)
	query := "SELECT char_level, class_name, char_name, char_race, " +
		"account_name, DATETIME(last_seen) " +
		"FROM chars WHERE vis = 't' AND " + ofAccount +
		" ORDER BY char_level DESC, char_name ASC"

	rows, err := db.Query(query, name, name)
	ChkErr(err)
	defer rows.Close()

	var accts []string
	for rows.Next() {
		var c Char
		ChkErr(rows.Scan(&c.lvl, &c.class, &c.name,
			&c.race, &c.acct, &c.seen))
		if !slices.Contains(accts, c.acct) {
			accts = append(accts, c.acct)
		}
		if f.fits(c) {
			alts = append(alts, c)
		}
	}
	ChkRows(rows)
	switch {
	case len(accts) == 0:
		return nil, noChar(db, "character or account", name)
	case noClass != "":
		return nil, []string{NotFound("class", noClass)}
	case len(alts) == 0 && len(accts) == 1:
		return nil, []string{"@" + accts[0] + " has no " + f.String() + "."}
	case len(alts) == 0:
		return nil, []string{"@" + strings.Join(accts, " and @") +
			" have no " + f.String() + "."}
	}
	return alts, nil
}

// Who lists the names of the alts oper asks for (see findAlts), a line for
// each account.
func Who(oper string) []string {
	db := OpenDB()
	defer db.Close()

	alts, miss := findAlts(db, oper)
	if miss != nil {
		return miss
	}
	var accts []string
	names := map[string][]string{} // each account's alts
	for _, c := range alts {
		if names[c.acct] == nil {
			accts = append(accts, c.acct)
		}
		names[c.acct] = append(names[c.acct], c.name)
	}
	var txts []string
	for _, acct := range accts {
		txts = append(txts, "@"+acct+": "+strings.Join(names[acct], ", "))
	}
	return txts
}

// Clist lists the alts oper asks for (see findAlts), a line each in the
// form NyyLIB reads (see nyylib_test.go).
func Clist(oper string) []string {
	db := OpenDB()
	defer db.Close()

	alts, miss := findAlts(db, oper)
	if miss != nil {
		return miss
	}
	var txts []string
	for _, c := range alts {
		txts = append(txts, c.line())
	}
	return txts
}

// altFilter is which alts a who, clist or class lists: those of class, or
// of any class if it's "", from level lo to level hi.
type altFilter struct {
	class  string
	lo, hi int
}

// anyLevel is the top of a level range that has none.
const anyLevel = math.MaxInt

// altLevel is a level in a who, clist or class: one level (50), a range
// (40-50), or the bottom of a range with no top (45+).
var altLevel = regexp.MustCompile(`^(\d{1,3})(?:-(\d{1,3})|(\+))?$`)

// parseAlts reads a who's or clist's oper: the name of a char or account,
// then which of its alts to list, if not all (see parseFilter). noClass is
// what was given as a class if it names none.
func parseAlts(db *sql.DB, oper string) (name string, f altFilter,
	noClass string) {
	words := strings.Fields(oper)
	if len(words) == 0 {
		return "", altFilter{hi: anyLevel}, ""
	}
	class, lo, hi, _ := parseFilter(words[1:])
	f = altFilter{lo: lo, hi: hi}
	if class != "" {
		var ok bool
		if f.class, ok = classFor(db, class); !ok {
			noClass = class
		}
	}
	return words[0], f, noClass
}

// parseFilter reads which alts to list: a class, a level, or both, in
// either order. The class is as it was typed, for classFor to look up. The
// level can be one (50), a range (40-50, or 40 50) or a lowest (45+), and
// can come after the word level or lvl. With no level, leveled is false,
// and lo to hi is every level.
func parseFilter(words []string) (class string, lo, hi int, leveled bool) {
	var names []string
	var levels []int
	for _, w := range words {
		m := altLevel.FindStringSubmatch(w)
		switch {
		case m != nil:
			for _, n := range m[1:3] {
				if n != "" {
					lvl, _ := strconv.Atoi(n) // three digits at most
					levels = append(levels, lvl)
				}
			}
			if m[3] != "" {
				levels = append(levels, anyLevel)
			}
		case strings.EqualFold(w, "level") || strings.EqualFold(w, "lvl"):
		default:
			names = append(names, w)
		}
	}
	class = strings.Join(names, " ")
	if len(levels) == 0 {
		return class, 0, anyLevel, false
	}
	// levels given more than once, or a range given high to low, are read
	// as the one range they span
	return class, slices.Min(levels), slices.Max(levels), true
}

// fits reports whether c is one of the alts f lists.
func (f altFilter) fits(c Char) bool {
	return (f.class == "" || c.class == f.class) &&
		c.lvl >= f.lo && c.lvl <= f.hi
}

// String names the alts f lists, as a reply that found none says it:
// "@Bob has no level 50 Cleric."
func (f altFilter) String() string {
	alts := "alt"
	if f.class != "" {
		alts = f.class
	}
	switch {
	case f.lo == 0 && f.hi == anyLevel:
		return alts
	case f.lo == f.hi:
		return fmt.Sprintf("level %d %s", f.lo, alts)
	case f.hi == anyLevel:
		return fmt.Sprintf("%s of level %d or higher", alts, f.lo)
	}
	return fmt.Sprintf("%s of level %d to %d", alts, f.lo, f.hi)
}

func CharInfo(oper string) []string {
	db := OpenDB()
	defer db.Close()

	query := "SELECT char_level, class_name, char_name, char_race, " +
		"account_name, DATETIME(last_seen) " +
		"FROM chars WHERE vis = 't' " +
		"AND LOWER(char_name) = LOWER(?)"

	var c Char
	err := db.QueryRow(query, oper).Scan(
		&c.lvl, &c.class, &c.name, &c.race, &c.acct, &c.seen)
	if err == sql.ErrNoRows {
		return noChar(db, "character", oper)
	}
	ChkErr(err)
	return []string{c.line()}
}

func Find(oper string) []string {
	db := OpenDB()
	defer db.Close()

	query := "SELECT account_name, char_name, " +
		"(STRFTIME('%s','now') - STRFTIME('%s',last_seen)) seconds " +
		"FROM chars WHERE vis = 't' AND " + ofAccount +
		" ORDER BY JULIANDAY(last_seen) DESC LIMIT 1"

	var txt string
	var seconds int
	var c Char
	err := db.QueryRow(query, oper, oper).Scan(&c.acct, &c.name, &seconds)
	if err == sql.ErrNoRows {
		return noChar(db, "character or account", oper)
	} else if err != nil {
		fatal(err)
	} else {
		online := false
		secs := time.Duration(seconds) * time.Second
		if secs.Hours() >= 24 && secs.Hours() < 48 {
			c.seen = "1 day"
		} else if secs.Hours() >= 48 {
			days := int(secs.Hours()) / 24
			c.seen = fmt.Sprintf("%d days", days)
		} else if secs.Seconds() > 3600 {
			hours := int(secs.Seconds()) / 3600
			minutes := (int(secs.Seconds()) % 3600) / 60
			c.seen = fmt.Sprintf("%dh%dm", hours, minutes)
		} else if secs.Seconds() > 60 {
			minutes := int(secs.Seconds()) / 60
			seconds = int(secs.Seconds()) % 60
			c.seen = fmt.Sprintf("%dm%ds", minutes, seconds)
		} else if secs.Seconds() <= 60 && secs.Seconds() >= 0 {
			c.seen = fmt.Sprintf("%ds", int(secs.Seconds()))
			online = true
		} else {
			log.Printf("'find' error: seconds were %d\n", int(secs.Seconds()))
		}
		if !online {
			txt = fmt.Sprintf(
				"@%s last seen %s ago as %s",
				c.acct, c.seen, c.name)
		} else {
			txt = fmt.Sprintf(
				"@%s is online as %s",
				c.acct, c.name)
		}
	}
	return []string{txt}
}

// Name is name's reply: the real name the player of the account oper means
// gave with addname, or that they gave none. If oper means two accounts,
// one by its own name and one by a char's, it answers for the one with a
// name on record. Of two with one, that's the account the DB has had longer,
// and of two with none, the first by name: the order the two queries this
// one replaced happened to answer in.
func Name(oper string) []string {
	db := OpenDB()
	defer db.Close()

	query := "SELECT account_name, player_name FROM accounts WHERE " +
		ofAccount + " ORDER BY player_name IS NULL, " +
		"CASE WHEN player_name IS NULL THEN account_name END, rowid LIMIT 1"
	var acct string
	var name sql.NullString
	err := db.QueryRow(query, oper, oper).Scan(&acct, &name)
	switch {
	case err == sql.ErrNoRows:
		return noChar(db, "character or account", oper)
	case err != nil:
		fatal(err)
	case !name.Valid:
		return []string{fmt.Sprintf("@%s did not disclose their real name",
			acct)}
	}
	return []string{fmt.Sprintf("@%s's real name is %s", acct, name.String)}
}

// onlineWindow is how lately a char has to have been on the who list to
// count as online. Katumi reads the who list every 30 seconds.
const onlineWindow = time.Minute

// FindClass is class's reply to asker, for filling a group slot: the
// accounts online with a level 50 alt of the class oper names, or one of the
// level it gives (see parseFilter), one line each, with the char its player
// is online as, so the asker knows whom to tell, then those alts. Accounts
// online as one of them come first, then the rest by name. The asker's own account is left out, and so are alts
// that can't group with the asker's char, going by race (see otherSide).
// Hidden alts aren't listed, and an account online only as a hidden alt
// doesn't count as online.
func FindClass(oper string, asker string) []string {
	db := OpenDB()
	defer db.Close()

	name, lo, hi, leveled := parseFilter(strings.Fields(oper))
	if name == "" { // only a level
		name = oper
	}
	class, ok := classFor(db, name)
	if !ok {
		return []string{NotFound("class", name)}
	}
	if !leveled {
		lo, hi = 50, 50
	}
	level := strconv.Itoa(lo)
	switch {
	case hi == anyLevel:
		level += "+"
	case hi != lo:
		level += "-" + strconv.Itoa(hi)
	}

	// the asker's account and race type, or neither for a char Katumi
	// hasn't seen, or Someone, who she can't see
	var askerAcct, askerSide string
	err := db.QueryRow("SELECT c.account_name, COALESCE(r.race_type, '') "+
		"FROM chars c LEFT JOIN races r ON r.race_name = c.char_race "+
		"WHERE LOWER(c.char_name) = LOWER(?)", asker).Scan(
		&askerAcct, &askerSide)
	if err != nil && err != sql.ErrNoRows {
		fatal(err)
	}

	// Stored times carry different offsets (or none), so they're compared
	// as times, not as text: as text, the hour after clocks fall back sorts
	// ahead of the hour before it. The char an account is online as is its
	// visible one seen last. An alt of a race the races table doesn't have
	// is kept, as its side isn't known.
	query := "WITH alts AS (" +
		"SELECT c.char_name AS alt, c.char_race AS race, " +
		"c.account_name AS acct, " +
		"(SELECT o.char_name FROM chars o " +
		"WHERE o.account_name = c.account_name AND o.vis = 't' " +
		"ORDER BY JULIANDAY(o.last_seen) DESC, o.char_name LIMIT 1) " +
		"AS online " +
		"FROM chars c LEFT JOIN races r ON r.race_name = c.char_race " +
		"WHERE c.class_name = ? AND c.char_level BETWEEN ? AND ? " +
		"AND c.vis = 't' " +
		"AND c.account_name != ? AND r.race_type IS NOT ? " +
		"AND c.account_name IN (SELECT account_name FROM chars " +
		"WHERE vis = 't' AND JULIANDAY(last_seen) > JULIANDAY(?))) " +
		"SELECT alt, race, acct, online FROM alts " +
		"ORDER BY LOWER(acct), online = alt DESC, alt"
	since := now().UTC().Add(-onlineWindow).Format("2006-01-02 15:04:05.000")
	rows, err := db.Query(query, class, lo, hi, askerAcct, otherSide(askerSide),
		since)
	ChkErr(err)
	defer rows.Close()

	// an account and its alts, the one it's online as first
	type account struct {
		acct, online string
		onOne        bool // online as one of alts
		alts         []string
	}
	var accts []*account
	for rows.Next() {
		var alt, race, acct, online string
		ChkErr(rows.Scan(&alt, &race, &acct, &online))
		if len(accts) == 0 || accts[len(accts)-1].acct != acct {
			accts = append(accts, &account{acct: acct, online: online})
		}
		a := accts[len(accts)-1]
		a.onOne = a.onOne || alt == online
		a.alts = append(a.alts, alt+" ("+race+")")
	}
	ChkRows(rows)
	// those who can come as they are first
	sort.SliceStable(accts, func(i, j int) bool {
		return accts[i].onOne && !accts[j].onOne
	})

	side := ""
	if otherSide(askerSide) != "" {
		side = " on the " + strings.ToLower(askerSide) + " side"
	}
	which := "a level " + level + " " + class + side
	if len(accts) == 0 {
		return []string{"No one else online has " + which + "."}
	}
	txts := []string{"Accounts online with " + which + ":"}
	for _, a := range accts {
		txts = append(txts, "@"+a.acct+", online as "+a.online+": "+
			strings.Join(a.alts, ", "))
	}
	return txts
}

// otherSide is the race type whose chars can't group with a char of race
// type side, as the good races and the evil ones are at war. It's "" for
// the one neutral race: half-orcs play on both sides (there are half-orc
// paladins and half-orc battlechanters), so their race doesn't say which,
// and FindClass lists them for both and shows a half-orc asker both.
func otherSide(side string) string {
	switch side {
	case "Good":
		return "Evil"
	case "Evil":
		return "Good"
	}
	return ""
}

// classFor is the class oper names, as the classes table spells it: by its
// name, its abbreviation on the who list, or the start of its name, three
// letters or more, if that starts no other. Case, spaces, hyphens and a
// plural's s don't count, so cleric, Cle, cler and clerics are all Cleric,
// and a-p and anti paladin are Anti-Paladin. ok is false if oper names no
// class.
func classFor(db *sql.DB, oper string) (class string, ok bool) {
	rows, err := db.Query("SELECT class_name, class_abbr FROM classes")
	ChkErr(err)
	defer rows.Close()
	var names, abbrs []string
	for rows.Next() {
		var name, abbr string
		ChkErr(rows.Scan(&name, &abbr))
		names = append(names, name)
		abbrs = append(abbrs, abbr)
	}
	ChkRows(rows)

	want := letters(oper)
	tries := []string{want}
	if one := strings.TrimSuffix(want, "s"); one != want {
		tries = append(tries, one)
	}
	for _, w := range tries {
		var starts []string
		for i, name := range names {
			if w == letters(name) || w == letters(abbrs[i]) {
				return name, true
			}
			if len(w) >= 3 && strings.HasPrefix(letters(name), w) {
				starts = append(starts, name)
			}
		}
		if len(starts) == 1 {
			return starts[0], true
		}
	}
	return "", false
}

// letters is s in lower case, with everything but its letters taken out.
func letters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// DelAlt is delalt's reply to char: the alt oper names is hidden from then
// on, if it's visible and on char's own account.
func DelAlt(oper string, char string) string {
	return setVis(oper, char, false)
}

// AddAlt is addalt's reply to char: the alt oper names is shown again, if
// it's on char's own account. One that wasn't hidden gets the same reply.
func AddAlt(oper string, char string) string {
	return setVis(oper, char, true)
}

// setVis hides the alt oper names, or shows it again, for char, who has to
// be on the same account, and says which it did. Only a visible alt can be
// hidden.
func setVis(oper string, char string, show bool) string {
	db := OpenDB()
	defer db.Close()

	vis, visible := "t", ""
	done := "Re-added character to your alt list:: "
	if !show {
		vis, visible = "f", "AND vis = 't' "
		done = "Removed character from your alt list:: "
	}
	var acct string
	err := db.QueryRow("SELECT account_name FROM chars "+
		"WHERE LOWER(char_name) = LOWER(?) "+visible+
		"AND account_name = "+
		"(SELECT account_name FROM chars WHERE char_name = ?)",
		oper, char).Scan(&acct)
	if err == sql.ErrNoRows {
		return NotFound("character or account", oper)
	}
	ChkErr(err)
	// One statement commits as it runs, so if it fails, nothing was saved,
	// and the reply says the records are unavailable instead.
	_, err = db.Exec("UPDATE chars SET vis = ? "+
		"WHERE LOWER(char_name) = LOWER(?)", vis, oper)
	ChkErr(err)
	if !show {
		log.Printf("Delalt: %s\n", oper)
	}
	return done + oper
}

// titleCase gives each word of a name a capital first letter and leaves the
// rest as typed, so "mary-jane o'brien" becomes "Mary-Jane O'Brien". It does
// what strings.Title did, which Go has deprecated: a word starts wherever
// the character before isn't part of one.
func titleCase(s string) string {
	startsWord := true
	return strings.Map(func(r rune) rune {
		first := startsWord
		startsWord = !inWord(r)
		if first {
			return unicode.ToTitle(r)
		}
		return r
	}, s)
}

// inWord reports whether r is part of a word for titleCase: a letter, a
// digit or an underscore, and, as in strings.Title, anything outside ASCII
// that isn't a space.
func inWord(r rune) bool {
	if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	return r >= utf8.RuneSelf && !unicode.IsSpace(r)
}

func AddName(oper string, char string) string {
	db := OpenDB()
	defer db.Close()

	query := "SELECT account_name " +
		"FROM chars " +
		"WHERE char_name = ?"

	var txt string
	var c Char
	err := db.QueryRow(query, char).Scan(&c.acct)
	if err == sql.ErrNoRows {
		txt = NotFound("character", char)
	} else if err != nil {
		fatal(err)
	} else {
		_, err = db.Exec("UPDATE accounts SET player_name = ? "+
			"WHERE account_name = ?", titleCase(oper), c.acct)
		ChkErr(err)
		txt = fmt.Sprintf("Your real name recorded as: %s", oper)
	}
	return txt
}

func LoadReport(oper string, char string) []string {
	db := OpenDB()
	defer db.Close()

	var txts []string
	var txt string
	var c Char
	if oper == "" {
		query := "SELECT char_name, report_text, " +
			"DATETIME(report_time) " +
			"FROM loads WHERE boot_id = " +
			"(SELECT MAX(boot_id) FROM boots) " +
			"AND deleted = 'f' ORDER BY rowid"

		rows, err := db.Query(query)
		ChkErr(err)
		defer rows.Close()

		var found bool
		counter := 1
		for rows.Next() {
			var report string
			var date string
			ChkErr(rows.Scan(&c.name, &report, &date))
			txt = fmt.Sprintf(
				"%d: %s [%s at %s UTC]",
				counter, report, c.name, date,
			)
			txts = append(txts, txt)
			counter++
			found = true
		}
		ChkRows(rows)
		if !found {
			txts = append(txts, "No loads reported for current boot.")
		}
	} else if strings.Contains(oper, " ") {
		_, err := db.Exec("INSERT INTO loads "+
			"VALUES((SELECT MAX(boot_id) FROM boots), ?, ?, ?, 'f')",
			now().UTC(), oper, char)
		ChkErr(err)
		txts = append(txts, fmt.Sprintf("Load reported: %s", oper))
	} else {
		txts = append(txts, BadSyntax)
	}
	return txts
}

func LRDel(oper string) string {
	db := OpenDB()
	defer db.Close()

	num, err := strconv.Atoi(oper)
	if err != nil {
		return BadSyntax
	}

	// the same reports, in the same order, that lr lists
	query := "SELECT rowid, report_text FROM loads " +
		"WHERE deleted = 'f' " +
		"AND boot_id = (SELECT MAX(boot_id) FROM boots) ORDER BY rowid"

	rows, err := db.Query(query)
	ChkErr(err)
	defer rows.Close()

	var txt string
	var row int64
	report := ""
	counter := 1
	for rows.Next() {
		var id int64
		var text string
		ChkErr(rows.Scan(&id, &text))
		if counter == num {
			row = id
			report = text
		}
		counter++
	}
	ChkRows(rows)
	if counter > 1 {
		if report != "" {
			// by rowid: matching on report_time needed the stored time read
			// back in exactly the form it was written
			_, err = db.Exec("UPDATE loads SET deleted = 't' WHERE rowid = ?",
				row)
			ChkErr(err)
			txt = fmt.Sprintf("Load deleted: %s", report)
		} else {
			txt = "Invalid load report number."
		}
	} else {
		txt = "No loads reported for current boot."
	}
	return txt
}

var BadSyntax string = "Invalid syntax. For valid syntax: tell katumi ?, " +
	"tell katumi help <cmd>"

// The lines of the ? menu after the first, by the words each begins with. A
// command's group says which line it is on.
const (
	itemCmds   = "Find items"
	mobCmds    = "Find mobs"
	peopleCmds = "Find people"
	miscCmds   = "Misc"
)

// menu is the reply to ? and to help alone: an opening line, then a line for
// each group of commands, in the order tellCommands first names the groups,
// saying of each command what its entry there has as menu.
func menu() []string {
	lines := []string{"I am a Helper Bot (Beta). Each command I accept " +
		"has further help files available at: tell katumi help <cmd>"}
	at := make(map[string]int) // the line each group is on
	for _, c := range tellCommands() {
		n, ok := at[c.group]
		if !ok {
			at[c.group] = len(lines)
			lines = append(lines, c.group+": "+c.menu)
			continue
		}
		lines[n] += ", " + c.menu
	}
	return lines
}

// tellCommand is a command Katumi takes in a tell, with all that is said
// about it: a new command is one entry in tellCommands and nothing else.
type tellCommand struct {
	name string
	// group is the line of the ? menu the command is on (itemCmds and the
	// rest), and menu what that line says of it
	group, menu string
	// help is help's reply for the command, a tell or more to each string
	help []string
	// bare: it answers with nothing after it, as lr and help do. Sent
	// alone, any other command gets its help pointed out (see badCommand).
	bare bool
	// prefix: any word that starts with name is this command, as hidden?
	// is hidden
	prefix bool
	// reply is the answer to char's tell, oper being what followed the
	// command
	reply func(char, oper string) []string
	// hint, if the command has one, is what a reply cut short says after
	// its count of the tells left out
	hint func(oper string) string
}

// tellCommands are the commands ReplyTo takes, guessCommand picks from, help
// explains and the ? menu lists, in this order: of two commands as close to
// a typo, the first wins, and the menu names them as they come here. ? is
// help with nothing after it.
func tellCommands() []tellCommand {
	return []tellCommand{
		{name: "stat", group: itemCmds,
			menu: "Acronymed stats: stat <item name>",
			help: []string{"Syntax: tell katumi stat <item> -- " +
				"Example: tell katumi stat isha cloak -- " +
				"Katumi provides stat info for the item named, then for the " +
				"items that share its name, " + upTo(itemLimit) +
				", as Kegor numbers them: " +
				"a longsword 1, 2 and 3. Add the number for one alone: stat " +
				"longsword 2. " +
				"Use 'astat' for the long form, with keywords and flags. " +
				"The name search is fairly forgiving. Stats come from " +
				"Kegor's TorilDB, updated daily. Mwrite new stats to Kegor."},
			reply: func(_, oper string) []string {
				return Stat(oper)
			}},
		{name: "astat", group: itemCmds,
			menu: "Stats fully spelled out: astat <item name>",
			help: []string{"Syntax: tell katumi astat <item> -- " +
				"Example: tell katumi astat destruction sword -- " +
				"Katumi provides full " +
				"stat information for the item named, then the mobs known to " +
				"carry it, " + upTo(loadsOnLimit) +
				". Items that share its name follow, as with " +
				"stat. Use 'stat' for short " +
				"text. The name search is fairly forgiving."},
			reply: func(_, oper string) []string {
				return Astat(oper)
			}},
		{name: "fstat", group: itemCmds,
			menu: "Find items by attributes, slots, etc.: (for proper " +
				"usage, tell katumi help fstat)",
			help: fstatHelp(),
			reply: func(_, oper string) []string {
				return Fstat(oper)
			}},
		{name: "mstat", group: mobCmds,
			menu: "Stats and the eq they carry: mstat <mob name>",
			help: []string{"Syntax: tell katumi mstat <mob> -- " +
				"Example: tell katumi mstat pit fiend -- " +
				"Katumi provides stat info for the mob named: level, race, " +
				"size, " +
				"zone and flags, then the eq it's known to carry and the items " +
				"its quest uses. Mobs that share a name, like the bartender in " +
				"many zones, are listed together, " + upTo(mobLimit) +
				". The name search is " +
				"fairly forgiving. Stats come from Kegor's TorilDB, updated " +
				"daily."},
			reply: func(_, oper string) []string {
				return FindMob(oper)
			}},
		{name: "who", group: peopleCmds,
			menu: "Acct and char info: who <char/acct>",
			help: []string{"Syntax: tell katumi who <acct/char> " +
				"[class] [level] -- " +
				"Example: tell katumi who rynshana -- " +
				"Katumi provides the account name along with a list of every " +
				"known alt of the named character as a reply. Also works with " +
				"account names. Add a class, a level, or both, as for " +
				"clist, to list only the alts that fit -- " +
				"Example: tell katumi who rynshana 45+"},
			reply: func(_, oper string) []string {
				return Who(oper)
			}},
		{name: "clist", group: peopleCmds,
			menu: "clist <char/acct> [class] [level]",
			help: []string{"Syntax: tell katumi clist <acct/char> " +
				"[class] [level] -- " +
				"Example: tell katumi clist rynshana -- " +
				"Katumi provides a full " +
				"listing of every known alt belonging to <char>, including " +
				"race, " +
				"class, level, and date/time last seen, matching the format of " +
				"the 'char' command. Also works with account names.",
				"Katumi lists only the alts of a class, a level, " +
					"or both, given after the name in either order -- " +
					"Example: tell katumi clist rynshana cleric 50 -- " +
					"The class can be its who list abbreviation (cle) or the " +
					"start " +
					"of its name (necro), and the level a range (40-50) or a " +
					"lowest " +
					"(45+)."},
			reply: func(_, oper string) []string {
				return Clist(oper)
			}, hint: func(oper string) string {
				if len(strings.Fields(oper)) > 1 {
					return ""
				}
				return "To list fewer, add a class or level: clist " + oper +
					" cleric 50"
			}},
		{name: "char", group: peopleCmds, menu: "char <char>",
			help: []string{"Syntax: tell katumi char <char> -- " +
				"Example: tell katumi char rynshana -- " +
				"Katumi provides the account name along with full information " +
				"on the named character as a reply, " +
				"to include level, class, race, and date/time last seen."},
			reply: func(_, oper string) []string {
				return CharInfo(oper)
			}},
		{name: "find", group: peopleCmds,
			menu: "Show last online alt: find <char/acct>",
			help: []string{"Syntax: tell katumi find <acct/char> -- " +
				"Example: tell katumi find rynshana -- " +
				"Katumi provides the account name along with the last known " +
				"sighting of any of that character's alts. " +
				"If they have an alt online, " +
				"the time will measure in seconds. " +
				"Also works with account names."},
			reply: func(_, oper string) []string {
				return Find(oper)
			}},
		{name: "class", group: peopleCmds,
			menu: "Find level 50 alts of a class among people online: " +
				"class <class>",
			help: []string{"Syntax: tell katumi class <class> [level] -- " +
				"Example: tell katumi class cleric -- " +
				"Katumi lists the accounts online now with a level 50 alt of " +
				"that class: who each player is online as, so you know whom to " +
				"ask to fill a group slot, then those alts. Only alts of your " +
				"side of the racewar are listed (half-orcs count for both), and " +
				"none of your own. The class can be its who list abbreviation " +
				"(cle) or the start of its name (necro). For alts of another " +
				"level, add it: one level (49), a range (40-50) or a lowest " +
				"(45+)."},
			reply: func(char, oper string) []string {
				return FindClass(oper, char)
			}},
		{name: "name", group: peopleCmds, menu: "RL names: name <char/acct>",
			help: []string{"Syntax: tell katumi name <acct/char> -- " +
				"Example: tell katumi name rynshana -- " +
				"Katumi provides the real name the account's player shared " +
				"with 'addname', if they've shared one. Also works with " +
				"account names."},
			reply: func(_, oper string) []string {
				return Name(oper)
			}},
		{name: "addname", group: peopleCmds, menu: "addname <name>",
			help: []string{"Syntax: tell katumi addname <name> -- " +
				"Example: tell katumi addname Pat -- " +
				"Katumi records <name> as the real name for your account, " +
				"which anyone can then see with 'name'. Use addname again " +
				"to change it."},
			reply: func(char, oper string) []string {
				return []string{AddName(oper, char)}
			}},
		{name: "delalt", group: peopleCmds,
			menu: "Control your listing: delalt <char>",
			help: []string{"Syntax: tell katumi delalt <char> -- " +
				"Example: tell katumi delalt rynshana -- " +
				"Katumi no longer " +
				"provides information on the alt, removing it from 'clist', " +
				"'who', and 'find' commands. Only works for characters " +
				"attached to the same account requesting the removal."},
			reply: func(char, oper string) []string {
				return []string{DelAlt(oper, char)}
			}},
		{name: "addalt", group: peopleCmds, menu: "addalt <char>",
			help: []string{"Syntax: tell katumi addalt <char> -- " +
				"Example: tell katumi addalt rynshana -- " +
				"Katumi begins " +
				"providing information on the named alt, who had previously " +
				"been removed with 'delalt', adding the character back to " +
				"'clist', 'who', and 'find' commands. Only works for chars " +
				"attached to the same account."},
			reply: func(char, oper string) []string {
				return []string{AddAlt(oper, char)}
			}},
		{name: "help", group: miscCmds, bare: true,
			menu: "This message: ?, More info on each command: help <cmd>",
			help: []string{"Syntax: tell katumi help <cmd> -- " +
				"Example: tell katumi help stat -- " +
				"Katumi explains the command named. " +
				"For a list of every command: tell katumi ?"},
			reply: func(_, oper string) []string {
				if oper == "" {
					return menu()
				}
				return Help(oper)
			}},
		{name: "hidden", group: miscCmds, bare: true, prefix: true,
			menu: "Find out if you're hidden: hidden",
			help: []string{"Syntax: tell katumi hidden -- " +
				"Katumi sends a tell in reply " +
				"if she can see you. If you receive no reply, you are hidden. " +
				"Katumi has permanent detect invis to ensure that won't cause " +
				"issues."},
			reply: func(char, _ string) []string {
				// a char Katumi can't see tells her as Someone, and no
				// reply is how they know they're hidden
				if char == "Someone" {
					return nil
				}
				return []string{char + " is NOT hidden!"}
			}},
		{name: "lr", group: miscCmds, bare: true,
			menu: "Load reports for rares or global mobs: lr, lr <report>",
			help: []string{"Syntax: tell katumi lr -- " +
				"Katumi provides a list of load " +
				"reports for the current boot. This could be rares or quests " +
				"other players have found or completed. Use the 'lrdel' command " +
				"to remove bad or out of date reports.",
				"Syntax: tell katumi lr <report> -- " +
					"Example: tell katumi lr timestop gnome at ako village -- " +
					"Katumi adds <report> " +
					"to the list of load reports for the current boot. If you " +
					"find " +
					"a rare, global load, or complete a quest or the like, " +
					"report " +
					"it along with a location so other players will know!"},
			reply: func(char, oper string) []string {
				return LoadReport(oper, char)
			}},
		{name: "lrdel", group: miscCmds, menu: "lrdel <num>",
			help: []string{"Syntax: tell katumi lrdel <num> -- " +
				"Example: tell katumi lrdel 3 -- " +
				"Katumi removes the " +
				"numbered item from the load reports, if a quest is completed " +
				"or a rare killed, or a report found to be inaccurate. Please " +
				"do not abuse this command - this service helps everyone."},
			reply: func(_, oper string) []string {
				return []string{LRDel(oper)}
			}},
	}
}

// findCommand is the command cmd names, if it names one.
func findCommand(cmd string) (tellCommand, bool) {
	for _, c := range tellCommands() {
		if cmd == c.name || c.prefix && strings.HasPrefix(cmd, c.name) {
			return c, true
		}
	}
	return tellCommand{}, false
}

// ReplyTo is Katumi's reply to char's tell: a line for each tell she sends
// back, which katumi.tin runs.
func ReplyTo(char string, tell string) (tells []string) {
	// A lookup in toril.db that fails, as when the file is locked, ends
	// with fatal. The tell gets an answer all the same, so the player isn't
	// left waiting on nothing. Any other panic is a bug, and goes on up.
	defer func() {
		if r := recover(); r != nil {
			msg, ok := r.(fatalError)
			if !ok {
				panic(r)
			}
			log.Printf("Tell from %s failed: %s: %s\n", char, tell, msg)
			tells = []string{tellSafe("t "+char+" "+recordsDown) + "\n"}
		}
	}()

	oper := ""
	split := strings.SplitN(tell, " ", 2)
	cmd := strings.ToLower(split[0])
	if len(split) > 1 {
		oper = strings.TrimSpace(split[1])
	}
	if cmd == "?" { // help with nothing after it, whatever follows
		cmd, oper = "help", ""
	}

	txt := []string{BadSyntax}
	// what a reply cut short says after the count of tells left out
	hint := ""
	if c, ok := findCommand(cmd); ok && (oper != "" || c.bare) {
		txt = c.reply(char, oper)
		if c.hint != nil {
			hint = c.hint(oper)
		}
	} else if guess := bareItem(tell); guess != "" {
		// before badCommand: star sapphire ring is that ring, not a typo of
		// stat sapphire ring
		txt = append(txt, guess)
	} else if guess := badCommand(cmd, oper); guess != "" {
		txt = append(txt, guess)
	}
	for _, t := range txt {
		for _, part := range splitTell(t) {
			// katumi.tin runs the line as a tintin command, and a reply can
			// repeat what a player sent: 404s, load reports, real names
			tells = append(tells, tellSafe("t "+char+" "+part)+"\n")
		}
	}
	return capTells(char, tells, hint)
}

// maxReplyBytes is the most a reply to one tell sends the MUD. The MUD
// disconnects a character that sends it more than about 4 KB at once: 50
// tells of clist lines (about 3.8 KB) get through and 60 (4.6 KB) don't,
// while 80 short tells do. A clist or who of an account with dozens of alts
// runs past that, and so can class. The 1 KB to spare leaves room for
// anything else sent in the same moment. fstat's ten matches come to about
// 1 KB.
const maxReplyBytes = 3000

// capTells cuts a reply down to maxReplyBytes, counting each tell with the
// \r\n tintin ends it with. A reply cut short keeps as many tells as fit and
// ends with how many more there were, and hint, if there is one.
func capTells(char string, tells []string, hint string) []string {
	used := 0
	for _, t := range tells {
		used += len(t) + 1
	}
	if used <= maxReplyBytes {
		return tells
	}
	var kept []string
	used = 0
	for i, t := range tells {
		// keep this tell only if the count of the ones after it still fits
		if used+len(t)+1+len(moreTells(char, len(tells)-i-1, hint))+1 >
			maxReplyBytes {
			return append(kept, moreTells(char, len(tells)-i, hint))
		}
		kept = append(kept, t)
		used += len(t) + 1
	}
	return kept
}

// moreTells is the tell that ends a reply cut short, saying how many more
// tells there were, then hint, if there is one.
func moreTells(char string, more int, hint string) string {
	s := "s"
	if more == 1 {
		s = ""
	}
	if hint != "" {
		hint = " " + hint
	}
	return tellSafe(fmt.Sprintf(
		"t %s ...and %d more tell%s, too many to send at once.%s",
		char, more, s, hint)) + "\n"
}

// tellLimit is the most text katumi puts in a single tell.
const tellLimit = 300

// splitTell breaks a reply into as many pieces as it takes to keep each one
// within tellLimit, breaking at a space where there is one.
func splitTell(t string) []string {
	var parts []string
	for len(t) > tellLimit {
		cut := strings.LastIndex(t[:tellLimit+1], " ")
		if cut <= 0 {
			cut = tellLimit // no space to break at
		}
		if part := strings.TrimRight(t[:cut], " "); part != "" {
			parts = append(parts, part)
		}
		t = strings.TrimLeft(t[cut:], " ")
	}
	if t != "" || len(parts) == 0 {
		parts = append(parts, t)
	}
	return parts
}
