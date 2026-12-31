package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/ledongthuc/pdf"
	"golang.org/x/sys/windows"
)

const docLimit = 16 << 20

var errUnreadable = errors.New("belgede okunabilir metin yok, belge bozuk veya boyut sınırı aşıldı")

func paged(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".pdf" || ext == ".docx"
}

// The PDF parser receives only bytes on stdin. No paths, network, embedded
// actions, external conversion programs or access to MCP's stdout.
func pdfTextWorker() int {
	debug.SetMemoryLimit(192 << 20)
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return 2
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	limits.ProcessMemoryLimit = 384 << 20
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		return 2
	}
	if windows.AssignProcessToJobObject(job, windows.CurrentProcess()) != nil {
		return 2
	}
	raw, e := io.ReadAll(io.LimitReader(os.Stdin, docLimit+1))
	if e != nil || len(raw) > docLimit {
		return 2
	}
	reader, e := pdf.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		return 2
	}
	n := reader.NumPage()
	if n < 1 || n > 1000 {
		return 2
	}
	for i := 1; i <= n; i++ {
		text, e := reader.Page(i).GetPlainText(nil)
		if e != nil {
			return 2
		}
		if i != 1 {
			fmt.Fprint(os.Stdout, "\n\f\n")
		}
		if _, e = fmt.Fprint(os.Stdout, strings.ReplaceAll(strings.TrimSpace(text), "\f", " ")); e != nil {
			return 2
		}
	}
	return 0
}
func readPDF(data []byte) ([]byte, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	ctx, stop := context.WithTimeout(lifetime, 15*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, exe, "_pdf_text")
	cmd.Stdin = bytes.NewReader(data)
	hideConsole(cmd)
	out := gitBuffer{limit: docLimit}
	cmd.Stdout = &out
	if cmd.Run() != nil || out.overflow {
		return nil, errUnreadable
	}
	return out.data.Bytes(), nil
}
func readDOCX(data []byte) ([]byte, error) {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > 5000 {
		return nil, errUnreadable
	}
	var body *zip.File
	for _, f := range z.File {
		if f.Name == "word/document.xml" {
			if body != nil || f.UncompressedSize64 > docLimit {
				return nil, errUnreadable
			}
			body = f
		}
	}
	if body == nil {
		return nil, errUnreadable
	}
	stream, e := body.Open()
	if e != nil {
		return nil, errUnreadable
	}
	defer stream.Close()
	dec := xml.NewDecoder(io.LimitReader(stream, docLimit+1))
	var b bytes.Buffer
	text := false
	pageBreak := false
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil || b.Len() > docLimit {
			return nil, errUnreadable
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, errUnreadable
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				text = true
			case "tab":
				b.WriteByte('\t')
			case "br":
				page := false
				for _, attr := range t.Attr {
					if attr.Name.Local == "type" && attr.Value == "page" {
						page = true
					}
				}
				if page {
					pageBreak = true
				} else {
					b.WriteByte('\n')
				}
			case "lastRenderedPageBreak", "pageBreakBefore":
				pageBreak = true
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				text = false
			}
			if t.Name.Local == "p" {
				b.WriteByte('\n')
			}
		case xml.CharData:
			if text {
				if pageBreak {
					b.WriteString("\n\f\n")
					pageBreak = false
				}
				b.Write(t)
			}
		}
	}
	return b.Bytes(), nil
}
func pageText(name string, data []byte) ([]byte, error) {
	var e error
	if strings.EqualFold(filepath.Ext(name), ".pdf") {
		data, e = readPDF(data)
	} else {
		data, e = readDOCX(data)
	}
	if e != nil || len(data) > docLimit || len(bytes.TrimSpace(data)) == 0 || !utf8.Valid(data) {
		return nil, errUnreadable
	}
	if err := checkDocument(name, string(data)); err != nil {
		return nil, fmt.Errorf("belge metni reddedildi: %w", err)
	}
	return data, nil
}
func hasPagedInput(d *delegation) bool {
	var rows []consultInput
	if d.Mode != "consult" || json.Unmarshal([]byte(d.Source), &rows) != nil {
		return false
	}
	for _, r := range rows {
		if paged(r.Name) {
			return true
		}
	}
	return false
}

// pageRows gives the first window of every document. sourceText repeats the
// checks, because a document can change after the request.
func pageRows(roots []string, source string) ([]excerpt, error) {
	var saved []consultInput
	if json.Unmarshal([]byte(source), &saved) != nil || len(saved) == 0 || len(saved) > maxConsultFiles {
		return nil, errUnreadable
	}
	var rows []excerpt
	for i, r := range saved {
		data, e := sourceDocument(roots, r.Name, r.Path)
		if e != nil {
			return nil, fmt.Errorf("belge %d kullanılamıyor: %w", i+1, e)
		}
		if documentDigest(data) != r.Digest {
			return nil, fmt.Errorf("belge %d istekten sonra değişti, yeni istek gönderin: %s", i+1, r.Name)
		}
		src := splitSource(data)
		last := src.fill(1, len(src.text))
		rows = append(rows, excerpt{Name: r.Name, Path: r.Path, Digest: r.Digest, First: 1, Last: last, Truncated: last < len(src.text), doc: i + 1})
	}
	return rows, nil
}
