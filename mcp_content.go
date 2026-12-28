package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Use value-bearing patterns for requests and model output. The more
// conservative hasSecret policy still governs saved memory and templates.
// Named alternatives let us report a rule without quoting any matched text.
var secretContent = regexp.MustCompile(
	`(?i)(?P<pem_block>-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----)` +
		`|(?P<provider_key>\b(?:sk-|gh[pousr]_|github_pat_|AIza|glpat-|xox[baprs]-)[a-z0-9_-]{16,})` +
		`|(?P<bearer>\bbearer[ \t]+[a-z0-9._~+/=-]{8,})` +
		`|(?P<url_credentials>[a-z][a-z0-9+.-]*://[^\s/:@?#]+:[^\s/@?#]+@)` +
		`|(?P<jwt>\beyJ[a-z0-9_-]{6,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]{8,})` +
		`|(?P<credential_assignment>(?:(?:^|[^\pL\pN])(?:api[ _-]?key|password|passwd|parola|ş[iİı]fre|anahtar|(?:client[ _-]?)?secret|(?:(?:access|auth|refresh|id)[ _-]?)?token|(?:private|access|secret)[ _-]?key)|[?&]key)["']?\s*[:=]\s*["']?[^\s"',;}\]]+)`)

// Embedded JSON (media findings, image evidence and checkpoint responses)
// may escape quotes and query separators in credential assignments.
var contentEscapes = strings.NewReplacer(`\"`, `"`, `\u0026`, "&", `\u003d`, "=", `\u003a`, ":", `\/`, "/")

func credentialRule(text string) string {
	if strings.Contains(text, `\`) {
		text = contentEscapes.Replace(text)
	}
	hit := secretContent.FindStringSubmatchIndex(text)
	for i := 2; i < len(hit); i += 2 {
		if hit[i] >= 0 {
			return secretContent.SubexpNames()[i/2]
		}
	}
	return ""
}

func checkMCPContent(label, text string) error {
	if rule := credentialRule(text); rule != "" {
		return fmt.Errorf("%s reddedildi: gizli değer algılandı [%s]", label, rule)
	}
	return nil
}

const maxMCPReport = 2 << 20

func checkMCPReport(report, summary string) error {
	if len(report) > maxMCPReport {
		return errors.New("rapor 2 MiB sınırını aşıyor [report_size]")
	}
	if err := checkMCPContent("rapor", report); err != nil {
		return err
	}
	return checkMCPContent("özet", summary)
}
