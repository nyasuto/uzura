package dom_test

import (
	"strings"
	"testing"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/html"
)

func TestCleanTextContent_HTML(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"source line breaks are spaces", "<p>one\n   two</p>", "one two"},
		{"blocks without white space between them", "<p>one</p><p>two</p>", "one\ntwo"},
		{"no blank lines", "<div>\n\n<div>\n<p>one</p>\n\n\n</div>\n<p> two </p></div>", "one\ntwo"},
		{"inline elements do not split words", "a<b>b</b>c <i> d</i>", "abc d"},
		{"line break", "one<br>\ntwo<br><br>three", "one\ntwo\nthree"},
		{"list", "<ul><li>one</li><li>two</li></ul>", "one\ntwo"},
		{"table", "<table><tr><th>a</th><th>b</th></tr>\n<tr><td> 1 </td>\n<td>2</td></tr></table>", "a\tb\n1\t2"},
		{"preformatted", "<p>x</p><pre>if a {\n\n\tb  c\n}\n</pre><p>y</p>", "x\nif a {\n\n\tb  c\n}\ny"},
		{"inline element in preformatted", "<pre><b>a</b>\n  <b>b</b></pre>", "a\n  b"},
		{"non-breaking spaces", "a&nbsp;&nbsp; b", "a b"},
		{"ideographic space", "山田　花子", "山田　花子"},
		{"hidden block", "a<div hidden>x</div>b", "ab"},
		{"datalist", "<datalist><option>x</option></datalist>a", "a"},
		{"select", "Region<select><option>All<option selected> Japan \n (ja)<option>Peru</select>next",
			"Region [select: Japan (ja) (3 options)] next"},
		{"select without a choice", "<select><option>All<option>Japan</select>", "[select: All (2 options)]"},
		{"select with a group", "<select><optgroup label=g><option>a<option>b</optgroup></select>", "[select: a (2 options)]"},
		{"select multiple", "<select multiple><option selected>a<option>b<option selected>c</select>", "[select: a, c (3 options)]"},
		{"select multiple without a choice", "<select multiple><option>a</select>", "[select: 1 options]"},
		{"select with an empty choice", "<select><option value=''></option><option>a</select>", "[select: 2 options]"},
		{"empty select", "<select></select>", "[select: 0 options]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := html.Parse(strings.NewReader("<body>" + tt.body + "</body>"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSuffix(dom.CleanTextContent(doc.Body()), "\n"); got != tt.want {
				t.Errorf("CleanTextContent() = %q, want %q", got, tt.want)
			}
		})
	}
}
