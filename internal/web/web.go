// Package web serves the owner's view of the workbench from the vhwb binary.
//
// It holds no state between requests: every request opens the registry and
// the project store, renders, and closes them, exactly as a CLI invocation
// would. Pages are server-rendered HTML with no JavaScript.
//
// Two boundaries matter here:
//   - The management pages carry the owner's authority. They accept changes
//     only with a per-process token and only from an allowed Host.
//   - Material attached to work (HTML an agent generated, say) is untrusted.
//     It is shown as text, or rendered inside a sandboxed frame that has an
//     opaque origin and so cannot read or act on the management pages.
package web

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/vhqtvn/vh-workbench/internal/handoff"
	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/registry"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

//go:embed page.html
var pages embed.FS

type Server struct {
	Home home.Home
	// Hosts are the Host header values accepted. Empty means any (use only
	// behind a unix socket or a proxy that authenticates).
	Hosts []string
	token string
	tmpl  *template.Template
	// msgs are the outcomes of recent actions, shown on the page an action
	// redirects to by an id only this process issued: text in a link cannot
	// pose as one.
	mu   sync.Mutex
	msgs map[string]string
	ids  []string
}

// remember keeps an outcome to show after a redirect and returns its id.
func (s *Server) remember(text string) string {
	b := make([]byte, 9)
	rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.msgs == nil {
		s.msgs = map[string]string{}
	}
	s.msgs[id] = text
	s.ids = append(s.ids, id)
	if len(s.ids) > 256 {
		delete(s.msgs, s.ids[0])
		s.ids = s.ids[1:]
	}
	return id
}

func (s *Server) recall(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.msgs[id]
}

func New(h home.Home, hosts []string) *Server {
	b := make([]byte, 16)
	rand.Read(b)
	s := &Server{Home: h, Hosts: hosts, token: hex.EncodeToString(b)}
	s.tmpl = template.Must(template.New("").Funcs(template.FuncMap{
		"clip":  view.Clip,
		"paths": func(p []string, known bool) string { return view.Paths(p, known, 12) },
		"join":  func(a []string) string { return strings.Join(a, " ") },
		"when": func(ts string) string {
			if len(ts) >= 16 {
				return ts[:10] + " " + ts[11:16] + "Z"
			}
			return ts
		},
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
	}).ParseFS(pages, "page.html"))
	return s
}

const pageCSP = "default-src 'none'; style-src 'unsafe-inline'; frame-src 'self'; form-action 'self'; base-uri 'self'; frame-ancestors 'self'"

// frameCSP applies to untrusted material rendered in a frame: an opaque
// origin (no allow-same-origin), no network access, inline content only.
const frameCSP = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:"

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("POST /p/{pid}/new", s.newWork)
	mux.HandleFunc("GET /p/{pid}/w/{wid}", s.work)
	mux.HandleFunc("POST /p/{pid}/w/{wid}/act", s.act)
	mux.HandleFunc("GET /p/{pid}/i/{id}", s.item)
	mux.HandleFunc("GET /p/{pid}/raw/{id}", s.raw)
	mux.HandleFunc("GET /p/{pid}/frame/{id}", s.frame)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", pageCSP)
		if r.Method == http.MethodPost {
			// A page on another origin cannot read the token, and a browser
			// says so when a request comes from one.
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				http.Error(w, "cross-site request refused", http.StatusForbidden)
				return
			}
			if r.ParseForm() != nil || r.PostForm.Get("token") != s.token {
				http.Error(w, "missing or stale form token; reload the page", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(host string) bool {
	if len(s.Hosts) == 0 {
		return true
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	for _, a := range s.Hosts {
		if strings.EqualFold(a, host) {
			return true
		}
	}
	return false
}

var prefixRe = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+/?$`)

// basePath is "/" or, behind a prefix-stripping proxy (a VH-Solara view),
// the prefix it reports. Only a plain local path is accepted, so it can
// never turn a link or redirect into another site.
func basePath(r *http.Request) string {
	if p := r.Header.Get("X-Forwarded-Prefix"); prefixRe.MatchString(p) {
		return strings.TrimRight(p, "/") + "/"
	}
	return "/"
}

type crumb struct{ Href, Text string }

type page struct {
	Base, Title, Token, Flash string
	Crumbs                    []crumb
}

func (s *Server) page(r *http.Request, title string, crumbs ...crumb) page {
	return page{Base: basePath(r), Title: title, Token: s.token, Flash: s.recall(r.URL.Query().Get("m")), Crumbs: crumbs}
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		fmt.Fprintf(w, "<pre>render error: %s</pre>", template.HTMLEscapeString(err.Error()))
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, registry.ErrNotFound) {
		code = http.StatusNotFound
	}
	http.Error(w, err.Error(), code)
}

// open opens the project named in the URL for the duration of one request.
func (s *Server) open(r *http.Request) (*workspace.Session, error) {
	reg, err := registry.Open(s.Home.RegistryPath(), false)
	if err != nil {
		return nil, err
	}
	sess, err := workspace.OpenProject(s.Home, reg, r.PathValue("pid"))
	if err != nil {
		reg.Close()
		return nil, err
	}
	return sess, nil
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	type wsRow struct {
		Path    string
		Missing bool
	}
	type workRow struct {
		store.Work
		Rev       int
		Objective string
		Attention []string
	}
	type projRow struct {
		registry.Project
		Workspaces []wsRow
		Work       []workRow
		Err        string
	}
	data := struct {
		page
		Home     string
		Projects []projRow
	}{page: s.page(r, "projects"), Home: s.Home.Root}
	if reg, err := registry.Open(s.Home.RegistryPath(), false); err == nil {
		defer reg.Close()
		ps, _ := reg.Projects()
		for _, p := range ps {
			row := projRow{Project: p}
			wss, _ := reg.Workspaces(p.ID)
			for _, ws := range wss {
				_, err := os.Stat(ws.Path)
				row.Workspaces = append(row.Workspaces, wsRow{ws.Path, err != nil})
			}
			sess, err := workspace.OpenProject(s.Home, reg, p.ID)
			if err != nil {
				row.Err = err.Error()
			} else {
				works, _ := sess.Store.Works(false)
				for _, wk := range works {
					if o, err := view.Build(sess, wk.ID, false); err == nil {
						row.Work = append(row.Work, workRow{wk, o.Intent.Rev, o.Intent.Text, o.Attention})
					}
				}
				sess.Store.Close()
			}
			data.Projects = append(data.Projects, row)
		}
	}
	s.render(w, "index", data)
}

func (s *Server) newWork(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer sess.Close()
	wk, _, err := sess.Store.CreateWork("", r.PostForm.Get("text"), sess.Config.Owner)
	if err != nil {
		s.redirect(w, r, "./", err)
		return
	}
	s.redirect(w, r, "p/"+sess.Project.ID+"/w/"+wk.ID, nil)
}

// redirect answers a POST with a relative redirect; an error is shown on
// the page it leads to (by id, see remember).
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, to string, err error) {
	base := basePath(r)
	if to == "./" {
		to = ""
	}
	u := base + to
	if err != nil {
		u += "?m=" + s.remember(err.Error())
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

func (s *Server) work(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer sess.Close()
	o, err := view.Build(sess, store.NormID(r.PathValue("wid")), true)
	if err != nil {
		s.fail(w, err)
		return
	}
	type hist struct {
		store.Intent
		Prev store.Intent
	}
	data := struct {
		page
		O           *view.Overview
		P           string
		HistoryDesc []hist
		Current     []view.ExecView // finished, on the source as it is now
		Earlier     []view.ExecView // finished, on source that has since changed
		Unknown     []view.ExecView
		Awaiting    []view.AssignmentView
	}{page: s.page(r, o.Work.ID+" "+o.Work.Title, crumb{"./", o.ProjectName}), O: o, P: "p/" + sess.Project.ID}
	for i := len(o.History) - 1; i >= 1; i-- {
		data.HistoryDesc = append(data.HistoryDesc, hist{o.History[i], o.History[i-1]})
	}
	for _, e := range o.Executions {
		switch {
		case e.State != "finished":
			data.Unknown = append(data.Unknown, e)
		case e.SourceCurrent:
			data.Current = append(data.Current, e)
		default:
			data.Earlier = append(data.Earlier, e)
		}
	}
	for _, a := range o.Assignments {
		if a.Awaiting {
			data.Awaiting = append(data.Awaiting, a)
		}
	}
	s.render(w, "work", data)
}

// revisionBound are the actions written against the objective a page
// showed. A private note is not (it changes nothing and is the owner's own);
// a revise carries its base instead.
var revisionBound = map[string]bool{"correction": true, "observation": true, "decision": true, "outcome": true, "reconcile": true, "handoff": true}

// act applies one owner action from a form. The web view always acts as the owner.
func (s *Server) act(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer sess.Close()
	wid := store.NormID(r.PathValue("wid"))
	back := "p/" + sess.Project.ID + "/w/" + wid
	f, owner, st := r.PostForm, sess.Config.Owner, sess.Store
	text := strings.TrimSpace(f.Get("text"))
	if _, err := st.Work(wid); err != nil {
		s.fail(w, err)
		return
	}
	action := f.Get("action")
	// What participants see, a reading and a handoff are written against the
	// objective the page showed; the store refuses them if another is
	// current when they commit. A form that does not say which one it
	// showed is refused rather than recorded under whatever is current.
	seen := 0
	if revisionBound[action] {
		if seen, err = strconv.Atoi(f.Get("seen")); err != nil || seen < 1 {
			s.redirect(w, r, back, fmt.Errorf("this form did not say which objective it was showing; nothing was recorded. Reload the page and try again"))
			return
		}
	}
	switch action {
	case "note", "correction", "observation", "decision", "outcome":
		_, err = st.AddEntry(store.Entry{WorkID: wid, Kind: action, Author: owner, Body: text, ReID: store.NormID(f.Get("id")), ExpectRev: seen})
	case "revise":
		base, _ := strconv.Atoi(f.Get("base"))
		_, err = st.Revise(wid, base, text, f.Get("reason"), owner)
	case "reconcile":
		_, err = st.ReconcileAt(store.NormID(f.Get("id")), f.Get("verdict"), text, owner, seen)
	case "seen":
		err = st.MarkSeen(wid)
	case "handoff":
		if strings.TrimSpace(f.Get("to")) == "" {
			err = fmt.Errorf("say who the handoff is for")
			break
		}
		var a store.Assignment
		if a, _, err = handoff.Create(sess, handoff.Request{WorkID: wid, To: strings.TrimSpace(f.Get("to")), Purpose: f.Get("purpose"), Brief: text, Actor: owner, ExpectRev: seen}); err == nil {
			back = "p/" + sess.Project.ID + "/i/" + a.ID
		}
	default:
		err = fmt.Errorf("unknown action %q", view.ClipLine(action, 40))
	}
	s.redirect(w, r, back, err)
}

type fact struct{ K, V string }

type itemPage struct {
	page
	ID, Kind, Note, Frame, Raw string
	Facts                      []fact
	HasText                    bool
	TextTitle, Text            string
}

// content returns the bytes behind an item: a package, captured output or material.
func content(sess *workspace.Session, id string) (b []byte, name string, err error) {
	switch id[0] {
	case 'A':
		a, err := sess.Store.Assignment(id)
		if err != nil {
			return nil, "", err
		}
		b, err = sess.Artifacts.Read(a.PackageSHA)
		return b, id + ".md", err
	case 'X':
		e, err := sess.Store.Execution(id)
		if err != nil {
			return nil, "", err
		}
		if e.State != "finished" {
			return nil, "", fmt.Errorf("%s: %s", id, e.Outcome())
		}
		b, err = sess.Artifacts.Read(e.OutputSHA)
		return b, id + ".txt", err
	case 'F':
		res, err := sess.Store.Resource(id)
		if err != nil {
			return nil, "", err
		}
		switch res.Kind {
		case "artifact":
			b, err = sess.Artifacts.Read(res.SHA256)
		case "file":
			var state string
			state, b = view.OpenResource(sess, res)
			if state == "missing" {
				err = fmt.Errorf("%s: %s is missing", id, res.Ref)
			}
		default:
			err = fmt.Errorf("%s is a link: %s", id, res.Ref)
		}
		return b, path.Base(res.Ref), err
	}
	return nil, "", fmt.Errorf("%s has no content: %w", id, store.ErrNotFound)
}

func (s *Server) item(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer sess.Close()
	id := store.NormID(r.PathValue("id"))
	if id == "" {
		http.NotFound(w, r)
		return
	}
	if id[0] == 'C' {
		// A reading is shown with the result it judges, which lists it.
		rc, err := sess.Store.Reconciliation(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		id = rc.ResultID
	}
	p := "p/" + sess.Project.ID
	d := itemPage{ID: id}
	workID := ""
	add := func(k, v string) {
		if v != "" {
			d.Facts = append(d.Facts, fact{k, v})
		}
	}
	text := func(title string) {
		b, _, err := content(sess, id)
		if err != nil {
			d.Note = err.Error()
			return
		}
		d.Raw = p + "/raw/" + id
		d.HasText, d.TextTitle = true, title
		if !utf8.Valid(b) {
			d.Text = fmt.Sprintf("(%d bytes of binary content; use the raw link to download)", len(b))
		} else if len(b) > 512<<10 {
			d.Text = string(b[:512<<10]) + "\n… (truncated; use the raw link)"
		} else {
			d.Text = string(b)
		}
	}
	switch id[0] {
	case 'A':
		a, err := sess.Store.Assignment(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		workID, d.Kind = a.WorkID, "assignment"
		add("to", a.Participant)
		add("purpose", a.Purpose)
		add("objective", fmt.Sprintf("r%d", a.IntentRev))
		add("source", a.Source.Short())
		add("status", a.Status+" "+a.CloseNote)
		add("prepared", a.CreatedAt+" by "+a.CreatedBy)
		add("give the participant", "vhwb show "+a.ID+" --raw")
		as := view.AssignmentSince(sess.Store, a)
		for _, l := range as.Lines {
			add("since then", l)
		}
		for _, l := range as.Now {
			add("now", l)
		}
		for _, l := range view.AboutLines(view.RecordedAbout(sess.Store, a.WorkID, a.ID, true, false)) {
			add("since then", l)
		}
		text("The package that was handed over")
	case 'R':
		res, err := sess.Store.Result(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		workID, d.Kind = res.WorkID, "result — an attributed claim"
		add("by", res.Author+" on "+res.AssignmentID)
		add("status claimed", res.Status)
		add("answers objective", fmt.Sprintf("r%d (objective was r%d when it arrived)", res.IntentRev, res.ReceivedIntentRev))
		add("source", res.Source.Short()+" ("+res.SourceRelation+" relative to the assignment)")
		add("received", res.CreatedAt)
		recs, cur := view.Readings(sess.Store, res)
		if len(recs) == 0 {
			add("owner's reading", "none recorded")
		}
		for _, rc := range recs {
			add("owner's reading", view.ReadingLine(rc, cur))
		}
		if l := view.ResultNow(res, recs, cur); l != "" {
			add("now", l)
		}
		for _, l := range view.ResultLater(sess.Store, res, true, false) {
			add("since then", l)
		}
		d.HasText, d.TextTitle, d.Text = true, "Report", res.Body
	case 'X':
		e, err := sess.Store.Execution(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		workID, d.Kind = e.WorkID, "execution — "+e.Outcome()
		add("command", view.QuoteArgv(e.Argv))
		add("cwd", e.Cwd)
		add("checks", e.Criterion)
		for _, in := range e.Inputs {
			add("input", view.InputLabel(in))
		}
		if o, err := view.Build(sess, e.WorkID, true); err == nil {
			for _, l := range o.RunSince(e.ID).Lines {
				add("since then", l)
			}
		}
		readers, _ := sess.Store.ExecutionsReading(e)
		for _, x := range readers {
			if x.Candidate {
				add("maybe given to", x.ID+" on "+x.WorkID+": "+x.Outcome()+" (an older record: its input bears this run's label and output digest, so it may also be a file of that name)")
			} else {
				add("given to", x.ID+" on "+x.WorkID+" as stdin: "+x.Outcome())
			}
		}
		add("by", e.Actor+", "+attribution(sess, e.IntentRev, e.AssignmentID))
		add("source", e.Source.Short())
		add("requested / started / finished", e.RequestedAt+" / "+e.StartedAt+" / "+e.FinishedAt)
		text("Captured output")
	case 'F':
		res, err := sess.Store.Resource(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		workID, d.Kind = res.WorkID, res.Kind
		state, _ := view.OpenResource(sess, res)
		if where := view.ResourceElsewhere(sess.Snapshot(), res); where != "" {
			add("attached in", where+" (another checkout: the file at that path here may differ)")
		}
		add("reference", res.Ref)
		add("label", res.Label)
		add("state", state)
		add("sha256 when attached", res.SHA256)
		add("added", res.CreatedAt+" by "+res.AddedBy+", source then "+res.Source.Short())
		for _, l := range view.AboutLines(view.RecordedAbout(sess.Store, res.WorkID, res.ID, true, false)) {
			add("since then", l)
		}
		switch {
		case res.Kind == "url":
		case state == "missing":
			d.Note = "The referenced content is no longer there. The reference and its hash are kept."
		case state == "corrupt":
			d.Note = "The kept snapshot is corrupt: its bytes no longer hash to the recorded sha256, so they are not shown."
		default:
			if state == "changed" {
				d.Note = "The file has changed since it was attached; this is its current content."
			}
			text("Content")
			if ext := strings.ToLower(path.Ext(res.Ref)); d.HasText && (ext == ".html" || ext == ".htm" || ext == ".svg") {
				d.Frame = p + "/frame/" + id
			}
		}
	case 'N':
		e, err := sess.Store.Entry(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		workID, d.Kind = e.WorkID, e.Kind
		add("by", e.Author)
		add("when", e.CreatedAt+", "+attribution(sess, e.IntentRev, e.AssignmentID))
		add("re", e.ReID)
		for _, l := range view.LaterAbout(sess.Store, e, true, false).Lines() {
			add("since then", l)
		}
		d.HasText, d.TextTitle, d.Text = true, e.Kind, e.Body
	default:
		http.NotFound(w, r)
		return
	}
	d.page = s.page(r, id, crumb{"./", sess.Project.Name}, crumb{p + "/w/" + workID, workID})
	s.render(w, "item", d)
}

// raw serves content as inert bytes: never as HTML, whatever it contains.
func (s *Server) raw(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer sess.Close()
	b, name, err := content(sess, store.NormID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	if utf8.Valid(b) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	}
	w.Write(b)
}

// frame serves attached HTML for display inside a sandboxed iframe only.
// Requested any other way (typed into the address bar, opened in a new tab,
// or through a proxy that rewrites our CSP header) it is served as plain text.
func (s *Server) frame(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		s.raw(w, r)
		return
	}
	sess, err := s.open(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer sess.Close()
	id := store.NormID(r.PathValue("id"))
	if id == "" || id[0] != 'F' {
		http.NotFound(w, r)
		return
	}
	b, name, err := content(sess, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Security-Policy", frameCSP)
	if strings.HasSuffix(strings.ToLower(name), ".svg") {
		w.Header().Set("Content-Type", "image/svg+xml")
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	w.Write(b)
}

// attribution reads a record's revision against the assignment it was for.
func attribution(sess *workspace.Session, rev int, assignID string) string {
	arev := 0
	if assignID != "" {
		if a, err := sess.Store.Assignment(assignID); err == nil {
			arev = a.IntentRev
		}
	}
	return view.Attribution(rev, assignID, arev)
}
