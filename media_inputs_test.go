package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// approvedFolder is a hidden folder outside the project, as a scratch folder
// usually is.
func approvedFolder(t *testing.T, a *App) string {
	t.Helper()
	dir := filepath.Join(canonical(t.TempDir()), ".shots")
	mustApply(t, os.MkdirAll(filepath.Join(dir, "run"), 0700))
	mustApply(t, a.alter(func(b *board) error { b.InputFolders = append(b.InputFolders, dir); return nil }))
	return dir
}

func TestMediaFromApprovedFolders(t *testing.T) {
	a, names, r := stillFixture(t, 1)
	dir := approvedFolder(t, a)
	shot := filepath.Join(dir, "run", "shot.png")
	syntheticStill(t, shot, 77)
	outside := filepath.Join(t.TempDir(), "other.png")
	syntheticStill(t, outside, 77)

	_, res, err := runStills(t, a, stillArgs("roots.0001", []string{names[0], shot}))
	mustApply(t, err)
	if rows := resultRows(t, res); rows[1]["file"] != ".shots/run/shot.png" || res["passed"] != true {
		t.Fatal(res)
	}
	for _, p := range r.prompts {
		if strings.Contains(p, "shot.png") || strings.Contains(p, dir) {
			t.Fatal("name in the prompt")
		}
	}
	for path, want := range map[string]string{outside: "klasor ekle", filepath.Join(dir, "none.png"): "bulunamadı", "../up.png": "proje kökünün içinde"} {
		_, err = a.acceptDelegation(stillArgs("roots.0002", []string{names[0], path}), func(string) error { return nil })
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "görsel 2") {
			t.Error(path, err)
		}
	}

	clip := filepath.Join(dir, "clip.mp4")
	mustApply(t, os.WriteFile(clip, []byte("synthetic"), 0600))
	id := submitTest(t, a, toolArgs{Mode: "media", Kind: "video", Task: "What happens?", Source: clip, AllowUpload: true, RequestID: "roots.0003", Start: 1.5, Duration: 2})
	raw, err := a.callTool(testCall("neon_task_detail", object{"project": a.project, "id": id}))
	mustApply(t, err)
	var detail object
	mustApply(t, json.Unmarshal([]byte(raw), &detail))
	if textList(detail["inputs"]) != `{"duration_seconds":2,"kind":"video","sources":[".shots/clip.mp4"],"start_seconds":1.5}` || detail["question"] != "What happens?" {
		t.Fatal(raw)
	}
	// A follow-up keeps the labels.
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Phase, t.Delegate.Report = "tamamlandı", `{"durum":"tamam"}` }))
	next := submitTest(t, a, toolArgs{ID: id, Task: "And then?", AllowUpload: true, RequestID: "roots.0004"})
	raw, err = a.callTool(testCall("neon_task_detail", object{"project": a.project, "id": next}))
	mustApply(t, err)
	if !strings.Contains(raw, ".shots/clip.mp4") || !strings.Contains(raw, "And then?") {
		t.Fatal(raw)
	}
	if _, err = validateMediaSource(a.inputRoots(), toolArgs{Kind: "video", Source: filepath.Join(dir, "run", "shot.png"), AllowUpload: true}, true); err == nil {
		t.Fatal("a picture is not a recording")
	}
}

func TestPatchFileFromApprovedFolder(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	dir := approvedFolder(t, a)
	patch := "diff --git a/x.txt b/x.txt\nnew file mode 100644\n--- /dev/null\n+++ b/x.txt\n@@ -0,0 +1 @@\n+hello\n"
	good, bad := filepath.Join(dir, "change.patch"), filepath.Join(dir, "token.patch")
	mustApply(t, os.WriteFile(good, []byte(patch), 0600))
	mustApply(t, os.WriteFile(bad, []byte(patch), 0600))
	diff, _, err := a.reviewRequest(toolArgs{PatchFile: good, AllowUpload: true})
	mustApply(t, err)
	if !strings.Contains(string(diff), "+hello") {
		t.Fatal(string(diff))
	}
	if _, _, err = a.reviewRequest(toolArgs{PatchFile: bad, AllowUpload: true}); err == nil {
		t.Fatal("protected name accepted")
	}
	mustApply(t, a.alter(func(b *board) error { b.InputFolders = nil; return nil }))
	if _, _, err = a.reviewRequest(toolArgs{PatchFile: good, AllowUpload: true}); err == nil || !strings.Contains(err.Error(), "klasor ekle") {
		t.Fatal(err)
	}
}

// A browser tool writes into a hidden folder of the project itself.
func TestApprovedHiddenFolderInsideProject(t *testing.T) {
	a, names, _ := stillFixture(t, 1)
	dir := filepath.Join(a.project, ".playwright-mcp")
	mustApply(t, os.MkdirAll(filepath.Join(dir, ".deeper"), 0700))
	syntheticStill(t, filepath.Join(dir, "page.png"), 77)
	syntheticStill(t, filepath.Join(dir, ".deeper", "page.png"), 77)
	if _, _, err := localInput(a.inputRoots(), ".playwright-mcp/page.png"); err == nil {
		t.Fatal("hidden folder open without approval")
	}
	// The test project lies inside the private folder of Neon, which the
	// command refuses.
	mustApply(t, a.alter(func(b *board) error { b.InputFolders = append(b.InputFolders, canonical(dir)); return nil }))
	_, res, err := runStills(t, a, stillArgs("nested.0001", []string{names[0], ".playwright-mcp/page.png"}))
	mustApply(t, err)
	if rows := resultRows(t, res); rows[1]["file"] != ".playwright-mcp/page.png" || rows[0]["file"] != names[0] {
		t.Fatal(res)
	}
	if _, _, err = localInput(a.inputRoots(), filepath.Join(dir, ".deeper", "page.png")); err == nil {
		t.Fatal("hidden folder below the approved one")
	}
	if out, err := frameOutput(a.inputRoots(), dir); err != nil || !sameLocalPath(out, dir) {
		t.Fatal(out, err)
	}
	patch := filepath.Join(dir, "change.patch")
	mustApply(t, os.WriteFile(patch, []byte("diff --git a/x.txt b/x.txt\nnew file mode 100644\n--- /dev/null\n+++ b/x.txt\n@@ -0,0 +1 @@\n+hello\n"), 0600))
	if _, _, err = a.reviewRequest(toolArgs{PatchFile: patch, AllowUpload: true}); err != nil {
		t.Fatal(err)
	}
}

func TestShortNamesDoNotOpenHiddenFolders(t *testing.T) {
	a := folderFixture(t)
	hidden := filepath.Join(a.project, ".hidden folder")
	mustApply(t, os.MkdirAll(hidden, 0700))
	syntheticStill(t, filepath.Join(hidden, "page.png"), 50)
	short := filepath.Base(shortPathSpelling(hidden))
	if !strings.Contains(short, "~") {
		t.Skip("this drive has no short names")
	}
	for _, name := range []string{short + "/page.png", filepath.Join(a.project, short, "page.png")} {
		if _, _, err := localInput(a.inputRoots(), name); err == nil || !strings.Contains(err.Error(), "gizli") {
			t.Error(name, err)
		}
	}
	for _, name := range []string{short, filepath.Join(a.project, short), short + "/new~1"} {
		if out, err := frameOutput(a.inputRoots(), name); err == nil {
			t.Error("accepted", name, out)
		}
	}
	list, err := os.ReadDir(hidden)
	mustApply(t, err)
	if len(list) != 1 {
		t.Error("something was written into the hidden folder")
	}
}

func TestFramesInABracketFolderAreFound(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proje [eski]", "neon-frame-1")
	mustApply(t, os.MkdirAll(dir, 0700))
	for _, name := range []string{"kare-1.png", "kare-2.png", "note.txt"} {
		mustApply(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600))
	}
	if got := pngFiles(dir); len(got) != 2 || filepath.Base(got[1]) != "kare-2.png" {
		t.Fatal(got)
	}
}

func TestMissingHelperIsNamed(t *testing.T) {
	a := folderFixture(t)
	mustApply(t, os.WriteFile(filepath.Join(a.project, "clip.mp4"), []byte("synthetic"), 0600))
	t.Setenv("PATH", t.TempDir())
	second := 1.0
	for _, args := range []toolArgs{{Source: "clip.mp4", Seconds: &second}, {Source: "clip.mp4", DetectScenes: true}} {
		if _, err := a.extractFrame(args); err == nil || !strings.Contains(err.Error(), "Python") {
			t.Error(err)
		}
	}
}

func TestPictureContentDecidesTheFormat(t *testing.T) {
	a, _, _ := stillFixture(t, 1)
	jpg := filepath.Join(a.project, "real.jpg")
	syntheticStill(t, jpg, 60)
	mustApply(t, os.Rename(jpg, filepath.Join(a.project, "saved-as.png")))
	args := stillArgs("format.0001", []string{"saved-as.png"})
	_, res, err := runStills(t, a, args)
	mustApply(t, err)
	if res["passed"] != true {
		t.Fatal(res)
	}
	mustApply(t, os.WriteFile(filepath.Join(a.project, "anim.png"), []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"), 0600))
	if _, err = a.acceptDelegation(stillArgs("format.0002", []string{"anim.png"}), func(string) error { return nil }); err == nil {
		t.Fatal("other formats stay closed")
	}
}

func TestFrameOutputAndCleanupInApprovedFolder(t *testing.T) {
	a := folderFixture(t)
	dir := approvedFolder(t, a)
	out, err := frameOutput(a.inputRoots(), filepath.Join(dir, "run", "frames"))
	mustApply(t, err)
	if out != filepath.Join(dir, "run", "frames") {
		t.Fatal(out)
	}
	if out, err = frameOutput(a.inputRoots(), dir); err != nil || out != dir {
		t.Fatal(out, err)
	}
	if out, err = frameOutput(a.inputRoots(), "stills"); err != nil || out != filepath.Join(a.project, "stills") {
		t.Fatal(out, err)
	}
	for _, bad := range []string{t.TempDir(), "../up", filepath.Join(dir, ".hidden"), filepath.Join(dir, "secrets"), filepath.Dir(dir)} {
		if _, err = frameOutput(a.inputRoots(), bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	frames := filepath.Join(dir, "run", "neon-frame-1")
	mustApply(t, os.MkdirAll(frames, 0700))
	file, foreign := filepath.Join(frames, "kare-1.png"), filepath.Join(frames, "mine.png")
	syntheticStill(t, file, 50)
	mustApply(t, a.recordFrames([]string{file}))
	syntheticStill(t, foreign, 50)
	// One file that cannot be registered does not keep the others out.
	second := filepath.Join(frames, "kare-2.png")
	syntheticStill(t, second, 51)
	if err = a.recordFrames([]string{filepath.Join(frames, "gone.png"), second}); err == nil {
		t.Fatal("missing file registered")
	}
	raw, err := a.frameCleanup(toolArgs{Cleanup: "preview"})
	mustApply(t, err)
	var preview struct {
		ID    string `json:"cleanup_id"`
		Files []string
	}
	mustApply(t, json.Unmarshal([]byte(raw), &preview))
	if !slices.Equal(preview.Files, []string{file, second}) {
		t.Fatal(raw)
	}
	_, err = a.frameCleanup(toolArgs{Cleanup: "delete", CleanupID: preview.ID})
	mustApply(t, err)
	if _, err = os.Stat(foreign); err != nil {
		t.Fatal("foreign file removed")
	}
	if _, err = os.Stat(file); err == nil {
		t.Fatal("frame is still there")
	}
}

func TestToolFailureIsFiltered(t *testing.T) {
	src := `C:\Users\someone\private\clip.mp4`
	raw := "first\nsecond\n[mov @ 000001f2b3c4d5e6] moov atom not found\n[in#0 @ 0000021ab34cd56f] Error opening input: Invalid data\nError opening input file " + src + ".\nC:\\Users\\someone\\other thing\\x.mp4: broken\nask me@example.com\n"
	got := toolFailure(raw, src)
	for _, want := range []string{"moov atom not found", "clip.mp4", "[yol]", "[email]"} {
		if !strings.Contains(got, want) {
			t.Error(want, got)
		}
	}
	for _, leak := range []string{"someone", "first", "example.com", "0000021ab"} {
		if strings.Contains(got, leak) {
			t.Error("leak", leak, got)
		}
	}
	if got = toolFailure("password = Zx81-kQ72-vvT90-aaPq"); strings.Contains(got, "Zx81") {
		t.Error(got)
	}
}

func silentChunk() mediaChunk {
	var c mediaChunk
	mustUnmarshal(`{"no":1,"aralik":"00-01","okundu":true,"durum":"tamam","hesap":1,"ozet":"hello","kanit":{"ses":false,"kaynak_sessiz":true,"goruntu":true,"kaynak_baslangic_ms":0,"kaynak_bitis_ms":1000,"sure_ms":1000,"okuma_sayisi":1}}`, &c)
	return c
}

func mustUnmarshal(raw string, v any) {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		panic(err)
	}
}

func TestSilentVideoIsHonestProof(t *testing.T) {
	c := silentChunk()
	if !c.valid("video") || c.valid("audio") {
		t.Fatal("silence counts for the picture only")
	}
	c.Proof.Silent = false
	if c.valid("video") {
		t.Fatal("a missing audio read is not a silent source")
	}
	c = silentChunk()
	c.Proof.Audio = true
	if c.valid("video") {
		t.Fatal("contradicting proof")
	}
	c = silentChunk()
	report, _ := json.Marshal(mediaReport{State: "tamam", Read: true, Chunks: []mediaChunk{c}})
	d := &delegation{Mode: "media", Kind: "video", Report: string(report)}
	res := object{}
	d.mediaFields(res, &taskItem{Phase: "tamamlandı", Delegate: d})
	if res["audio"] != false || strings.Contains(textList(res["not_reliable"]), "loudness") || strings.Contains(textList(res["sampling"]), "audio") {
		t.Fatal(res)
	}
	d.Report = `{"sources":[{"index":1,"report":` + string(report) + `},{"index":2,"report":{"durum":"tamam","dilimler":[{"kanit":{"ses":true}}]}}],"complete":true}`
	res = object{}
	d.mediaFields(res, &taskItem{Phase: "tamamlandı", Delegate: d})
	if res["audio"] != true || textList(res["silent_sources"]) != "[1]" || textList(res["sampling"]) != `{"audio_channels":2,"audio_hz":48000,"height":360,"model_fps":1}` {
		t.Fatal(res)
	}
	d.Kind, res = "audio", object{}
	d.mediaFields(res, &taskItem{Phase: "tamamlandı", Delegate: d})
	if res["audio"] != nil || textList(res["not_reliable"]) != `["loudness","short_effects","cut_clicks"]` {
		t.Fatal(res)
	}
}

func TestSilentCheckpointOnlyForVideo(t *testing.T) {
	for kind, want := range map[string]bool{"video": true, "audio": false} {
		a := folderFixture(t)
		mustApply(t, os.WriteFile(filepath.Join(a.project, "clip.mp4"), []byte("synthetic"), 0600))
		id := submitTest(t, a, toolArgs{Mode: "media", Kind: kind, Task: "x", Source: "clip.mp4", AllowUpload: true, RequestID: "silent.0001"})
		stop, err := a.startJob("assistant", "gemini")
		mustApply(t, err)
		mustApply(t, a.update(id, "", func(t *taskItem) { t.Owner, t.ModelCalls, t.Phase = a.job.Key, 1, "çalışıyor" }))
		record, _ := json.Marshal(silentChunk())
		line := fmt.Sprintf(`{"key":"%s","no":1,"start":0,"end":1000,"record":%s}`, strings.Repeat("a", 64), record)
		err = (&mediaStream{app: a, id: id}).save([]byte(line))
		stop()
		if (err == nil) != want {
			t.Error(kind, err)
		}
	}
}

// One line about a password field must not end a paid job. The slice is not
// stored, and the final report loses only that line.
func TestSliceWithACredentialWordIsNotStored(t *testing.T) {
	a := folderFixture(t)
	mustApply(t, os.WriteFile(filepath.Join(a.project, "clip.mp4"), []byte("synthetic"), 0600))
	id := submitTest(t, a, toolArgs{Mode: "media", Kind: "video", Task: "x", Source: "clip.mp4", AllowUpload: true, RequestID: "slices.0001"})
	stop, err := a.startJob("assistant", "gemini")
	mustApply(t, err)
	defer stop()
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Owner, t.ModelCalls, t.Phase = a.job.Key, 2, "çalışıyor" }))
	stream := &mediaStream{app: a, id: id}
	for i, text := range []string{"Password: field label is cut off", "Giriş ekranı"} {
		c := silentChunk()
		c.No, c.Summary = i+1, text
		record, _ := json.Marshal(c)
		if _, err = fmt.Fprintf(stream, `NEON_CHECKPOINT {"key":"%s","no":%d,"start":0,"end":1000,"record":%s}`+"\n", strings.Repeat("a", 64), i+1, record); err != nil {
			t.Fatal(text, err)
		}
	}
	if p := ptr(mustView(t, a)).find(id).Delegate.MediaProgress; p == nil || len(p.Parts) != 1 || len(p.Parts["2"]) == 0 {
		t.Fatal(textList(p))
	}
}

// fakeHelper puts a python.exe in PATH that prints one prepared output of the
// media helper per call: a checkpoint for each slice, then the report.
func fakeHelper(t *testing.T, recordings ...[][2]string) {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	source := filepath.Join(bin, "main.go")
	mustApply(t, os.WriteFile(source, []byte(`package main
import ("fmt"; "os"; "path/filepath")
func main() {
	for i := range 9 {
		p := filepath.Join(os.Getenv("NEON_TEST_OUTPUT"), fmt.Sprint(i))
		if raw, e := os.ReadFile(p); e == nil && os.Rename(p, p+".done") == nil { os.Stdout.Write(raw); return }
	}
}`), 0600))
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "python.exe"), source).CombinedOutput(); err != nil {
		t.Skip("go yok", string(out))
	}
	for n, parts := range recordings {
		var out strings.Builder
		var chunks, findings []object
		for i, p := range parts {
			proof := object{"ses": true, "goruntu": true, "sure_ms": 60000, "okuma_sayisi": 1}
			answer := replyJSON(object{"findings": []object{{"note": p[0]}}, "summary": p[1]})
			record := object{"durum": "tamam", "okundu": true, "kanit": proof, "hesap": 1, "model": "m", "yanit": answer}
			fmt.Fprintln(&out, "NEON_CHECKPOINT "+replyJSON(object{"key": strings.Repeat("a", 64), "no": i + 1, "start": i * 60000, "end": (i + 1) * 60000, "record": record}))
			proof = object{"ses": true, "goruntu": true, "sure_ms": 60000, "okuma_sayisi": 1, "kaynak_baslangic_ms": i * 60000, "kaynak_bitis_ms": (i + 1) * 60000}
			chunks = append(chunks, object{"no": i + 1, "aralik": fmt.Sprintf("0%d:00-0%d:00", i, i+1), "durum": "tamam", "okundu": true, "hesap": 1, "model": "m", "ozet": p[1], "kanit": proof})
			findings = append(findings, object{"an": "00:01", "an_sn": 1, "tur": "ekran", "not": p[0], "guven": "yuksek", "dilim": []int{i + 1}})
		}
		fmt.Fprintln(&out, replyJSON(object{"durum": "tamam", "okundu": true, "dilimler": chunks, "bulgular": findings}))
		mustApply(t, os.WriteFile(filepath.Join(dir, fmt.Sprint(n)), []byte(out.String()), 0600))
	}
	t.Setenv("NEON_TEST_OUTPUT", dir)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The line with the name of a password is removed. The bare value must not
// stay in the summary, in another recording or in the comparison prompt.
func TestWithheldValueStaysOutOfTheWholeMediaReply(t *testing.T) {
	for name, tc := range map[string]struct {
		more  []string
		reads [][][2]string
	}{
		"summary": {nil, [][][2]string{{{"Parola: kedicik99", "Ayar ekranı"}, {"Menü", "Ekranda kedicik99 yazısı duruyor"}}}},
		"second":  {[]string{"two.mp4"}, [][][2]string{{{"Parola: kedicik99", "Ayar ekranı"}}, {{"Ekranda kedicik99 yazıyor", "Menü"}}}},
		"first":   {[]string{"two.mp4"}, [][][2]string{{{"Ekranda kedicik99 yazıyor", "Menü"}}, {{"Parola: kedicik99", "Ayar ekranı"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			a := folderFixture(t)
			put(t, a.cwd, "one.mp4", "synthetic one")
			put(t, a.cwd, "two.mp4", "synthetic two")
			fakeHelper(t, tc.reads...)
			args := toolArgs{Mode: "media", Kind: "video", Task: "x", Source: "one.mp4", Additional: tc.more, AllowUpload: true, RequestID: "value.0001"}
			if len(tc.more) > 0 {
				args.Duration = 90
			}
			id := submitTest(t, a, args)
			mustApply(t, a.update(id, "", func(t *taskItem) { t.ModelCalls = 2 }))
			asked := ""
			mustApply(t, a.runDelegation(id, func(_ *App, _, prompt string) (string, error) { asked = prompt; return "İkisi de ayar ekranı", nil }, nil))
			job := jobStatus(t, a, id)
			if job["success"] != true || job["withheld_lines"] == nil || strings.Contains(textList(job), "kedicik99") || name == "second" && strings.Contains(asked, "kedicik99") {
				t.Fatal(textList(job), asked)
			}
			if !strings.Contains(textList(job["report"]), "Ayar ekranı") {
				t.Fatal("the other lines are gone", textList(job["report"]))
			}
		})
	}
}

// The reply describes the copy the model gets. The copy is made in Python.
func TestSamplingMatchesTheHelper(t *testing.T) {
	raw, err := mediaFiles.ReadFile(mediaDir + "/kulak_goz.py")
	mustApply(t, err)
	for _, want := range []string{
		fmt.Sprintf(`AYAR_VIDEO = \{.*"yukseklik": %d,`, sliceHeight),
		fmt.Sprintf(`Use low resolution, %d FPS`, modelFPS),
		fmt.Sprintf(`def _video_dilim_komutu[\s\S]*?"-ar", "%d", "-ac", "2"[\s\S]*?def _ses_dilim_komutu[\s\S]*?"-ar", "%d", "-ac", "1"`, sliceAudioRate, sliceAudioRate),
	} {
		if !regexp.MustCompile(want).Match(raw) {
			t.Error(want)
		}
	}
}

func compareReport(slices, findings int, note string) string {
	r := mediaReport{State: "tamam", Read: true}
	for i := range slices {
		c := silentChunk()
		c.No, c.Range, c.Summary = i+1, fmt.Sprintf("%02d:00-%02d:00", i, i+1), fmt.Sprintf("part %d summary", i+1)
		r.Chunks = append(r.Chunks, c)
	}
	for i := range findings {
		sure := []string{"yuksek", "orta", "dusuk", "belirsiz"}[i%4]
		var f map[string]json.RawMessage
		raw, _ := json.Marshal(object{"an": fmt.Sprintf("00:%02d", i%60), "tur": "ses", "not": fmt.Sprintf("%s %d", note, i), "guven": sure, "alinti": "quoted words", "dilim": []int{1}})
		_ = json.Unmarshal(raw, &f)
		r.Findings = append(r.Findings, f)
	}
	raw, _ := json.Marshal(r)
	return string(raw)
}

func TestComparisonSeesWholeRecordings(t *testing.T) {
	long, short := compareReport(20, 600, "a longer remark about the recording"), compareReport(1, 3, "door")
	text, cut := compareNotes([]string{long, short}, maxCompareNotes)
	if cut == 0 || commandUnits(text) > maxCompareNotes+200 {
		t.Fatal(cut, len(text))
	}
	for _, want := range []string{"Source 1:", "Source 2:", "part 20 summary", "no sound track", "door 0", "door 2", "quoted words"} {
		if !strings.Contains(text, want) {
			t.Error(want)
		}
	}
	if n := strings.Count(text, "[yuksek]"); n < 140 || strings.Contains(text[:strings.Index(text, "Source 2:")], "[belirsiz]") {
		t.Error("certain findings go first", n)
	}
	if text, cut = compareNotes([]string{short, short}, maxCompareNotes); cut != 0 || strings.Count(text, "door") != 6 {
		t.Error(cut, text)
	}
}

func TestNewMediaOptionsAreInTheSchema(t *testing.T) {
	specs := map[string]object{}
	for _, tool := range mcpTools() {
		specs[tool["name"].(string)] = tool
	}
	props := func(name string) object { return specs[name]["inputSchema"].(object)["properties"].(object) }
	if props("neon_image")["files"].(object)["maxItems"] != maxImageFiles || props("neon_image")["reference_index"].(object)["maximum"] != maxImageFiles || props("neon_revise")["files"] == nil || props("neon_revise")["criteria"] == nil || props("neon_frame")["start_seconds"] == nil {
		t.Fatal("schema")
	}
	for name, want := range map[string]string{"neon_image": "1–24", "neon_revise": "same rubric", "neon_media": "360p", "neon_frame": "failed_seconds"} {
		if !strings.Contains(specs[name]["description"].(string), want) {
			t.Error(name, specs[name]["description"])
		}
	}
}
