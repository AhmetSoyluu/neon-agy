// Offline AGY transport fixture for tests/claude_mcp.py. No external calls.
package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Red pictures have a flaw, all others are fine. The answer follows the files
// that were really staged, so a wrong group or number shows up in the test.
func gradeByColour(cwd, args string) string {
	if !strings.HasPrefix(filepath.Base(cwd), "Neon-Images-") || strings.Contains(args, "shot-") || strings.Contains(args, "7.5") {
		os.Exit(59)
	}
	_, tail, ok := strings.Cut(args, "image numbers: ")
	if !ok {
		os.Exit(60)
	}
	tail, _, _ = strings.Cut(tail, ".")
	wanted := map[string]bool{}
	for _, n := range strings.Split(tail, ", ") {
		wanted[strings.TrimSpace(n)] = true
	}
	entries, err := os.ReadDir(cwd)
	if err != nil || len(entries) > 8 {
		os.Exit(61)
	}
	var rows []map[string]any
	for _, entry := range entries {
		var number int
		if n, _ := fmt.Sscanf(entry.Name(), "image-%02d.png", &number); n != 1 {
			os.Exit(62)
		}
		f, err := os.Open(entry.Name())
		if err != nil {
			os.Exit(63)
		}
		pic, err := png.Decode(f)
		f.Close()
		if err != nil {
			os.Exit(64)
		}
		fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s"}}}}`+"\n", entry.Name())
		if !wanted[fmt.Sprint(number)] {
			continue
		}
		row := map[string]any{"index": number, "evidence": "looked at it"}
		if strings.Contains(args, "Maximum per criterion") {
			score, lost := 9, 1
			if r, g, _, _ := pic.At(0, 0).RGBA(); r > g {
				score, lost = 6, 4
			}
			row["criteria"] = []map[string]any{{"name": "eyes", "score": score, "evidence": "seen", "to_pass": "repaint", "deductions": []map[string]any{{"where": "left eye", "amount": lost, "reason": "tint"}}}}
		}
		rows = append(rows, row)
	}
	data, _ := json.Marshal(map[string]any{"answer": "graded by colour", "images": rows})
	return string(data)
}

func main() {
	root := os.Getenv("NEON_TEST_MCP_HOME")
	if root == "" || root != os.Getenv("LOCALAPPDATA") || len(os.Args) < 2 {
		os.Exit(50)
	}
	slot := filepath.Base(os.Getenv("USERPROFILE"))
	if slot != "2" && slot != "3" {
		slot = "1"
	}
	switch os.Args[1] {
	case "login":
		fmt.Printf("Google OAuth: test%s@example.invalid\n", slot)
		return
	case "usage":
		fmt.Println(`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini","buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1},{"id":"gemini-weekly","window":"weekly","remaining_fraction":1}]}]}}}`)
		return
	case "models":
		fmt.Println("gemini-4-neon-high\ngemini-pro-orchestrator-neon\ngemini-helium-high")
		return
	}
	cwd, e := os.Getwd()
	if e != nil {
		panic(e)
	}
	args := strings.Join(os.Args[1:], " ")
	if !strings.Contains(args, `"useG1Credits":false`) || !strings.Contains(args, "--sandbox") || strings.Contains(args, "--dangerously") {
		os.Exit(51)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		panic(err)
	}
	id := fmt.Sprintf("%x-%x-%x-%x-%x", random[:4], random[4:6], random[6:8], random[8:10], random[10:])
	fmt.Printf("{\"event\":\"init\",\"conversation_id\":%q}\n", id)
	var reply string
	switch {
	case strings.Contains(args, "--json-schema") && strings.Contains(args, "approved"):
		reply = `{"approved":true,"report":"fixture checks passed"}`
	case strings.Contains(args, "--json-schema") && strings.Contains(args, "models"):
		if strings.Contains(args, "correction01") {
			reply = `{"tasks":["correct alpha"],"files":[["alpha.txt"]],"models":["neon"]}`
		} else {
			reply = `{"tasks":["alpha","beta","gamma"],"files":[["alpha.txt"],["beta.txt"],["gamma.txt"]],"models":["neon","helium","helium"]}`
		}
	case strings.HasPrefix(filepath.Base(cwd), "agent-") && strings.Contains(args, "stay-in-scope"):
		reply = "No authorized changes"
	case strings.HasPrefix(filepath.Base(cwd), "agent-"):
		isCopy := strings.HasPrefix(filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(cwd)))), "Neon-Patch-") && filepath.Base(filepath.Dir(filepath.Dir(cwd))) == "trees"
		if !isCopy && !strings.HasPrefix(cwd, filepath.Join(root, "NeonAgy", "swarm")+string(os.PathSeparator)) {
			os.Exit(52)
		}
		name := map[string]string{"agent-1": "alpha.txt", "agent-2": "beta.txt", "agent-3": "gamma.txt"}[filepath.Base(cwd)]
		if name == "" {
			os.Exit(53)
		}
		if isCopy {
			if strings.Contains(args, "Only change files") {
				data, e := os.ReadFile("base.txt")
				if e != nil || string(data) != "latest" {
					os.Exit(77)
				}
				if _, err := os.Stat("private.txt"); err == nil {
					os.Exit(78)
				}
				if _, err := os.Stat("fresh.txt"); err != nil {
					os.Exit(79)
				}
			}
			if _, err := os.Stat("base.txt"); err != nil {
				os.Exit(67)
			}
			for _, hidden := range []string{".env", "secret.md", "key.pem"} {
				if _, err := os.Stat(hidden); err == nil {
					os.Exit(68)
				}
			}
		}
		answer := "ok\n"
		if strings.Contains(args, "correction01") {
			prior, err := os.ReadFile(name)
			if err != nil || strings.TrimSpace(string(prior)) != "ok" {
				os.Exit(54)
			}
			answer = "corrected\n"
		}
		if strings.Contains(args, "timeout01") && name == "beta.txt" {
			if f, err := os.OpenFile(filepath.Join(root, "fail-once"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
				f.Close()
				os.Exit(55)
			}
		}
		if err := os.WriteFile(name, []byte(answer), 0600); err != nil {
			panic(err)
		}
		reply = "fixture applied"
	case strings.Contains(args, "clip-01.mp4"):
		var rows []map[string]any
		for i := 1; i <= 4; i++ {
			name := fmt.Sprintf("clip-%02d.mp4", i)
			if _, err := os.Stat(name); os.IsNotExist(err) {
				break
			}
			_, tail, ok := strings.Cut(args, name+" (")
			var ms int
			if n, err := fmt.Sscanf(tail, "%d ms)", &ms); !ok || n != 1 || err != nil || ms < 1 {
				os.Exit(56)
			}
			if i == 2 && strings.Contains(args, "partial-proof") {
				ms--
			}
			fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s","VideoOptions":{"ContentLayers":["frames","audio"],"StartTime":0,"EndTime":%d}}}}}`+"\n", name, ms)
			rows = append(rows, map[string]any{"index": i, "summary": fmt.Sprintf("recording %d", i)})
		}
		data, _ := json.Marshal(map[string]any{"comparison": "Compared in order", "sources": rows})
		reply = string(data)
	case strings.Contains(args, "Use AGY search_web"):
		fmt.Println(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"search_web","state":"DONE","tool_info":{}}}`)
		if !strings.Contains(args, "missing-page") {
			fmt.Println(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_url_content","state":"DONE","tool_info":{"Parameters":{"URL":"https://example.org/article"},"Output":{"Content":"2026-12-28 Example data for offline testing.","StatusCode":200}}}}`)
		}
		reply = `{"claims":[{"claim":"Test data","date":"2026-12-28","url":"https://example.org/article","evidence":"Example data for offline testing."}]}`
		if strings.Contains(args, "missing-page") {
			reply = strings.ReplaceAll(reply, "example.org", "example.invalid")
		}
	case strings.Contains(args, "Compare the verified observations"):
		reply = "Compared in order"
	case strings.Contains(args, "schema-check"):
		reply = `{"answer":4}`
		if strings.Contains(args, "failed validation") {
			reply = `{"answer":"passed"}`
		}
	case strings.Contains(args, "Search inventory"):
		reply = `{"files":[],"terms":["PricingDelta"]}`
		for i := 1; i <= 8; i++ {
			file := fmt.Sprintf("document-%02d.txt", i)
			data, err := os.ReadFile(file)
			if err != nil {
				break
			}
			if strings.Contains(string(data), "NO_UPLOAD_MARK") || strings.Contains(string(data), "danger.go") || strings.Contains(string(data), ".env") || strings.Contains(string(data), "unsafe.py") {
				os.Exit(93)
			}
			fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s"}}}}`+"\n", file)
			for _, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, "kargo_ucreti") && strings.Contains(line, "dosya_137.py") {
					num, _, _ := strings.Cut(line, "|")
					reply = fmt.Sprintf(`{"files":[%s],"terms":["kargo","shipping","delivery","island"]}`, num)
				}
			}
		}
	case strings.Contains(args, "Merge notes."):
		for i := 1; i <= 8; i++ {
			file := fmt.Sprintf("document-%02d.txt", i)
			if _, e := os.Stat(file); e != nil {
				break
			}
			fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s"}}}}`+"\n", file)
		}
		reply = `{"answer":"merged","evidence":[],"found":false}`
	case strings.Contains(args, "original line numbers"):
		for i := 1; i <= 8; i++ {
			file := fmt.Sprintf("document-%02d.txt", i)
			if _, e := os.Stat(file); e != nil {
				break
			}
			fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s"}}}}`+"\n", file)
		}
		reply = `{"answer":"found","evidence":[{"file":"document-01","line_start":2,"line_end":2,"quote":"func PricingDelta() {}"}]}`
		if strings.Contains(args, "Teslimat bedeli") || strings.Contains(args, "blank-probe") {
			reply = `{"answer":"none","evidence":[],"next_terms":["more"]}`
			for i := 1; i <= 8; i++ {
				file := fmt.Sprintf("document-%02d.txt", i)
				data, _ := os.ReadFile(file)
				if strings.Contains(string(data), "26|def kargo_ucreti(ada):") && strings.Contains(args, "Teslimat bedeli") {
					reply = fmt.Sprintf(`{"answer":"on the island","evidence":[{"file":"document-%02d","line_start":26,"line_end":26,"quote":"def kargo_ucreti(ada):"}]}`, i)
				}
			}
		}
		if strings.Contains(args, "two-facts") {
			data, _ := os.ReadFile("document-01.txt")
			switch {
			case strings.Contains(string(data), "26|def kargo_ucreti"):
				reply = `{"answer":"document-01 contains the first function.","need_more":true,"next_terms":["demo_203"],"evidence":[{"file":"document-01","line_start":26,"line_end":26,"quote":"def kargo_ucreti(ada):"}]}`
			case strings.Contains(string(data), "1|def demo_203"):
				reply = `{"answer":"document-01 contains the second function.","evidence":[{"file":"document-01","line_start":1,"line_end":1,"quote":"def demo_203():"}]}`
			default:
				reply = `{"answer":"none","evidence":[]}`
			}
		}
		if strings.Contains(args, "page-probe") {
			data, _ := os.ReadFile("document-01.txt")
			for _, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, "Second paragraph") {
					n, _, _ := strings.Cut(line, "|")
					reply = fmt.Sprintf(`{"answer":"on page two","evidence":[{"file":"document-01","line_start":%s,"line_end":%s,"quote":"Second paragraph"}]}`, n, n)
				}
			}
		}
	case strings.Contains(args, "document-01.txt"):
		if strings.Contains(args, "long.md") || !strings.Contains(args, "Never include paths") {
			os.Exit(65)
		}
		single := strings.Contains(args, "citation-probe")
		count := 2
		if single {
			count = 1
		}
		for i := 1; i <= count; i++ {
			name := fmt.Sprintf("document-%02d.txt", i)
			data, err := os.ReadFile(name)
			if err != nil || len(data) > 128<<10 || !single && i == 1 && len(data) < 130000 {
				os.Exit(66)
			}
			fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s"}}}}`+"\n", name)
		}
		reply = "document review"
		if single {
			path := filepath.Join(cwd, "document-01.txt")
			uri := "file:///" + strings.ReplaceAll(filepath.ToSlash(path), " ", "%20")
			reply = fmt.Sprintf("Kaynak [belge](%s#L1-L3) ve %s", uri, path)
			switch {
			case strings.Contains(args, "reply-leak"):
				reply += " token=NEVER_SHOW_THIS_VALUE"
			case strings.Contains(args, "public-url"):
				reply += " Anahtar kelime depo. https://example.org/help"
			}
		}
	case strings.Contains(args, "scripted-set"):
		reply = gradeByColour(cwd, args)
	case strings.Contains(args, "image-01.png"):
		if !strings.HasPrefix(filepath.Base(cwd), "Neon-Images-") || strings.Contains(args, "left.png") || strings.Contains(args, "right.png") {
			os.Exit(59)
		}
		entries, err := os.ReadDir(cwd)
		if err != nil || len(entries) != 2 {
			os.Exit(60)
		}
		for i := 1; i <= 2; i++ {
			name := fmt.Sprintf("image-%02d.png", i)
			data, err := os.ReadFile(name)
			if err != nil || strings.Contains(string(data), "fixture-private-metadata") {
				os.Exit(61)
			}
			if i == 2 && strings.Contains(args, "partial-test") {
				break
			}
			fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s"}}}}`+"\n", name)
		}
		reply = `{"answer":"left","images":[{"index":1,"score":8.5,"evidence":"red"},{"index":2,"score":6,"evidence":"blue"}]}`
		if strings.Contains(args, "Maximum per criterion") {
			if strings.Contains(args, "9.25") || strings.Contains(args, `"passed"`) || strings.Contains(args, "pass_score") {
				os.Exit(87)
			}
			reply = `{"answer":"assessed","passed":true,"images":[{"index":1,"evidence":"red","criteria":[{"name":"face","score":10,"evidence":"face visible","deductions":[]},{"name":"eyes","score":9,"evidence":"edge","deductions":[{"where":"left","amount":1,"reason":"blur"}],"to_pass":"sharpen"}]},{"index":2,"evidence":"blue","criteria":[{"name":"face","score":10,"evidence":"visible","deductions":[]},{"name":"eyes","status":"not_visible","evidence":"hidden","deductions":[]}]}]}`
			if strings.Contains(args, "missing-row") {
				reply = strings.Replace(reply, `"name":"eyes"`, `"name":"other"`, 1)
			}
		}
	case strings.Contains(args, "Open the file dilim-"):
		name := "dilim-01.mp4"
		if strings.Contains(args, "Open the file dilim-02.mp4") {
			name = "dilim-02.mp4"
		}
		if !strings.HasPrefix(filepath.Base(cwd), "Neon-Medya-") {
			os.Exit(57)
		}
		if _, err := os.Stat(name); err != nil {
			os.Exit(58)
		}
		if name == "dilim-02.mp4" && strings.Contains(args, "interrupt02") {
			f, err := os.OpenFile(filepath.Join(root, "interrupted-02"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err == nil {
				f.Close()
				os.Exit(69)
			}
		}
		end := 700000
		reply = `{"summary":"verified read","findings":[{"t":"0:01","type":"speech","note":"offline fixture","confidence":"high"}]}`
		if strings.Contains(args, "plain-proof") {
			reply = `{"summary":"Anahtar kelime depodur. https://example.org/info","findings":[]}`
		} else if strings.Contains(args, "reject-proof") {
			reply = `{"summary":"token=NEVER_SHOW_THIS_VALUE","findings":[]}`
		}
		if f, err := os.OpenFile(filepath.Join(root, "missing-read"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
			f.Close()
			end = 500
			reply = `{"summary":"bad partial read","findings":[]}`
		}
		fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","tool_name":"read_file","state":"DONE","tool_info":{"Parameters":{"Path":"%s","VideoOptions":{"ContentLayers":["frames","audio"],"StartTime":0,"EndTime":%d}}}}}`+"\n", name, end)
	case strings.Contains(args, "delay01"):
		time.Sleep(15 * time.Second)
		reply = "should have been canceled"
	case strings.Contains(args, "draft01"):
		reply = "test response"
	default:
		os.Exit(56)
	}
	raw, _ := json.Marshal(map[string]any{"event": "result", "result": map[string]any{"conversation_id": id, "status": "SUCCESS", "response": reply}})
	fmt.Println(string(raw))
}
