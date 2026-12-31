package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func syntheticStill(t *testing.T, path string, w int) {
	t.Helper()
	pic := image.NewRGBA(image.Rect(0, 0, w, 50))
	for x := 0; x < w/2; x++ {
		for y := 0; y < 50; y++ {
			pic.Set(x, y, color.RGBA{R: 240, A: 255})
		}
	}
	var b bytes.Buffer
	if strings.HasSuffix(path, ".jpg") {
		mustApply(t, jpeg.Encode(&b, pic, nil))
	} else {
		mustApply(t, png.Encode(&b, pic))
	}
	mustApply(t, os.WriteFile(path, b.Bytes(), 0600))
}

// gradeReply runs one model reply about all files through the local checks.
func gradeReply(t *testing.T, s imageSpec, text string) (string, string) {
	t.Helper()
	groups := s.groups()
	part := &imagePart{}
	turn := imageTurn{files: groups[0], want: s.graded(0, groups[0]), parts: 1}
	opened := make([]bool, len(s.Files))
	for i := range opened {
		opened[i] = true
	}
	s.absorb(part, turn, text, opened)
	raw, summary, err := s.report(groups, []*imagePart{part})
	mustApply(t, err)
	return raw, summary
}
func TestImageConsentOrderingAndBinding(t *testing.T) {
	root := t.TempDir()
	syntheticStill(t, filepath.Join(root, "örnek 1.png"), 100)
	syntheticStill(t, filepath.Join(root, "2.jpg"), 110)
	mustApply(t, os.WriteFile(filepath.Join(root, "bogus.png"), []byte("<script>other</script>"), 0600))
	args := toolArgs{Kind: "image", Source: "örnek 1.png", Additional: []string{"2.jpg"}, ScoreMax: 10}
	if _, e := mediaInput([]string{root}, args); e == nil {
		t.Fatal("missing upload consent")
	}
	args.AllowUpload = true
	spec, e := mediaInput([]string{root}, args)
	mustApply(t, e)
	for _, path := range []string{"../outside.png", "bogus.png", "ÖRNEK 1.PNG", "https://example.com/2.jpg", "2.jpg:stream"} {
		bad := args
		bad.Additional = []string{path}
		if _, e := mediaInput([]string{root}, bad); e == nil {
			t.Fatal(path)
		}
	}
	for _, kind := range []string{"video", "audio"} {
		bad := args
		bad.Kind = kind
		if _, e := mediaInput([]string{root}, bad); e == nil {
			t.Fatal("ignored extra files")
		}
	}
	dir := t.TempDir()
	images, e := loadImages(spec)
	mustApply(t, e)
	mustApply(t, images.process([]string{root}, images.groups()[0], dir, true))
	if len(images.Files) != 2 || images.Files[1].Width != 110 || images.Files[0].Width != 100 {
		t.Fatal(images)
	}
	for _, file := range []string{"image-01.png", "image-02.png"} {
		data, e := os.ReadFile(filepath.Join(dir, file))
		mustApply(t, e)
		if _, e = png.Decode(bytes.NewReader(data)); e != nil {
			t.Fatal(e)
		}
	}
	syntheticStill(t, filepath.Join(root, "2.jpg"), 120)
	if e = images.process([]string{root}, images.groups()[0], t.TempDir(), true); e == nil {
		t.Fatal("changed after approval")
	}
}
func TestImageReadRequiresAllDistinctFiles(t *testing.T) {
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "image-01.png"), filepath.Join(dir, "image-02.png")}
	var r mediaReply
	seen := make([]bool, 2)
	read := func(name, state string) error {
		var e turnEvent
		e.Event = "step_update"
		e.Step.Type = "tool"
		e.Step.Tool = "read_file"
		e.Step.State = state
		e.Step.Info, _ = json.Marshal(object{"Parameters": object{"Path": name}})
		return r.observeFiles(e, files, seen)
	}
	mustApply(t, read(files[1], "DONE"))
	mustApply(t, read("image-02.png", "DONE"))
	mustApply(t, read(files[0], "ACTIVE"))
	if r.Read {
		t.Fatal("partial read accepted")
	}
	if read("unrelated.png", "DONE") == nil {
		t.Fatal("other file read")
	}
	mustApply(t, read("image-01.png", "DONE"))
	if !r.Read {
		t.Fatal("all files read")
	}
}
func TestImageScores(t *testing.T) {
	spec := imageSpec{ScoreMax: 10, Files: make([]imageSource, 2)}
	ok := `{"answer":"A","images":[{"index":2,"score":4.5,"evidence":"small"},{"index":1,"score":9,"evidence":"clear"}]}`
	val, summary := gradeReply(t, spec, ok)
	if summary != "A" || !strings.Contains(val, "4.5") {
		t.Fatal(val)
	}
	for _, bad := range []string{"not json", strings.Replace(ok, "4.5", "10.5", 1), strings.Replace(ok, "4.5", "null", 1), strings.Replace(ok, "2", "1", 1)} {
		if raw, _ := gradeReply(t, spec, bad); !strings.Contains(raw, `"status":"invalid"`) {
			t.Fatal(bad, raw)
		}
	}
}

func TestImageToolAndUnscoredComparison(t *testing.T) {
	found := false
	for _, x := range mcpTools() {
		if x["name"] == "neon_image" {
			found = true
		}
	}
	if !found {
		t.Fatal("neon_image missing")
	}
	spec := imageSpec{Files: make([]imageSource, 2)}
	raw, _ := gradeReply(t, spec, `{"answer":"compare","images":[{"index":1,"evidence":"red"},{"index":2,"evidence":"blue"}]}`)
	var result struct{ Images []imageOpinion }
	mustApply(t, json.Unmarshal([]byte(raw), &result))
	if !result.Images[0].Read || result.Images[1].Evidence != "blue" || result.Images[0].Evidence != "red" {
		t.Fatal(raw)
	}
	if raw, _ = gradeReply(t, spec, "just the first image"); strings.Count(raw, "yanıt geçerli JSON değildi") != 2 {
		t.Fatal("no per-image findings")
	}
}
