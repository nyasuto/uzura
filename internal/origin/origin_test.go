package origin

import (
	"net/url"
	"testing"
)

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want Relation
	}{
		{"https://a.test/x", "https://a.test/y?z", SameOrigin},
		{"https://A.test/", "https://a.test:443/", SameOrigin},
		{"http://a.test:80/", "http://a.test/", SameOrigin},
		{"https://www.example.co.uk/", "https://api.example.co.uk:8443/", SameSite},
		{"https://日本語.jp/", "https://xn--wgv71a119e.jp/", SameOrigin},
		{"https://one.公司.cn/", "https://two.公司.cn/", CrossSite},
		{"http://127.0.0.1:1/", "http://127.0.0.1:2/", SameSite},
		{"http://[::1]:1/", "http://[::1]:2/", SameSite},
		{"http://127.0.0.1/", "http://10.0.0.1/", CrossSite},
		{"https://one.co.uk/", "https://two.co.uk/", CrossSite},
		{"https://one.github.io/", "https://two.github.io/", CrossSite},
		{"https://a.test/", "http://a.test/", CrossSite},
		{"about:blank", "about:blank", CrossSite},
	}
	for _, tt := range tests {
		a, errA := url.Parse(tt.a)
		b, errB := url.Parse(tt.b)
		if errA != nil || errB != nil {
			t.Fatal(errA, errB)
		}
		if got := Compare(a, b); got != tt.want {
			t.Errorf("Compare(%s, %s) = %s, want %s", tt.a, tt.b, got, tt.want)
		}
		if got := Compare(b, a); got != tt.want {
			t.Errorf("Compare(%s, %s) = %s, want %s", tt.b, tt.a, got, tt.want)
		}
	}
}

func TestOf(t *testing.T) {
	for raw, want := range map[string]string{
		"https://U:p@A.test:443/x?y#z": "https://a.test",
		"http://[::1]:80/":             "http://[::1]",
		"http://a.test:8080/":          "http://a.test:8080",
		"about:blank":                  "null",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := Of(u); got != want {
			t.Errorf("Of(%s) = %s, want %s", raw, got, want)
		}
	}
}
