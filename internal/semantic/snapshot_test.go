package semantic

import (
	"errors"
	"strings"
	"testing"

	"github.com/nyasuto/uzura/internal/html"
)

func TestSnapshotElement(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<main><a href="/a">a</a><a href="/b">b</a></main>`))
	if err != nil {
		t.Fatal(err)
	}
	s := NewSnapshot(doc, 0)
	if want := "[main] ab\n  [link#2] a → /a\n  [link#3] b → /b\n"; s.String() != want {
		t.Fatalf("String() = %q, want %q", s, want)
	}
	el, err := s.Element(3)
	if err != nil || el.GetAttribute("href") != "/b" {
		t.Fatalf("Element(3) = %v, %v", el, err)
	}

	el.Remove()
	tests := []struct {
		name string
		s    *Snapshot
		id   int
		want error
	}{
		{"removed from the page", s, 3, ErrNodeGone},
		{"never existed", s, 99, ErrUnknownNode},
		{"no snapshot yet", nil, 1, ErrUnknownNode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.s.Element(tt.id); !errors.Is(err, tt.want) {
				t.Errorf("Element(%d) error = %v, want %v", tt.id, err, tt.want)
			}
		})
	}
}

func TestParseNodeSelector(t *testing.T) {
	tests := []struct {
		input string
		id    int
		ok    bool
	}{
		{"node:1", 1, true},
		{"node:42", 42, true},
		{"node:0", 0, false},
		{"node:-1", 0, false},
		{"node:abc", 0, false},
		{"#btn", 0, false},
		{".class", 0, false},
		{"", 0, false},
	}

	for _, tt := range tests {
		id, ok := ParseNodeSelector(tt.input)
		if ok != tt.ok || id != tt.id {
			t.Errorf("ParseNodeSelector(%q) = (%d, %v), want (%d, %v)", tt.input, id, ok, tt.id, tt.ok)
		}
	}
}
