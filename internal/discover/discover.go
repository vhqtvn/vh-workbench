// Package discover finds vhwb capabilities and documentation by what a
// participant wants to do, not only by name.
//
// It indexes what already exists — command metadata, embedded documents
// split at their headings, the agent skill, and (when asked) the work items
// the caller may see — and ranks with a plain term-weighting score. The index
// is built on every call from those sources, so it cannot drift from them;
// there is no model, embedding or stored index.
package discover

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Item is one thing that can be found.
type Item struct {
	Kind  string `json:"kind"`  // command | doc | skill | example | work
	ID    string `json:"id"`    // e.g. "handoff", "design#7-a-handoff-is-…", "N12"
	Title string `json:"title"` // one line
	Open  string `json:"open"`  // the command that shows it in full
	// Name and Text are searched; Name (command name, heading) weighs more.
	Name string `json:"-"`
	Text string `json:"-"`
	// Weight multiplies the score; 0 is taken as 1.
	Weight float64 `json:"-"`
}

// Hit is a ranked search result.
type Hit struct {
	Item
	Score   float64  `json:"score"`
	Matched []string `json:"matched"`
	Snippet string   `json:"snippet,omitempty"`
}

var word = regexp.MustCompile(`[\p{L}\p{N}]+`)

var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are as at be by can do does for from has have how i if in into is it its
		me my of on or so that the this to was what when where which who why will with without you your
		should would could want need get use using vhwb`) {
		stop[w] = true
	}
}

// stem reduces a word to a crude common form so that "reports", "reported"
// and "reporting" meet. It only has to be consistent, not linguistic.
func stem(w string) string {
	for _, suf := range []string{"ations", "ation", "ness", "ments", "ment", "ings", "ing", "ies", "ied", "ly", "ed", "es", "s"} {
		if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
			w = strings.TrimSuffix(w, suf)
			if suf == "ies" || suf == "ied" {
				w += "y"
			}
			break
		}
	}
	return w
}

// Terms splits text into searchable terms.
func Terms(s string) []string {
	var out []string
	for _, w := range word.FindAllString(strings.ToLower(s), -1) {
		if stop[w] || (len(w) < 2 && !unicode.IsDigit(rune(w[0]))) {
			continue
		}
		out = append(out, stem(w))
	}
	return out
}

// Search ranks items for a query with BM25 over name and text (name terms
// count three times). Ties keep the order of items, so commands, listed
// first, win over the documents that describe them.
func Search(items []Item, query string, n int) []Hit {
	q := Terms(query)
	if len(q) == 0 {
		return nil
	}
	type doc struct {
		tf  map[string]float64
		len float64
	}
	docs := make([]doc, len(items))
	df := map[string]int{}
	total := 0.0
	for i, it := range items {
		d := doc{tf: map[string]float64{}}
		for _, t := range Terms(it.Name) {
			d.tf[t] += 3
			d.len += 3
		}
		for _, t := range Terms(it.Text) {
			d.tf[t]++
			d.len++
		}
		for t := range d.tf {
			df[t]++
		}
		docs[i] = d
		total += d.len
	}
	avg := total / math.Max(1, float64(len(items)))
	const k1, b = 1.2, 0.75
	var hits []Hit
	for i, d := range docs {
		score := 0.0
		var matched []string
		seen := map[string]bool{}
		for _, t := range q {
			if seen[t] {
				continue
			}
			seen[t] = true
			f := d.tf[t]
			if f == 0 {
				// "bench" and "benchmark": a term that begins the other
				// counts for half.
				for dt, n := range d.tf {
					if len(t) >= 4 && len(dt) >= 4 && (strings.HasPrefix(dt, t) || strings.HasPrefix(t, dt)) {
						f += n / 2
					}
				}
				if f == 0 {
					continue
				}
			}
			idf := math.Log(1 + (float64(len(items))-float64(df[t])+0.5)/(float64(df[t])+0.5))
			score += idf * f * (k1 + 1) / (f + k1*(1-b+b*d.len/avg))
			matched = append(matched, t)
		}
		if score == 0 {
			continue
		}
		// Covering more of the question matters more than repeating one word.
		score *= float64(len(matched)) / float64(len(seen))
		if w := items[i].Weight; w > 0 {
			score *= w
		}
		hits = append(hits, Hit{Item: items[i], Score: math.Round(score*100) / 100, Matched: matched, Snippet: snippet(items[i].Text, matched)})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if n > 0 && len(hits) > n {
		hits = hits[:n]
	}
	return hits
}

// snippet is the line of text that matches the most query terms.
func snippet(text string, matched []string) string {
	best, bestN := "", 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "-*|#>"))
		if line == "" {
			continue
		}
		n := 0
		ts := map[string]bool{}
		for _, t := range Terms(line) {
			ts[t] = true
		}
		for _, m := range matched {
			if ts[m] {
				n++
			}
		}
		if n > bestN {
			best, bestN = line, n
		}
	}
	r := []rune(strings.Join(strings.Fields(best), " "))
	if len(r) > 160 {
		r = append(r[:159], '…')
	}
	return string(r)
}

// Section is part of a Markdown document, from one heading to the next
// heading of the same or a higher level.
type Section struct {
	Doc     string `json:"doc"`
	Anchor  string `json:"anchor"`
	Level   int    `json:"level"`
	Heading string `json:"heading"`
	Body    string `json:"-"`
}

// Sections splits a Markdown document at its headings. Text before the
// first heading belongs to a level-0 section named after the document.
func Sections(doc, text string) []Section {
	var out []Section
	cur := Section{Doc: doc, Anchor: "", Heading: doc}
	var body []string
	flush := func() {
		cur.Body = strings.TrimSpace(strings.Join(body, "\n"))
		if cur.Body != "" || cur.Level > 0 {
			out = append(out, cur)
		}
	}
	fence := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fence = !fence
		}
		lvl := 0
		for lvl < len(line) && line[lvl] == '#' {
			lvl++
		}
		if !fence && lvl > 0 && lvl <= 4 && len(line) > lvl && line[lvl] == ' ' {
			flush()
			h := strings.TrimSpace(line[lvl:])
			cur, body = Section{Doc: doc, Anchor: Anchor(h), Level: lvl, Heading: h}, nil
			continue
		}
		body = append(body, line)
	}
	flush()
	return out
}

// Anchor is a heading's identifier, the way GitHub forms it.
func Anchor(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// Body returns a section with all of its subsections.
func Body(secs []Section, i int) string {
	var b strings.Builder
	for j := i; j < len(secs); j++ {
		if j > i && secs[j].Level <= secs[i].Level {
			break
		}
		if secs[j].Level > 0 {
			b.WriteString(strings.Repeat("#", secs[j].Level) + " " + secs[j].Heading + "\n\n")
		}
		b.WriteString(secs[j].Body + "\n\n")
	}
	return strings.TrimSpace(b.String()) + "\n"
}
