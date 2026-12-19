package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/handoff"
	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/registry"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

type fixture struct {
	t    *testing.T
	srv  *httptest.Server
	h    home.Home
	pid  string
	dir  string
	host string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	h := home.Home{Root: filepath.Join(base, "home")}
	dir := filepath.Join(base, "proj")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "inspector.html"), []byte("<h1>inspector</h1><script>parent.document.title='pwned'</script>"), 0o644)
	sess, err := workspace.Init(h, dir, workspace.InitOptions{Name: "proj"})
	if err != nil {
		t.Fatal(err)
	}
	st := sess.Store
	st.CreateWork("", "the first objective", "owner")
	a, _, err := handoff.Create(sess, handoff.Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	st.AddEntry(store.Entry{WorkID: "W1", Kind: "note", Author: "owner", Body: "PRIVATE-THOUGHT"})
	st.Revise("W1", 1, "the second objective", "trial", "owner")
	st.AddResult(store.Result{AssignmentID: a.ID, Status: "done", Body: "<b>claimed</b> result"})
	sha, size, _ := sess.Artifacts.PutBytes([]byte("<h1>inspector</h1><script>parent.document.title='pwned'</script>"))
	st.AddResource(store.Resource{WorkID: "W1", Kind: "artifact", Ref: "inspector.html", SHA256: sha, Size: size, AddedBy: "agent:a"})
	pid := sess.Project.ID
	sess.Close()
	s := New(h, []string{"127.0.0.1"})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &fixture{t: t, srv: srv, h: h, pid: pid, dir: dir}
}

func (f *fixture) do(req *http.Request) (*http.Response, string) {
	f.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (f *fixture) get(path string, hdr ...string) (*http.Response, string) {
	req, _ := http.NewRequest("GET", f.srv.URL+path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return f.do(req)
}

func (f *fixture) post(path string, form url.Values, hdr ...string) (*http.Response, string) {
	req, _ := http.NewRequest("POST", f.srv.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return f.do(req)
}

func (f *fixture) token() string {
	_, body := f.get("/p/" + f.pid + "/w/W1")
	m := regexp.MustCompile(`name="token" value="([0-9a-f]+)"`).FindStringSubmatch(body)
	if m == nil {
		f.t.Fatal("no form token on the page")
	}
	return m[1]
}

func (f *fixture) objective() store.Intent {
	st, err := store.Open(f.h.ProjectState(f.pid))
	if err != nil {
		f.t.Fatal(err)
	}
	defer st.Close()
	in, _ := st.CurrentIntent("W1")
	return in
}

func TestWorkPageShowsTheOwnersPicture(t *testing.T) {
	f := setup(t)
	resp, body := f.get("/p/" + f.pid + "/w/W1")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	for _, want := range []string{"the second objective", "r2 replaced r1: trial", "the first objective", "PRIVATE-THOUGHT",
		"answers earlier objective r1", "arrived after the change", "May need you", "&lt;b&gt;claimed&lt;/b&gt; result", "inspector.html"} {
		if !strings.Contains(body, want) {
			t.Errorf("work page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "<b>claimed") {
		t.Fatal("participant-supplied text reached the page unescaped")
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") {
		t.Fatalf("management pages must not allow scripts: %q", csp)
	}
	_, index := f.get("/")
	if !strings.Contains(index, "proj") || !strings.Contains(index, "the second objective") || strings.Contains(index, "PRIVATE-THOUGHT") {
		t.Fatal("index page wrong")
	}
}

func TestChangesNeedTokenAllowedHostAndSameSite(t *testing.T) {
	f := setup(t)
	act := "/p/" + f.pid + "/w/W1/act"
	form := url.Values{"action": {"revise"}, "base": {"2"}, "text": {"hijacked"}}

	if resp, _ := f.post(act, form); resp.StatusCode != 403 {
		t.Fatalf("POST without token: %d", resp.StatusCode)
	}
	form.Set("token", f.token())
	if resp, _ := f.post(act, form, "Sec-Fetch-Site", "cross-site"); resp.StatusCode != 403 {
		t.Fatalf("cross-site POST: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", f.srv.URL+"/", nil)
	req.Host = "evil.example"
	if resp, _ := f.do(req); resp.StatusCode != 403 {
		t.Fatalf("DNS-rebinding style Host accepted: %d", resp.StatusCode)
	}
	if f.objective().Text != "the second objective" {
		t.Fatal("a refused request changed the objective")
	}
	if resp, _ := f.post(act, form); resp.StatusCode != 303 || f.objective().Text != "hijacked" {
		t.Fatalf("legitimate revise failed: %d", resp.StatusCode)
	}
}

func TestFormActionsKeepTheInvariants(t *testing.T) {
	f := setup(t)
	act := "/p/" + f.pid + "/w/W1/act"
	tok := f.token()

	// A note changes nothing about the objective.
	f.post(act, url.Values{"token": {tok}, "action": {"note"}, "text": {"new objective: something else"}})
	if in := f.objective(); in.Rev != 2 || in.Text != "the second objective" {
		t.Fatalf("a note changed the objective: %+v", in)
	}
	// A revise from a page that is out of date is refused and says so.
	resp, _ := f.post(act, url.Values{"token": {tok}, "action": {"revise"}, "base": {"1"}, "text": {"from a stale tab"}})
	if _, shown := f.get("/" + strings.TrimPrefix(resp.Header.Get("Location"), "/")); !strings.Contains(shown, `class="flash">objective changed`) {
		t.Fatalf("stale revise not reported:\n%s", shown)
	}
	if f.objective().Text != "the second objective" {
		t.Fatal("stale revise overwrote the objective")
	}
	// A handoff from the page never includes the private note.
	_, w1 := f.get("/p/" + f.pid + "/w/W1")
	ho := formFor(t, w1, "handoff").fill("to", "local:m")
	resp, _ = f.post(ho.Action, ho.Values)
	_, pkg := f.get("/" + strings.TrimPrefix(resp.Header.Get("Location"), "/"))
	if !strings.Contains(pkg, "the second objective") || strings.Contains(pkg, "PRIVATE-THOUGHT") {
		t.Fatalf("handoff page wrong:\n%s", pkg)
	}
}

func TestGeneratedContentIsIsolated(t *testing.T) {
	f := setup(t)
	p := "/p/" + f.pid
	// Shown as escaped text on the item page, with a sandboxed frame.
	_, item := f.get(p + "/i/F5")
	if !strings.Contains(item, `<iframe sandbox="allow-scripts" src="p/`+f.pid+`/frame/F5">`) || strings.Contains(item, "<script>parent") {
		t.Fatalf("item page wrong:\n%s", item)
	}
	// Raw is never HTML.
	resp, _ := f.get(p + "/raw/F5")
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("raw served as %q", ct)
	}
	// The frame URL opened directly (not as an iframe) is also inert.
	resp, _ = f.get(p + "/frame/F5")
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("frame URL navigated to directly served as %q", ct)
	}
	// As an iframe it renders, in an opaque origin without network access.
	resp, body := f.get(p+"/frame/F5", "Sec-Fetch-Dest", "iframe")
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(body, "<script>") {
		t.Fatal("frame did not render the artifact")
	}
	if !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "connect-src") {
		t.Fatalf("frame CSP does not isolate: %q", csp)
	}
	// Only attached material can be framed, not packages or outputs.
	if resp, _ := f.get(p+"/frame/A2", "Sec-Fetch-Dest", "iframe"); resp.StatusCode != 404 {
		t.Fatalf("framing a non-material item: %d", resp.StatusCode)
	}
}

func TestProxyPrefixKeepsLinksRelative(t *testing.T) {
	f := setup(t)
	_, body := f.get("/p/"+f.pid+"/w/W1", "X-Forwarded-Prefix", "/_p/abc123/wb")
	if !strings.Contains(body, `<base href="/_p/abc123/wb/">`) || strings.Contains(body, `href="/p/`) || strings.Contains(body, `action="/p/`) {
		t.Fatal("links are not relative to the proxy prefix")
	}
	resp, _ := f.post("/p/"+f.pid+"/w/W1/act", url.Values{"token": {f.token()}, "action": {"seen"}}, "X-Forwarded-Prefix", "/_p/abc123/wb")
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "/_p/abc123/wb/p/") {
		t.Fatalf("redirect escaped the prefix: %q", loc)
	}
	// A prefix that is not a plain local path is ignored: no open redirect, no foreign base.
	for _, bad := range []string{"//evil.test", "/a/../..//evil.test", "/x\"y", "https://evil.test"} {
		resp, body := f.get("/p/"+f.pid+"/w/W1", "X-Forwarded-Prefix", bad)
		if !strings.Contains(body, `<base href="/">`) {
			t.Fatalf("prefix %q accepted", bad)
		}
		resp, _ = f.post("/p/"+f.pid+"/w/W1/act", url.Values{"token": {f.token()}, "action": {"seen"}}, "X-Forwarded-Prefix", bad)
		if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "/p/") {
			t.Fatalf("prefix %q produced redirect %q", bad, loc)
		}
	}
	if resp, _ := f.get("/p/p-doesnotexist/w/W1"); resp.StatusCode != 404 {
		t.Fatalf("unknown project: %d", resp.StatusCode)
	}
}

// The owner reads a page at r2 and, while another client revises to r3,
// judges a result and prepares a handoff from it. Submitted as the browser
// would (the rendered forms, only the controls a person fills), neither may
// be recorded under r3: nothing is written, no assignment or package is
// made, and after reloading the same request succeeds once, under r3.
func TestFormsFromAPageAreNotRecordedUnderALaterObjective(t *testing.T) {
	f := setup(t)
	_, page := f.get("/p/" + f.pid + "/w/W1")
	rec := formFor(t, page, "reconcile").fill("verdict", "applies").fill("text", "written at r2")
	ho := formFor(t, page, "handoff").fill("to", "agent:b").fill("text", "written at r2")
	ent := formFor(t, page, "note").fill("action", "observation").fill("text", "written at r2")

	sess, err := workspace.OpenProject(f.h, mustRegistry(t, f.h), f.pid)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if _, err := sess.Store.Revise("W1", 2, "the third objective", "moved by another client", "agent:a"); err != nil {
		t.Fatal(err)
	}
	count := func() (int, int, int) {
		rcs, _ := sess.Store.Reconciliations("W1")
		as, _ := sess.Store.Assignments("W1")
		es, _ := sess.Store.Entries("W1")
		return len(rcs), len(as), len(es)
	}
	r0, a0, e0 := count()
	for _, form := range []*htmlForm{rec, ho, ent} {
		resp, _ := f.post(form.Action, form.Values)
		if loc, _ := url.QueryUnescape(resp.Header.Get("Location")); resp.StatusCode != 303 && resp.StatusCode != 409 || resp.StatusCode == 303 && !strings.Contains(loc, "/w/W1") {
			t.Fatalf("%s: %d %q", form.Values.Get("action"), resp.StatusCode, loc)
		}
	}
	if r, a, e := count(); r != r0 || a != a0 || e != e0 {
		t.Fatalf("recorded under r3 from a page showing r2: readings %d→%d, assignments %d→%d, entries %d→%d", r0, r, a0, a, e0, e)
	}
	// A form that does not say which objective it showed is refused too.
	stripped := formFor(t, page, "reconcile").fill("verdict", "applies")
	stripped.Values.Del("seen")
	f.post(stripped.Action, stripped.Values)
	if r, _, _ := count(); r != r0 {
		t.Fatal("a reading without the objective it was made against was recorded")
	}
	// Reloaded at r3, the same reading is recorded once, under r3.
	_, page = f.get("/p/" + f.pid + "/w/W1")
	again := formFor(t, page, "reconcile").fill("verdict", "applies").fill("text", "read at r3")
	if resp, _ := f.post(again.Action, again.Values); resp.StatusCode != 303 {
		t.Fatalf("reload and retry: %d", resp.StatusCode)
	}
	rcs, _ := sess.Store.Reconciliations("W1")
	if len(rcs) != r0+1 || rcs[len(rcs)-1].IntentRev != 3 || rcs[len(rcs)-1].Note != "read at r3" {
		t.Fatalf("readings after retry: %+v", rcs)
	}
}

func mustRegistry(t *testing.T, h home.Home) *registry.Registry {
	t.Helper()
	reg, err := registry.Open(h.RegistryPath(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	return reg
}

// What a page says about the outcome of an action comes from this server:
// a link carrying text, or an id it did not issue, shows nothing. A real
// outcome is shown after the redirect, also behind a path prefix, and the
// text the owner wrote is not in the URL.
func TestOnlyTheServerSaysWhatHappened(t *testing.T) {
	f := setup(t)
	w1 := "/p/" + f.pid + "/w/W1"
	for _, q := range []string{"?flash=Saved+N9+as+your+decision", "?m=0123456789abcdef01", "?said=Kept"} {
		if _, body := f.get(w1 + q); strings.Contains(body, `class="flash"`) || strings.Contains(body, "Saved N9") || strings.Contains(body, "Kept") {
			t.Fatalf("%s was shown as a message", q)
		}
	}
	resp, _ := f.post("/p/"+f.pid+"/w/W1/act", url.Values{"token": {f.token()}, "action": {"revise"}, "base": {"1"}, "text": {"zz-draft-text"}}, "X-Forwarded-Prefix", "/_p/abc/wb")
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/_p/abc/wb/p/") || strings.Contains(loc, "zz-draft") || strings.Contains(loc, "objective") {
		t.Fatalf("redirect: %q", loc)
	}
	_, body := f.get(strings.TrimPrefix(loc, "/_p/abc/wb"), "X-Forwarded-Prefix", "/_p/abc/wb")
	if !strings.Contains(body, `class="flash">objective changed`) {
		t.Fatalf("the outcome is not shown after the redirect:\n%s", body)
	}
}
