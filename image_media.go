package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "golang.org/x/image/webp"
)

const (
	maxImageFiles  = 24
	maxTurnImages  = 8
	maxImageSize   = 24 << 20
	maxImageBytes  = 80 << 20
	maxImageArea   = 32_000_000
	maxTotalPixels = 80_000_000
)

// The encrypted job captures the identity of every approved input. Original
// names, directory paths and file metadata stay out of the Gemini prompt.
type imageSpec struct {
	Criteria       []string `json:",omitempty"`
	PassScore      *float64 `json:",omitempty"`
	ReferenceIndex int      `json:",omitempty"`
	Files          []imageSource
	ScoreMax       int
}
type imageSource struct {
	Path, Digest  string
	Width, Height int
}

type changedImage int

func (i changedImage) Error() string {
	return fmt.Sprintf("görsel %d seçim sonrasında değişti. Yeni istek oluşturun", int(i)+1)
}

func stillFile(i int) string { return fmt.Sprintf("image-%02d.png", i+1) }

func imageInput(roots []string, args toolArgs) (string, error) {
	if !args.AllowUpload {
		return "", errors.New("görsellerin Google'a gönderilmesi için izin gerekli")
	}
	if args.Start != 0 || args.Duration != 0 || args.ScoreMax < 0 || args.ScoreMax > 100 {
		return "", errors.New("puan ölçeği 1–100 olabilir. Görselde süre kullanılamaz")
	}
	spec := imageSpec{ScoreMax: args.ScoreMax, Criteria: args.Criteria, PassScore: args.PassScore, ReferenceIndex: args.ReferenceIndex}
	for _, path := range append([]string{args.Source}, args.Additional...) {
		spec.Files = append(spec.Files, imageSource{Path: path})
	}
	return spec.saved(roots)
}

// saved checks every input once and binds the job to the current content.
func (s *imageSpec) saved(roots []string) (string, error) {
	if len(s.Files) < 1 || len(s.Files) > maxImageFiles {
		return "", fmt.Errorf("1–%d görsel seçin", maxImageFiles)
	}
	if err := s.validateRubric(len(s.Files)); err != nil {
		return "", err
	}
	for _, group := range s.groups() {
		if err := s.process(roots, group, "", false); err != nil {
			return "", err
		}
	}
	seen := map[string]bool{}
	for _, f := range s.Files {
		if seen[strings.ToLower(f.Path)] {
			return "", errors.New("aynı görsel dosyası iki kez seçilemez")
		}
		seen[strings.ToLower(f.Path)] = true
	}
	raw, err := json.Marshal(s)
	return string(raw), err
}
func loadImages(saved string) (imageSpec, error) {
	var spec imageSpec
	if json.Unmarshal([]byte(saved), &spec) != nil || len(spec.Files) < 1 || len(spec.Files) > maxImageFiles || spec.ReferenceIndex < 0 || spec.ReferenceIndex > len(spec.Files) {
		return spec, errors.New("görsel listesi okunamadı")
	}
	return spec, nil
}

// One model turn looks at eight pictures at most. With a reference every
// turn also gets the reference, so all scores share the same yardstick.
func (s imageSpec) groups() [][]int {
	ref, size := s.ReferenceIndex-1, maxTurnImages
	var rest []int
	for i := range s.Files {
		if len(s.Files) <= maxTurnImages || i != ref {
			rest = append(rest, i)
		}
	}
	split := len(s.Files) > maxTurnImages && ref >= 0
	if split {
		size--
	}
	var groups [][]int
	for part := range slices.Chunk(rest, size) {
		group := slices.Clone(part)
		if split {
			group = append(group, ref)
			slices.Sort(group)
		}
		groups = append(groups, group)
	}
	return groups
}

// The reference is part of every group but gets its own row only once.
func (s imageSpec) graded(n int, group []int) []int {
	if n == 0 || s.ReferenceIndex == 0 {
		return group
	}
	return slices.DeleteFunc(slices.Clone(group), func(i int) bool { return i == s.ReferenceIndex-1 })
}

// process checks one group against the limits of a single turn. bound demands
// the content that was approved at submission. dir receives anonymous copies.
func (s *imageSpec) process(roots []string, group []int, dir string, bound bool) error {
	var total, pixels, output int64
	for _, i := range group {
		entry := s.Files[i]
		path, _, err := localInput(roots, entry.Path)
		if err != nil {
			return fmt.Errorf("görsel %d: %w", i+1, err)
		}
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("görsel %d açılamadı", i+1)
		}
		raw, err := io.ReadAll(io.LimitReader(file, maxImageSize+1))
		file.Close()
		total += int64(len(raw))
		if err != nil || len(raw) > maxImageSize || total > maxImageBytes {
			return fmt.Errorf("görsel %d: görsel başına 24 MiB, %d görsellik grup başına 80 MiB sınırı", i+1, maxTurnImages)
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(raw))
		if bound && entry.Digest != sum {
			return changedImage(i)
		}
		// The content decides. A JPEG saved as .png is still a picture, and only
		// the re-encoded pixels leave this computer.
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || (format != "png" && format != "jpeg" && format != "webp") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32768 || cfg.Height > 32768 {
			return fmt.Errorf("görsel %d geçersiz. PNG, JPEG veya WebP seçin", i+1)
		}
		area := int64(cfg.Width) * int64(cfg.Height)
		pixels += area
		if area > maxImageArea || pixels > maxTotalPixels {
			return fmt.Errorf("görsel %d: görsel başına 32 MP, %d görsellik grup başına 80 MP sınırı", i+1, maxTurnImages)
		}
		s.Files[i] = imageSource{Path: path, Digest: sum, Width: cfg.Width, Height: cfg.Height}
		if dir != "" {
			n, e := stageStill(dir, i, raw, cfg)
			if e != nil {
				return fmt.Errorf("görsel %d hazırlanamadı: %w", i+1, e)
			}
			output += n
			if output > maxImageBytes {
				return errors.New("hazırlanan PNG toplamı 80 MiB sınırını aşıyor")
			}
		}
	}
	return nil
}
func stageStill(dir string, i int, raw []byte, cfg image.Config) (int64, error) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || src.Bounds().Dx() != cfg.Width || src.Bounds().Dy() != cfg.Height {
		return 0, errors.New("resim verisi çözülemedi")
	}
	f, err := os.OpenFile(filepath.Join(dir, stillFile(i)), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err = enc.Encode(f, src); err != nil {
		return 0, err
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}
