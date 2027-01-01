package tracker

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// previewProblems is one problem per source, each with a secret in every free text it has.
func previewProblems() map[Source]Problem {
	ci := ciProblem()
	ci.Message = "cannot reach " + testSecret
	ci.Log = "project: forged\nkey " + testSecret
	at := time.Date(2026, 9, 1, 3, 4, 5, 0, time.UTC)
	return map[Source]Problem{
		SourceCI:       ci,
		SourceValidate: {Source: SourceValidate, Status: "error", Category: "semantic", Message: "bad value " + testSecret, OccurredAt: at},
		SourceDoctor:   {Source: SourceDoctor, Status: "failed", Check: "docker daemon", Message: "no socket " + testSecret, OccurredAt: at},
	}
}

func TestPreviewTitlesAndRequestKeys(t *testing.T) {
	titles := map[Source]string{
		SourceCI:       "[dva] acme-api ci full unit-test: failed",
		SourceValidate: "[dva] acme-api validate - semantic: error",
		SourceDoctor:   "[dva] acme-api doctor - docker daemon: failed",
	}
	keys := []string{
		"body", "fingerprint", "id", "idempotency_key", "label", "labels",
		"operation", "project_key", "protocol", "title",
	}
	for source, problem := range previewProblems() {
		t.Run(string(source), func(t *testing.T) {
			item := testRenderer(Options{}).Render(problem)
			if item.Title != titles[source] {
				t.Errorf("title = %q, want %q", item.Title, titles[source])
			}
			for _, operation := range []Operation{
				OperationCheck, OperationFind, OperationCreate, OperationComment, OperationReopen, OperationStatus,
			} {
				data, err := json.Marshal(item.Request(operation, "7"))
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]any
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, keys) {
					t.Errorf("%s: keys = %q, want %q", operation, got, keys)
				}
			}
		})
	}
}

// With the excerpts open, free text appears only inside a fence and only redacted.
func TestPreviewLinesAreAllowlistedWithOpenExcerpts(t *testing.T) {
	excerpts := map[Source][]string{
		SourceCI:       {"cannot reach [redacted]", "project: forged", "key [redacted]"},
		SourceValidate: {"bad value [redacted]"},
		SourceDoctor:   {"no socket [redacted]"},
	}
	for source, problem := range previewProblems() {
		t.Run(string(source), func(t *testing.T) {
			item := testRenderer(Options{IncludeMessage: true, LogLines: 10}).Render(problem)
			for name, text := range map[string]string{"body": item.Body, "comment": item.Comment} {
				var fenced []string
				inside := false
				for line := range strings.SplitSeq(text, "\n") {
					switch {
					case line == "```":
						inside = !inside
					case inside:
						fenced = append(fenced, line)
					case line != "" && line != "message:" && line != "run log tail (all steps):" && !fieldLine.MatchString(line):
						t.Errorf("%s: line is not allowed: %q", name, line)
					}
				}
				if inside {
					t.Errorf("%s: a fence is not closed:\n%s", name, text)
				}
				if !slices.Equal(fenced, excerpts[source]) {
					t.Errorf("%s: excerpts = %q, want %q", name, fenced, excerpts[source])
				}
			}
		})
	}
}

// Masking comes before normalisation, which would otherwise hide such secrets as <n> or <hex>.
func TestPreviewSignatureMasksDigitAndHexSecrets(t *testing.T) {
	redactor := NewRedactor([]string{"8402571936", "deadbeef00112233"}, Paths{}, false)
	got := redactor.signature("pin 8402571936 then deadbeef00112233 refused, try 12 of cafe0123")
	if want := "pin [redacted] then [redacted] refused, try <n> of <hex>"; got != want {
		t.Errorf("signature = %q, want %q", got, want)
	}
}

// This shows that the corpus case mask-x-oauth-basic depends on one variant alone.
func TestPreviewOAuthBasicNeedsTheTrimmedVariant(t *testing.T) {
	const secret = "SYNTHETIC-pw1"
	text := base64.StdEncoding.EncodeToString([]byte(secret + ":x-oauth-basic"))
	var found []string
	for _, variant := range encodedVariants(secret) {
		if len(variant) >= minSecretBytes && strings.Contains(text, variant) && !slices.Contains(found, variant) {
			found = append(found, variant)
		}
	}
	if want := []string{"U1lOVEhFVElDLXB3M"}; !slices.Equal(found, want) {
		t.Errorf("variants in %q = %q, want %q", text, found, want)
	}
}

func TestPreviewTwoMachinesRenderChecksTheSame(t *testing.T) {
	for name, problem := range map[string]Problem{
		"validate": {Source: SourceValidate, Status: "error", Category: "semantic"},
		"doctor":   {Source: SourceDoctor, Status: "failed", Check: "docker daemon"},
	} {
		t.Run(name, func(t *testing.T) {
			render := func(m machine, number, id string) Item {
				p := problem
				p.Message = m.failure(m.paths.Temp[len(m.paths.Temp)-1], number, id)
				return NewRenderer(Options{ProjectKey: "acme-api", IncludeMessage: true}, m.redactor()).Render(p)
			}
			hosts := machines()
			first, second := render(hosts[0], "3", "deadbeef01"), render(hosts[1], "3", "deadbeef01")
			if first.Title != second.Title || first.Body != second.Body || first.Comment != second.Comment ||
				first.Fingerprint != second.Fingerprint {
				t.Errorf("first:\n%s\nsecond:\n%s", first.Body, second.Body)
			}
			if !strings.Contains(first.Body, "<home>/.netrc with [redacted] failed after 3 tries") {
				t.Errorf("the message is not in the body:\n%s", first.Body)
			}
			if later := render(hosts[1], "117", "0123456789abcdef"); later.Fingerprint != first.Fingerprint {
				t.Errorf("fingerprints %s and %s differ by a count and an id", first.Fingerprint, later.Fingerprint)
			}
		})
	}
}
