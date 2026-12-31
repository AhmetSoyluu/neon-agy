package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const maxReportText = 256 << 10 // bytes of all quotes in one report

// searchProject answers a question over project files. A normal search reads
// up to two chosen groups of excerpts. read_all and a list schema use further
// rounds while the call budget lasts.
func (a *App) searchProject(t *taskItem, rule *outputRule) (string, error) {
	d := t.Delegate
	r := a.newReading(t, rule, true)
	var inv *searchInventory
	var rows []excerpt
	var e error
	// Without a parent job the stored list is only what was read so far.
	if d.Source == "" || d.Parent == "" {
		inv, e = indexSources(r.roots, d.Paths)
		d.Coverage = inv.exploreCoverage
		if e != nil || len(inv.Files) == 0 {
			d.Coverage.Status = "partial"
			if x := r.save(); x != nil {
				return "", x
			}
			if e != nil || inv.NeedsPaths {
				return "", e
			}
			return `{"answer":"Okunabilecek güvenli kaynak yok.","evidence":[],"answer_status":"partial"}`, errors.New("okunabilecek güvenli kaynak bulunamadı")
		}
		if d.ReadAll {
			for _, f := range inv.Files {
				src := r.add(f.Name, splitSource(f.Text)).src
				for _, w := range src.windows(span{1, len(src.text)}) {
					rows = append(rows, excerpt{Name: f.Name, Path: f.Path, Digest: documentDigest(f.Text), First: w[0], Last: w[1], Truncated: w != span{1, len(src.text)}})
				}
			}
		}
	} else {
		if json.Unmarshal([]byte(d.Source), &rows) != nil || len(rows) == 0 {
			return "", errors.New("kaynak listesi okunamadı")
		}
		if d.Coverage == nil {
			d.Coverage = &exploreCoverage{Total: len(rows) + len(d.SkippedFiles), Eligible: len(rows) + len(d.SkippedFiles), Skips: map[string][]string{"legacy": d.SkippedFiles}}
		}
		if e = r.load(rows); e != nil {
			return "", e
		}
	}
	c := d.Coverage
	c.Status, c.Rounds = "partial", 0
	var res exploration
	if d.ReadAll || inv == nil {
		res, e = r.everything(rows)
	} else {
		res, e = r.search(inv)
	}
	return r.finish(inv, res, e)
}

// load opens the sources of a follow-up and checks their stored ranges.
func (r *reading) load(rows []excerpt) error {
	for i := range rows {
		row := &rows[i]
		f, e := r.open(*row)
		if e != nil {
			return e
		}
		total := len(f.src.text)
		if row.Last == total+1 {
			row.Last-- // up to 6.3.5 the empty text after the last line break was counted
		}
		if row.First < 1 || row.Last < row.First || row.Last > total {
			return errors.New("geçersiz satır aralığı")
		}
	}
	return nil
}

func (r *reading) search(inv *searchInventory) (exploration, error) {
	var plan searchPlan
	left, e := r.a.remainingSearchCalls(r.t.ID)
	if e != nil {
		return exploration{}, e
	}
	if len(inv.Files) > 1 && left > 1 {
		if plan, e = r.a.planSearch(r.t, inv); e != nil {
			return exploration{}, e
		}
	}
	c := r.d.Coverage
	list := r.rule.collects()
	rule := r.rule
	guide := `If the excerpts are insufficient return an empty evidence list, set need_more to true and give next_terms (up to 12) for another local search. `
	if list {
		rule = r.rule.part()
		guide += listGuide
	}
	var res exploration
	var items listAnswer
	rows := inv.pick(r.t.Task, plan, nil)
	if len(rows) == 0 {
		return res, errors.New("inceleme için uygun satır yok, okunacak dosyaları paths ile seçin")
	}
	for {
		for i := range rows {
			rows[i].doc = i + 1
		}
		c.Rounds++
		before := r.shown()
		got, e := r.round(rows, guide, rule, 0)
		if e != nil && c.Rounds == 1 {
			return got, e
		}
		if e != nil {
			// The first answer is already paid and checked.
			r.fail(e)
			r.forget(rows)
			res.More = true
			break
		}
		if list {
			items.add(r.rule, got.Answer)
		}
		res.join(got)
		proven := len(res.Evidence) > 0 && (!got.More || r.rule != nil)
		if !list && (proven || c.Rounds == 2) {
			break
		}
		if e = r.save(); e != nil {
			return res, e
		}
		if left, e = r.a.remainingSearchCalls(r.t.ID); e != nil || left < 1 {
			break
		}
		known := r.seen()
		if r.shown() == before {
			// Nothing proves what the model has read. Go on with other windows
			// instead of sending the same ones until the budget is gone.
			for name, sent := range sentSpans(r.sent) {
				known[name] = slices.Concat(known[name], sent)
			}
		}
		if rows = inv.pick(r.t.Task, searchPlan{Terms: got.NextTerms, matching: list}, known); len(rows) == 0 {
			break
		}
	}
	if list {
		return r.closeList(res, items)
	}
	return res, nil
}

// join adds a later round. Its answer replaces an earlier one that had no
// proof, and an answer without proof never replaces a proven one.
func (res *exploration) join(got exploration) {
	var first, second string
	switch {
	case len(res.Evidence) == 0:
		*res = got
		return
	case len(got.Evidence) == 0:
		return
	case json.Unmarshal(res.Answer, &first) == nil && json.Unmarshal(got.Answer, &second) == nil:
		res.Answer = jsonText(first + "\n" + second)
	default:
		res.Answer = got.Answer
	}
	res.addEvidence(got.Evidence)
	res.More, res.Found = got.More, got.Found
}

func (res *exploration) addEvidence(more []evidence) {
	for _, e := range more {
		if !slices.Contains(res.Evidence, e) {
			res.Evidence = append(res.Evidence, e)
		}
	}
}

const wholeGuide = "These parts belong to a complete reading of all selected sources. Answer only from these parts and give every relevant finding. Other parts are read separately, so never say that the rest is missing. "
const listGuide = "Return every matching item of these parts. Other parts are read separately and Neon joins the lists, so ignore minItems and maxItems. An empty list is a valid answer. "

type roundNote struct {
	rows []excerpt
	res  exploration
	err  error // the answer is plain text instead of the asked JSON
}

// everything sends all rows in as many rounds as the budget allows. One call
// stays reserved for merging the answers of several rounds.
func (r *reading) everything(rows []excerpt) (exploration, error) {
	d := r.d
	c := d.Coverage
	if d.ReadAll {
		d.ReadTotal = len(rows)
	}
	list := r.rule.collects()
	var notes []roundNote
	var items listAnswer
	var last error
	var bad exploration
	var lost []excerpt
	failed := 0
	for queue := rows; len(queue) > 0 && failed < 2; {
		left, e := r.a.remainingSearchCalls(r.t.ID)
		if e != nil {
			last = cmp.Or(last, e) // the failed round says more than an empty budget
			break
		}
		group := packRounds(queue, r.size)[0]
		queue = queue[len(group):]
		reserve := 0
		if len(notes) > 0 && !list && (r.rule != nil || len(notes) > 1 || left > 1) {
			reserve = 1
		}
		if left <= reserve {
			break
		}
		// The schema of the caller fits only an answer over everything. The
		// last call that is left has to use it, whatever is still unread.
		rule, guide := r.rule, ""
		if whole := len(notes) == 0 && len(queue) == 0; !whole {
			guide = wholeGuide
			if rule != nil && !list && (len(notes) > 0 || left > 2) {
				rule = nil
			}
		}
		if list {
			rule = r.rule.part()
			guide += listGuide
		}
		reserve = 0
		if rule == nil && guide != "" {
			reserve = 1
		}
		got, e := r.round(group, guide, rule, reserve)
		c.Rounds++
		if e != nil {
			last = e
			r.fail(e)
		}
		switch {
		case e == nil || rule == nil && got.Answer != nil:
			// A plain text answer is a useful note even without its JSON shape.
			failed = 0
			if list {
				items.add(r.rule, got.Answer)
			}
			notes = append(notes, roundNote{group, got, e})
		default:
			failed++
			if got.Answer != nil {
				bad = got
				lost = append(lost, group...)
			}
		}
		for _, row := range group {
			if row.again || !d.ReadAll {
				continue
			}
			for _, s := range r.unread(row) {
				part := row
				part.First, part.Last, part.again = s[0], s[1], true
				queue = append(queue, part)
			}
		}
		if e = r.save(); e != nil {
			return bad, e
		}
	}
	if len(notes) > 0 {
		r.forget(lost) // their findings are not in the answer
	}
	if d.ReadAll {
		d.ReadDone = 0
		for _, row := range rows {
			if coversSpan(r.files[row.Name].seen, span{row.First, row.Last}) {
				d.ReadDone++
			}
		}
	}
	if len(notes) == 0 {
		if last == nil {
			last = errors.New("çağrı bütçesi okuma için yetmedi")
		}
		d.ReadError = "" // the job itself reports this error
		return bad, last
	}
	if list {
		res := exploration{Found: foundIn(notes)}
		for _, n := range notes {
			res.addEvidence(n.res.Evidence)
		}
		return r.closeList(res, items)
	}
	if len(notes) == 1 && notes[0].err != nil {
		d.ReadError = ""
		return notes[0].res, notes[0].err
	}
	if len(notes) == 1 && (r.rule == nil || r.rule.check(notes[0].res.Answer) == "") {
		return notes[0].res, nil
	}
	return r.merge(notes)
}

// foundIn is false only when every round said that its part has no answer.
func foundIn(notes []roundNote) *bool {
	var out *bool
	for _, n := range notes {
		if out = n.res.Found; out == nil || *out {
			break
		}
	}
	return out
}

func plainAnswer(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

func jsonText(s string) json.RawMessage { return json.RawMessage(jsonLine(s)) }

// merge combines the round answers in one call. The quotes were checked
// before, so the model only names their numbers. When the call fails, the
// answers of the rounds are returned one after the other.
func (r *reading) merge(notes []roundNote) (exploration, error) {
	res := exploration{Found: foundIn(notes)}
	var texts []string
	var b strings.Builder
	for i, n := range notes {
		fmt.Fprintf(&b, "===== Part %d:", i+1)
		for k, row := range n.rows {
			if k == 20 {
				fmt.Fprintf(&b, " and %d more parts", len(n.rows)-k)
				break
			}
			src := r.files[row.Name].src
			fmt.Fprintf(&b, " %s lines %d-%d;", row.Name, src.number(row.First), src.number(row.Last))
		}
		text := strings.TrimSpace(plainAnswer(n.res.Answer))
		texts = append(texts, text)
		b.WriteString(" =====\n" + text + "\n")
		for _, ev := range n.res.Evidence {
			if slices.Contains(res.Evidence, ev) {
				continue
			}
			res.Evidence = append(res.Evidence, ev)
			fmt.Fprintf(&b, "[%d] %s:%d-%d %s\n", len(res.Evidence), ev.File, ev.Start, ev.End, short(strings.Join(strings.Fields(ev.Quote), " "), maxQuoteLine))
		}
	}
	res.Answer = jsonText(strings.Join(texts, "\n\n"))
	left, e := r.a.remainingSearchCalls(r.t.ID)
	if left < 1 && r.rule == nil {
		return res, nil // the answers stand one after the other, nothing is missing
	}
	if e == nil && left < 1 {
		e = errors.New("tur yanıtlarını birleştirmek için çağrı bütçesi kalmadı")
	}
	if e == nil {
		e = r.mergeCall(b.String(), &res)
	}
	if e != nil {
		r.fail(e)
		if r.rule != nil {
			return res, fmt.Errorf("%w: tur yanıtları birleştirilemedi", errSchema)
		}
	}
	return res, nil
}

func (r *reading) mergeCall(notes string, res *exploration) error {
	src := splitSource([]byte(notes))
	parts := src.windows(span{1, len(src.text)})
	if len(parts) > maxConsultFiles {
		return errors.New("tur yanıtları birleştirme için fazla uzun")
	}
	dir, e := os.MkdirTemp("", "Neon-Merge-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	var paths, labels []string
	var counts []int
	ends := make([][]int, len(parts))
	for i, p := range parts {
		labels = append(labels, docAlias(i))
		paths = append(paths, filepath.Join(dir, docAlias(i)))
		if ends[i], e = stageText(paths[i], []byte(strings.Join(src.text[p[0]-1:p[1]], "\n")+"\n")); e != nil {
			return e
		}
		counts = append(counts, len(ends[i]))
	}
	prompt := "Merge notes. " + openFiles(labels, counts) + answerRules + `{"answer":"...","evidence":[1,2],"found":true}. ` + "The files hold the answers to one question for consecutive parts of the same sources, with numbered quotes. Combine them into one complete answer. Keep names, numbers and line references, remove repetitions, and let later parts of one file win when they replace an earlier decision. evidence lists the numbers of the quotes that support the answer. Set found to false only when no part contains what is asked. " + wordingRule
	if r.rule != nil {
		prompt += schemaNote("the JSON value of answer only", r.d.Schema)
	}
	var out struct {
		Answer   json.RawMessage `json:"answer"`
		Evidence []int           `json:"evidence"`
		Found    *bool           `json:"found"`
	}
	views, e := r.ask("explore_merge", dir, paths, prompt+"\nQuestion:\n"+r.t.Task, 0, func(text string) error {
		got := out
		got.Answer, got.Evidence, got.Found = nil, nil, nil
		if json.Unmarshal([]byte(cleanJSON(text)), &got) != nil || len(got.Answer) == 0 || r.rule == nil && string(got.Answer) == "null" {
			return errAnswer
		}
		got.Answer = json.RawMessage(maskEmails(string(got.Answer)))
		out = got
		if r.rule == nil {
			return nil
		}
		if why := r.rule.check(got.Answer); why != "" {
			return fmt.Errorf("%w: %s", errSchema, why)
		}
		return nil
	})
	if e != nil {
		if out.Answer != nil {
			res.Answer = out.Answer // it breaks the schema but holds all rounds
		}
		return e
	}
	for i, n := range counts {
		if len(missingSpans(1, n, viewedLines(views[i], ends[i]))) > 0 {
			return errors.New("birleştirme turu bütün yanıtları okumadı")
		}
	}
	var chosen []evidence
	for _, n := range out.Evidence {
		if n >= 1 && n <= len(res.Evidence) && !slices.Contains(chosen, res.Evidence[n-1]) {
			chosen = append(chosen, res.Evidence[n-1])
		}
	}
	if chosen != nil {
		res.Evidence = chosen
	}
	res.Answer = out.Answer
	if out.Found != nil && *out.Found {
		res.Found = out.Found
	}
	return nil
}

// closeList checks the joined list against the full schema.
func (r *reading) closeList(res exploration, items listAnswer) (exploration, error) {
	res.Answer = items.value(r.rule)
	r.d.ReadOmitted = items.omitted
	if why := r.rule.check(res.Answer); why != "" {
		return res, fmt.Errorf("%w: %s", errSchema, why)
	}
	return res, nil
}

// finish sets the honest status and stores the report.
func (r *reading) finish(inv *searchInventory, res exploration, failed error) (string, error) {
	d := r.d
	c := d.Coverage
	if inv != nil && !d.ReadAll {
		delete(c.Skips, "not_selected")
		for _, f := range inv.Files {
			if r.files[f.Name] == nil {
				inv.skip("not_selected", f.Name)
			}
		}
	}
	size := 0
	for i, ev := range res.Evidence {
		if size += len(ev.Quote); i == maxReportQuotes || size > maxReportText {
			d.ReadUncited += len(res.Evidence) - i
			res.Evidence = res.Evidence[:i]
			break
		}
	}
	d.FilesRead, d.ReadPartial = r.coverage()
	complete := len(d.ReadPartial) == 0 && len(d.FilesRead) == c.Eligible
	whole := d.ReadAll || r.rule.collects()
	proven := len(res.Evidence) > 0
	c.Status = "partial"
	switch {
	case failed != nil || d.ReadError != "":
	case proven && (whole && complete || !whole && !res.More):
		c.Status = "found"
	case !proven && complete && skipped(c) == 0 && d.ReadDropped == 0 && d.ReadWithheld == 0 && (res.Found == nil && !d.ReadAll || res.Found != nil && !*res.Found):
		c.Status = "not_found_in_scope"
	}
	if e := r.save(); e != nil && failed == nil {
		failed = e
	}
	if failed == nil && !proven {
		if d.Schema == "" && !d.ReadAll {
			s := "İncelenen dosyalarda doğrulanmış kanıt bulunamadı."
			if c.Status == "partial" {
				s += " Projenin geri kalanı hakkında kesin sonuç çıkarılamaz."
			}
			if d.ReadDropped > 0 {
				res.Unverified = res.Answer // it had quotes, but none of them stands in the source
			}
			res.Answer = jsonText(s)
		} else {
			d.ReadUnverified = c.Status != "not_found_in_scope"
		}
	}
	if len(res.Answer) == 0 {
		return "", failed
	}
	if res.Evidence == nil {
		res.Evidence = []evidence{}
	}
	res.Status, res.NextTerms, res.More, res.Found = c.Status, nil, false, nil
	return jsonLine(res), failed
}

func skipped(c *exploreCoverage) int {
	n := 0
	for _, names := range c.Skips {
		n += len(names)
	}
	return n
}
