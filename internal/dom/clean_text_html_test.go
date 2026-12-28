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
		{"empty cells keep their column", "<table><tr><td>a</td><td></td><td>c</td></tr><tr><td></td><td>b</td><td></td></tr></table>", "a\t\tc\n\tb"},
		{"form in a row", "<table><tr><form action=/c><input type=hidden><td>a</td><td>b</td></form></tr></table>", "a\tb"},
		{"blocks in cells", "<table><tr><td><p>a</p></td><td><div>b</div></td></tr></table>", "a\tb"},
		{"hidden cell", "<table><tr><td>a</td><td hidden>b</td><td>c</td></tr></table>", "a\tc"},
		{"layout table", "<table><tr><td>menu</td><td><h1>a</h1><p>b</p></td><td>side</td></tr></table>", "menu\na\nb\nside"},
		{"nested table", "<table><tr><td>1.</td><td><table><tr><td>x</td><td>y</td></tr></table></td></tr></table>", "1.\tx\ty"},
		{"headings and other blocks", "<h2>a</h2><div>b</div><section>c</section><dl><dt>d</dt><dd>e</dd></dl>", "a\nb\nc\nd\ne"},
		{"line breaks in preformatted", "<pre>a<br><br>b</pre>", "a\n\nb"},
		{"textarea", "<textarea>a\n  b</textarea>", "a\n  b"},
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
		{"empty select", "a<select></select>b", "a b"},
		{"select with styled options", "<select><button><selectedcontent></selectedcontent></button><option><span>&#127471;</span> Japan</select>", "[select: \U0001F1EF Japan (1 options)]"},
		{"select without an end tag", "<form><select><option>x<option>y</form><p>text</p><a href=/a>link</a>", "x\ny\ntext\nlink"},
		{"text after the options without an end tag", "<select><option>x</option></form>text <button>go</button>", "x\ntext go"},
		{"text in a select without options", "a<select></form>text <b>b</b>", "a text b"},
		{"select with many choices", "<select multiple>" + strings.Repeat("<option selected>12345678", 50) + "</select>",
			"[select: " + strings.Repeat("12345678, ", 10) + "… (50 options)]"},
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

func TestCleanTextLine(t *testing.T) {
	tests := []struct {
		name string
		body string
		opts dom.LineOptions
		want string
	}{
		{"blocks, cells and code", "<p>a</p><table><tr><td>b</td><td>c</td></tr></table><pre>d\n  e</pre>", dom.LineOptions{}, "a b c d e"},
		{"ideographic space", "<p>山田　花子</p>", dom.LineOptions{}, "山田　花子"},
		{"skip", "a<select><option>b</select><i>c</i>", dom.LineOptions{Skip: []string{"select", "i"}}, "a"},
		{"skip keeps what follows a select without an end tag", "a<select><option>b<p>c</p>", dom.LineOptions{Skip: []string{"select"}}, "a b c"},
		{"hidden", "<i aria-hidden=true>x</i><script>y</script>", dom.LineOptions{Hidden: true}, "x"},
		{"up to the limit", "<p>ab</p><p>cd</p>", dom.LineOptions{MaxLen: 5}, "ab cd"},
		{"over the limit", "<p>ab</p><p>cd</p><p>ef</p>", dom.LineOptions{MaxLen: 5}, "ab cd…"},
		{"not within a character", "ああ", dom.LineOptions{MaxLen: 4}, "あ…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := html.Parse(strings.NewReader("<body>" + tt.body + "</body>"))
			if err != nil {
				t.Fatal(err)
			}
			if got := dom.CleanTextLine(doc.Body(), tt.opts); got != tt.want {
				t.Errorf("CleanTextLine() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCleanTextContent_Document checks that the root element is read even if the
// page hides it, as some do until a script shows it, and that it may be missing.
func TestCleanTextContent_Document(t *testing.T) {
	for _, page := range []string{
		`<html><title>T</title><p>text</p></html>`,
		`<html style="display:none"><title>T</title><p>text</p></html>`,
		`<html hidden><title>T</title><p>text</p></html>`,
		`<html aria-hidden="true"><title>T</title><p>text</p></html>`,
	} {
		doc, err := html.Parse(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		if got := dom.CleanTextContent(doc); got != "T\ntext" {
			t.Errorf("%s: text = %q", page, got)
		}
		doc.DocumentElement().Remove()
		if got := dom.CleanTextContent(doc); got != "" {
			t.Errorf("without a root: text = %q", got)
		}
	}
}
