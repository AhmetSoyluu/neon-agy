package main

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestResearchRequiresOpenedSource(t *testing.T) {
	const page = "https://example.org/news"
	const snippet = "A local example with a short quote"
	const answer = `{"claims":[{"claim":"Example","url":"https://example.org/news","date":"2026-12-28","evidence":"a short quote"}]}`
	for _, tc := range []struct {
		label, url, body, answer string
		code                     int
		want                     bool
	}{
		{"read", page, "2026-12-28 " + snippet, answer, 200, true},
		{"wrong URL", page + "/else", "2026-12-28 " + snippet, answer, 200, false},
		{"bad date", page, "2026-12-27 " + snippet, answer, 200, true},
		{"not opened", page, "", answer, 200, false},
		{"error", page, "2026-12-28 " + snippet, answer, 403, false},
		{"imaginary quote", page, "2026-12-28 " + snippet, strings.Replace(answer, "short", "bogus", 1), 200, false},
		{"local", "https://127.0.0.1/news", "2026-12-28 " + snippet, strings.Replace(answer, "example.org", "127.0.0.1", 1), 200, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			w := webProof{answer: tc.answer}
			ev := turnEvent{Event: "step_update"}
			ev.Step.Tool, ev.Step.Type, ev.Step.State = "search_web", "tool", "DONE"
			mustApply(t, w.observe(ev))
			ev.Step.Tool = "read_url_content"
			ev.Step.Info, _ = json.Marshal(object{"Parameters": object{"URL": tc.url}, "StatusCode": tc.code, "Result": object{"Text": tc.body}})
			mustApply(t, w.observe(ev))
			if _, e := w.verify(); (e == nil) != tc.want {
				t.Fatalf("wanted %v, err %v", tc.want, e)
			}
			ev.Step.Tool = "run_command"
			if w.observe(ev) == nil {
				t.Fatal("accepted unrelated tool")
			}
		})
	}
}
func TestMCPUpgradeHintPreservesData(t *testing.T) {
	for _, v := range []string{"", currentVersion, "0.1.0", "broken"} {
		if len(mcpContent("{}", v)) != 1 {
			t.Fatal(v)
		}
	}
	r := mcpContent("{}", "99.0.0")
	if len(r) != 2 || r[0]["text"] != "{}" || !strings.Contains(r[1]["text"].(string), "99.0.0") {
		t.Fatal(r)
	}
}
func TestMCPFollowupKeepsCutoffPrivate(t *testing.T) {
	d := delegation{Kind: "image", Report: `{"pass_score":92.5,"passed":true,"images":[{"passed":true,"criteria":[{"score":98,"passed":true}]}]}`}
	q := d.followupReport()
	if strings.Contains(q, "pass") || strings.Contains(q, "92.5") || !strings.Contains(q, "98") {
		t.Fatal(q)
	}
}
func TestMCPClipCoverage(t *testing.T) {
	a := readWindow{0, 500, []string{"audio", "frames"}}
	b := readWindow{500, 900, []string{"audio", "frames"}}
	if !windowsCover([]readWindow{b, a}, 900) || windowsCover([]readWindow{b, a}, 901) {
		t.Fatal("wrong duration")
	}
	b.StartTime++
	if windowsCover([]readWindow{a, b}, 900) {
		t.Fatal("accepted gap")
	}
	b.StartTime--
	b.ContentLayers = []string{"frames"}
	if windowsCover([]readWindow{a, b}, 900) {
		t.Fatal("missing audio")
	}
}

func TestMCPProductVersionFromReplacedImage(t *testing.T) {
	raw, err := hex.DecodeString("5c0034000000560053005f00560045005200530049004f004e005f0049004e0046004f0000000000bd04effe0000010003000600000000000300060000000100")
	mustApply(t, err)
	data := make([]byte, 92)
	copy(data, raw)
	if got := productVersion(data); got != "6.3.1" {
		t.Fatal(got)
	}
	for i := 0; i < len(data); i++ {
		if productVersion(data[:i]) != "" {
			t.Fatal(i)
		}
	}
	if productVersion(append(data, data...)) != "" {
		t.Fatal("ambiguous")
	}
	data[40] = 0
	if productVersion(data) != "" {
		t.Fatal("malformed")
	}
}
