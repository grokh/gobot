package main

import (
	"database/sql"
	"os"
	"slices"
	"testing"
	"time"
)

func Test_Guesses(t *testing.T) {
	for _, c := range []struct {
		a, b string
		n    int
	}{
		{"stud", "stud", 0}, {"stdu", "stud", 1}, {"teh", "the", 1},
		{"stats", "stat", 1}, {"kriik", "kri'ik", 1}, {"", "abc", 3},
		{"kitten", "sitting", 3},
	} {
		if n := edits(c.a, c.b); n != c.n {
			t.Errorf("edits(%q, %q) check failed: %d, not %d", c.a, c.b, n,
				c.n)
		}
	}

	for cmd, good := range map[string]string{
		"stats": "stat", "STAT": "stat", "astats": "astat", "fsat": "fstat",
		"mstats": "mstat", "hlep": "help", "clsit": "clist",
		"addnmae": "addname", "delaltt": "delalt", "stat,": "stat",
		// words players use for a command, no typo of it
		"id": "stat", "identify": "stat", "ID": "stat", "add": "addalt",
		"del": "delalt", "alt": "clist", "alts": "clist", "last": "find",
		// too far from any command to be a typo of one
		"hello": "", "blah": "", "hi": "", "": "",
	} {
		if guess := guessCommand(cmd); guess != good {
			t.Errorf("guessCommand(%q) check failed: %q, not %q", cmd, guess,
				good)
		}
	}

	for word, good := range map[string][]string{
		"rubies": {"rubies", "ruby"}, "ruby": {"ruby", "rubies"},
		"gauntlets": {"gauntlets", "gauntlet"}, "mages": {"mages", "mage"},
		"torches": {"torches", "torch"}, "boxes": {"boxes", "box"},
		"traveling": {"traveling", "travel"},
		// too little left to go by, or nothing to take off
		"ties": {"ties"}, "gas": {"gas"}, "king": {"king"}, "sky": {"sky"},
		"glass": {"glass"}, "cloak": {"cloak"},
	} {
		if forms := looseForms(word); !slices.Equal(forms, good) {
			t.Errorf("looseForms(%q) check failed: %q, not %q", word, forms,
				good)
		}
	}
}

// Test_LooseGuesses checks the guesses for an item lookup whose words are
// all in names, or near none, against names shaped like Kegor's: the ones
// that fit apostrophes, plurals and dots aside, and the ones that fit all
// but one word. It checks too that a tell that is only an item's name is
// offered with stat in front, ahead of a guess at its first word.
func Test_LooseGuesses(t *testing.T) {
	var items []dbRow
	for _, name := range []string{
		"a belt of the mind's eye", "a necklace of hag's teeth",
		"a chainmail earring studded with rubies",
		"a midnight-blue chainmail earring", "a small travel pouch",
		"a vial of undulating weirdness", "etched iron tail plating",
		"a star sapphire ring", "a black leather belt",
		"a black leather cap", "a black leather vest",
		"a black leather whip", "a ruby ring", "a torch", "a giants girdle",
		"a giant's toe",
	} {
		items = append(items, dbRow{"name": name, "short_stats": name})
	}
	src, err := os.Getwd()
	chkErr(t, err)
	chkErr(t, os.Chdir(t.TempDir()))
	defer os.Chdir(src)
	chkErr(t, os.MkdirAll("logs", 0750))
	writeItemDB(t, itemDBFile, items)
	db, err := OpenItemDB()
	chkErr(t, err)
	defer db.Close()

	for oper, good := range map[string]string{
		// apostrophes aside, in the lookup or the name
		"belt minds eye":  "Did you mean a belt of the mind's eye?",
		"necklace hags":   "Did you mean a necklace of hag's teeth?",
		"hag's tooth":     "",
		"belt mi'nds eye": "Did you mean a belt of the mind's eye?",
		// an apostrophe the name lacks, in a word another name has
		"giant's girdle": "Did you mean a giants girdle?",
		// a typo fixed, then apostrophes aside
		"blet minds eye": "Did you mean a belt of the mind's eye?",
		// a plural for a singular, and the other way
		"chainmail earring ruby": "Did you mean a chainmail earring " +
			"studded with rubies?",
		"rubies ring": "Did you mean a ruby ring or a chainmail earring " +
			"studded with rubies?",
		"torches":         "Did you mean a torch?",
		"traveling pouch": "Did you mean a small travel pouch?",
		// dots for spaces, as the game's commands take them
		"etched.iron.plating": "Did you mean etched iron tail plating?",
		"iron.plating etched": "Did you mean etched iron tail plating?",
		// all but one word of three or more
		"potion of undulating weirdness": "Did you mean a vial of " +
			"undulating weirdness?",
		"sapphire star necklace": "Did you mean a star sapphire ring?",
		// but not of two
		"undulating potion": "",
		"sapphire necklace": "",
		// nor when more than guessLimit names fit all but one
		"black leather potion": "",
		// two words missing
		"potion of undulating madness": "",
	} {
		guess, err := guessNames(db, "eq", oper)
		chkErr(t, err)
		if guess != good {
			t.Errorf("guessNames(%q) check failed: %q, not %q", oper, guess,
				good)
		}
	}
	// up to guessLimit names that fit all but one word, shortest first
	guess, err := guessNames(db, "eq", "leather cap whip")
	chkErr(t, err)
	if good := "Did you mean a black leather cap or a black leather whip?"; guess != good {
		t.Errorf("guessNames(leather cap whip) check failed: %q, not %q",
			guess, good)
	}

	bad := "t Yog " + BadSyntax + "\n"
	for tell, good := range map[string][]string{
		// the whole tell is the ring: star is no typo of stat here
		"star sapphire ring": {bad, "t Yog Did you mean 'tell katumi stat " +
			"star sapphire ring'?\n"},
		"a  Star Sapphire  ring ": {bad, "t Yog Did you mean 'tell katumi " +
			"stat a Star Sapphire ring'?\n"},
		"mind's eye": {bad, "t Yog Did you mean 'tell katumi stat " +
			"mind's eye'?\n"},
		// words of two names, part of a word, one word, and chat
		"star leather":  {bad, "t Yog Did you mean 'tell katumi stat leather'?\n"},
		"sapph ring":    {bad},
		"sapphire":      {bad},
		"thanks a lot!": {bad},
	} {
		chk(t, "ReplyTo(Yog, "+tell+")", good, ReplyTo("Yog", tell))
	}
}

// testCharGuesses checks the guesses who, clist, char, find and name give
// for a name they can't find, against chars put in toril.db for it and
// taken out again: those seen lately whose names it is a typo or the start
// of.
func testCharGuesses(t *testing.T, db *sql.DB) {
	seen := func(ago time.Duration) string {
		return now().UTC().Add(-ago).Format("2006-01-02 15:04:05.000000000-07:00")
	}
	day := 24 * time.Hour
	alts := []struct {
		acct, name, vis string
		ago             time.Duration
	}{
		{"Lilith", "Lilithelle", "t", time.Hour},
		{"Lilith", "Lilabipple", "t", 2 * time.Hour},
		{"Lily", "Lilypad", "t", 3 * time.Hour},
		{"Lilith", "Lilahidden", "f", time.Minute},
		{"Lilith", "Liloldster", "t", guessSeen + day},
		{"Jerth", "Jerthalenkor", "t", 3 * day},
		{"Jerth", "Jarth", "t", 2 * day},
		{"Mira", "Mira", "t", 5 * day},
		{"Mira", "Mirabella", "t", 9 * day},
		{"Mira", "Mirabelle", "t", day},
		{"Olden", "Oldenmoor", "t", guessSeen + day},
	}
	for _, a := range alts {
		_, err := db.Exec("INSERT OR IGNORE INTO accounts (account_name) "+
			"VALUES (?)", a.acct)
		chkErr(t, err)
		_, err = db.Exec("INSERT INTO chars VALUES (?, ?, 'Cleric', "+
			"'Human', 50, ?, ?)", a.acct, a.name, seen(a.ago), a.vis)
		chkErr(t, err)
	}
	defer func() {
		for _, a := range alts {
			_, err := db.Exec("DELETE FROM chars WHERE account_name = ?",
				a.acct)
			chkErr(t, err)
			_, err = db.Exec("DELETE FROM accounts WHERE account_name = ?",
				a.acct)
			chkErr(t, err)
		}
	}()

	both := "character or account"
	for tell, good := range map[string][]string{
		// a typo: two letters swapped, in a name long enough for two edits
		"who liltihelle": {both, "liltihelle", "Lilithelle"},
		"find Lilithele": {both, "Lilithele", "Lilithelle"},
		// clist's name is its first word
		"clist liltihelle cleric 50": {both, "liltihelle", "Lilithelle"},
		"name lilithellee":           {both, "lilithellee", "Lilithelle"},
		"char lilithell":             {"character", "lilithell", "Lilithelle"},
		// the start of a name; of names as near, the latest seen first, up
		// to guessLimit of them (Lilypad and @Lily are left out), and never
		// a hidden alt or one not seen lately
		"who lil":    {both, "lil", "Lilithelle, @Lilith or Lilabipple"},
		"who jert":   {both, "jert", "@Jerth or Jerthalenkor"},
		"who jearth": {both, "jearth", "Jarth or @Jerth"},
		// one edit comes before two, whichever was seen later
		"who mirabela": {both, "mirabela", "Mirabella or Mirabelle"},
		// an account whose char of that name is offered is that char
		"who mirra": {both, "mirra", "Mira"},
		// a short name gets one edit, not two
		"who jrath": {both, "jrath", "Jarth"},
		"who joth":  {both, "joth", ""},
		// too short to be the start of anything
		"who li": {both, "li", ""},
		// near only a char not seen lately, or a hidden one
		"who oldenmor":   {both, "oldenmor", ""},
		"who liloldste":  {both, "liloldste", ""},
		"who lilahiddem": {both, "lilahiddem", ""},
		// not one name
		"find addalt lilithele": {both, "addalt lilithele", ""},
		"who lilithele2":        {both, "lilithele2", ""},
	} {
		want := []string{"t Yog 404 " + good[0] + " not found: " + good[1] +
			"\n"}
		if good[2] != "" {
			want = append(want, "t Yog Did you mean "+good[2]+"?\n")
		}
		chk(t, "ReplyTo(Yog, "+tell+")", want, ReplyTo("Yog", tell))
	}
	// a char that is there gets no guess
	chk(t, "ReplyTo(Yog, who mira)",
		[]string{"t Yog @Mira: Mira, Mirabella, Mirabelle\n"},
		ReplyTo("Yog", "who mira"))
}

// testGuesses checks the guesses tells get against the test TorilDB.db.
func testGuesses(t *testing.T) {
	checks := []struct {
		tell string
		good []string
	}{
		{"stat infernal stileto", []string{
			"t Yog 404 item not found: infernal stileto\n",
			"t Yog Did you mean the infernal stiletto of bane?\n"}},
		{"astat lordly plaet", []string{
			"t Yog 404 item not found: lordly plaet\n",
			"t Yog Did you mean a suit of lordly plate?\n"}},
		// the shortest first, as stat would find them
		{"stat mithril stdu", []string{
			"t Yog 404 item not found: mithril stdu\n",
			"t Yog Did you mean a tiny mithril stud or a tiny mithril stud " +
				"set with a ruby?\n"}},
		// mobs go by their names without Kegor's numbers
		{"mstat kriik", []string{
			"t Yog 404 mob not found: kriik\n",
			"t Yog Did you mean the pit fiend, Kri'ik?\n"}},
		{"mstat bartendr", []string{
			"t Yog 404 mob not found: bartendr\n",
			"t Yog Did you mean the bartender?\n"}},
		// a word near none in the names
		{"stat stiletto blah",
			[]string{"t Yog 404 item not found: stiletto blah\n"}},
		// words that are all in names, just not in the same one
		{"stat ruby longsword",
			[]string{"t Yog 404 item not found: ruby longsword\n"}},
		{"stats infernal stiletto", []string{"t Yog " + BadSyntax + "\n",
			"t Yog Did you mean 'tell katumi stat infernal stiletto'?\n"}},
		{"stat", []string{"t Yog " + BadSyntax + "\n",
			"t Yog See 'tell katumi help stat'.\n"}},
		{"help stats", []string{"t Yog 404 help file not found: stats\n",
			"t Yog Did you mean 'tell katumi help stat'?\n"}},
		// a nickname for a command
		{"id infernal stiletto", []string{"t Yog " + BadSyntax + "\n",
			"t Yog Did you mean 'tell katumi stat infernal stiletto'?\n"}},
		{"del tom", []string{"t Yog " + BadSyntax + "\n",
			"t Yog Did you mean 'tell katumi delalt tom'?\n"}},
		{"id", []string{"t Yog " + BadSyntax + "\n",
			"t Yog See 'tell katumi help stat'.\n"}},
		{"stats", []string{"t Yog " + BadSyntax + "\n",
			"t Yog Did you mean 'tell katumi stat'?\n"}},
		{"help alt", []string{"t Yog 404 help file not found: alt\n",
			"t Yog Did you mean 'tell katumi help clist'?\n"}},
		// an item's name with no command: stat is offered, never run
		{"infernal stiletto of bane", []string{"t Yog " + BadSyntax + "\n",
			"t Yog Did you mean 'tell katumi stat infernal stiletto of " +
				"bane'?\n"}},
		{"ring evil", []string{"t Yog " + BadSyntax + "\n",
			"t Yog Did you mean 'tell katumi stat ring evil'?\n"}},
		// not whole words of one name, and one word alone
		{"infernal stilet", []string{"t Yog " + BadSyntax + "\n"}},
		{"evil plate", []string{"t Yog " + BadSyntax + "\n"}},
		{"stiletto", []string{"t Yog " + BadSyntax + "\n"}},
		// a plural, and a word too many
		{"stat mithril studs ruby", []string{
			"t Yog 404 item not found: mithril studs ruby\n",
			"t Yog Did you mean a tiny mithril stud set with a ruby?\n"}},
		{"stat lordly plate armor", []string{
			"t Yog 404 item not found: lordly plate armor\n",
			"t Yog Did you mean a suit of lordly plate?\n"}},
		{"mstat fire.giant", []string{"t Yog 404 mob not found: fire.giant\n",
			"t Yog Did you mean a fire giant?\n"}},
	}
	for _, c := range checks {
		chk(t, "ReplyTo(Yog, "+c.tell+")", c.good, ReplyTo("Yog", c.tell))
	}
	// -item, which Ynnd's ASSOC stat runs, doesn't guess
	chk(t, "FindItem(infernal stileto)",
		[]string{"404 item not found: infernal stileto"},
		FindItem("infernal stileto", "short_stats"))

	// a guessed name is TorilDB.db's text, so it comes back tintin-safe, the
	// @ included, which would make a tell of the rest of it
	db, err := sql.Open("sqlite3", itemDBFile)
	chkErr(t, err)
	defer db.Close()
	insertRows(t, db, "mobs", []dbRow{{"name": "a gargoyle of @doom; {x}",
		"zone": "Waterdeep", "short_stats": "a gargoyle", "long_stats": ""}})
	chk(t, "ReplyTo(Yog, mstat gargoyle of dom)", []string{
		"t Yog 404 mob not found: gargoyle of dom\n",
		"t Yog Did you mean a gargoyle of doom, (x)?\n"},
		ReplyTo("Yog", "mstat gargoyle of dom"))
	_, err = db.Exec("DELETE FROM mobs WHERE name LIKE 'a gargoyle of %'")
	chkErr(t, err)

	// a row Kegor has no stats for isn't an answer, however near its name:
	// the loose lookup goes on to the nearest that has some
	insertRows(t, db, "eq", []dbRow{
		{"name": "a statless wand", "short_stats": "", "long_stats": ""},
		{"name": "a statless wand of ice", "short_stats": "a statless wand " +
			"of ice * Wt:1", "long_stats": "a statless wand of ice"}})
	insertRows(t, db, "mobs", []dbRow{
		{"name": "a statless ogre", "zone": "Waterdeep", "short_stats": "",
			"long_stats": ""},
		{"name": "a statless ogre chief", "zone": "Waterdeep",
			"short_stats": "a statless ogre chief * L50",
			"long_stats":  "a statless ogre chief"}})
	chk(t, "ReplyTo(Yog, stat statless wand)",
		[]string{"t Yog a statless wand of ice * Wt:1\n"},
		ReplyTo("Yog", "stat statless wand"))
	chk(t, "ReplyTo(Yog, mstat statless ogr)",
		[]string{"t Yog a statless ogre chief * L50\n"},
		ReplyTo("Yog", "mstat statless ogr"))
	for _, table := range []string{"eq", "mobs"} {
		_, err = db.Exec("DELETE FROM " + table +
			" WHERE name LIKE 'a statless %'")
		chkErr(t, err)
	}
}
