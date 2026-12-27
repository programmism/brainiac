package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Help section is wired into the page and every page it offers is served.
// A page listed in help.js but missing from static/help would show a reader an
// error, which is the one thing a help section may not do.
func TestServesHelp(t *testing.T) {
	handler := Handler()

	get := func(path string) (int, string) {
		t.Helper()
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, path, nil))
		return resp.Code, resp.Body.String()
	}

	code, index := get("/")
	if code != http.StatusOK {
		t.Fatalf("index: status = %d", code)
	}
	for _, want := range []string{
		`data-tab="help"`,
		`<section id="help"`,
		`id="help-nav"`,
		`id="help-body"`,
		`<script src="/help.js"></script>`,
		`href="/help.css"`,
		`'help'`, // present in SECTIONS, so the tab can be shown and hidden
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not wire the help section: missing %q", want)
		}
	}

	code, js := get("/help.js")
	if code != http.StatusOK || !strings.Contains(js, "async function doHelp") {
		t.Fatalf("/help.js: status = %d, want HTTP 200 and doHelp", code)
	}
	if code, _ := get("/help.css"); code != http.StatusOK {
		t.Errorf("/help.css: status = %d, want HTTP 200", code)
	}

	for _, page := range helpPagesIn(js) {
		code, body := get("/help/" + page + ".html")
		if code != http.StatusOK {
			t.Errorf("/help/%s.html: status = %d, want HTTP 200", page, code)
			continue
		}
		if !strings.Contains(body, "<h2>") {
			t.Errorf("/help/%s.html has no heading — is it a help page?", page)
		}
	}
}

// helpPagesIn pulls the page ids out of the HELP_PAGES table in help.js, so the
// test covers whatever the nav actually offers rather than a copy of the list.
func helpPagesIn(js string) []string {
	_, rest, ok := strings.Cut(js, "HELP_PAGES = [")
	if !ok {
		return nil
	}
	table, _, _ := strings.Cut(rest, "];")
	var pages []string
	for _, line := range strings.Split(table, "\n") {
		_, after, ok := strings.Cut(line, "['")
		if !ok {
			continue
		}
		if id, _, ok := strings.Cut(after, "'"); ok {
			pages = append(pages, id)
		}
	}
	return pages
}
