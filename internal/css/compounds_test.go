package css

import (
	"slices"
	"testing"
)

func TestCompounds(t *testing.T) {
	tests := []struct {
		selector string
		want     []string
	}{
		{"a", []string{"a"}},
		{" section  h2.x > a#y ", []string{"section", "h2.x", "a#y"}},
		{"a+b~c>d", []string{"a", "b", "c", "d"}},
		{`a[title="x ] > y"] b`, []string{`a[title="x ] > y"]`, "b"}},
		{`a[title='it"s, ok'] b`, []string{`a[title='it"s, ok']`, "b"}},
		{"li:not(.a, .b > c) a", []string{"li:not(.a, .b > c)", "a"}},
		{"li:nth-child(2n + 1)", []string{"li:nth-child(2n + 1)"}},
		{`.md\:flex a`, []string{`.md\:flex`, "a"}},
		{`.a\,b a`, []string{`.a\,b`, "a"}},
		{`main #\32 024 a`, []string{"main", `#\32 024`, "a"}},
		{`#\000032 a`, []string{`#\000032 a`}},
		{`a\`, []string{`a\`}},
		{"a, b", nil},
		{"", nil},
		{" > ", nil},
	}
	for _, tt := range tests {
		if got := Compounds(tt.selector); !slices.Equal(got, tt.want) {
			t.Errorf("Compounds(%q) = %q, want %q", tt.selector, got, tt.want)
		}
	}
}
