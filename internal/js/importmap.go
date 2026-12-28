package js

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// importMap is the content of a <script type="importmap">.
type importMap struct {
	Imports map[string]string            `json:"imports"`
	Scopes  map[string]map[string]string `json:"scopes"`
}

func parseImportMap(src string) (importMap, error) {
	var m importMap
	if err := json.Unmarshal([]byte(src), &m); err != nil {
		return importMap{}, fmt.Errorf("import map: %w", err)
	}
	return m, nil
}

// resolve finds the URL that spec means in the module at from. base is the URL
// that the addresses in the map are relative to.
func (m importMap) resolve(spec, from string, base *url.URL) (string, error) {
	fromURL, err := url.Parse(from)
	if err != nil {
		return "", err
	}
	name := spec
	relative := strings.HasPrefix(spec, "/") || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
	if relative {
		ref, err := parseReference(spec)
		if err != nil {
			return "", err
		}
		name = fromURL.ResolveReference(ref).String()
	}

	target, ok := "", false
	best := ""
	for scope, imports := range m.Scopes {
		prefix := absolute(scope, base)
		if len(prefix) < len(best) || (from != prefix && (!strings.HasSuffix(prefix, "/") || !strings.HasPrefix(from, prefix))) {
			continue
		}
		if t, found := lookupImport(imports, name, base); found {
			best, target, ok = prefix, t, true
		}
	}
	if !ok {
		target, ok = lookupImport(m.Imports, name, base)
	}
	if !ok {
		target = name
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("cannot resolve module %q", spec)
	}
	return u.String(), nil
}

// lookupImport finds name in the map: as it is, or by its longest prefix that
// ends in a slash.
func lookupImport(imports map[string]string, name string, base *url.URL) (string, bool) {
	best, target := "", ""
	for key, value := range imports {
		full := key
		if strings.HasPrefix(key, "/") || strings.HasPrefix(key, "./") || strings.HasPrefix(key, "../") {
			full = absolute(key, base)
		}
		if full == name {
			return absolute(value, base), true
		}
		if strings.HasSuffix(full, "/") && strings.HasPrefix(name, full) && len(full) > len(best) {
			best, target = full, absolute(value, base)+strings.TrimPrefix(name, full)
		}
	}
	return target, best != ""
}

func absolute(raw string, base *url.URL) string {
	if ref, err := parseReference(raw); err == nil {
		return base.ResolveReference(ref).String()
	}
	return raw
}
