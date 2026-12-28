// Offline AGY transport fixture for tests/claude_mcp.py. No external calls.
package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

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
