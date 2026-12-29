package main

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestResearchPublicHTTPSOnly(t *testing.T) {
	for _, addr := range []string{"10.10.0.1", "169.254.169.254", "192.168.0.3", "::1", "fe80::1", "::ffff:127.0.0.1", "127.1.2.3", "100.64.5.6", "198.19.1.2", "2001:db8::1", "0.0.0.0", "::", "ff00::1"} {
		if citationIP(netip.MustParseAddr(addr)) {
			t.Fatal(addr)
		}
	}
	for _, s := range []string{"http://example.org", "file:///D:/a", "https://local", "https://host.internal", "https://a.example.org:888", "https://example.org/abc?token=a", "https://127.0.0.1/", "https://[::1]/", "https://a@b.com/", "https://foo.bar/?path=x", "https://foo.invalid/", "https://a.b/%0d"} {
		if publicSource(s) {
			t.Fatal(s)
		}
	}
	if !publicSource("https://developers.google.com/search/docs") {
		t.Fatal("public source rejected")
	}
}
func TestResearchChecksBodyWhenAGYOmitsIt(t *testing.T) {
	w := webProof{answer: `{"claims":[{"claim":"Test","url":"https://example.org/news","date":"2025-12-10","evidence":"laboratory test data"}]}`}
	calls := 0
	fetch := func(url string) (string, error) {
		calls++
		return citationText([]byte(`<!DOCTYPE html><html><head><title>skip</title></head><body><script>bad</script><p>laboratory <strong>test</strong> data</p>Last updated 2026-12-28 UTC.</body></html>`), true)
	}
	if _, err := w.verifySources(fetch); err == nil || calls != 0 {
		t.Fatal("search missing")
	}
	w.searched = true
	s, err := w.verifySources(fetch)
	if err != nil || !strings.Contains(s, "2026-12-28") || !strings.Contains(s, "neon_https") || calls != 1 {
		t.Fatal(err, s, calls)
	}
	w.answer = strings.Replace(w.answer, "laboratory test data", "invented words", 1)
	if _, err = w.verifySources(fetch); err == nil {
		t.Fatal("bad evidence")
	}
	if _, err = w.verifySources(func(string) (string, error) { return "", errSource }); err == nil {
		t.Fatal("offline")
	}
}
func TestResearchLivePublicDocument(t *testing.T) {
	if os.Getenv("NEON_LIVE_CITATION") != "1" {
		t.Skip("optional public page check without AGY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := openCitation(ctx, "https://developers.google.com/search/docs/appearance/structured-data/intro-structured-data")
	mustApply(t, err)
	t.Log("page bytes", len(s), "update field", updateDate.FindString(s))
	if !strings.Contains(s, "structured data") || updateDate.FindString(s) == "" {
		t.Fatal("content unavailable")
	}
}

// Test the HTTP and quote verification path with synthetic claim objects,
// without an AGY call or any access to project files.
func TestResearchLiveUndatedExamples(t *testing.T) {
	if os.Getenv("NEON_LIVE_CITATION") != "1" {
		t.Skip("optional release page checks without AGY")
	}
	for _, tc := range []struct{ label, url, quote string }{
		{"Go", "https://go.dev/doc/devel/release", "Release History"},
		{"Python", "https://www.python.org/downloads/release/python-3130/", "Python 3.13.0"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			raw, err := json.Marshal(object{"claims": []object{
				{"claim": "Example heading", "url": tc.url, "evidence": tc.quote, "date": nil},
				{"claim": "Bad quotation", "url": tc.url, "evidence": "Invented excerpt 38d8bb70e8"},
			}})
			mustApply(t, err)
			w := webProof{searched: true, answer: string(raw)}
			s, err := w.verifySources(func(url string) (string, error) { return openCitation(ctx, url) })
			if err != nil {
				t.Fatal(err, s)
			}
			var result struct{ Claims, Rejected []object }
			mustApply(t, json.Unmarshal([]byte(s), &result))
			if len(result.Claims) != 1 || len(result.Rejected) != 1 || result.Rejected[0]["reason"] != "quote_not_found" ||
				result.Claims[0]["date"] != nil || result.Claims[0]["date_verified"] != false || result.Claims[0]["verified_by"] != "neon_https" {
				t.Fatal(s)
			}
		})
	}
}
