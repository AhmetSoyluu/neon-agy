package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// neon_apply puts a finished coding result into the working files. It never
// commits, stages, merges or pushes. The result is first built in a
// temporary folder, so a conflict leaves every project file as it was.
type appliedPatch struct {
	Files  []string
	Before map[string][]byte // no entry: the file did not exist
	After  map[string]string // sha256 of the new content, empty: deleted
	Part   map[string]string // sha256 of the applied part of the patch
	Origin map[string][]byte // start content where an earlier result was replaced, nil: no file
	When   int64
}

type applyConflict struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

const maxApplyBytes = 48 << 20

func (a *App) appliedFile(id string) string {
	return filepath.Join(a.root, "transactions", projectHash(a.boardProject()), id+".applied.bin")
}

func contentHash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// readTarget returns nil and false for a missing file.
func readTarget(path string) ([]byte, bool, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		// A redirected parent folder would move the new file elsewhere.
		for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
			if _, e := os.Lstat(dir); e == nil {
				if !unredirected(dir) {
					return nil, false, errors.New("yönlendirilmiş klasör")
				}
				return nil, false, nil
			}
			if dir == filepath.Dir(dir) {
				return nil, false, errors.New("klasör bulunamadı")
			}
		}
	}
	if err != nil {
		return nil, false, err
	}
	if !st.Mode().IsRegular() || !unredirected(path) || st.Size() > 32<<20 {
		return nil, false, errors.New("normal bir yerel dosya değil veya 32 MB üzerinde")
	}
	if st.Mode().Perm()&0200 == 0 {
		return nil, false, errors.New("dosya salt okunur")
	}
	data, err := os.ReadFile(path)
	return data, true, err
}

func onlyCRLF(b []byte) bool {
	n := bytes.Count(b, []byte("\n"))
	return n > 0 && n == bytes.Count(b, []byte("\r\n"))
}

func toLF(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }

var baseBlob = regexp.MustCompile(`(?m)^index ([0-9a-f]{40})\.\.`)

// editedSince reports a file that is not as the job saw it. Git then places
// the change by the lines around it, and those can exist in another spot too.
func editedSince(part, data []byte) bool {
	m := baseBlob.FindSubmatch(part)
	if m == nil {
		return false
	}
	for _, b := range [][]byte{data, toLF(data)} {
		if fmt.Sprintf("%x", sha1.Sum(fmt.Appendf(nil, "blob %d\x00%s", len(b), b))) == string(m[1]) {
			return false
		}
	}
	return true
}

func newFilePart(part []byte) bool {
	head, _, _ := bytes.Cut(part, []byte("\n@@ "))
	return bytes.Contains(head, []byte("\nnew file mode "))
}

// newFileCRLF says which new files get CRLF line ends. It follows
// core.autocrlf and the eol and text rules in .gitattributes.
func newFileCRLF(project string, names []string) map[string]bool {
	auto, _ := gitText(project, "config", "--get", "core.autocrlf")
	crlf := map[string]bool{}
	for _, name := range names {
		crlf[name] = strings.EqualFold(auto, "true")
	}
	raw, err := gitCall(project, []byte(strings.Join(names, "\x00")+"\x00"), "check-attr", "-z", "--stdin", "eol", "text")
	if err != nil {
		return crlf
	}
	rows := strings.Split(string(raw), "\x00")
	for i := 0; i+2 < len(rows); i += 3 {
		switch rows[i+1] + "=" + rows[i+2] {
		case "eol=crlf":
			crlf[rows[i]] = true
		case "eol=lf", "text=unset":
			crlf[rows[i]] = false
		}
	}
	return crlf
}

// buildResult applies the patch to copies of the current files. A worktree
// patch has LF lines, while the working file may have CRLF. Compare in LF
// and give the file its own line ends back.
// written names files that already got this change or an earlier form of it.
// There the present change may be found, but it is never added.
func buildResult(names []string, parts map[string][]byte, before map[string][]byte, newCRLF map[string]bool, written map[string]bool) (after map[string][]byte, present []string, conflicts []applyConflict, err error) {
	dir, err := os.MkdirTemp("", "Neon-apply-")
	if err != nil {
		return nil, nil, nil, err
	}
	defer os.RemoveAll(dir)
	// A private repository keeps Git from finding one above the temp folder.
	if _, err = gitText(dir, "init", "-q"); err != nil {
		return nil, nil, nil, err
	}
	// Attributes in the patch or of the user must not convert or filter here.
	attributes := filepath.Join(dir, ".git", "info", "attributes")
	if err = os.MkdirAll(filepath.Dir(attributes), 0700); err != nil {
		return nil, nil, nil, err
	}
	if err = os.WriteFile(attributes, []byte("* -text -ident -filter !eol !working-tree-encoding\n"), 0600); err != nil {
		return nil, nil, nil, err
	}
	crlf := map[string]bool{}
	for _, name := range names {
		part := parts[name]
		old, exists := before[name]
		if !bytes.Contains(part, []byte("\nGIT binary patch")) && !bytes.Contains(part, []byte("\r\n")) {
			if !exists {
				crlf[name] = newCRLF[name]
			} else if onlyCRLF(old) {
				crlf[name] = true
				old = toLF(old)
			}
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return nil, nil, nil, err
		}
		if exists {
			if err = os.WriteFile(target, old, 0600); err != nil {
				return nil, nil, nil, err
			}
		}
	}
	apply := func(part []byte, more ...string) error {
		args := append([]string{"-c", "core.autocrlf=false", "-c", "core.longpaths=true", "apply", "--binary", "--whitespace=nowarn"}, more...)
		_, e := gitCall(dir, part, append(args, "-")...)
		return e
	}
	var all []byte
	var fresh []string
	for _, name := range names {
		// Among equal lines the change would fit a second time.
		if written[name] {
			if apply(parts[name], "--check", "--reverse") == nil {
				present = append(present, name)
			} else {
				conflicts = append(conflicts, applyConflict{name, "önceki sonucun üstüne düzenleme yapılmış"})
			}
			continue
		}
		fresh = append(fresh, name)
		all = append(all, parts[name]...)
	}
	names = fresh
	todo := names
	if len(names) > 0 && apply(all) != nil {
		// Look at each file alone to say what does not fit.
		todo = nil
		var rest []byte
		for _, name := range names {
			_, exists := before[name]
			e := apply(parts[name], "--check")
			switch {
			case e == nil:
				todo = append(todo, name)
				rest = append(rest, parts[name]...)
			case apply(parts[name], "--check", "--reverse") == nil:
				present = append(present, name)
			case strings.Contains(e.Error(), "already exists"):
				conflicts = append(conflicts, applyConflict{name, "yeni olması gereken dosya zaten var ve içeriği farklı"})
			case !exists:
				conflicts = append(conflicts, applyConflict{name, "değiştirilecek dosya projede yok"})
			default:
				conflicts = append(conflicts, applyConflict{name, "yamanın beklediği satırlar bu dosyada yok veya değişmiş"})
			}
		}
		if len(todo) > 0 {
			if err = apply(rest); err != nil {
				return nil, nil, nil, err
			}
		}
	}
	after = map[string][]byte{}
	for _, name := range todo {
		data, e := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if errors.Is(e, os.ErrNotExist) {
			after[name] = nil // deleted
			continue
		}
		if e != nil {
			return nil, nil, nil, e
		}
		if crlf[name] {
			// Exactly what toLF took out, so other line ends survive.
			data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
		}
		if data == nil {
			data = []byte{} // empty, not deleted
		}
		after[name] = data
	}
	return after, present, conflicts, nil
}

// earlierResults lists what neon_apply still holds of the results that this
// job corrected, the nearest first. Such a job carries the whole change from
// the same start, so it takes their place instead of coming on top.
func (a *App) earlierResults(t *taskItem, b *board) (ids []string, records []appliedPatch, kept [][]string) {
	var below []string
	for range 50 {
		d := t.Delegate
		if d == nil || d.Parent == "" || d.PatchOnly && d.SeedState != "applied" {
			break
		}
		below = append(below, d.SeedKept...)
		var record appliedPatch
		if loadPrivate(a.appliedFile(d.Parent), &record) == nil && len(record.Files) > 0 {
			ids, records, kept = append(ids, d.Parent), append(records, record), append(kept, slices.Clone(below))
		}
		if t = b.find(d.Parent); t == nil {
			break
		}
	}
	return ids, records, kept
}

// startOf returns the content from before an applied result while the file
// still holds exactly that result.
func (p appliedPatch) startOf(name string, now []byte, exists bool) (start []byte, ok bool) {
	after, known := p.After[name]
	hash := ""
	if exists {
		hash = contentHash(now)
	}
	if !known || hash != after {
		return nil, false
	}
	if start, ok = p.Origin[name]; ok {
		return start, true
	}
	if start, ok = p.Before[name]; ok && start == nil {
		start = []byte{}
	}
	return start, true
}

// olderDraft lists files that still hold a change of this job from before it
// was resumed, when the finished result changes them in another way or not at
// all. Nothing would tell the user about them.
func (a *App) olderDraft(older appliedPatch, parts map[string][]byte) (left []string, err error) {
	for _, name := range older.Files {
		if older.Part[name] == contentHash(parts[name]) {
			continue
		}
		data, exists, e := readTarget(filepath.Join(a.project, filepath.FromSlash(name)))
		if e != nil {
			return nil, fmt.Errorf("%s: %w", name, e)
		}
		if old, had := older.Before[name]; exists != had || !bytes.Equal(old, data) {
			left = append(left, name)
		}
	}
	return left, nil
}

type missingResult struct {
	ID    string   `json:"id"`
	Files []string `json:"files"`
}

// missingBelow lists files of the corrected results that this job found in
// its copy and that the project no longer has, for example after an undo.
// The patch of this job does not contain them.
func (a *App) missingBelow(t *taskItem, b *board, own map[string]string) (out []missingResult) {
	seen := map[string]bool{}
	for range 50 {
		d := t.Delegate
		if d == nil || d.Parent == "" || !d.PatchOnly {
			break
		}
		id := d.Parent
		next := b.find(id)
		if len(d.SeedKept) > 0 {
			from := next
			if from == nil {
				from = &taskItem{ID: id}
			}
			v, _, err := a.jobPatch(from)
			parts := splitPatches(v.Patch)
			if err != nil || len(parts) != len(v.Files) {
				break
			}
			gone := missingResult{ID: id}
			for i, name := range v.Files {
				if !slices.Contains(d.SeedKept, name) || own[strings.ToLower(name)] != "" || seen[name] {
					continue
				}
				data, exists, e := readTarget(filepath.Join(a.project, filepath.FromSlash(name)))
				if e != nil {
					continue
				}
				if fresh := newFilePart(parts[i]); fresh && !exists || !fresh && exists && !editedSince(parts[i], data) {
					gone.Files, seen[name] = append(gone.Files, name), true
				} else if holdsResult(parts[i], data, exists) {
					seen[name] = true // else it can be at the start of an earlier job
				}
			}
			if len(gone.Files) > 0 {
				out = append(out, gone)
			}
		}
		if t = next; t == nil {
			break
		}
	}
	return out
}

func holdsResult(part, data []byte, exists bool) bool {
	m := patchBlobs.FindSubmatch(part)
	if m == nil || !exists {
		return m != nil && strings.Trim(string(m[2]), "0") == ""
	}
	for _, b := range [][]byte{data, toLF(data)} {
		if fmt.Sprintf("%x", sha1.Sum(fmt.Appendf(nil, "blob %d\x00%s", len(b), b))) == string(m[2]) {
			return true
		}
	}
	return false
}

// takenOut reports that a change is gone again, without a rest of it, while
// the file may hold other edits. was is the content the change was made on.
func takenOut(name string, part, was, now []byte) bool {
	done, _, conflicts, err := buildResult([]string{name}, map[string][]byte{name: part}, map[string][]byte{name: was}, nil, nil)
	if err != nil || len(conflicts) > 0 || done[name] == nil {
		return false
	}
	// A line that was only moved is still there.
	count := func(b []byte, line string) (n int) {
		for l := range strings.SplitSeq(string(toLF(b)), "\n") {
			if l == line {
				n++
			}
		}
		return n
	}
	_, hunks, _ := bytes.Cut(part, []byte("\n@@ "))
	for l := range strings.SplitSeq(string(toLF(hunks)), "\n") {
		if strings.HasPrefix(l, "+") && strings.TrimSpace(l[1:]) != "" && count(now, l[1:]) > count(was, l[1:]) {
			return false
		}
	}
	dir, err := os.MkdirTemp("", "Neon-apply-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	for file, data := range map[string][]byte{"now": now, "done": done[name], "was": was} {
		if os.WriteFile(filepath.Join(dir, file), toLF(data), 0600) != nil {
			return false
		}
	}
	// Taking the change out of a file that no longer has it changes nothing.
	left, err := gitCall(dir, nil, "merge-file", "-p", "now", "done", "was")
	return err == nil && bytes.Equal(left, toLF(now))
}

func (a *App) partOf(b *board, id, name string) []byte {
	v, _, err := a.jobPatch(b.find(id))
	parts := splitPatches(v.Patch)
	if k := slices.Index(v.Files, name); err == nil && k >= 0 && len(parts) == len(v.Files) {
		return parts[k]
	}
	return nil
}

// first returns the content from before the result was written.
func (p appliedPatch) first(name string) (data []byte, exists bool) {
	if data, exists = p.Origin[name]; exists {
		return data, data != nil
	}
	data, exists = p.Before[name]
	return data, exists
}

func (a *App) applyJob(r toolArgs, b *board) (string, error) {
	if !checkpointID.MatchString(r.ID) {
		return "", errors.New("geçersiz görev kimliği")
	}
	t := b.find(r.ID)
	switch {
	case t == nil && r.Undo:
		// The job list can be cleared. The undo record outlives it.
	case t == nil || t.Delegate == nil || t.Delegate.Mode != "":
		return "", errors.New("bu kimlikte bir kod işi yok. neon_status ile listeleyin")
	case !delegationFinished(t):
		return "", errors.New("iş sürüyor. Önce neon_wait ile bitmesini bekleyin")
	}
	if b.Blocked {
		return "", errors.New("bu projede otomasyon kapalı")
	}
	if root := repository(a.project); root != "" && !sameLocalPath(root, a.project) {
		return "", errors.New("proje klasörü başka bir Git deposunun içinde. Depo kökünü kullanın")
	}
	if r.Undo {
		if len(r.Files) > 0 {
			return "", errors.New("undo bu işin yazdığı bütün dosyaları geri alır. files vermeyin")
		}
		return a.undoApplied(r)
	}
	v, draft, err := a.jobPatch(t)
	if err != nil {
		return "", err
	}
	if draft != "" && !r.AllowUnverified {
		return "", errors.New("bu iş başarısız bitti, yama doğrulanmadı. neon_task_diff ile okuyun, yine de istiyorsanız allow_unverified=true verin")
	}
	pieces := splitPatches(v.Patch)
	if len(pieces) != len(v.Files) {
		return "", errors.New("yama dosyaları eşleşmedi")
	}
	parts, spelled := map[string][]byte{}, map[string]string{}
	var names []string
	for i, name := range v.Files {
		// Windows sees one file where the patch deletes one and adds the other.
		if other := spelled[strings.ToLower(name)]; other != "" {
			return "", fmt.Errorf("%s ve %s yalnız harf büyüklüğüyle ayrılıyor. Bu yamayı neon_task_diff ile okuyup elle uygulayın", other, name)
		}
		spelled[strings.ToLower(name)] = name
		if len(r.Files) > 0 && !slices.ContainsFunc(r.Files, func(want string) bool { return filepath.ToSlash(want) == name }) {
			continue
		}
		head, _, _ := bytes.Cut(pieces[i], []byte("\n@@ "))
		if bytes.Contains(head, []byte(" 120000\n")) || bytes.Contains(head, []byte(" 160000\n")) {
			return "", fmt.Errorf("%s bir bağlantı veya alt depo. Bunu neon_task_diff ile okuyup elle ekleyin", name)
		}
		if !filepath.IsLocal(name) || sensitive(name) || strings.HasPrefix(name, "-") || strings.Contains("/"+strings.ToLower(name)+"/", "/.git/") {
			return "", errors.New("korumalı yama yolu")
		}
		names = append(names, name)
		parts[name] = pieces[i]
	}
	if len(names) == 0 || len(r.Files) > 0 && len(names) != len(r.Files) {
		return "", fmt.Errorf("files listesindeki bir dosya bu yamada yok. Yamadaki dosyalar: %s", short(strings.Join(v.Files, ", "), 400))
	}
	earlierIDs, earlier, inCopy := a.earlierResults(t, b)
	// A file that only the earlier result changed goes back as well.
	var dropped []string
	for i, record := range earlier {
		for _, name := range record.Files {
			if len(r.Files) == 0 && !slices.Contains(inCopy[i], name) && spelled[strings.ToLower(name)] == "" && !slices.Contains(dropped, name) {
				dropped = append(dropped, name)
			}
		}
	}
	worker := *a
	worker.cwd = a.project
	end, err := worker.startJob("merge", "")
	if err != nil {
		return "", err
	}
	defer end()
	for _, name := range slices.Concat(names, dropped) {
		if err = worker.claimFile(filepath.FromSlash(name)); err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
	}
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return "", err
	}
	defer unlock()
	var older appliedPatch
	if err = loadPrivate(a.appliedFile(r.ID), &older); err != nil {
		return "", fmt.Errorf("önceki uygulamanın geri alma kaydı okunamadı, hiçbir dosya değiştirilmedi: %w", err)
	}
	if len(r.Files) == 0 {
		left, e := a.olderDraft(older, parts)
		if e != nil {
			return "", e
		}
		if len(left) > 0 {
			return "", fmt.Errorf("bu işin önceki hali şu dosyalarda duruyor: %s. Önce neon_apply undo=true ile geri alın, sonra yeniden uygulayın. Onları korumak için files verin", short(strings.Join(left, ", "), 400))
		}
	}
	before, start, origin := map[string][]byte{}, map[string][]byte{}, map[string][]byte{}
	var held, open, restored, stays []string
	written := map[string]bool{}
	total := 0
	for _, name := range slices.Concat(names, dropped) {
		data, exists, e := readTarget(filepath.Join(a.project, filepath.FromSlash(name)))
		if e != nil {
			return "", fmt.Errorf("%s: %w", name, e)
		}
		if exists {
			before[name] = data
			if total += len(data); total > maxApplyBytes {
				return "", errors.New("geri alma kaydı 48 MB sınırını aşıyor. files ile parça parça uygulayın")
			}
		}
		part := parts[name]
		found := false
		for _, record := range earlier {
			old, ok := record.startOf(name, data, exists)
			if !ok || part != nil && (old == nil) != newFilePart(part) || part != nil && old != nil && editedSince(part, old) {
				continue
			}
			found = true
			origin[name] = old
			if old != nil {
				start[name] = old
			}
			break
		}
		if part == nil {
			if found && ((origin[name] != nil) != exists || !bytes.Equal(origin[name], data)) {
				restored = append(restored, name)
			}
			if _, own := older.Part[name]; !found && exists && !own {
				// The user edited it, so it cannot go back by itself.
				for i, record := range earlier {
					if _, ok := record.After[name]; !ok || slices.Contains(inCopy[i], name) {
						continue
					}
					if was, had := record.first(name); !had || !bytes.Equal(was, data) && !takenOut(name, a.partOf(b, earlierIDs[i], name), was, data) {
						stays = append(stays, name)
					}
					break
				}
			}
			continue
		}
		if !found && exists {
			start[name] = data
		}
		if exists && editedSince(part, data) && !found {
			// This job wrote here before. The user can have changed that very
			// line, and then Git would find a second place for it.
			if older.Part[name] != "" {
				was, had := older.first(name)
				written[name] = older.Part[name] != contentHash(part) || !had || !takenOut(name, part, was, data)
			}
			for i, record := range earlier {
				if _, ok := record.After[name]; ok && !slices.Contains(inCopy[i], name) {
					written[name] = true
				}
			}
		}
		// Among equal lines a patch fits a second time. The record knows. A
		// resumed job can have a newer patch, so compare that as well.
		if exists && older.Part[name] == contentHash(parts[name]) && older.After[name] == contentHash(data) {
			held = append(held, name)
		} else {
			open = append(open, name)
		}
	}
	var newCRLF map[string]bool
	if !t.Delegate.PatchOnly || t.Delegate.IncludeUncommitted {
		newCRLF = newFileCRLF(a.project, open)
	}
	after, present, conflicts, err := buildResult(open, parts, start, newCRLF, written)
	if err != nil {
		return "", err
	}
	present = append(held, present...)
	for _, name := range open {
		// The correction kept this file as the earlier result left it.
		data, exists := before[name]
		if made, ok := after[name]; ok && exists == (made != nil) && bytes.Equal(made, data) {
			present = append(present, name)
		}
	}
	info := object{"id": r.ID, "applied": false, "files": names, "stats": patchStats(names, parts), "test_state": t.Delegate.TestState, "tests_passed": t.Delegate.TestState == "passed"}
	if draft != "" {
		info["unverified"] = true
		info["draft_reason"] = draft
	}
	if len(present) > 0 {
		info["already_present"] = present
	}
	if len(stays) > 0 {
		info["still_from_earlier"] = stays
		info["still_note"] = "Düzeltme bu dosyalardaki değişikliği geri aldı. Dosyalar sonradan düzenlendiği için dokunulmadı. Eski değişikliği okuyup elle çıkarın."
	}
	if len(r.Files) == 0 {
		if gone := a.missingBelow(t, b, spelled); len(gone) > 0 {
			info["missing_from_earlier"] = gone
			info["missing_note"] = "Bu düzeltme önceki sonucun üstüne kurulu, ama o sonucun bu dosyaları projede yok. Gerekiyorsa listedeki id ve files ile neon_apply çalıştırın."
		}
	}
	if len(conflicts) > 0 {
		info["conflicts"] = conflicts
		info["note"] = "Hiçbir dosya değiştirilmedi. Çakışmayanları files ile uygulayabilir, kalanı neon_task_diff file= ile okuyup elle ekleyebilirsiniz."
		if len(earlierIDs) > 0 {
			info["note"] = "Hiçbir dosya değiştirilmedi. Bu işin düzelttiği önceki sonuç hâlâ dosyalarda ve üstüne düzenleme yapılmış. Önceki işi neon_apply undo=true ile geri almayı deneyin: " + earlierIDs[0]
		}
		if r.DryRun {
			info["dry_run"], info["applicable"] = true, false
		}
		return marshalReply(info)
	}
	if len(present) == len(names) && len(restored) == 0 {
		info["already_applied"] = true
		info["note"] = "Bu değişiklik dosyalarda zaten var."
		return marshalReply(info)
	}
	names = slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(present, name) })
	var edited []string
	for _, name := range names {
		if data, ok := start[name]; ok && editedSince(parts[name], data) {
			edited = append(edited, name)
		}
	}
	if len(restored) > 0 {
		// The correction no longer changes these files.
		info["restored"] = restored
		for _, name := range restored {
			after[name] = origin[name]
		}
		names = append(names, restored...)
	}
	if len(earlierIDs) > 0 && len(origin) > 0 {
		info["replaces"] = earlierIDs[0]
	}
	if len(edited) > 0 {
		info["edited_since_start"] = edited
		info["edited_note"] = "Bu dosyalar işin gördüğü halde değil. Yama çevresindeki satırlara göre yerleşir, doğru yere geldiğini okuyup kontrol edin."
	}
	if r.DryRun {
		info["dry_run"] = true
		info["applicable"] = true
		return marshalReply(info)
	}
	record := appliedPatch{Files: names, Before: map[string][]byte{}, After: map[string]string{}, Part: map[string]string{}, Origin: map[string][]byte{}, When: time.Now().UnixMilli()}
	for _, name := range names {
		record.Part[name] = contentHash(parts[name])
		if data, ok := origin[name]; ok {
			record.Origin[name] = data
		}
		if data, ok := before[name]; ok {
			record.Before[name] = data
		}
		if data := after[name]; data != nil {
			record.After[name] = contentHash(data)
		} else {
			record.After[name] = ""
		}
	}
	// A second partial apply must keep the first one undoable.
	if len(older.Files) > 0 {
		record = older.merge(record)
	}
	if err = savePrivate(a.appliedFile(r.ID), record); err != nil {
		return "", err
	}
	if err = a.writeFiles(names, before, after); err != nil {
		switch {
		case errors.Is(err, errNotRestored):
			// The new record holds the only copy of the old content.
		case len(older.Files) > 0:
			err = errors.Join(err, savePrivate(a.appliedFile(r.ID), older))
		default:
			_ = os.Remove(a.appliedFile(r.ID))
		}
		return "", err
	}
	if err = a.alter(func(b *board) error {
		if t := b.find(r.ID); t != nil && t.Delegate != nil {
			t.Delegate.Applied = record.Files
		}
		b.log(r.ID, "MCP • Çalışma dosyalarına uygulandı")
		return nil
	}); err != nil {
		return "", err
	}
	info["applied"] = true
	info["written"] = names
	info["undo"] = "neon_apply undo=true"
	info["note"] = "Commit yapılmadı. Testleri projede kendiniz çalıştırın."
	return marshalReply(info)
}

// merge keeps the files of an earlier apply. A file written again returns to
// its content before this last write, which may hold edits made in between.
func (p appliedPatch) merge(next appliedPatch) appliedPatch {
	out := appliedPatch{Files: append([]string{}, p.Files...), Before: map[string][]byte{}, After: map[string]string{}, Part: map[string]string{}, Origin: map[string][]byte{}, When: next.When}
	for k, v := range p.Before {
		out.Before[k] = v
	}
	for k, v := range p.After {
		out.After[k] = v
	}
	for k, v := range p.Part {
		out.Part[k] = v
	}
	for k, v := range p.Origin {
		out.Origin[k] = v
	}
	for _, name := range next.Files {
		out.After[name], out.Part[name] = next.After[name], next.Part[name]
		if !slices.Contains(out.Files, name) {
			out.Files = append(out.Files, name)
		}
		if data, ok := next.Before[name]; ok {
			out.Before[name] = data
		} else {
			delete(out.Before, name)
		}
		if data, ok := next.Origin[name]; ok {
			out.Origin[name] = data
		} else {
			delete(out.Origin, name)
		}
	}
	return out
}

var errNotRestored = errors.New("bazı dosyalar eski haline getirilemedi. Dosyayı tutan programı kapatıp neon_apply undo=true çalıştırın")

// heldByOther reports an error that ends when another program lets go.
func heldByOther(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// swapFile replaces the content of one file only while it is still from. nil
// means no file. Each new try looks again, so an edit that another program
// saved in the meantime is not overwritten.
func swapFile(path string, from, to []byte) error {
	for wait := 5 * time.Millisecond; ; wait *= 2 {
		now, exists, err := readTarget(path)
		if err == nil && (exists != (from != nil) || !bytes.Equal(now, from)) {
			return errors.New("dosya bu sırada değişti")
		}
		switch {
		case err != nil:
		case to != nil:
			if err = os.MkdirAll(filepath.Dir(path), 0755); err == nil {
				err = writeTempAndRename(path, to, false)
			}
		case exists:
			err = os.Remove(path)
		}
		if err == nil || !heldByOther(err) || wait > 320*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}

// writeFiles changes all files or none. A file edited since it was read is
// left alone.
func (a *App) writeFiles(names []string, before, after map[string][]byte) error {
	for i, name := range names {
		path := filepath.Join(a.project, filepath.FromSlash(name))
		err := swapFile(path, before[name], after[name])
		if err == nil {
			continue
		}
		err = fmt.Errorf("%s yazılamadı: %w", name, err)
		for _, back := range slices.Backward(names[:i]) {
			if e := swapFile(filepath.Join(a.project, filepath.FromSlash(back)), after[back], before[back]); e != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w: %w", back, errNotRestored, e))
			}
		}
		return err
	}
	return nil
}

func (a *App) undoApplied(r toolArgs) (string, error) {
	var record appliedPatch
	if err := loadPrivate(a.appliedFile(r.ID), &record); err != nil || len(record.Files) == 0 {
		return "", errors.New("bu iş neon_apply ile uygulanmamış veya zaten geri alınmış")
	}
	worker := *a
	worker.cwd = a.project
	end, err := worker.startJob("merge", "")
	if err != nil {
		return "", err
	}
	defer end()
	for _, name := range record.Files {
		if err = worker.claimFile(filepath.FromSlash(name)); err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
	}
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return "", err
	}
	defer unlock()
	// Another apply of this job can have finished before the lock was free.
	var latest appliedPatch
	if err = loadPrivate(a.appliedFile(r.ID), &latest); err != nil || latest.When != record.When || !slices.Equal(latest.Files, record.Files) {
		return "", errors.New("bu işin uygulama kaydı bu sırada değişti. neon_apply undo=true çağrısını yineleyin")
	}
	now, back := map[string][]byte{}, map[string][]byte{}
	var names, changed []string
	for _, name := range record.Files {
		data, exists, e := readTarget(filepath.Join(a.project, filepath.FromSlash(name)))
		if e != nil {
			return "", fmt.Errorf("%s: %w", name, e)
		}
		old, had := record.Before[name]
		if had && old == nil {
			old = []byte{}
		}
		hash := ""
		if exists {
			hash = contentHash(data)
		}
		switch {
		case exists == had && bytes.Equal(data, old):
			// An apply or undo that was cut off did not reach this file.
		case hash == record.After[name]:
			names = append(names, name)
			now[name], back[name] = data, old
		default:
			changed = append(changed, name)
		}
	}
	info := object{"id": r.ID, "undone": false, "files": record.Files}
	if len(changed) > 0 {
		info["changed_since"] = changed
		info["note"] = "Bu dosyalar sonradan değişmiş. Hiçbir dosyaya dokunulmadı."
		return marshalReply(info)
	}
	if r.DryRun {
		info["dry_run"], info["applicable"] = true, true
		return marshalReply(info)
	}
	if err = a.writeFiles(names, now, back); err != nil {
		return "", err
	}
	if err = os.Remove(a.appliedFile(r.ID)); err != nil {
		return "", err
	}
	if err = a.alter(func(b *board) error {
		if t := b.find(r.ID); t != nil && t.Delegate != nil {
			t.Delegate.Applied = nil
		}
		b.log(r.ID, "MCP • Uygulanan yama geri alındı")
		return nil
	}); err != nil {
		return "", err
	}
	info["undone"] = true
	return marshalReply(info)
}

func patchStats(names []string, parts map[string][]byte) []diffStat {
	stats := []diffStat{}
	for _, name := range names {
		stats = append(stats, countLines(name, parts[name]))
	}
	return stats
}
