// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestErrorCodesAreTranslated makes sure every error code the API can send
// has a text in the interface's message catalogs.
func TestErrorCodesAreTranslated(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`errorf\(http\.Status\w+, "([a-z_]+)"`),
		regexp.MustCompile(`Code: "([a-z_]+)"`),
		regexp.MustCompile(`oidcFail\(w, r, rc, "([a-z_]+)"`),
		regexp.MustCompile(`testResult\{[^}]*Code: "([a-z_]+)"`),
		regexp.MustCompile(`code := "([a-z_]+)"`),
		regexp.MustCompile(`code = "([a-z_]+)"`),
	}
	codes := map[string]bool{"validation_failed": true}
	// The builders of the table designer and of database accounts return
	// their own codes.
	for _, pkg := range []string{"ddl", "accounts"} {
		more, err := filepath.Glob(filepath.Join("..", pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, more...)
	}
	patterns = append(patterns, regexp.MustCompile(`bad\("([a-z_]+)"`))
	for _, f := range files {
		if filepath.Ext(f) != ".go" || regexp.MustCompile(`_test\.go$`).MatchString(f) {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range patterns {
			for _, m := range p.FindAllStringSubmatch(string(src), -1) {
				codes[m[1]] = true
			}
		}
	}
	if len(codes) < 20 {
		t.Fatalf("found only %d codes; the patterns no longer match the source", len(codes))
	}
	for _, lang := range []string{"en", "de"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "i18n", "messages", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var catalog map[string]string
		if err := json.Unmarshal(raw, &catalog); err != nil {
			t.Fatal(err)
		}
		for code := range codes {
			if catalog["error."+code] == "" {
				t.Errorf("%s.json has no text for the API error code %q", lang, code)
			}
		}
	}
}
