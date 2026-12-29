package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/sys/windows"
)

func frameTool() object {
	spec := toolSpec("neon_frame", "Local-only extraction or scene detection. Pass source with seconds, seconds_list or detect_scenes. Cleanup requires preview, then delete with its cleanup_id. No model calls.", object{
		"source":        object{"type": "string", "description": "Project video or public YouTube URL"},
		"seconds":       object{"type": "number", "minimum": 0},
		"seconds_list":  object{"type": "array", "maxItems": 24, "minItems": 1, "items": object{"type": "number", "minimum": 0}},
		"contact_sheet": object{"type": "boolean"}, "output_dir": object{"type": "string", "description": "Project-relative output folder"},
		"scene_threshold": object{"type": "number", "exclusiveMinimum": 0, "maximum": 1, "description": "RGB scene change threshold, default 0.32. Lower values detect subtler transitions."},
		"detect_scenes":   object{"type": "boolean", "description": "Detect up to 24 visual transitions in a local video, optionally extract as a contact sheet"},
		"cleanup":         object{"type": "string", "enum": []string{"preview", "delete"}}, "cleanup_id": object{"type": "string"},
	}, nil, false)
	spec["annotations"].(object)["openWorldHint"] = true
	return spec
}

type frameInfo struct {
	Path    string  `json:"path"`
	Seconds float64 `json:"seconds"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
}

func frameOutput(root, rel string) (string, error) {
	if rel == "" || rel == "." {
		return root, nil
	}
	if filepath.IsAbs(rel) {
		var e error
		rel, e = filepath.Rel(root, rel)
		if e != nil {
			return "", errors.New("geçersiz çıktı yolu")
		}
	}
	if !filepath.IsLocal(rel) || protectedName(rel) || strings.ContainsAny(rel, ":\x00") {
		return "", errors.New("proje içi güvenli çıktı klasörü gerekli")
	}
	dir := root
	for _, p := range strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/") {
		dir = filepath.Join(dir, p)
		if e := os.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return "", e
		}
		if !unredirected(dir) {
			return "", errors.New("yönlendirilmiş çıktı klasörü reddedildi")
		}
	}
	return dir, nil
}
func (a *App) extractFrame(req toolArgs) (string, error) {
	if v := req.SceneThreshold; v != nil && (!req.DetectScenes || req.Cleanup != "" || *v <= 0 || *v > 1 || math.IsNaN(*v)) {
		return "", errors.New("scene_threshold yalnız sahne tespitinde 0’dan büyük ve en çok 1 olabilir")
	}
	if req.Cleanup != "" {
		return a.frameCleanup(req)
	}
	if req.CleanupID != "" || req.Seconds != nil && req.SecondsList != nil || req.DetectScenes && (req.Seconds != nil || req.SecondsList != nil) {
		return "", errors.New("tek kare, liste veya sahne taraması seçin")
	}
	src, e := validateMediaSource(a.project, toolArgs{Kind: "video", Source: req.Source}, false)
	if e != nil {
		return "", e
	}
	times := append([]float64{}, req.SecondsList...)
	if req.Seconds != nil {
		times = []float64{*req.Seconds}
	}
	result := object{"model_calls": 0, "mime_type": "image/png"}
	if req.DetectScenes {
		if strings.HasPrefix(src, "https://") {
			return "", errors.New("sahne taraması yalnızca yerel videoda kullanılabilir")
		}
		var out bytes.Buffer
		args := []string{"kare", src, "--sahneler", "--json"}
		if req.SceneThreshold != nil {
			args = append(args, "--sahne-esigi", secondsText(*req.SceneThreshold))
		}
		if e = runMedia(args, &out, &tailLog{}, "", a.project); e != nil || json.Unmarshal(out.Bytes(), &times) != nil {
			return "", errors.New("sahne değişimleri okunamadı")
		}
		result["scenes"] = times
		if !req.ContactSheet || len(times) == 0 {
			raw, _ := json.Marshal(result)
			return string(raw), nil
		}
	}
	if len(times) < 1 || len(times) > 24 {
		return "", errors.New("1–24 farklı zaman gerekli")
	}
	args := []string{"kare", src}
	wanted := map[int]int{}
	for i, v := range times {
		if v < 0 || v > 1e8 || math.IsNaN(v) {
			return "", errors.New("geçersiz zaman")
		}
		ms := int(math.Round(v * 1000))
		if _, dup := wanted[ms]; dup {
			return "", errors.New("yinelenen kare zamanı")
		}
		wanted[ms] = i
		args = append(args, strconv.FormatFloat(v, 'f', 3, 64))
	}
	base, e := frameOutput(a.project, req.OutputDir)
	if e != nil {
		return "", e
	}
	dir, e := os.MkdirTemp(base, "neon-frame-")
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(dir) // Only if empty. Never recursively delete project data.
		}
	}()
	var out bytes.Buffer
	if e = runMedia(append(args, "--is", dir, "--json"), &out, &tailLog{}, "", a.project); e != nil {
		return "", fmt.Errorf("kare çıkarılamadı: %w", e)
	}
	var rows []struct {
		At   float64 `json:"an_sn"`
		Path string  `json:"dosya"`
	}
	if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != len(times) {
		return "", errors.New("kare çıktısı doğrulanamadı")
	}
	files := make([]frameInfo, len(rows))
	var paths []string
	for _, r := range rows {
		k := int(math.Round(r.At * 1000))
		i, exists := wanted[k]
		if !exists || !sameLocalPath(filepath.Dir(r.Path), dir) || !unredirected(r.Path) || filepath.Ext(r.Path) != ".png" {
			return "", errors.New("istenen zaman videonun dışında veya kare doğrulanamadı")
		}
		delete(wanted, k)
		f, e := os.Open(r.Path)
		if e != nil {
			return "", e
		}
		cfg, e := png.DecodeConfig(f)
		f.Close()
		if e != nil || uint64(cfg.Width)*uint64(cfg.Height) > maxImageArea {
			return "", errors.New("geçersiz veya çok büyük kare")
		}
		files[i] = frameInfo{r.Path, r.At, cfg.Width, cfg.Height}
		paths = append(paths, r.Path)
	}
	if req.Seconds != nil {
		v := files[0]
		result["path"], result["seconds"], result["width"], result["height"] = v.Path, v.Seconds, v.Width, v.Height
	} else {
		result["frames"] = files
	}
	if req.ContactSheet {
		file := filepath.Join(dir, "contact-sheet.png")
		if e = contactSheet(files, file); e != nil {
			return "", e
		}
		result["contact_sheet"] = file
		paths = append(paths, file)
	}
	if e = a.recordFrames(paths); e != nil {
		return "", e
	}
	raw, e := json.Marshal(result)
	ok = e == nil
	return string(raw), e
}

func contactSheet(frames []frameInfo, target string) error {
	cols := min(len(frames), 4)
	sheet := image.NewRGBA(image.Rect(0, 0, cols*320, ((len(frames)+cols-1)/cols)*208))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{15, 21, 32, 255}), image.Point{}, draw.Src)
	for i, r := range frames {
		f, e := os.Open(r.Path)
		if e != nil {
			return e
		}
		img, e := png.Decode(f)
		f.Close()
		if e != nil {
			return e
		}
		x, y := i%cols*320, i/cols*208
		scale := min(312/float64(r.Width), 176/float64(r.Height))
		w, h := int(float64(r.Width)*scale), int(float64(r.Height)*scale)
		pos := image.Pt(x+(320-w)/2, y+(180-h)/2)
		draw.ApproxBiLinear.Scale(sheet, image.Rectangle{Min: pos, Max: pos.Add(image.Pt(w, h))}, img, img.Bounds(), draw.Src, nil)
		label := font.Drawer{Dst: sheet, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(x+9, y+197)}
		ms := int(math.Round(r.Seconds * 1000))
		label.DrawString(fmt.Sprintf("%02d   %02d:%02d:%02d.%03d", i+1, ms/3600000, ms/60000%60, ms/1000%60, ms%1000))
	}
	f, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	e = png.Encode(f, sheet)
	return errors.Join(e, f.Close())
}

// The encrypted registry lives outside the project. Unregistered, replaced or
// modified files never become deletion candidates, even with a matching name.
type frameIndex struct {
	Files   map[string]string
	Preview map[string]string
	ID      string
}

func (a *App) framesPath() string {
	return filepath.Join(a.root, "frame-index", projectHash(a.project)+".bin")
}
func (a *App) frameDigest(path string) string {
	rel, e := filepath.Rel(a.project, path)
	if e != nil || !filepath.IsLocal(rel) || !strings.HasPrefix(filepath.Base(filepath.Dir(path)), "neon-frame-") || filepath.Ext(path) != ".png" || !unredirected(path) {
		return ""
	}
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	st, e := f.Stat()
	var info windows.ByHandleFileInformation
	if e != nil || !st.Mode().IsRegular() || st.Size() > 160<<20 || windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 {
		return ""
	}
	hash := sha256.New()
	if n, e := io.Copy(hash, io.LimitReader(f, st.Size()+1)); e != nil || n != st.Size() {
		return ""
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x-%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds(), st.ModTime().UnixNano(), hash.Sum(nil))
}
func (a *App) recordFrames(paths []string) error {
	unlock, e := a.guard(studioGuard)
	if e != nil {
		return e
	}
	defer unlock()
	var index frameIndex
	if e = loadPrivate(a.framesPath(), &index); e != nil {
		return e
	}
	if index.Files == nil {
		index.Files = map[string]string{}
	}
	for _, p := range paths {
		digest := a.frameDigest(p)
		if digest == "" {
			return errors.New("çıktı kaydı doğrulanamadı")
		}
		index.Files[p] = digest
	}
	return savePrivate(a.framesPath(), index)
}
func (a *App) frameCleanup(r toolArgs) (string, error) {
	unlock, e := a.guard(studioGuard)
	if e != nil {
		return "", e
	}
	defer unlock()
	var index frameIndex
	if e = loadPrivate(a.framesPath(), &index); e != nil {
		return "", e
	}
	var files = []string{}
	result := object{"model_calls": 0}
	switch r.Cleanup {
	case "preview":
		index.ID = runID()
		index.Preview = map[string]string{}
		for p, digest := range index.Files {
			if digest != "" && a.frameDigest(p) == digest {
				files = append(files, p)
				index.Preview[p] = digest
			}
		}
		result["cleanup_id"] = index.ID
	case "delete":
		if index.ID == "" || index.ID != r.CleanupID {
			return "", errors.New("önce cleanup=preview ile listeleyin")
		}
		for p, digest := range index.Preview {
			if digest != "" && index.Files[p] == digest && a.frameDigest(p) == digest && os.Remove(p) == nil {
				files = append(files, p)
				delete(index.Files, p)
				_ = os.Remove(filepath.Dir(p))
			}
		}
		result["skipped"] = len(index.Preview) - len(files)
		index.ID = ""
		index.Preview = nil
	default:
		return "", errors.New("cleanup preview veya delete olmalı")
	}
	sort.Strings(files)
	result["files"] = files
	if e = savePrivate(a.framesPath(), index); e != nil {
		return "", e
	}
	data, e := json.Marshal(result)
	return string(data), e
}
