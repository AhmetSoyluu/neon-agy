package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func frameTool() object {
	spec := toolSpec("neon_frame", "Extract one PNG at an absolute timestamp from a project video or a public YouTube URL. Writes to a new folder in the project, no model call or upload. Returns path and dimensions.", object{
		"source":  object{"type": "string", "description": "Local project video or public YouTube URL"},
		"seconds": object{"type": "number", "minimum": 0, "description": "Timestamp in seconds from the start of the source, e.g. 12.5"},
	}, []string{"source", "seconds"}, false)
	spec["annotations"].(object)["openWorldHint"] = true
	return spec
}

func (a *App) extractFrame(req toolArgs) (string, error) {
	if req.Seconds == nil || *req.Seconds < 0 || *req.Seconds > 1e8 || math.IsNaN(*req.Seconds) {
		return "", errors.New("videoda geçerli bir saniye seçin")
	}
	at := *req.Seconds
	// Validate the input using the same path and YouTube restrictions. The kare
	// action has no model or upload mode, even for a project without accounts.
	src, err := validateMediaSource(a.project, toolArgs{Kind: "video", Source: req.Source}, false)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(a.project, "neon-frame-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	var out bytes.Buffer
	var stderr tailLog
	if err = runMedia([]string{"kare", src, strconv.FormatFloat(at, 'f', 3, 64), "--is", dir, "--json"}, &out, &stderr, "", a.project); err != nil {
		return "", fmt.Errorf("kare çıkarılamadı: %w %s", err, short(strings.TrimSpace(string(stderr)), 450))
	}
	var rows []struct {
		At   float64 `json:"an_sn"`
		Path string  `json:"dosya"`
	}
	if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 1 || !sameLocalPath(filepath.Dir(rows[0].Path), dir) || !unredirected(rows[0].Path) || filepath.Ext(rows[0].Path) != ".png" {
		return "", errors.New("kare çıktısı doğrulanamadı")
	}
	r := rows[0]
	if math.Abs(r.At-at) > 0.011 {
		return "", errors.New("istenen zaman videonun dışında")
	}
	f, err := os.Open(r.Path)
	if err != nil {
		return "", err
	}
	cfg, err := png.DecodeConfig(f)
	f.Close()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(object{"path": r.Path, "seconds": r.At, "width": cfg.Width, "height": cfg.Height, "model_calls": 0, "mime_type": "image/png"})
	keep = err == nil
	return string(raw), err
}
