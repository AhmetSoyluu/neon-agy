package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

const defaultCalls = 8

// Tool arguments, stored job fields and reply fields for images, audio and video. Each kind of
// work keeps its own additions, so the shared MCP files stay short.
type mediaArgs struct {
	// Worked out by an image follow-up. No JSON name, so a caller cannot set it.
	prepared preparedMedia
}

type preparedMedia struct {
	mediaRecord
	source string
}

type mediaRecord struct {
	// Private labels for replies. They never enter a prompt or a report.
	InputNames []string     `json:",omitempty"`
	ImageParts []*imagePart `json:",omitempty"`
	// A plain question about pictures that were scored before.
	Unscored bool `json:",omitempty"`
	// New files are judged under the rubric of an earlier job.
	Revised       bool                 `json:",omitempty"`
	FirstQuestion string               `json:",omitempty"`
	Earlier       map[int]earlierImage `json:",omitempty"`
	// Paths of replaced pictures and their number now, 0 for none. The
	// question may still name them, and no file name may reach the prompt.
	Former     map[string]int `json:",omitempty"`
	EarlierCut bool           `json:",omitempty"`
	// Characters of verified notes that did not fit into the comparison.
	ComparisonCut int `json:",omitempty"`
}

// acceptMedia checks the new arguments of one request and fills the job record.
// The returned value becomes part of the request fingerprint. nil adds nothing.
func (a *App) acceptMedia(req *toolArgs, parent *delegation, job *mediaRecord) (any, error) {
	*job = req.prepared.mediaRecord
	if parent != nil && len(job.InputNames) == 0 {
		// A question about the same recordings.
		job.InputNames = parent.InputNames
	}
	if job.Unscored {
		return object{"unscored": true}, nil
	}
	return nil, nil
}

// mediaInputs checks the files or links of a new media job.
func (a *App) mediaInputs(req *toolArgs) (string, []recordInput, error) {
	roots := a.inputRoots()
	if req.Kind == "image" {
		source, err := mediaInput(roots, *req)
		if err != nil {
			return "", nil, err
		}
		spec, err := loadImages(source)
		if err == nil {
			err = a.enoughCalls(req, len(spec.groups()))
		}
		if err != nil {
			return "", nil, err
		}
		req.prepared.InputNames = labelsOf(roots, spec.Files)
		return source, nil, nil
	}
	records, err := recordInputs(roots, *req)
	if err != nil {
		return "", nil, err
	}
	for _, r := range records {
		name := r.Source
		if !strings.HasPrefix(name, "https://") {
			if _, label, e := localInput(roots, name); e == nil {
				name = label
			}
		}
		req.prepared.InputNames = append(req.prepared.InputNames, name)
	}
	return records[0].Source, records, nil
}

// An unfinished job that kept its report is partial, never a success.
func (d *delegation) mediaFields(res object, t *taskItem) {
	if d.Mode != "media" {
		return
	}
	if d.Kind == "image" {
		d.imageFields(res, t)
	} else {
		d.recordingFields(res)
	}
	if d.Report != "" {
		res["result_state"] = "complete"
		if t.Phase != "tamamlandı" {
			res["result_state"] = "partial"
		}
	}
}

// mediaDetail answers what a finished job was about. Only task_detail shows it.
func (d *delegation) mediaDetail(res object, t *taskItem) {
	if d == nil || d.Mode != "media" {
		return
	}
	res["question"] = emailRE.ReplaceAllString(t.Task, "[email]")
	if d.Kind == "image" {
		spec, err := loadImages(d.Source)
		if err != nil {
			return
		}
		in := object{"files": d.inputNames(spec)}
		if spec.ReferenceIndex > 0 {
			in["reference_index"] = spec.ReferenceIndex
		}
		if len(spec.Criteria) > 0 {
			in["criteria"] = spec.Criteria
		}
		res["inputs"] = in
		return
	}
	names := d.InputNames
	if len(names) == 0 {
		// Jobs of older versions.
		names = []string{localBase(d.Source)}
		if len(d.Records) > 0 {
			names = nil
			for _, r := range d.Records {
				names = append(names, localBase(r.Source))
			}
		}
	}
	res["inputs"] = object{"kind": d.Kind, "sources": names, "start_seconds": d.Start, "duration_seconds": d.Duration}
}

// What the model gets is a small copy of the recording. The numbers match the
// settings of kulak_goz.py, a test compares them.
const (
	sliceHeight    = 360
	modelFPS       = 1
	sliceAudioRate = 48000
)

func (d *delegation) recordingFields(res object) {
	if d.Report == "" {
		return
	}
	sampling, limits := object{}, []string{}
	sound, channels := true, 1
	if d.Kind == "video" {
		channels = 2
		sampling["height"], sampling["model_fps"] = sliceHeight, modelFPS
		limits = append(limits, "smoothness", "small_text")
		if silent, total := silentSources(d.Report); total > 0 {
			sound = len(silent) < total
			res["audio"] = sound
			if len(silent) > 0 && total > 1 {
				res["silent_sources"] = silent
			}
		}
	}
	if sound {
		sampling["audio_hz"], sampling["audio_channels"] = sliceAudioRate, channels
		limits = append(limits, "loudness", "short_effects", "cut_clicks")
	}
	res["sampling"], res["not_reliable"] = sampling, limits
	if d.ComparisonCut > 0 {
		res["comparison_input_truncated"] = true
		res["comparison_input_cut_chars"] = d.ComparisonCut
	}
}

func silentSources(report string) (silent []int, total int) {
	var doc struct {
		mediaReport
		Sources []struct {
			Report mediaReport `json:"report"`
		} `json:"sources"`
	}
	if json.Unmarshal([]byte(report), &doc) != nil {
		return nil, 0
	}
	list := []mediaReport{doc.mediaReport}
	if len(doc.Sources) > 0 {
		list = nil
		for _, s := range doc.Sources {
			list = append(list, s.Report)
		}
	}
	for i, r := range list {
		for _, c := range r.Chunks {
			if c.Proof.Silent {
				silent = append(silent, i+1)
				break
			}
		}
	}
	return silent, len(list)
}

func extendMediaTools(tools []object, props map[string]object) []object {
	set := func(tool, field, key string, value any) { props[tool][field].(object)[key] = value }
	files := fmt.Sprintf("Local PNG, JPEG or WebP files in the project or an approved input folder, up to %d. More than %d are judged in groups, one model call per group, and max_calls must cover every group. With reference_index each group also gets the reference.", maxImageFiles, maxTurnImages)
	for _, name := range []string{"neon_image", "neon_media"} {
		set(name, "reference_index", "maximum", maxImageFiles)
	}
	set("neon_image", "files", "description", files)
	set("neon_media", "source", "description", "File in the project or an approved input folder (absolute, or relative to the project), or public https://www.youtube.com/watch?v=... or https://youtu.be/... URL")
	set("neon_media", "additional_sources", "description", fmt.Sprintf("Extra sources in input order. Up to 3 audio/video or %d image files. All local files require allow_upload.", maxImageFiles-1))
	set("neon_media", "kind", "description", "image inspects local PNG, JPEG or WebP files, audio listens only and needs a sound track, video looks and listens. A video without sound is judged by its picture and reported with audio=false.")
	revise := props["neon_revise"]
	revise["files"] = object{"type": "array", "minItems": 1, "maxItems": maxImageFiles, "uniqueItems": true, "items": object{"type": "string"}, "description": "Only after an image job: new versions of its pictures, all or only the changed ones. The same path, a name that goes on from the old one (a.png, a-fixed.png), or the same count and order tells which earlier picture is meant. no_earlier_score in the reply lists the rest. Criteria, scale, pass_score and the reference stay. The reply has a delta per image and criterion."}
	revise["criteria"] = object{"type": "array", "minItems": 1, "maxItems": 12, "uniqueItems": true, "items": object{"type": "string", "maxLength": 64}, "description": "Only after a scored image job without files: repeat the criteria to score the same pictures again. Without it a plain question is answered without new scores."}
	for _, spec := range tools {
		switch spec["name"] {
		case "neon_image":
			spec["description"] = fmt.Sprintf("Inspect, compare or score 1–%d local images in the supplied order. Only anonymous normalized images are sent to Google, with explicit user consent. The reply carries passed, score_max, pass_score and one short verdict per image. result_state=partial names the rows without a usable score. To judge fixed versions use neon_revise with files.", maxImageFiles) + waitHint
		case "neon_media":
			spec["description"] = spec["description"].(string) + fmt.Sprintf(" The model gets a %dp copy and sees %d frame per second. See sampling and not_reliable in the reply, and confirm fine detail with neon_frame.", sliceHeight, modelFPS)
		case "neon_revise":
			spec["description"] = "Correct a finished job. A coding job continues from its saved result: a branch, a patch_only patch, or the unverified draft of a failed job. It produces one new cumulative branch or patch and leaves the earlier result alone. Read neon_task_diff at the end. Also asks a follow-up via task on a completed consult, explore, image or media job with the same inputs. After an image job, files judges the fixed pictures under the same rubric. Renew allow_upload for local files." + waitHint
		}
	}
	return tools
}
