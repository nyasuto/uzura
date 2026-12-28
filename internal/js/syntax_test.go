package js

import (
	"fmt"
	"testing"
)

// Syntax and built-ins that ordinary site scripts use and that depend on the
// goja version. One unsupported construct stops the whole script.
func TestEngineSupportsCommonSyntax(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"for await", `(async () => { for await (const x of [1]) {} })(); "ok"`, "ok"},
		{"named groups", `/(?<year>\d{4})/.exec("in 2026").groups.year`, "2026"},
		{"unicode property escape", `/^\p{L}+$/u.test("日本語")`, "true"},
		{"max code point escape", `"\u{10ffff}".length`, "2"},
		{"Object.groupBy", `Object.groupBy([1, 2, 3], n => n % 2 ? "odd" : "even").odd.length`, "2"},
		{"Promise.withResolvers", `typeof Promise.withResolvers().resolve`, "function"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := New().Eval(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != tt.want {
				t.Errorf("got %v, want %s", got, tt.want)
			}
		})
	}
}
