# gobot

Katumi, a helper bot for TorilMUD, and the TorilEQ item search at grokh.com/torileq/. It is one Go program (`package main`, no subpackages) that tintin++ runs once for each event. README.md describes all of it: read it before changing how anything behaves, and update it in the same change.

## Checks

    gofmt -l .                       # must print nothing
    go vet ./... && go test ./...

- They need gcc, since go-sqlite3 compiles SQLite, and the `sqlite3` CLI. The first run takes about a minute.
- `Test_Tintin` runs `katumi.tin` in tt++ 2.02.20 or later, and skips without one. `go test -short` leaves it out.
- CI (`.github/workflows/ci.yml`) runs the same checks on every pull request, and fails if `Test_Tintin` skips.
- The README's last line lists what the server runs. `Test_ReadmeVersions` holds its Go and tintin++ to the workflow's `GO_VERSION` and `TINTIN_COMMIT`, and its go-sqlite3 and SQLite to `go.mod` and the library built in, so change them together. Go is written without a patch level (`1.27`), because nothing here knows the server's. Debian and the sqlite3 CLI can only be read on the server, so look there before changing either.
- `staticcheck ./...` and `shellcheck *.sh` print nothing either. CI doesn't run them, so run them where they are installed and keep it that way.
- `ChkErr` and `fatal` panic with a `fatalError`. `main` ends the run on one as `log.Fatal` would, logging it under the run's flags (`endRun`), `ReplyTo` answers the tell with `recordsDown` instead, and the site answers 500. Call `fatal`, not `log.Fatal`, which ends the program at once, without the run's name: in `Test_All`, whose log goes to `logs/test.log`, one that fails would stop the whole test binary with nothing on the console but `FAIL`. `fail`, in `gobot.go`, is only for `main`'s runs that are started by hand or from cron (`-bak`, `-res`, `-checkitems`, the alerts): it says why in the log and on stderr, and exits 1.

## Where things are

| File | Holds |
|---|---|
| `gobot.go` | the flags, `main`, how a run that ends early is logged (`endRun`), and the log's clean-up of what players send |
| `tell.go` | every tell command but `fstat`, the help for all of them, `tellSafe`, `tintinSafe`, `maxReplyBytes` |
| `fstat.go` | `fstat`: how it reads a search, for tells and the site's `?fstat=` links, its guesses at a field it can't read, and how `eq` is tested for each thing a search can name (`fstatThings`), which the site's form uses too |
| `items.go`, `mobs.go` | lookups in Kegor's `TorilDB.db` (its `eq` and `mobs` tables) |
| `guess.go` | what Katumi suggests for a mistyped tell |
| `who.go`, `time.go`, `online.go` | who lists, boots, hourly player counts |
| `web.go`, `html/` | the TorilEQ site (`gobot -port`): the search, what the site serves (`siteMux`), and `-preview`, which answers as the site does behind nginx |
| `build.go`, `best.go`, `html/build.*` | the site's build designer (`/build`, and `/build/names` for `build.js`), and its Fill (`best.go`), which fills a set with the best items for a stat |
| `paste.go` | reading item names out of a list pasted into the site, and `-glist`'s |
| `db.go` | opening, backing up and restoring `toril.db` |
| `local.go` | `-glist` |
| `ntfy.go` | reboot alerts, and the alert when Katumi stops logging in |
| `katumi.tin` | the tintin script that logs Katumi in and calls gobot |
| `init_db.sql` | the schema of the bot's `toril.db`, which the tests build from |
| `dbcopy.sh`, `dbcopy_public.sql`, `dbcopy_items.sql` | the published copy of `toril.db` |
| `torildb.sh`, `publish.sh`, `torileq.service` | what the server runs |

## Rules

- **Nothing here may connect to torilmud.com.** `katumi.tin` logs in as soon as tintin starts, so never run `tt++ katumi.tin` by hand. The tests read copies with the `#session` lines and login events taken out, and refuse to run if one is left. Keep that guard.
- **Replies are run by tintin as commands.** Every reply line goes through `tellSafe`, and text from `TorilDB.db` through `tintinSafe` as well. A reply sends the MUD at most `maxReplyBytes`.
- **A tell command is one entry in `tellCommands`**, which `ReplyTo` answers from, the typo guesses pick from, `help` explains from and the `?` menu is made of. The entry holds everything said about the command: its `help`, its `group` and `menu` text for the `?` menu, and its reply. Don't describe a command anywhere else. A limit a help file states comes from the constant the command counts with (`upTo`). `testHelp` fails for an entry without help or a place in the menu.
- **Nothing reads a reply back.** A lookup that finds no item, mob or character answers with `noName` or `noChar` (`guess.go`), which put the guess after the 404 where the miss is known. Don't test a reply's text to decide what to do next: return what the caller needs to know. `-item` gets no guess (`FindItem`), since Ynnd's tintin passes on one line.
- **A name is matched one way.** `nameMatches` (`tell.go`) lists the ways, best first, `looseMatches` the ones after the exact name, and `nameMatch.sql` is the only place one becomes a test of the `name` column: stat, mstat, the site's form and a designer slot all use it. A name's number comes off with `baseName` in SQL and `baseOf` in Go, which `Test_NameMatch` holds together.
- **tintin fires only the first `#act` that matches a line.** Actions are tried by priority, then in ASCII order of their patterns, so a trigger with no anchor takes any tell that quotes its words. The tell trigger runs at priority 4 for that reason. A trigger that does something with what it matches needs an anchor, or should act only while it's needed, as the bad-character `#zap` does.
- **A `^` holds only for a line that comes on its own.** tintin waits `PACKET PATCH`'s 0.05 seconds for the rest of a line that ends without a newline, as the prompt does, and puts whatever comes in that time on the prompt's line. A reply goes out before tintin has read the prompt after the tell, so its echo is often back in time, and a tell can come along with it. So the tell and echo triggers let one prompt come first, `^%!{(?:<[^<>]*> )?}`: written with `%!`, the group takes no number, and the body's `%1` and `%2` stay as they were. A new trigger for a line that can follow a prompt needs the same.
- **A tintin wildcard takes as little as it can unless it ends the pattern.** `(@%*)` stops at the first `)`, and anything after it on the line is never seen. A capture that has to reach the end of the line needs the pattern to end in `$`, as the who trigger's does, so that `whoAcct` gets the whole of what follows the account.
- **tintin fires a time event, like `#event {DAY}`, in every session that has it,** and the MUD's session starts with a copy of the startup session's events. `katumi.tin` drops the copy of its midnight `-bak` in `SESSION CREATED`, so the backup runs once, from the startup session. A new time event needs the same, or it runs twice. `reconnect` checks the backup.
- **MUD text reaches gobot through a shell.** `shellsafe` in `katumi.tin` cleans it, and the text always sits inside double quotes. Keep both when changing how gobot is called. `torilmud.tin`, in the private mud repo, has the same alias, and that repo's `tincheck` fails when the two differ. Nothing here runs that check, so a change to `shellsafe` goes in here first and then there, in the same sitting.
- **What matters goes in `logs/bot.log`, not stderr.** tintin leaves gobot's stderr on its screen, and tmux keeps about two hours of that. So `endRun` logs a fatal error or a bug under the run's flags, and flag errors are logged before gobot exits. What only tintin sees, like a drop or a login gone wrong, `katumi.tin`'s `botlog` writes there as a `tintin:` line, dated the way gobot dates its own. `checkBotLog` in `reconnect_test.go` pins those lines through each login the tests put it through.
- **Two tintin setups call gobot.** Katumi runs it from `/srv/bot`. `torilmud.tin`, in the private mud repo, runs `-tell "stat ..."`, `-item` and `-glist` from `~/mud/torilmud`. A change to those flags, to what they print, or to where gobot looks for `TorilDB.db` and `logs/` has to work for both. `TORILMUD_TIN=<path to torilmud.tin> go test -run Tintin ./...` checks the second.
- **NyyLIB reads Katumi's `clist` and `char` replies, the NHC welcome, and the published `toril.db`.** `Test_NyyLIB` and `Test_DBCopyItems` pin them. Don't reword those lines or reshape those tables to get a test passing. Say what would change in the pull request, because Nyyrazzilyss has to be told first.
- **The published `toril.db` is an allowlist.** Only what `dbcopy_public.sql` lists is copied. Real names (`accounts.player_name`), hidden alts (`vis = 'f'`), load reports and the `online` table stay out, and nothing may add them. A new table or column stays private until it is listed there.
- **`init_db.sql` has to match the live database**, lookup rows included. A class or race added by hand on the server goes into it too, and into `testNewClasses` in `full_test.go`. A new table also goes into `botTables` in `db.go` (`Test_BotTables` checks), and into the live database before that gobot is installed: `-bak` and `-res` refuse a database that lacks one of those tables.
- **Never in the repo:** `toril.db`, `TorilDB.db`, `torildb.url` (Kegor's download link is his to share), `tokens.tin`, `ntfy.url`. `.gitignore` covers them.
- **The form's search is an fstat search.** `formQuery` in `web.go` turns the form's fields into `fstat`'s fields, so the SQL that tests `eq` for a stat, resist, slot, effect, flag, zone or type is written once, in `fstat.go`. Something new to search on is a row in a table in `items.go`, and both pick it up. Don't write a test of `eq` in `web.go`: `testWeb` compares the two for every thing the form offers, and checks that the page's fields are the ones `formKeys` lists.
- **No inline script or style in `html/`.** grokh.com sends `Content-Security-Policy: default-src 'self'`, and `Test_PageCSP` checks the pages. A new file the site serves needs a line in `siteMux`, in `web.go`.
- **`-preview` repeats what grokh.com's nginx does**, and that nginx's config isn't in this repo: the prefix it takes off (`sitePrefix`), the headers it adds (`siteHeaders`), the largest request it takes (`nginxMaxBody`) and the methods it lets through (`siteMethods`), all in `web.go`. `Test_Preview` holds them to today's values. When the server's nginx config for the site changes, change them to match, or the preview shows a site that isn't the live one. The repository that keeps that config has a check that reads these four out of `web.go` by name, and the port out of `torileq.service`, and fails when the config says otherwise. So keep each of them one declaration with its value written out: a new name, a value worked out in code, or a second place that says the same thing would break that check or get past it. Without `-preview`, `-port` must stay exactly what nginx reaches: the site at the top, adding no headers. `Test_PortRun` checks both.
- **What is true of one designer slot is on its row in `buildSlots`** (`build.go`): the first slot a second goes with, whether it takes dual wield, which races have it. Don't test a slot's key in code (`s.key == "tail"`), and don't start another table keyed by slot. `handSlots` and `covers` stay separate because their order is the order a fill tries things in, which decides ties. `Test_SlotKeys` checks that every key they and `handChoices` name is a slot's.
- **Begin every transaction on `toril.db` with `Begin()` on `OpenDB`'s handle**, which starts it with `BEGIN IMMEDIATE`. A transaction that reads before its first write, begun any other way, gets "database is locked" at once whenever another gobot is writing, without the 5-second wait. `testWhoWaits` checks `WhoBatch`.
- The live `toril.db` stays in rollback-journal mode, by the owner's choice. `dbcopy.sh` works with either mode.
- The build designer's class and race rules follow TorilMUD's builder docs where Kegor's `-ONLY` summaries differ, by the owner's choice: ANTI-RANGER bars hexblades, and ANTI-HUMAN or ANTI-ORC bars half-orcs. Don't change them to match his summaries.
- With the race left blank, a Fill stands for every race but yuan-ti, by the owner's choice (`standsFor`): the set has ears, legs and feet, and nothing on the tail. A yuan-ti wears nothing in the ears, on the legs or feet, nor a whole-body item (`bareSlots`).
- Only the classes `help dual wield` names (`dualWielders`) can wield a secondary weapon, as the owner showed in November 2026: the game tells a psionicist who wields a second weapon "You lack the training to use two weapons." Don't go by players who say anyone can dual wield. With the class left blank, a Fill wields no secondary weapon, by the owner's choice (`twoWeapons`), since a blank class stands for every class.

## Previewing the site

    go run . -port 8081 -preview     # then open http://127.0.0.1:8081/torileq/

Run it in a folder holding `html/`, an empty `logs/` and a `TorilDB.db` copy. A checkout with the last two added will do: `.gitignore` covers both. `-preview` stands in for the server's nginx (README.md says how), so the pages load their stylesheet and scripts, the site's Content-Security-Policy is in force, and an address that leaves out `/torileq/` gets a 404 and a line on stderr. Read stderr after clicking around: that line is how a link that only works locally shows. Without `-preview`, a bare `gobot -port` shows the pages unstyled.

The templates in `html/*.html` are read once, when gobot starts, so start it again after changing one. The stylesheet and the scripts are read for every request.

## The server

The checkout is `~/go/src/github.com/grokh/gobot`. A merged change goes live when the owner pulls there, and then:

- the bot: `go install`, and the next event uses the new binary
- the site: `./publish.sh`, after `go install`. It copies the gobot that `go install` built and the checkout's `html/`, and the two have to come from the same commit: `index.html` reads fields of `Page` in `web.go` by name, and a page that names one the binary doesn't have fails on every request.
- `katumi.tin`: copied to `/srv/bot`, then Katumi's tintin restarted. If it passes gobot a flag gobot didn't take before, gobot is installed first: an older one rejects the flag, logs `Bad flags for ...`, and the event is lost.
- `dbcopy.sh`, its two SQL files and `torildb.sh`: nothing more, since cron runs them from the checkout

The owner does all of that. If you are asked to look at the server, read only, and mind the bot's database: a query on the live `/srv/bot/toril.db` holds a read lock for as long as it runs, and the bot's writes then fail with "database is locked". For anything slower than a count, copy it first (`sqlite3 /srv/bot/toril.db ".backup <tmp>/toril.db"`) and query the copy. Put `timeout 20` in front of every remote `sqlite3`.

## Working here

- Branch from `origin/main` and open a pull request. The owner merges.
- A shared checkout may sit on an old branch. Run `git fetch` and read `origin/main` before trusting what its files show.
- On Windows:
  - The tests use Git for Windows' `sh`, `gzip` and `zcat`, and WinTin++ for `Test_Tintin`.
  - The Windows `sqlite3` can't open MSYS paths such as `/c/x` or `/tmp/x`. Give it `C:/x` (`cygpath -m`).
  - A checkout with CRLF line endings makes `gofmt -l .` list every file. Check one with `tr -d '\r' < file.go | gofmt -l`.
