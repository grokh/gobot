package main

import (
	"database/sql"
	"log"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Katumi's guesses at what a tell meant (issue #22): the command a mistyped
// one is a typo of, stat for a tell that is only an item's name, and the
// names a stat, astat, mstat, who, clist, char, find or name that found
// nothing was likely after. They're only ever suggestions: a guessed command
// is never run, since some of them change what Katumi keeps.

// typoEdits is how many edits a word can be from the one it's taken for a
// typo of: one for a word of up to six letters, two for a longer one. So
// stats is stat, but hello isn't help.
func typoEdits(word string) int {
	if len([]rune(word)) < 7 {
		return 1
	}
	return 2
}

// edits is how many letters it takes to add, drop, change, or swap with the
// next one, to make a into b: the optimal string alignment distance, so a
// swap like stdu for stud is one edit, not two.
func edits(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			change := 1
			if ra[i-1] == rb[j-1] {
				change = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+change)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// nicknames are words players use for a command that are no typo of its
// name, each seen in tells: id for stat, del for delalt.
var nicknames = map[string]string{
	"id": "stat", "identify": "stat",
	"add": "addalt", "del": "delalt",
	"alt": "clist", "alts": "clist",
	"last": "find",
}

// guessCommand is the command in tellCommands that cmd is a nickname of, or
// else the one it is closest to, if it's near enough to be a typo of it:
// stats is stat and fsat fstat. It's "" if cmd is near none.
func guessCommand(cmd string) string {
	cmd = strings.ToLower(cmd)
	if name, ok := nicknames[cmd]; ok {
		return name
	}
	best, most := "", typoEdits(cmd)
	for _, c := range tellCommands() {
		if e := edits(cmd, c.name); e <= most {
			best, most = c.name, e-1
		}
	}
	return best
}

// badCommand is the reply's line after BadSyntax for a tell whose command
// Katumi doesn't take: the tell with the command it looks like a typo of,
// or the command's help, if all it lacks is what to look up, or it's a
// nickname sent alone. It's "" if there's nothing to suggest.
func badCommand(cmd string, oper string) string {
	guess := guessCommand(cmd)
	_, nickname := nicknames[strings.ToLower(cmd)]
	switch {
	case guess == "":
		return ""
	case guess == strings.ToLower(cmd), nickname && oper == "":
		return "See 'tell katumi help " + guess + "'."
	}
	return "Did you mean 'tell katumi " + strings.TrimSpace(guess+" "+oper) +
		"'?"
}

// nameEdge is what nameWords trims from the ends of a word in a name.
const nameEdge = `,.;:!?()"`

// nameWords are the words of a name in lower case, without the punctuation
// around them.
func nameWords(lower string) []string {
	var words []string
	for _, w := range strings.Fields(lower) {
		if w = strings.Trim(w, nameEdge); w != "" {
			words = append(words, w)
		}
	}
	return words
}

// bareItem is the reply's line after BadSyntax for a tell that is an item's
// name with no command before it: the tell with stat in front. The tell has
// to be two words or more, each of them a whole word of the one name, so
// that chat sent to Katumi by mistake gets no guess: "good bot" is no
// bottle of good wine. It's "" for any other tell, and when TorilDB.db
// can't be read.
func bareItem(tell string) string {
	words := strings.Fields(strings.ToLower(tell))
	if len(words) < 2 {
		return ""
	}
	db, err := OpenItemDB()
	if err != nil {
		return ""
	}
	defer db.Close()
	_, lower, err := tableNames(db, "eq")
	if err != nil {
		log.Printf("%s: guessing at %s: %v\n", itemDBFile, tell, err)
		return ""
	}
	for _, l := range lower {
		in := nameWords(l)
		whole := true
		for _, w := range words {
			if !slices.Contains(in, w) {
				whole = false
				break
			}
		}
		if whole {
			return "Did you mean 'tell katumi stat " +
				strings.Join(strings.Fields(tell), " ") + "'?"
		}
	}
	return ""
}

// noName is the reply to a tell that looked oper up in table (eq or mobs)
// and found nothing: the 404 for what it was after (item or mob), then the
// names in the table that oper was likely meant for, if there are any
// (guessNames). The lookup that came up empty calls it, so the miss is acted
// on where it's known, and nothing has to read a 404 back out of a reply.
func noName(db *sql.DB, table, what, oper string) []string {
	txt := []string{NotFound(what, oper)}
	guess, err := guessNames(db, table, oper)
	if err != nil {
		log.Printf("%s: guessing at %s: %v\n", itemDBFile, oper, err)
		return txt
	}
	if guess != "" {
		txt = append(txt, tintinSafe(guess))
	}
	return txt
}

// guessLimit is the most names a guess offers.
const guessLimit = 3

// tableNames are the names in table (eq or mobs), each once, and the same
// names in lower case. Mobs go by their names without Kegor's numbers.
func tableNames(db *sql.DB, table string) (names, lower []string, err error) {
	rows, err := db.Query("SELECT name FROM " + table)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, nil, err
		}
		if table == "mobs" { // the bartender 12 is the bartender
			name = strings.TrimRight(strings.TrimRight(name, "0123456789"), " ")
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		lower = append(lower, strings.ToLower(name))
	}
	return names, lower, rows.Err()
}

// guessNames is the line suggesting what a lookup of oper in table (eq or
// mobs) that found nothing was after. Each of oper's words that's in no
// name is taken for a typo of the word in the names closest to it, the
// commonest if several are as close, and the line offers the names that
// have every word once those are fixed, the shortest first, as stat would.
// If that finds none, it offers the names that fit loosely (looseNames).
// It's "" if nothing fits either way.
func guessNames(db *sql.DB, table string, oper string) (string, error) {
	names, lower, err := tableNames(db, table)
	if err != nil {
		return "", err
	}
	used := make(map[string]int) // how many names each word is in
	for _, l := range lower {
		for _, w := range nameWords(l) {
			used[w]++
		}
	}

	words := strings.Fields(strings.ToLower(oper))
	fixed := false // a word was read as a typo
	for n, w := range words {
		if inAny(lower, w) {
			continue
		}
		most := typoEdits(w)
		best, bestEdits := "", most+1
		for v, count := range used {
			if len(v) < len(w)-most || len(v) > len(w)+most {
				continue
			}
			e := edits(w, v)
			closer := e < bestEdits
			asClose := e == bestEdits && best != "" &&
				(count > used[best] || count == used[best] && v < best)
			if closer || asClose {
				best, bestEdits = v, e
			}
		}
		if best == "" {
			// near no word: left as it is, it fits no name but a loose one
			continue
		}
		words[n] = best
		fixed = true
	}

	var guesses []string
	if fixed {
		for n, l := range lower {
			if hasAll(l, words) {
				guesses = append(guesses, names[n])
			}
		}
	}
	if len(guesses) == 0 {
		guesses = looseNames(names, lower, words)
	}
	if len(guesses) == 0 {
		return "", nil
	}
	sort.Slice(guesses, func(a, b int) bool {
		if len(guesses[a]) != len(guesses[b]) {
			return len(guesses[a]) < len(guesses[b])
		}
		return guesses[a] < guesses[b]
	})
	if len(guesses) > guessLimit {
		guesses = guesses[:guessLimit]
	}
	return "Did you mean " + orList(guesses) + "?", nil
}

// fold is s without its apostrophes, so minds is mind's and hags hag's.
func fold(s string) string {
	return strings.NewReplacer("'", "", "’", "").Replace(s)
}

// shortestStem is the least that's left of a word once looseForms takes
// its ending off.
const shortestStem = 3

// looseForms are the forms of a folded word a loose match takes for it: the
// word, its singular if it looks plural (rubies is ruby, torches torch,
// gauntlets gauntlet), its plural if it ends in y (ruby is rubies), and
// what it has before -ing (traveling is travel).
func looseForms(w string) []string {
	forms := []string{w}
	add := func(stem, end string) {
		if len(stem) >= shortestStem {
			forms = append(forms, stem+end)
		}
	}
	switch {
	case strings.HasSuffix(w, "ies"):
		add(strings.TrimSuffix(w, "ies"), "y")
	case strings.HasSuffix(w, "ses"), strings.HasSuffix(w, "xes"),
		strings.HasSuffix(w, "zes"), strings.HasSuffix(w, "ches"),
		strings.HasSuffix(w, "shes"):
		add(strings.TrimSuffix(w, "es"), "")
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		add(strings.TrimSuffix(w, "s"), "")
	case strings.HasSuffix(w, "ing"):
		add(strings.TrimSuffix(w, "ing"), "")
	case strings.HasSuffix(w, "y"):
		add(strings.TrimSuffix(w, "y"), "ies")
	}
	return forms
}

// looseNames are the names a lookup that found nothing, typos fixed or not,
// may still have been after. words are the lookup's, in lower case. A name
// fits a word loosely if it has one of the word's looseForms, apostrophes
// aside in both, and a word with dots in it is read as the words between
// them, the way the game's own commands take etched.iron.plating. The names
// that fit every word are offered. Failing that, for a lookup of three
// words or more, so are the names that fit all but one of them, as a vial
// of undulating weirdness does a potion of it, but only if no more than
// guessLimit do: a word too many that leaves the lookup fitting dozens of
// names says nothing about which was meant.
func looseNames(names, lower, words []string) []string {
	var forms [][]string
	for _, w := range words {
		for _, part := range strings.Split(fold(w), ".") {
			if part != "" {
				forms = append(forms, looseForms(part))
			}
		}
	}
	if len(forms) == 0 {
		return nil
	}
	var all, butOne []string
	for n, l := range lower {
		l = fold(l)
		missing := 0
		for _, f := range forms {
			if !slices.ContainsFunc(f, func(form string) bool {
				return strings.Contains(l, form)
			}) {
				missing++
			}
			if missing > 1 {
				break
			}
		}
		switch missing {
		case 0:
			all = append(all, names[n])
		case 1:
			butOne = append(butOne, names[n])
		}
	}
	switch {
	case len(all) > 0:
		return all
	case len(forms) >= 3 && len(butOne) <= guessLimit:
		return butOne
	}
	return nil
}

// noChar is the reply of a lookup in chars that found no one called name:
// the 404 for what it was after (character, or character or account), then
// the names it was likely meant for, if there are any (guessChars). name is
// what the command looked up: clist's is the first word of what it was sent.
// Only a name that's all letters gets a guess. As with noName, the lookup
// that came up empty calls it.
func noChar(db *sql.DB, what, name string) []string {
	txt := []string{NotFound(what, name)}
	if name == "" || strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r)
	}) {
		return txt
	}
	guess, err := guessChars(db, name)
	if err != nil {
		log.Printf("toril.db: guessing at %s: %v\n", name, err)
		return txt
	}
	if guess != "" {
		txt = append(txt, guess)
	}
	return txt
}

// shortestPrefix is the fewest letters guessChars takes for the start of a
// longer name.
const shortestPrefix = 3

// guessSeen is how lately a char has to have been on the who list for
// guessChars to offer it. Katumi knows tens of thousands of chars, so a
// short name is one letter from dozens of them, and most names she can't
// find are no typo: the char is hidden, or new to her. The players asked
// after are nearly all ones playing now, and few enough of those have been
// on in a month that a name near the one asked for is likely the one meant.
const guessSeen = 30 * 24 * time.Hour

// guessChars is the line suggesting who a lookup of name that found no one
// was after: up to guessLimit visible chars seen within guessSeen, and
// their accounts, whose names name is a typo of (typoEdits) or the start
// of. The nearest come first, a name it starts counting as one edit away,
// and of those as near, the one seen latest. An account goes by its name
// with an @, unless a char of that name is offered too. It's "" if no name
// is near. Hidden alts are never offered.
func guessChars(db *sql.DB, name string) (string, error) {
	since := now().UTC().Add(-guessSeen).Format("2006-01-02 15:04:05.000")
	rows, err := db.Query("SELECT char_name, account_name FROM chars "+
		"WHERE vis = 't' AND JULIANDAY(last_seen) > JULIANDAY(?) "+
		"ORDER BY JULIANDAY(last_seen) DESC, char_name", since)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	name = strings.ToLower(name)
	most := typoEdits(name)
	// away is how far a name is from the one looked up, or -1 if too far
	away := func(n string) int {
		n = strings.ToLower(n)
		if len(n) >= len(name)-most && len(n) <= len(name)+most {
			if e := edits(name, n); e <= most {
				return e
			}
		}
		if len(name) >= shortestPrefix && strings.HasPrefix(n, name) {
			return 1
		}
		return -1
	}
	type near struct {
		name string
		away int
	}
	var found []near
	seen := make(map[string]bool) // chars, in lower case, and @accounts
	for rows.Next() {
		var char, acct string
		if err := rows.Scan(&char, &acct); err != nil {
			return "", err
		}
		if e := away(char); e >= 0 && !seen[strings.ToLower(char)] {
			seen[strings.ToLower(char)] = true
			found = append(found, near{char, e})
		}
		if e := away(acct); e >= 0 && !seen["@"+strings.ToLower(acct)] {
			seen["@"+strings.ToLower(acct)] = true
			found = append(found, near{"@" + acct, e})
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	// the rows came latest seen first, and a stable sort keeps that order
	// among names as near
	sort.SliceStable(found, func(a, b int) bool {
		return found[a].away < found[b].away
	})
	var guesses []string
	for _, f := range found {
		// an account whose own char of that name is offered is that char
		if strings.HasPrefix(f.name, "@") &&
			seen[strings.ToLower(strings.TrimPrefix(f.name, "@"))] {
			continue
		}
		if guesses = append(guesses, f.name); len(guesses) == guessLimit {
			break
		}
	}
	if len(guesses) == 0 {
		return "", nil
	}
	return "Did you mean " + orList(guesses) + "?", nil
}

// inAny is whether any of names has word in it.
func inAny(names []string, word string) bool {
	for _, n := range names {
		if strings.Contains(n, word) {
			return true
		}
	}
	return false
}

// hasAll is whether name has every one of words in it.
func hasAll(name string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(name, w) {
			return false
		}
	}
	return true
}

// orList is a list in words: a, a or b, a, b or c.
func orList(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " +
		items[len(items)-1]
}
