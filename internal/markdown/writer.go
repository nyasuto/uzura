package markdown

import "strings"

// writer collects Markdown. It holds back a space until more text follows on
// the same line, so that no line has spaces around it that only came from the
// layout of the HTML source.
type writer struct {
	sb    strings.Builder
	space bool // a space is held back
}

// Write implements io.Writer.
func (w *writer) Write(p []byte) (int, error) {
	w.WriteString(string(p))
	return len(p), nil
}

// WriteString writes s as it is, after a space held back on the same line.
func (w *writer) WriteString(s string) {
	if s == "" {
		return
	}
	if w.space && s[0] != '\n' {
		w.sb.WriteByte(' ')
	}
	w.space = false
	w.sb.WriteString(s)
}

// writeSpace asks for a space before the next text on this line. There is only
// one, however often it is asked for, and none at the start of a line.
func (w *writer) writeSpace() {
	s := w.sb.String()
	w.space = s != "" && !strings.HasSuffix(s, "\n") && !strings.HasSuffix(s, " ")
}

// String returns what was written, without a space held back.
func (w *writer) String() string { return w.sb.String() }
