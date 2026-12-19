package web

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// htmlForm is a form as a browser would submit it from the rendered page:
// hidden and text inputs with their values, textareas with their content,
// selects with their selected (or first) option. Only controls a person can
// change may be filled; nothing else is added.
type htmlForm struct {
	t       *testing.T
	Action  string
	Values  url.Values
	visible map[string]bool
}

var (
	formRe     = regexp.MustCompile(`(?s)<form method="post" action="([^"]*)">(.*?)</form>`)
	inputRe    = regexp.MustCompile(`<input ([^>]*)>`)
	attrRe     = regexp.MustCompile(`(\w+)="([^"]*)"`)
	textareaRe = regexp.MustCompile(`(?s)<textarea ([^>]*)>(.*?)</textarea>`)
	selectRe   = regexp.MustCompile(`(?s)<select name="([^"]*)">(.*?)</select>`)
	optionRe   = regexp.MustCompile(`<option(?: value="([^"]*)")?( selected)?>([^<]*)</option>`)
)

func attrs(s string) map[string]string {
	m := map[string]string{}
	for _, a := range attrRe.FindAllStringSubmatch(s, -1) {
		m[a[1]] = html.UnescapeString(a[2])
	}
	return m
}

// formsOn lists the forms of a rendered page.
func formsOn(t *testing.T, body string) []*htmlForm {
	var out []*htmlForm
	for _, m := range formRe.FindAllStringSubmatch(body, -1) {
		f := &htmlForm{t: t, Action: "/" + strings.TrimPrefix(html.UnescapeString(m[1]), "/"), Values: url.Values{}, visible: map[string]bool{}}
		for _, in := range inputRe.FindAllStringSubmatch(m[2], -1) {
			a := attrs(in[1])
			if a["name"] == "" {
				continue
			}
			f.Values.Add(a["name"], a["value"])
			if a["type"] != "hidden" {
				f.visible[a["name"]] = true
			}
		}
		for _, ta := range textareaRe.FindAllStringSubmatch(m[2], -1) {
			a := attrs(ta[1])
			f.Values.Set(a["name"], html.UnescapeString(ta[2]))
			f.visible[a["name"]] = true
		}
		for _, se := range selectRe.FindAllStringSubmatch(m[2], -1) {
			val := ""
			for i, o := range optionRe.FindAllStringSubmatch(se[2], -1) {
				v := o[3]
				if strings.Contains(o[0], ` value="`) {
					v = o[1]
				}
				if i == 0 || o[2] != "" {
					val = html.UnescapeString(v)
				}
			}
			f.Values.Set(se[1], val)
			f.visible[se[1]] = true
		}
		out = append(out, f)
	}
	return out
}

// formFor is the form on the page whose action field is action.
func formFor(t *testing.T, body, action string) *htmlForm {
	t.Helper()
	for _, f := range formsOn(t, body) {
		if f.Values.Get("action") == action {
			return f
		}
	}
	t.Fatalf("no %s form on the page", action)
	return nil
}

// fill sets a control the person can change; a hidden or absent one fails.
func (f *htmlForm) fill(name, value string) *htmlForm {
	f.t.Helper()
	if !f.visible[name] {
		f.t.Fatalf("the %s form has no control %q a person could fill", f.Values.Get("action"), name)
	}
	f.Values.Set(name, value)
	return f
}
