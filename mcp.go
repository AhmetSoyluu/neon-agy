package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type object = map[string]any
type rpcMessage struct {
	JSONRPC string `json:"jsonrpc"`
	ID      json.RawMessage
	Method  string
	Params  struct {
		ProtocolVersion, Name string
		Arguments             struct{ Project, Task string }
	}
}

func description(name, desc string, task bool) object {
	fields := object{"project": object{"type": "string", "description": "Absolute path to the project explicitly enabled in Neon"}}
	required := []string{"project"}
	if task {
		fields["task"] = object{"type": "string", "maxLength": 6000}
		required = append(required, "task")
	}
	return object{"name": name, "description": desc, "inputSchema": object{"type": "object", "properties": fields, "required": required, "additionalProperties": false}}
}
func (a *App) callTool(m rpcMessage) (string, error) {
	dir := m.Params.Arguments.Project
	if !filepath.IsAbs(dir) || len(filepath.VolumeName(dir)) != 2 || dir[1] != ':' || strings.ContainsRune(dir, 0) {
		return "", errors.New("yerel, mutlak Git kökü gerekli")
	}
	c := *a
	c.cwd = canonical(dir)
	c.project = c.cwd
	b, e := c.view()
	if e != nil || !b.AllowMCP {
		return "", errors.New("bu klasörde önce neon proje mcp ac çalıştırın")
	}
	switch m.Params.Name {
	case "neon_queue":
		if repository(c.cwd) != c.project {
			return "", errors.New("proje kökü değişti")
		}
		id, e := c.addTask(m.Params.Arguments.Task)
		if e != nil {
			return "", e
		}
		return "Sıraya eklendi • " + id, e
	case "neon_status":
		var lines []string
		for _, t := range b.Tasks {
			lines = append(lines, t.ID+" • "+t.Phase)
		}
		if len(lines) == 0 {
			return "Görev yok", nil
		}
		return strings.Join(lines, "\n"), nil
	default:
		return "", errors.New("tanımsız Neon aracı")
	}
}
func (a *App) serveMCP(src io.Reader, dst io.Writer) error {
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 4096), 1<<20)
	out := json.NewEncoder(dst)
	for scan.Scan() {
		var m rpcMessage
		invalid := json.Unmarshal(scan.Bytes(), &m) != nil
		if !invalid && len(m.ID) == 0 {
			continue
		}
		reply := object{"jsonrpc": "2.0", "id": m.ID}
		switch {
		case invalid:
			reply["id"] = nil
			reply["error"] = object{"code": -32700, "message": "Parse error"}
		case m.JSONRPC != "2.0":
			reply["error"] = object{"code": -32600, "message": "Invalid request"}
		case m.Method == "initialize":
			v := m.Params.ProtocolVersion
			if !slices.Contains([]string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}, v) {
				v = "2025-06-18"
			}
			reply["result"] = object{"protocolVersion": v, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "neon", "version": currentVersion}}
		case m.Method == "ping":
			reply["result"] = object{}
		case m.Method == "tools/list":
			reply["result"] = object{"tools": []object{description("neon_status", "List Neon job IDs and phases in an enabled project", false), description("neon_queue", "Queue a coding task in Neon. Does not start a stopped queue. A running queue can pick it up.", true)}}
		case m.Method == "tools/call":
			value, e := a.callTool(m)
			if e != nil {
				value = e.Error()
			}
			reply["result"] = object{"content": []object{{"type": "text", "text": value}}, "isError": e != nil}
		default:
			reply["error"] = object{"code": -32601, "message": "Method not found"}
		}
		if e := out.Encode(reply); e != nil {
			return e
		}
	}
	return scan.Err()
}
func (a *App) mcp(args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("neon mcp • stdio")
	}
	done := make(chan error, 1)
	go func() { done <- a.serveMCP(os.Stdin, os.Stdout) }()
	select {
	case <-lifetime.Done():
		return lifetime.Err()
	case e := <-done:
		return e
	}
}
