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
	"regexp"
	"slices"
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
	spec := toolSpec("neon_frame", "Local-only extraction or scene detection. Pass source with seconds, seconds_list or detect_scenes. Good frames are kept when single times fail, see failed_seconds and video_seconds. Cleanup requires preview, then delete with its cleanup_id. No model calls.", object{
		"source":        object{"type": "string", "description": "Video in the project or an approved input folder, or public YouTube URL"},
		"seconds":       object{"type": "number", "minimum": 0},
		"seconds_list":  object{"type": "array", "maxItems": 24, "minItems": 1, "items": object{"type": "number", "minimum": 0}},
		"contact_sheet": object{"type": "boolean"}, "output_dir": object{"type": "string", "description": "Output folder, relative to the project or absolute inside the project or an approved input folder"},
		"scene_threshold": object{"type": "number", "exclusiveMinimum": 0, "maximum": 1, "description": "RGB scene change threshold, default 0.32. Lower values detect subtler transitions."},
		"detect_scenes":   object{"type": "boolean", "description": "Detect up to 24 visual transitions in a local video, optionally extract as a contact sheet. When truncated is true, continue with start_seconds = scanned_until."},
		"start_seconds":   object{"type": "number", "minimum": 0, "description": "Only with detect_scenes"}, "duration_seconds": object{"type": "number", "minimum": 0.001, "description": "Only with detect_scenes"},
		"cleanup": object{"type": "string", "enum": []string{"preview", "delete"}}, "cleanup_id": object{"type": "string"},
	}, nil, false)
	spec["annotations"].(object)["openWorldHint"] = true
	return spec
}

type frameInfo struct {
	Path    string  `json:"path"`
	Seconds float64 `json:"seconds"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	// Set when the last frame ends before the requested time.
	Asked *float64 `json:"requested_seconds,omitempty"`
}

// A relative folder means the project. An approved folder outside it needs its
// full path. The checks apply to the part below the approved folder.
func frameOutput(roots []string, name string) (string, error) {
	closed := errors.New("proje veya onaylı klasör içinde, gizli olmayan bir çıktı klasörü gerekli")
	if name != "" && !filepath.IsAbs(name) && !filepath.IsLocal(name) || strings.ContainsAny(strings.TrimPrefix(name, filepath.VolumeName(name)), ":\x00") {
		return "", closed
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(roots[0], name)
	}
	n, _, rel := rootOf(roots, longPathSpelling(name))
	if n < 0 {
		return "", fmt.Errorf("çıktı klasörü projenin ve onaylı klasörlerin dışında. Kullanıcı onaylarsa klasör şöyle eklenir: %s", inputFolderHelp)
	}
	dir := roots[n]
	if !unredirected(dir) {
		return "", errors.New("yönlendirilmiş çıktı klasörü reddedildi")
	}
	if rel == "." {
		return dir, nil
	}
	if protectedName(rel) {
		return "", closed
	}
	for p := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		dir = filepath.Join(dir, p)
		if e := os.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return "", e
		}
		if !unredirected(dir) {
			return "", errors.New("yönlendirilmiş çıktı klasörü reddedildi")
		}
		// A short 8.3 name can hide a protected folder until it is expanded.
		if protectedName(filepath.Base(longPathSpelling(dir))) {
			return "", closed
		}
	}
	return dir, nil
}

// Brackets in a folder name would be a pattern for filepath.Glob.
func pngFiles(dir string) (paths []string) {
	list, _ := os.ReadDir(dir)
	for _, f := range list {
		if filepath.Ext(f.Name()) == ".png" {
			paths = append(paths, filepath.Join(dir, f.Name()))
		}
	}
	return paths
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
	if (req.Start != 0 || req.Duration != 0) && !req.DetectScenes || req.Start < 0 || req.Duration < 0 || req.Start > 1e8 || req.Duration > 1e8 {
		return "", errors.New("start_seconds ve duration_seconds yalnız detect_scenes ile kullanılabilir")
	}
	roots := a.inputRoots()
	src, e := validateMediaSource(roots, toolArgs{Kind: "video", Source: req.Source}, false)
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
		var log tailLog
		args := []string{"kare", src, "--sahneler", "--rapor", "--json"}
		if req.SceneThreshold != nil {
			args = append(args, "--sahne-esigi", secondsText(*req.SceneThreshold))
		}
		if req.Start > 0 {
			args = append(args, "--baslangic", strconv.FormatFloat(req.Start, 'f', 3, 64))
		}
		if req.Duration > 0 {
			args = append(args, "--sure", strconv.FormatFloat(req.Duration, 'f', 3, 64))
		}
		var scan struct {
			Scenes []float64 `json:"sahneler"`
			Cut    bool      `json:"kesildi"`
			Until  float64   `json:"tarandi"`
			Length float64   `json:"sure"`
		}
		if e = runMedia(args, &out, &log, "", a.project); e != nil || json.Unmarshal(out.Bytes(), &scan) != nil {
			return "", fmt.Errorf("sahne değişimleri okunamadı. %s", helperFailure(e, log, src))
		}
		times = append([]float64{}, scan.Scenes...)
		result["scenes"], result["truncated"], result["scanned_until"], result["video_seconds"] = times, scan.Cut, scan.Until, scan.Length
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
	base, e := frameOutput(roots, req.OutputDir)
	if e != nil {
		return "", e
	}
	dir, e := os.MkdirTemp(base, "neon-frame-")
	if e != nil {
		return "", e
	}
	defer func() { _ = os.Remove(dir) }() // Only if empty. Never recursively delete project data.
	var out bytes.Buffer
	var log tailLog
	runErr := runMedia(append(args, "--is", dir, "--rapor", "--json"), &out, &log, "", a.project)
	// Whatever was written belongs to the cleanup list, also after an error.
	registerErr := a.recordFrames(pngFiles(dir))
	var set struct {
		Frames []struct {
			Asked float64 `json:"istenen"`
			At    float64 `json:"an_sn"`
			Path  string  `json:"dosya"`
		} `json:"kareler"`
		Failure string  `json:"hata"`
		Length  float64 `json:"sure"`
	}
	if runErr != nil || json.Unmarshal(out.Bytes(), &set) != nil {
		return "", fmt.Errorf("kare çıkarılamadı. %s", helperFailure(runErr, log, src, dir))
	}
	good := map[int]frameInfo{}
	reason := toolFailure(set.Failure, src, dir)
	for _, r := range set.Frames {
		i, asked := wanted[int(math.Round(r.Asked*1000))]
		if !asked || !sameLocalPath(filepath.Dir(r.Path), dir) || !unredirected(r.Path) || filepath.Ext(r.Path) != ".png" {
			continue
		}
		info, e := frameSize(r.Path)
		if e != nil {
			if reason == "" {
				reason = e.Error()
			}
			continue
		}
		info.Path, info.Seconds = r.Path, r.At
		if math.Abs(r.At-times[i]) > 0.0005 {
			info.Asked = &times[i]
		}
		good[i] = info
	}
	files, failed := []frameInfo{}, []float64{}
	for i, v := range times {
		if f, ok := good[i]; ok {
			files = append(files, f)
		} else {
			failed = append(failed, v)
		}
	}
	if len(files) == 0 {
		return "", fmt.Errorf("hiçbir kare çıkarılamadı. Video %s saniye, istenen zamanlar %s. %s", secondsText(set.Length), joinSeconds(failed), reason)
	}
	result["video_seconds"] = set.Length
	if len(failed) > 0 {
		result["failed_seconds"], result["failure"] = failed, reason
	}
	if req.Seconds != nil {
		v := files[0]
		result["path"], result["seconds"], result["width"], result["height"] = v.Path, v.Seconds, v.Width, v.Height
		if v.Asked != nil {
			result["requested_seconds"] = *v.Asked
		}
	} else {
		result["frames"] = files
	}
	if req.ContactSheet {
		file := filepath.Join(dir, "contact-sheet.png")
		if e = contactSheet(files, file); e != nil {
			_ = os.Remove(file)
			result["contact_sheet_error"] = "toplu görsel oluşturulamadı, kareler hazır"
		} else {
			result["contact_sheet"] = file
			registerErr = errors.Join(registerErr, a.recordFrames([]string{file}))
		}
	}
	if registerErr != nil {
		result["cleanup_warning"] = "bazı dosyalar temizlik listesine eklenemedi, elle silinmeleri gerekir"
	}
	raw, e := json.Marshal(result)
	return string(raw), e
}

func joinSeconds(list []float64) string {
	text := make([]string, len(list))
	for i, v := range list {
		text[i] = secondsText(v)
	}
	return strings.Join(text, ", ")
}

func frameSize(path string) (frameInfo, error) {
	f, e := os.Open(path)
	if e != nil {
		return frameInfo{}, errors.New("kare dosyası açılamadı")
	}
	defer f.Close()
	cfg, e := png.DecodeConfig(f)
	if e != nil {
		return frameInfo{}, errors.New("kare geçerli bir PNG değil")
	}
	if uint64(cfg.Width)*uint64(cfg.Height) > maxImageArea {
		return frameInfo{}, fmt.Errorf("kare %d×%d, 32 MP sınırını aşıyor", cfg.Width, cfg.Height)
	}
	return frameInfo{Width: cfg.Width, Height: cfg.Height}, nil
}

var (
	toolPointer = regexp.MustCompile(`\s@ (0x)?[0-9a-fA-F]{6,}`)
	localPath   = regexp.MustCompile(`(?i)(\\\\\?\\)?\b[a-z]:[\\/][^\r\n"'<>|]*`)
)

// toolFailure keeps the last lines of a tool's own error. They can hold
// private paths, and a damaged file can put any text into them.
func toolFailure(raw string, known ...string) string {
	var lines []string
	for line := range strings.Lines(raw) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	text := strings.Join(lines[max(0, len(lines)-5):], "\n")
	for _, p := range known {
		if p == "" || strings.HasPrefix(p, "https://") {
			continue
		}
		for _, form := range []string{p, filepath.ToSlash(p), strings.ReplaceAll(p, `\`, `\\`)} {
			text = strings.ReplaceAll(text, form, filepath.Base(p))
		}
	}
	text = toolPointer.ReplaceAllString(text, "")
	text = localPath.ReplaceAllString(text, "[yol]")
	text = emailRE.ReplaceAllString(text, "[email]")
	if credentialRule(text) != "" || hasSecret(text) {
		return "Aracın hata metni gizli bir değere benzediği için gösterilmedi."
	}
	return short(text, 400)
}

// helperFailure says why a helper run gave no result. Without Python there is no
// log at all, and the cause is only in the error itself.
func helperFailure(err error, log tailLog, known ...string) string {
	if text := toolFailure(string(log), known...); text != "" || err == nil {
		return text
	}
	return toolFailure(err.Error(), known...)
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
func frameDigest(roots []string, path string) string {
	inside := slices.ContainsFunc(roots, func(root string) bool {
		rel, e := filepath.Rel(root, path)
		return e == nil && filepath.IsLocal(rel)
	})
	if !inside || !strings.HasPrefix(filepath.Base(filepath.Dir(path)), "neon-frame-") || filepath.Ext(path) != ".png" || !unredirected(path) {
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
	if len(paths) == 0 {
		return nil
	}
	roots := a.inputRoots()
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
	var missed error
	for _, p := range paths {
		digest := frameDigest(roots, p)
		if digest == "" {
			missed = errors.New("çıktı kaydı doğrulanamadı")
			continue
		}
		index.Files[p] = digest
	}
	return errors.Join(missed, savePrivate(a.framesPath(), index))
}
func (a *App) frameCleanup(r toolArgs) (string, error) {
	roots := a.inputRoots()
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
			if digest != "" && frameDigest(roots, p) == digest {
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
			if digest != "" && index.Files[p] == digest && frameDigest(roots, p) == digest && os.Remove(p) == nil {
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
