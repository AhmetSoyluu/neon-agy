package main

import (
	"cmp"
	"errors"
)

// Tool arguments, stored job fields and reply fields for documents and project questions. Each kind of
// work keeps its own additions, so the shared MCP files stay short.
type readArgs struct {
	ReadAll bool `json:"read_all"`
}

type readRecord struct {
	ReadAll        bool       `json:",omitempty"`
	ReadPartial    []partRead `json:",omitempty"`
	ReadDone       int        `json:",omitempty"` // windows that the reader showed completely
	ReadTotal      int        `json:",omitempty"`
	ReadError      string     `json:",omitempty"` // a later round failed, earlier answers were kept
	ReadWithheld   int        `json:",omitempty"` // lines that the secret filter removed
	ReadDropped    int        `json:",omitempty"` // quotes that do not stand in the source
	ReadOmitted    int        `json:",omitempty"` // list items above maxItems
	ReadUncited    int        `json:",omitempty"` // quotes left out because there are too many
	ReadUnverified bool       `json:",omitempty"` // an answer without any checked quote
}

// acceptRead checks the new arguments of one request and fills the job record.
// The returned value becomes part of the request fingerprint. nil adds nothing.
func (a *App) acceptRead(req *toolArgs, parent *delegation, job *readRecord) (any, error) {
	if parent != nil {
		if req.ReadAll {
			return nil, errors.New("read_all yalnız yeni neon_explore isteğinde verilir, devam sorusu önceki kapsamı kullanır")
		}
		job.ReadAll, job.ReadPartial = parent.ReadAll, parent.ReadPartial
		return nil, nil
	}
	if !req.ReadAll {
		return nil, nil
	}
	if req.Mode != "explore" {
		return nil, errors.New("read_all yalnız neon_explore içindir")
	}
	job.ReadAll = true
	return "read_all", nil
}

// safeReport is the last check before an answer is stored. A paid answer
// loses the lines that the secret filter matches, not everything.
func (d *delegation) safeReport(report, summary string, failed error) (string, string, error) {
	w := &d.withheld
	text, n, e := w.answer(report)
	if e != nil {
		return "", "", e
	}
	d.ReadWithheld += n
	if d.Mode == "consult" || d.Mode == "explore" {
		summary = short(text, 1000)
	}
	summary, _, e = w.answer(summary)
	if e != nil {
		summary = ""
		if text == "" {
			return "", "", cmp.Or(failed, e)
		}
	}
	return text, summary, failed
}

const (
	maxPartialRows = 20
	maxListedFiles = 50
)

// readFields adds the reply fields of this file. read_all can cover thousands
// of files, so long name lists are cut and their real length is given.
func (d *delegation) readFields(res object, t *taskItem) {
	for _, key := range []string{"files_read", "truncated_files"} {
		if names, _ := res[key].([]string); len(names) > maxListedFiles {
			res[key], res[key+"_count"] = names[:maxListedFiles], len(names)
		}
	}
	d.readCounts(res, false)
}

// readCounts adds what a reader has to know before trusting an answer. The
// full list of unread lines goes only into the saved report.
func (d *delegation) readCounts(res object, all bool) {
	if d.ReadAll {
		res["read_all"] = true
		res["windows_read"], res["windows_total"] = d.ReadDone, d.ReadTotal
	}
	if n := len(d.ReadPartial); n > 0 {
		rows := d.ReadPartial
		if !all && n > maxPartialRows {
			rows = rows[:maxPartialRows]
		}
		res["partially_read"], res["partially_read_count"] = rows, n
	}
	if d.ReadError != "" {
		res["round_error"] = d.ReadError
	}
	if d.ReadUnverified {
		res["answer_verified"] = false
	}
	for name, n := range map[string]int{"withheld_lines": d.ReadWithheld, "evidence_dropped": d.ReadDropped, "items_omitted": d.ReadOmitted, "evidence_omitted": d.ReadUncited} {
		if n > 0 {
			res[name] = n
		}
	}
}

// compactRead keeps only the counts of skipped files in a compact reply. The
// names stay in neon_read_report with save=true.
func (d *delegation) compactRead(res object) {
	groups, ok := res["skipped_by_reason"].(object)
	if d.Mode != "explore" || !ok {
		return
	}
	counts := object{}
	for reason, v := range groups {
		if group, ok := v.(object); ok {
			counts[reason] = group["count"]
		}
	}
	res["skipped_by_reason"] = counts
	delete(res, "skipped_files")
}

const schemaHelp = "JSON Schema subset: one type or [type,\"null\"], properties, required, additionalProperties boolean, items, enum, bounds for numbers, lengths and items. title, description, format and $schema are ignored. Max 4096 bytes, 5 levels. One retry within budget, then the last answer comes back with schema_valid=false."

func extendReadTools(tools []object, props map[string]object) []object {
	props["neon_consult"]["output_schema"] = object{"type": "object", "description": schemaHelp}
	props["neon_explore"]["output_schema"] = object{"type": "object", "description": "As in neon_consult, applied to answer. A top-level array, or an object whose only required field is an array, is collected over several rounds and de-duplicated. Its other fields are kept only when all rounds agree."}
	props["neon_revise"]["output_schema"] = object{"type": "object", "description": "As in neon_consult."}
	props["neon_consult"]["files"] = object{"type": "array", "maxItems": maxConsultFiles, "items": object{"type": "string"}, "description": "Text, log, code, PDF or DOCX files of the project, or absolute paths in approved input folders. First 128 KiB of text each, use neon_explore with read_all for longer ones. Requires allow_upload. Files with secrets are refused with line numbers."}
	props["neon_explore"]["paths"] = object{"type": "array", "maxItems": 32, "items": object{"type": "string"}, "description": "Relative files, folders or globs, or absolute files in approved input folders. Only absolute files means no project scan."}
	props["neon_explore"]["read_all"] = object{"type": "boolean", "description": "Read every selected file to its end instead of searching, up to 1 MiB per call plus one merge call. For summaries, long logs and complete lists. Check windows_read, windows_total and partially_read."}
	return tools
}
