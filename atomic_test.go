package main

import (
	"bytes"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// newBotDB makes an empty toril.db from init_db.sql in a folder of its own
// and moves the test there until it ends.
func newBotDB(t *testing.T) {
	t.Helper()
	src, err := os.Getwd()
	chkErr(t, err)
	dir := t.TempDir()
	chkErr(t, os.Chdir(dir))
	t.Cleanup(func() { os.Chdir(src) })
	chkErr(t, exec.Command("sqlite3", "toril.db",
		".read "+strconv.Quote(filepath.Join(src, "init_db.sql"))).Run())
}

// count is what a query that gives one number gives.
func count(t *testing.T, query string, args ...any) int {
	t.Helper()
	db := OpenDB()
	defer db.Close()
	var n int
	chkErr(t, db.QueryRow(query, args...).Scan(&n))
	return n
}

// Several checks of a new boot that are written at once record one reboot,
// with one alert, which goes once toril.db is free again.
func Test_RebootOnce(t *testing.T) {
	newBotDB(t)
	db := OpenDB()
	defer db.Close()
	_, err := db.Exec("UPDATE boots SET boot_time = ?, uptime = '29:50:00'",
		time.Now().UTC().Add(-30*time.Hour))
	chkErr(t, err)
	before := count(t, "SELECT COUNT(*) FROM boots")

	var mu sync.Mutex
	alerts := 0
	defer func(was func()) { sendBootAlert = was }(sendBootAlert)
	sendBootAlert = func() {
		mu.Lock()
		defer mu.Unlock()
		alerts++
		if n := count(t, "SELECT COUNT(*) FROM boots"); n != before+1 {
			t.Errorf("%d boots saved when the alert goes, want %d",
				n, before+1)
		}
		// a write waits dbWait for whoever holds toril.db, then gives up
		if _, err := db.Exec("UPDATE boots SET uptime = uptime"); err != nil {
			t.Errorf("toril.db is held while the alert goes: %v", err)
		}
	}

	// Another process is writing as the checks come, so all of them are
	// under way before any can write.
	tx, err := db.Begin()
	chkErr(t, err)
	seen := time.Now()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if err := recover(); err != nil {
					t.Errorf("a check failed: %v", err)
				}
			}()
			Uptime("0:01:00", seen)
		}()
	}
	time.Sleep(500 * time.Millisecond)
	chkErr(t, tx.Rollback())
	wg.Wait()
	if n := count(t, "SELECT COUNT(*) FROM boots"); n != before+1 {
		t.Errorf("three checks of one new boot recorded %d boots", n-before)
	}
	if alerts != 1 {
		t.Errorf("three checks of one new boot sent %d alerts", alerts)
	}
}

// A new player whose char can't be saved has no account saved either, so the
// next try still welcomes them, and the log says nothing was added until it
// was.
func Test_NewCharWhole(t *testing.T) {
	newBotDB(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	c := func() *Char {
		return &Char{name: "Newbie", lvl: 1, class: "Tinker ",
			race: "Human", acct: "Fresh"}
	}
	func() {
		defer func() {
			if _, ok := recover().(fatalError); !ok {
				t.Error("a char of a class that isn't in the DB was saved")
			}
		}()
		c().who()
	}()
	if n := count(t, "SELECT COUNT(*) FROM accounts "+
		"WHERE account_name = 'Fresh'"); n != 0 {
		t.Error("the account was saved without its char")
	}
	if strings.Contains(logged.String(), "New ") {
		t.Errorf("the log names what wasn't saved: %s", logged.String())
	}

	db := OpenDB()
	_, err := db.Exec("INSERT INTO classes SELECT 'Tinker', 'Tin', " +
		"class_type, 'ANTI-TINKER' FROM classes LIMIT 1")
	chkErr(t, err)
	chkErr(t, db.Close())
	chk(t, "a new player's second try", []string{
		"nhc Welcome, Newbie. If you have any questions, " +
			"feel free to ask on this channel."}, c().who())
	for _, line := range []string{"New acct: @Fresh",
		"New char: [1 Tinker] Newbie (Human) (@Fresh) seen "} {
		if strings.Count(logged.String(), line) != 1 {
			t.Errorf("the log doesn't say %q once: %s", line, logged.String())
		}
	}
}

// Reading an fstat search guesses at none of the fields it can't read, which
// takes far longer than reading them: the site is sent searches thousands of
// fields long, and shows no guess.
func Test_FstatGuessesLate(t *testing.T) {
	const fields = 2000
	search := strings.Repeat("abcdefg,", fields)
	best := func(run func()) time.Duration {
		least := time.Hour
		for range 3 {
			start := time.Now()
			run()
			least = min(least, time.Since(start))
		}
		return least
	}
	reading := best(func() {
		if n := len(readFstat(search).unread()); n != fields {
			t.Fatalf("%d of %d fields unread", n, fields)
		}
	})
	guessing := best(func() {
		for range fields / 4 {
			guessField("abcdefg")
		}
	})
	if reading > guessing {
		t.Errorf("reading %d fields took %v, and guessing at a quarter of "+
			"them %v", fields, reading, guessing)
	}
}
