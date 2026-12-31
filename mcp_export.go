package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type diffStat struct {
	File    string `json:"file"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
}

func splitPatches(patch []byte) [][]byte {
	var chunks [][]byte
	for len(patch) > 0 {
		next := bytes.Index(patch, []byte("\ndiff --git "))
		if next < 0 {
			chunks = append(chunks, patch)
			break
		}
		chunks = append(chunks, patch[:next+1])
		patch = patch[next+1:]
	}
	return chunks
}

func countLines(name string, chunk []byte) diffStat {
	stat := diffStat{File: name}
	hunk := false
	for line := range strings.SplitSeq(string(chunk), "\n") {
		switch {
		case strings.HasPrefix(line, "@@ "):
			hunk = true
		case hunk && strings.HasPrefix(line, "+"):
			stat.Added++
		case hunk && strings.HasPrefix(line, "-"):
			stat.Deleted++
		}
	}
	return stat
}

// cutLines keeps whole lines within a number of characters.
func cutLines(text string, limit int) (string, bool) {
	runes := 0
	for i := range text {
		if runes == limit {
			if n := strings.LastIndexByte(text[:i], '\n'); n > 0 {
				i = n + 1
			}
			return text[:i], true
		}
		runes++
	}
	return text, false
}

// diffReply is the plain neon_task_diff answer. A patch that would fill Claude's
// context comes as whole files up to the limit, with counts for all files and
// the way to read the rest.
func (a *App) diffReply(id string) (string, error) {
	p, e := a.findPatch(id)
	if e != nil {
		return "", e
	}
	text, _ := sanitizePatchText(p.raw, 0)
	// Check the full text, also the part that does not fit.
	if credentialRule(text) != "" {
		return "", errors.New("yama gizli bir değer içeriyor. stat_only=true ile dosyaları görün, ötekileri file ile tek tek okuyun")
	}
	info := object{"patch": text, "files": p.files, "truncated": false, "verified": p.draft == ""}
	if p.draft != "" {
		info["draft_reason"] = p.draft
	}
	if utf8.RuneCountInString(text) <= maxInlinePatch {
		return marshalReply(info)
	}
	parts := splitPatches([]byte(text))
	stats, missing := make([]diffStat, len(parts)), []string{}
	var shown strings.Builder
	room := maxInlinePatch
	for i, part := range parts {
		name := patchName(part)
		if len(parts) == len(p.files) {
			name = p.files[i]
		}
		stats[i] = countLines(name, part)
		if size := utf8.RuneCount(part); size <= room {
			shown.Write(part)
			room -= size
		} else {
			missing = append(missing, name)
		}
	}
	info["patch"] = shown.String()
	if shown.Len() == 0 {
		info["patch"], _ = cutLines(text, maxInlinePatch)
	}
	info["truncated"], info["stats"], info["not_shown"] = true, stats, missing
	info["next"] = `Kalan dosyaları file="YOL" ile tek tek okuyun veya save=true ile tam yamayı dosyaya kaydedin.`
	if !p.stored {
		info["next"] = "Yama henüz teslim edilmedi. İş bitince file ve save kullanılabilir."
	}
	return marshalReply(info)
}

// patchName reads the path from a file header. It is only a label.
func patchName(part []byte) string {
	head, _, _ := strings.Cut(string(part), "\n")
	if _, name, ok := strings.Cut(head, " b/"); ok {
		return name
	}
	return head
}

func (a *App) exportResult(id, ext string, data []byte, info object) (string, error) {
	if !checkpointID.MatchString(id) || len(data) == 0 || !utf8.Valid(data) || credentialRule(string(data)) != "" || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("gizli veya geçersiz içerik dışa aktarılamadı")
	}
	b, e := a.view()
	if e != nil || !b.AllowMCP || b.find(id) == nil {
		return "", errors.New("yetkili görev gerekli")
	}
	dir := a.root
	for _, p := range []string{"exports", projectHash(a.project)} {
		if !unredirected(dir) {
			return "", errors.New("güvenli çıktı klasörü gerekli")
		}
		dir = filepath.Join(dir, p)
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	if !unredirected(dir) {
		return "", errors.New("yönlendirilmiş çıktı klasörü")
	}
	f, e := os.CreateTemp(dir, id+"-*."+ext)
	if e != nil {
		return "", e
	}
	_, we := f.Write(data)
	ce := f.Close()
	if we != nil || ce != nil {
		os.Remove(f.Name())
		return "", errors.New("çıktı kaydedilemedi")
	}
	info["path"], info["sha256"], info["bytes"] = f.Name(), documentDigest(data), len(data)
	info["kept_until"] = time.Now().Add(savedResultTime).Format(time.DateOnly)
	return marshalReply(info)
}

func (a *App) taskDiffOptions(r toolArgs, b *board) (string, error) {
	if !checkpointID.MatchString(r.ID) || !b.AllowMCP || b.find(r.ID) == nil {
		return "", errors.New("yetkili görev gerekli")
	}
	if r.Save && r.StatOnly {
		return "", errors.New("stat_only ve save birlikte kullanılamaz")
	}
	t := b.find(r.ID)
	v, reason, e := a.jobPatch(t)
	if e != nil {
		return "", e
	}
	// A Git job may change .gitignore or tokenizer.go. The plain diff shows
	// those, so reading one file or the counts must work as well.
	hidden := sensitive
	if t.Delegate != nil && t.Delegate.PatchOnly {
		hidden = protectedName
	}
	parts := splitPatches(v.Patch)
	if len(parts) != len(v.Files) {
		return "", errors.New("yama dosyaları eşleşmedi")
	}
	var data bytes.Buffer
	var stats []diffStat
	var files []string
	for i, name := range v.Files {
		if r.File != "" && filepath.ToSlash(r.File) != name {
			continue
		}
		if !filepath.IsLocal(name) || hidden(name) || credentialRule(name) != "" {
			return "", errors.New("korumalı yama yolu")
		}
		chunk := parts[i]
		stats = append(stats, countLines(name, chunk))
		files = append(files, name)
		if !r.StatOnly {
			if !utf8.Valid(chunk) || credentialRule(string(chunk)) != "" || bytes.Contains(chunk, []byte("\nGIT binary patch")) {
				return "", errors.New("gizli veya ikili yama dışa aktarılamadı")
			}
			data.Write(chunk)
		}
	}
	if len(files) == 0 {
		return "", errors.New("yamada bu dosya yok")
	}
	info := object{"id": r.ID, "files": files, "stats": stats, "truncated": false, "verified": reason == ""}
	ext := "patch"
	if reason != "" {
		info["draft_reason"] = reason
		ext = "draft.patch"
	}
	if r.Save {
		return a.exportResult(r.ID, ext, data.Bytes(), info)
	}
	if !r.StatOnly {
		text, _ := sanitizePatchText(data.Bytes(), 0)
		info["patch"], info["truncated"] = cutLines(text, maxInlinePatch)
		if info["truncated"] == true {
			info["next"] = "Bu dosyanın tam yaması için aynı çağrıya save=true ekleyin."
		}
	}
	return marshalReply(info)
}
