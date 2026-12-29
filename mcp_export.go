package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	raw, e := json.Marshal(info)
	return string(raw), e
}
func (a *App) taskDiffOptions(r toolArgs, b *board) (string, error) {
	if !checkpointID.MatchString(r.ID) || !b.AllowMCP || b.find(r.ID) == nil {
		return "", errors.New("yetkili görev gerekli")
	}
	if r.Save && r.StatOnly {
		return "", errors.New("stat_only ve save birlikte kullanılamaz")
	}
	var v verifiedPatch
	if loadPrivate(a.patchFile(r.ID), &v) != nil || len(v.Patch) == 0 {
		return "", errors.New("tam ve doğrulanmış yama henüz yok")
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
		if !filepath.IsLocal(name) || protectedName(name) || credentialRule(name) != "" {
			return "", errors.New("korumalı yama yolu")
		}
		chunk := parts[i]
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
		stats = append(stats, stat)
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
	info := object{"id": r.ID, "files": files, "stats": stats, "truncated": false}
	if r.Save {
		return a.exportResult(r.ID, "patch", data.Bytes(), info)
	}
	if !r.StatOnly {
		info["patch"], info["truncated"] = sanitizePatchText(data.Bytes(), 144000)
	}
	raw, e := json.Marshal(info)
	return string(raw), e
}
