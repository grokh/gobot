package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Test_Preview checks that gobot -port -preview answers as the site does
// behind grokh.com's nginx: under /torileq/, with the prefix taken off
// before the site sees the request, with nginx's headers on every answer,
// and with what nginx turns away turned away. It also checks that the site
// without -preview, which is what nginx reaches, is as it was.
func Test_Preview(t *testing.T) {
	// a stand-in for the site, which notes what it was asked for
	var asked []string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		if r.Method == "POST" {
			// as the designer answers a post: with a relative address
			w.Header().Set("Location", "build?a.head=hat")
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		io.WriteString(w, "the site")
	})
	site := preview(inner)
	// client_max_body_size in grokh.com's nginx file, which nginxMaxBody
	// has to keep to: the sizes below are spelled out so that the test
	// holds the number, not just the comparison
	const limit = 50 << 10
	for _, c := range []struct {
		method, target string
		body           int    // bytes posted
		code           int    // the answer's status
		loc            string // where it sends the browser, if anywhere
		asked          string // what the site was asked for, if anything
	}{
		{"GET", "/torileq/", 0, 200, "", "GET /"},
		{"HEAD", "/torileq/", 0, 200, "", "HEAD /"},
		{"GET", "/torileq/build?a.head=hat&b.head=", 0, 200, "",
			"GET /build?a.head=hat&b.head="},
		{"GET", "/torileq/build/names?slot=ear1&q=stud", 0, 200, "",
			"GET /build/names?slot=ear1&q=stud"},
		{"GET", "/torileq/style.css", 0, 200, "", "GET /style.css"},
		// a post, and its answer's address left as the site gave it
		{"POST", "/torileq/build", 100, 303, "build?a.head=hat", "POST /build"},
		// nginx's limit on what a request may carry, and one byte over
		{"POST", "/torileq/build", limit, 303, "build?a.head=hat",
			"POST /build"},
		{"POST", "/torileq/build", limit + 1, 413, "", ""},
		// methods nginx refuses
		{"PUT", "/torileq/", 0, 405, "", ""},
		{"DELETE", "/torileq/build", 0, 405, "", ""},
		{"OPTIONS", "/torileq/", 0, 405, "", ""},
		// the prefix with no slash, and the bare address
		{"GET", "/torileq", 0, 301, "/torileq/", ""},
		{"GET", "/", 0, 302, "/torileq/", ""},
		// addresses that aren't gobot's on grokh.com: a link or a file
		// asked for without the prefix
		{"GET", "/build", 0, 404, "", ""},
		{"GET", "/style.css", 0, 404, "", ""},
		{"GET", "/build/names?slot=ear1&q=stud", 0, 404, "", ""},
		{"POST", "/build", 100, 404, "", ""},
		{"GET", "/torileqx/", 0, 404, "", ""},
		{"GET", "/x/torileq/", 0, 404, "", ""},
	} {
		what := c.method + " " + c.target
		asked = nil
		var body io.Reader
		if c.body > 0 {
			body = strings.NewReader(strings.Repeat("a", c.body))
		}
		w := httptest.NewRecorder()
		site.ServeHTTP(w, httptest.NewRequest(c.method, c.target, body))
		if w.Code != c.code || w.Header().Get("Location") != c.loc {
			t.Errorf("preview() check failed: %s gave %d to %q, want %d to %q",
				what, w.Code, w.Header().Get("Location"), c.code, c.loc)
		}
		var want []string
		if c.asked != "" {
			want = []string{c.asked}
		}
		chk(t, "preview() "+what+": what the site was asked", want, asked)
		// every answer carries nginx's headers, the refusals too
		for _, kv := range append([][2]string{{"Cache-Control", "no-store"}},
			siteHeaders...) {
			if got := w.Header().Values(kv[0]); len(got) != 1 || got[0] != kv[1] {
				t.Errorf("preview() check failed: %s has %s %q, want %q",
					what, kv[0], got, kv[1])
			}
		}
	}
	// the headers are grokh.com's own
	for name, value := range map[string]string{
		"Content-Security-Policy": "default-src 'self';",
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "SAMEORIGIN",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
	} {
		w := httptest.NewRecorder()
		site.ServeHTTP(w, httptest.NewRequest("GET", "/torileq/", nil))
		if got := w.Header().Get(name); got != value {
			t.Errorf("preview() check failed: %s is %q, want %q", name, got,
				value)
		}
	}

	// The files the pages load, through the preview and without it: at
	// /torileq/ in the preview, as the pages ask for them, and at the top
	// without, where nginx asks for them. Without the preview nothing adds
	// a policy: nginx does, and a browser given two obeys both.
	for _, name := range []string{"style.css", "form.js", "build.js",
		"favicon.ico"} {
		file, err := os.ReadFile(filepath.Join("html", name))
		chkErr(t, err)
		for _, c := range []struct {
			what   string
			site   http.Handler
			target string
			code   int
			policy string
		}{
			{"the preview", preview(siteMux()), "/torileq/" + name, 200,
				"default-src 'self';"},
			{"the preview", preview(siteMux()), "/" + name, 404,
				"default-src 'self';"},
			{"the site alone", siteMux(), "/" + name, 200, ""},
		} {
			w := httptest.NewRecorder()
			c.site.ServeHTTP(w, httptest.NewRequest("GET", c.target, nil))
			if w.Code != c.code ||
				w.Header().Get("Content-Security-Policy") != c.policy {
				t.Errorf("siteMux() check failed: %s gave %d for %s, with "+
					"the policy %q, want %d and %q", c.what, w.Code, c.target,
					w.Header().Get("Content-Security-Policy"), c.code, c.policy)
			}
			if c.code == 200 && !bytes.Equal(w.Body.Bytes(), file) {
				t.Errorf("siteMux() check failed: %s didn't send html/%s "+
					"for %s", c.what, name, c.target)
			}
		}
	}
}

// testSite checks the site's pages through the preview, against the test
// TorilDB.db: each is reached under the prefix by the handler that is its
// own, and a post's answer stays under the prefix.
func testSite(t *testing.T) {
	site := preview(siteMux())
	for _, c := range []struct {
		target string
		kind   string   // the start of its Content-Type
		want   []string // what the answer holds
	}{
		{"/torileq/", "text/html", []string{"TorilEQ 3.0",
			"Items Updated: 2026-11-01", `id="searchForm"`}},
		{"/torileq/build", "text/html", []string{"TorilEQ Build Designer",
			"Nothing worn yet"}},
		{"/torileq/build?a.ear1=stud", "text/html", []string{
			`value="a tiny mithril stud"`, "Link to this build"}},
		{"/torileq/build/names?slot=ear1&q=stud", "application/json",
			[]string{`"a tiny mithril stud"`}},
	} {
		w := httptest.NewRecorder()
		site.ServeHTTP(w, httptest.NewRequest("GET", c.target, nil))
		body := w.Body.String()
		if w.Code != http.StatusOK ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), c.kind) {
			t.Errorf("siteMux() check failed: %s gave %d %s:\n%s", c.target,
				w.Code, w.Header().Get("Content-Type"), body)
		}
		for _, want := range c.want {
			if !strings.Contains(body, want) {
				t.Errorf("siteMux() check failed: %s has no %s:\n%s",
					c.target, want, body)
			}
		}
	}
	r := httptest.NewRequest("POST", "/torileq/build", strings.NewReader(
		url.Values{"a.ear1": {"stud"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	site.ServeHTTP(w, r)
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther ||
		loc != "build?a.ear1=a+tiny+mithril+stud" {
		t.Errorf("siteMux() check failed: a post to the designer gave %d to "+
			"%q", w.Code, loc)
	}
}

// Test_PortRun checks gobot -port as it is started, without -preview and
// with it. Without, it has to stay what nginx reaches on the server: the
// site at the top, with no headers of its own.
func Test_PortRun(t *testing.T) {
	if testing.Short() {
		t.Skip("builds gobot")
	}
	dir := t.TempDir()
	gobot := filepath.Join(dir, "gobot")
	if runtime.GOOS == "windows" {
		gobot += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", gobot, ".").
		CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	// a folder for the site to run in: the pages and their files, and logs/
	run := filepath.Join(dir, "run")
	chkErr(t, os.MkdirAll(filepath.Join(run, "logs"), 0750))
	chkErr(t, os.MkdirAll(filepath.Join(run, "html"), 0750))
	files, err := os.ReadDir("html")
	chkErr(t, err)
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join("html", f.Name()))
		chkErr(t, err)
		chkErr(t, os.WriteFile(filepath.Join(run, "html", f.Name()), data,
			0640))
	}
	css, err := os.ReadFile(filepath.Join("html", "style.css"))
	chkErr(t, err)
	client := &http.Client{Timeout: 10 * time.Second,
		// an answer that sends the browser on is the answer to check
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}

	for _, asLive := range []bool{false, true} {
		// a port nothing is using
		l, err := net.Listen("tcp", "127.0.0.1:0")
		chkErr(t, err)
		port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
		chkErr(t, l.Close())
		what, args := "gobot -port", []string{"-port", port}
		if asLive {
			what, args = what+" -preview", append(args, "-preview")
		}
		var said bytes.Buffer
		cmd := exec.Command(gobot, args...)
		cmd.Dir, cmd.Stderr = run, &said
		chkErr(t, cmd.Start())
		stop := func() {
			cmd.Process.Kill()
			cmd.Wait()
		}
		get := func(target string) (int, string, http.Header) {
			var resp *http.Response
			var err error
			// the site takes a moment to start listening
			for try := 0; try < 100; try++ {
				if resp, err = client.Get("http://127.0.0.1:" + port +
					target); err == nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if err != nil {
				stop()
				t.Fatalf("%s: %v\n%s", what, err, said.String())
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			chkErr(t, err)
			return resp.StatusCode, string(body), resp.Header
		}
		type answer struct {
			target string
			code   int
			body   string // what it holds, if that's checked
			loc    string
			policy string
			keep   string // its Cache-Control
		}
		// Without -preview the stylesheet is at the top, and nothing
		// answers for /torileq/ as such: the search page takes any
		// address, and with no TorilDB.db it says so.
		checks := []answer{
			{"/style.css", 200, string(css), "", "", ""},
			{"/torileq/style.css", 503, "", "", "", ""},
		}
		if asLive {
			policy := "default-src 'self';"
			checks = []answer{
				{"/torileq/style.css", 200, string(css), "", policy, "no-store"},
				{"/style.css", 404, "", "", policy, "no-store"},
				{"/favicon.ico", 404, "", "", policy, "no-store"},
				{"/", 302, "", "/torileq/", policy, "no-store"},
				{"/torileq/", 503, "", "", policy, "no-store"},
			}
		}
		for _, c := range checks {
			code, body, h := get(c.target)
			if code != c.code || h.Get("Location") != c.loc ||
				h.Get("Content-Security-Policy") != c.policy ||
				h.Get("Cache-Control") != c.keep ||
				c.body != "" && body != c.body {
				t.Errorf("%s check failed: %s gave %d to %q, with the "+
					"policy %q and Cache-Control %q, want %d to %q, with "+
					"%q and %q, and %d bytes", what, c.target, code,
					h.Get("Location"), h.Get("Content-Security-Policy"),
					h.Get("Cache-Control"), c.code, c.loc, c.policy, c.keep,
					len(c.body))
			}
		}
		stop()
		// with -preview it says where to look, and names each address
		// outside the prefix that was asked for, bar the icon a browser
		// asks for by itself
		want := ""
		if asLive {
			want = "Preview at http://127.0.0.1:" + port + "/torileq/\n" +
				"preview: GET /style.css is outside /torileq/, so grokh.com " +
				"wouldn't send it to gobot\n"
		}
		if said.String() != want {
			t.Errorf("%s check failed: it said %q on stderr, want %q", what,
				said.String(), want)
		}
	}
}
