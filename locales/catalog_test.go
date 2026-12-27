package locales

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChineseMessagesAndPlurals(t *testing.T) {
	zh := In("zh-Hans")
	if got := zh.Language(); got != "语言" {
		t.Fatalf("language = %q", got)
	}
	if got := zh.MsgDFileSChanged(2); got != "已更改 2 个文件" {
		t.Fatalf("Chinese count = %q", got)
	}
	en := In("en")
	if got := en.MsgDFileSChanged(1); got != "1 file changed" {
		t.Fatalf("English singular = %q", got)
	}
	if got := en.MsgDFileSChanged(2); got != "2 files changed" {
		t.Fatalf("English plural = %q", got)
	}
}

func TestLockedWorktreeRemovalWarnsAboutFilesInChinese(t *testing.T) {
	got := In("zh-Hans").GitWorktreeRemoveLockedQuestion("topic")
	want := "“topic”已锁定。解锁并删除它？工作树中已修改或未跟踪的文件将一并删除。分支保留。"
	if got != want {
		t.Fatalf("locked worktree warning = %q, want %q", got, want)
	}
}

func TestLocaleMatrixCompleteValidAndBiDiClean(t *testing.T) {
	files, err := filepath.Glob("*.json")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	if !slices.Contains(files, "en.json") {
		t.Fatalf("missing source catalog en.json in %v", files)
	}

	catalogs := make(map[string]map[string]string, len(files))
	metas := make(map[string]map[string]map[string]string, len(files))
	for _, f := range files {
		catalogs[f], metas[f] = decodeStrictLocaleJSON(t, f)
	}

	en := catalogs["en.json"]
	enMeta := metas["en.json"]
	if len(en) == 0 {
		t.Fatal("en.json is empty")
	}

	for _, f := range files {
		msgs := catalogs[f]
		meta := metas[f]
		for k, enVal := range en {
			val, ok := msgs[k]
			if !ok {
				t.Errorf("%s: missing key %q present in en.json", f, k)
				continue
			}
			if enVal != "" && strings.TrimSpace(val) == "" {
				t.Errorf("%s: key %q has empty translation", f, k)
			}
			enParams := extractICUParams(enVal)
			locParams := extractICUParams(val)
			if !mapsKeyEqual(enParams, locParams) {
				t.Errorf("%s: key %q placeholder mismatch: got %v want %v (en=%q loc=%q)",
					f, k, mapKeys(locParams), mapKeys(enParams), enVal, val)
			}
			if hasForbiddenBiDi(val) {
				t.Errorf("%s: key %q contains invisible BiDi control rune: %q", f, k, val)
			}
		}
		for k := range msgs {
			if _, ok := en[k]; !ok {
				t.Errorf("%s: extra key %q absent from en.json", f, k)
			}
		}
		for mk, enTypes := range enMeta {
			locTypes, ok := meta[mk]
			if !ok || !mapsExactEqual(enTypes, locTypes) {
				t.Errorf("%s: metadata %q mismatch: got %v want %v", f, mk, locTypes, enTypes)
			}
		}
	}

	// Format every entry across all locales & plural counts, ensuring zero BiDi control chars
	// or unformatted ICU blocks.
	locales := make([]string, 0, len(files)+1)
	locales = append(locales, "")
	for _, f := range files {
		locales = append(locales, strings.TrimSuffix(f, ".json"))
	}
	counts := []int{0, 1, 2, 5}
	for k, enVal := range en {
		params := extractICUParams(enVal)
		isPlural := false
		for _, pType := range params {
			if pType == "plural" || pType == "selectordinal" {
				isPlural = true
				break
			}
		}
		loopCounts := counts[:1]
		if isPlural {
			loopCounts = counts
		}
		for _, loc := range locales {
			for _, cnt := range loopCounts {
				args := make(map[string]any, len(params))
				for name, kind := range params {
					if kind == "plural" || kind == "selectordinal" || kind == "number" || enMeta[k][name] == "int" {
						args[name] = cnt
					} else {
						args[name] = "sample"
					}
				}
				var out string
				if len(args) == 0 {
					out = Catalog.Format(loc, k, nil)
				} else {
					out = Catalog.Format(loc, k, args)
				}
				if !utf8.ValidString(out) {
					t.Errorf("locale=%q key=%q produced invalid UTF-8: %q", loc, k, out)
				}
				if enVal != "" && strings.TrimSpace(out) == "" {
					t.Errorf("locale=%q key=%q formatted empty", loc, k)
				}
				if hasForbiddenBiDi(out) {
					t.Errorf("locale=%q key=%q formatted with BiDi control character: %q", loc, k, out)
				}
				if strings.Contains(out, ", plural,") {
					t.Errorf("locale=%q key=%q left unformatted ICU plural block: %q", loc, k, out)
				}
			}
		}
	}
}

func TestLocaleCodegenFreshness(t *testing.T) {
	en, _ := decodeStrictLocaleJSON(t, "en.json")
	src, err := os.ReadFile("catalog_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`Catalog\.Format\(msgs\.locale,\s*"([^"]+)"`)
	matches := re.FindAllSubmatch(src, -1)
	genKeys := make(map[string]bool, len(matches))
	for _, m := range matches {
		genKeys[string(m[1])] = true
	}
	for k := range en {
		if !genKeys[k] {
			t.Errorf("catalog_gen.go is missing key %q from en.json; run `go tool mygo generate .`", k)
		}
	}
	for k := range genKeys {
		if _, ok := en[k]; !ok {
			t.Errorf("catalog_gen.go has stale key %q absent from en.json; run `go tool mygo generate .`", k)
		}
	}
}

func decodeStrictLocaleJSON(t *testing.T, path string) (map[string]string, map[string]map[string]string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		t.Fatalf("%s: invalid JSON: %v", path, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		t.Fatalf("%s: expected top-level JSON object", path)
	}
	seen := make(map[string]bool)
	out := make(map[string]string)
	meta := make(map[string]map[string]string)
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			t.Fatalf("%s: reading key: %v", path, err)
		}
		key, ok := kt.(string)
		if !ok {
			t.Fatalf("%s: non-string key %T", path, kt)
		}
		if seen[key] {
			t.Fatalf("%s: duplicate JSON key %q", path, key)
		}
		seen[key] = true
		if strings.HasPrefix(key, "@") {
			var m struct {
				Placeholders map[string]struct {
					Type string `json:"type"`
				} `json:"placeholders"`
			}
			if err := dec.Decode(&m); err != nil {
				t.Fatalf("%s: metadata key %q invalid object: %v", path, key, err)
			}
			pt := make(map[string]string, len(m.Placeholders))
			for pn, pv := range m.Placeholders {
				pt[pn] = pv.Type
			}
			meta[strings.TrimPrefix(key, "@")] = pt
			continue
		}
		var val string
		if err := dec.Decode(&val); err != nil {
			t.Fatalf("%s: key %q value must be string: %v", path, key, err)
		}
		out[key] = val
	}
	if _, err := dec.Token(); err != nil {
		t.Fatalf("%s: closing object: %v", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Fatalf("%s: trailing data after JSON object: %v", path, err)
	}
	return out, meta
}

func mapsExactEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

func extractICUParams(s string) map[string]string {
	out := make(map[string]string)
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			// Skip ICU apostrophe escaping if paired; standalone apostrophe is literal.
			continue
		}
		if s[i] != '{' {
			continue
		}
		// Find matching top-level closing brace for this placeholder.
		depth := 1
		j := i + 1
		for j < len(s) && depth > 0 {
			switch s[j] {
			case '{':
				depth++
			case '}':
				depth--
			}
			j++
		}
		if depth != 0 {
			break
		}
		inner := s[i+1 : j-1]
		name := inner
		kind := "string"
		if comma := strings.IndexByte(inner, ','); comma >= 0 {
			name = inner[:comma]
			rest := strings.TrimSpace(inner[comma+1:])
			if comma2 := strings.IndexByte(rest, ','); comma2 >= 0 {
				kind = strings.TrimSpace(rest[:comma2])
			} else {
				kind = rest
			}
		}
		name = strings.TrimSpace(name)
		if name != "" {
			out[name] = kind
		}
		i = j - 1
	}
	return out
}

func hasForbiddenBiDi(s string) bool {
	for _, r := range s {
		switch {
		case r == '\u200E', r == '\u200F':
			return true
		case r >= '\u202A' && r <= '\u202E':
			return true
		case r >= '\u2066' && r <= '\u2069':
			return true
		}
	}
	return false
}

func mapsKeyEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func mapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
