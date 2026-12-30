package main

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

func (a *App) waitMany(ctx context.Context, ids []string, until string, seconds int, compact, brief bool) (string, bool, error) {
	if ctx == nil {
		ctx = lifetime
	}
	if until == "" {
		until = "all"
	}
	if until != "any" && until != "all" || len(ids) < 1 || len(ids) > 32 || seconds < 0 || seconds > 180 {
		return "", false, errors.New("1–32 kimlik, any veya all ve 0–180 saniye gerekli")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !checkpointID.MatchString(id) || seen[id] {
			return "", false, errors.New("geçersiz veya tekrarlanan iş kimliği")
		}
		seen[id] = true
	}
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for {
		b, e := a.view()
		if e != nil {
			return "", false, e
		}
		count := 0
		for _, id := range ids {
			t := b.find(id)
			if !b.AllowMCP || t == nil || t.Delegate == nil {
				return "", false, errors.New("yetkili devir kaydı yok")
			}
			if delegationFinished(t) {
				count++
			} else if (t.Phase == delegatePending || t.Delegate.Resuming) && time.Since(time.UnixMilli(t.Delegate.Requested)) > 2*time.Minute {
				if e = a.failPending(id, errors.New("işçi başlatma süresi doldu")); e != nil {
					return "", false, e
				}
			}
		}
		ready := count == len(ids) || until == "any" && count > 0
		if ready || !brief && !time.Now().Before(deadline) {
			rows := make([]object, 0, len(ids))
			success := true
			succeeded, failed := []string{}, []string{}
			for _, id := range ids {
				data, e := a.waitContext(ctx, id, 0, compact)
				if e != nil {
					return "", false, e
				}
				var row object
				if e = json.Unmarshal([]byte(data), &row); e != nil {
					return "", false, e
				}
				if row["done"] == true {
					if row["success"] == true {
						succeeded = append(succeeded, id)
					} else {
						success = false
						failed = append(failed, id)
					}
				}
				if brief {
					slim := object{}
					for _, k := range []string{"id", "done", "phase", "success", "model_calls", "test_state", "error"} {
						if v, ok := row[k]; ok {
							slim[k] = v
						}
					}
					row = slim
				}
				rows = append(rows, row)
			}
			data, e := json.Marshal(object{"done": ready, "until": until, "succeeded": succeeded, "failed": failed, "results": rows})
			return string(data), ready && success, e
		}
		delay := 500 * time.Millisecond
		if !brief {
			delay = min(delay, time.Until(deadline))
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(delay):
		}
	}
}
func (a *App) waitCommand(args []string) error {
	if len(args) < 2 {
		return errors.New("neon bekle PROJE KİMLİK [KİMLİK ...]")
	}
	p := args[0]
	if !unredirected(p) || !sameLocalPath(resolveProject(p), p) {
		return errors.New("mutlak yerel proje kökü gerekli")
	}
	a.project = canonical(p)
	out, ok, e := a.waitMany(lifetime, args[1:], "all", 0, true, true)
	if e != nil {
		return e
	}
	fmt.Fprintln(os.Stdout, out)
	if !ok {
		// 1: every job failed, 3: some succeeded. Both lists are in the JSON.
		var sum struct{ Succeeded []string }
		if json.Unmarshal([]byte(out), &sum) == nil && len(sum.Succeeded) > 0 {
			return mediaExit(3)
		}
		return mediaExit(1)
	}
	return nil
}

// Windows version APIs may return the already mapped image of this
// process after a live File.Replace. Read the on-disk PE resource instead.
// Only the fixed product version from Neon's winres layout is used for a
// hint. A missing, malformed or ambiguous block never triggers an action.
func installedVersion(path string) string {
	if path == "" {
		return ""
	}
	f, err := pe.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	section := f.Section(".rsrc")
	if section == nil || section.Size > 4<<20 {
		return ""
	}
	data, err := section.Data()
	if err != nil {
		return ""
	}
	return productVersion(data)
}

func productVersion(data []byte) string {
	const key = "V\x00S\x00_\x00V\x00E\x00R\x00S\x00I\x00O\x00N\x00_\x00I\x00N\x00F\x00O\x00\x00\x00"
	off := bytes.Index(data, []byte(key)) - 6
	if off < 0 || off%4 != 0 || off+92 > len(data) || bytes.Contains(data[off+40:], []byte(key)) {
		return ""
	}
	le := binary.LittleEndian
	block := data[off:]
	size := int(le.Uint16(block))
	if size < 92 || size > len(block) || le.Uint16(block[2:]) != 52 || le.Uint16(block[4:]) != 0 {
		return ""
	}
	info := block[40:92]
	if le.Uint32(info) != 0xfeef04bd || le.Uint32(info[4:]) != 0x10000 {
		return ""
	}
	ms, ls := le.Uint32(info[16:]), le.Uint32(info[20:])
	return fmt.Sprintf("%d.%d.%d", ms>>16, ms&0xffff, ls>>16)
}
func mcpContent(value, version string) []object {
	content := []object{{"type": "text", "text": value}}
	if newer(version) {
		content = append(content, object{"type": "text", "text": "Neon MCP " + currentVersion + " çalışıyor. Kurulu sürüm " + version + ". Yeni araçlar için Neon MCP’yi yeniden bağlayın."})
	}
	return content
}
