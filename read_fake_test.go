package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The test program plays the model's CLI when this variable is set. It asks
// the running test what to print, so every test can write its own model.
const fakeReaderVar = "NEON_FAKE_READER"

func init() {
	address := os.Getenv(fakeReaderVar)
	if address == "" || len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "login":
		slot := 0
		switch filepath.Base(os.Getenv("USERPROFILE")) {
		case "2":
			slot = 1
		case "3":
			slot = 2
		}
		fmt.Printf("Google OAuth: slot%d@example.invalid\n", slot)
	case "usage":
		fmt.Println(`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini","buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1},{"id":"gemini-weekly","window":"weekly","remaining_fraction":1}]}]}}}`)
	case "models":
		fmt.Println("gemini-4-neon-high\ngemini-4-neon-low")
	default:
		dir, _ := os.Getwd()
		body, _ := json.Marshal(fakeCall{Prompt: os.Args[len(os.Args)-1], Dir: dir})
		reply, e := http.Post(address, "application/json", bytes.NewReader(body))
		if e != nil || reply.StatusCode != 200 {
			os.Exit(1)
		}
		_, _ = io.Copy(os.Stdout, reply.Body)
	}
	os.Exit(0)
}

type fakeCall struct {
	Prompt, Dir string
	Docs        []string `json:"-"`
}

type fakeAnswer struct {
	text  string
	fail  bool                             // the CLI ends without an answer
	views func(doc int, text string) []any // nil reads every file to its end
}

type fakeReader struct {
	t     *testing.T
	calls []fakeCall
}

var fakeLines = regexp.MustCompile(`document-0[1-8]\.txt \(([0-9]+) lines\)`)

// wholeFile opens a file the way the prompt asks for it.
func wholeFile(_ int, text string) []any {
	var out []any
	ends := lineEnds([]byte(text))
	for first := 1; first <= len(ends); {
		seen := viewedLines([]fileView{{Start: first}}, ends)
		if len(seen) == 0 { // one line fills more than a view
			for at := 0; at < ends[first-1]; at += readerByteLimit {
				out = append(out, object{"StartLine": first, "EndLine": first, "ByteOffset": at})
			}
			first++
			continue
		}
		out = append(out, object{"StartLine": first, "EndLine": seen[0][1]})
		first = seen[0][1] + 1
	}
	return out
}

func useFakeReader(t *testing.T, a *App, answer func(call int, c fakeCall) fakeAnswer) *fakeReader {
	t.Helper()
	f := &fakeReader{t: t}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c fakeCall
		if json.NewDecoder(r.Body).Decode(&c) != nil {
			w.WriteHeader(500)
			return
		}
		for i := range maxConsultFiles {
			data, e := os.ReadFile(filepath.Join(c.Dir, docAlias(i)))
			if e != nil {
				break
			}
			c.Docs = append(c.Docs, string(data))
		}
		if told := fakeLines.FindAllStringSubmatch(c.Prompt, -1); len(told) != len(c.Docs) {
			t.Errorf("prompt names %d of %d files", len(told), len(c.Docs))
		} else {
			for i, m := range told {
				if m[1] != fmt.Sprint(lineCount([]byte(c.Docs[i]))) {
					t.Errorf("file %d has %d lines, prompt says %s", i+1, lineCount([]byte(c.Docs[i])), m[1])
				}
			}
		}
		if strings.Contains(c.Prompt, filepath.ToSlash(a.project)) || strings.Contains(c.Prompt, a.project) {
			t.Error("a local path reached the prompt")
		}
		f.calls = append(f.calls, c)
		reply := answer(len(f.calls), c)
		if reply.fail {
			w.WriteHeader(500)
			return
		}
		emit := json.NewEncoder(w)
		id := "00000000-1111-4222-8333-444444444444"
		_ = emit.Encode(object{"event": "init", "conversation_id": id})
		views := reply.views
		if views == nil {
			views = wholeFile
		}
		for i, text := range c.Docs {
			for _, v := range views(i+1, text) {
				params, extra := v.(object), object{}
				if out := params["output"]; out != nil {
					extra["output"] = out
				}
				call := object{"AbsolutePath": filepath.Join(c.Dir, docAlias(i))}
				for k, x := range params {
					if k != "output" {
						call[k] = x
					}
				}
				extra["Parameters"] = call
				_ = emit.Encode(object{"event": "step_update", "step_update": object{"step_type": "tool", "tool_name": "view_file", "state": "DONE", "tool_info": extra}})
			}
		}
		_ = emit.Encode(object{"event": "result", "result": object{"conversation_id": id, "status": "SUCCESS", "response": reply.text}})
	}))
	t.Cleanup(server.Close)
	t.Setenv(fakeReaderVar, server.URL)
	cli, e := os.Executable()
	mustApply(t, e)
	a.cli = cli
	return f
}

func readFixture(t *testing.T, files map[string]string) *App {
	t.Helper()
	a := boundTestApp(t)
	a.project = a.cwd
	mustApply(t, os.MkdirAll(a.project, 0700))
	for name, text := range files {
		p := filepath.Join(a.project, filepath.FromSlash(name))
		mustApply(t, os.MkdirAll(filepath.Dir(p), 0700))
		mustApply(t, os.WriteFile(p, []byte(text), 0600))
	}
	allowDelegate(t, a)
	return a
}

type readReply struct {
	object
	id     string
	report exploration
	err    error
}

// runReading submits a job, runs it in this process and returns the reply
// that neon_wait would give.
func runReading(t *testing.T, a *App, args toolArgs, agents ...swarmAgent) readReply {
	t.Helper()
	args.AllowUpload = true
	if args.RequestID == "" {
		args.RequestID = "read." + runID()
	}
	id := submitTest(t, a, args)
	b, e := a.view()
	mustApply(t, e)
	worker := *a
	var agent swarmAgent
	if len(agents) > 0 {
		agent = agents[0]
	}
	out := readReply{id: id, err: worker.assist(b.find(id), agent)}
	raw, e := a.waitDelegation(id, 0)
	mustApply(t, e)
	mustApply(t, json.Unmarshal([]byte(raw), &out.object))
	if text := reportText(out.object); text != "" {
		_ = json.Unmarshal([]byte(text), &out.report)
	}
	return out
}

func (r readReply) answer() string { return plainAnswer(r.report.Answer) }

func (r readReply) number(name string) int {
	n, _ := r.object[name].(float64)
	return int(n)
}

func (r readReply) names(name string) string {
	var out []string
	list, _ := r.object[name].([]any)
	for _, v := range list {
		if row, ok := v.(map[string]any); ok {
			out = append(out, fmt.Sprintf("%v %v", row["file"], row["missing"]))
		} else {
			out = append(out, fmt.Sprint(v))
		}
	}
	return strings.Join(out, ", ")
}

// testDocx writes a small document with one paragraph per page.
func testDocx(t *testing.T, pages ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, e := z.Create("word/document.xml")
	mustApply(t, e)
	body := ""
	for i, p := range pages {
		if i > 0 {
			body += `<w:p><w:r><w:br w:type="page"/></w:r></w:p>`
		}
		body += `<w:p><w:r><w:t>` + p + `</w:t></w:r></w:p>`
	}
	_, e = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+body+`</w:body></w:document>`)
	mustApply(t, e)
	mustApply(t, z.Close())
	return b.Bytes()
}
