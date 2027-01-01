package tracker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// corpusPaths spells Paths the way the corpus files do.
type corpusPaths struct {
	Root       []string `json:"root"`
	GoModCache []string `json:"go_mod_cache"`
	GoPath     []string `json:"go_path"`
	Temp       []string `json:"temp"`
	Home       []string `json:"home"`
}

// corpusCase is one file of testdata/redaction. Its expected text is written by hand.
type corpusCase struct {
	Why     string      `json:"why"`
	Secrets []string    `json:"secrets"`
	Paths   corpusPaths `json:"paths"`
	Input   string      `json:"input"`

	// LogLines renders the input as a run log instead of a message.
	LogLines int `json:"log_lines"`
	// SkipMasking and SkipEncodedPaths leave the remaining-secret check alone.
	SkipMasking      bool `json:"skip_masking"`
	SkipEncodedPaths bool `json:"skip_encoded_paths"`

	Want      string `json:"want"`
	Withheld  bool   `json:"withheld"`
	Truncated bool   `json:"truncated"`
	Warned    bool   `json:"warned"`
}

func TestRedactionCorpus(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "redaction", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus files: %v", err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var c corpusCase
			if err := json.Unmarshal(data, &c); err != nil {
				t.Fatal(err)
			}
			redactor := NewRedactor(c.Secrets, Paths(c.Paths), false)
			redactor.skipMasking = c.SkipMasking
			redactor.skipEncodedPaths = c.SkipEncodedPaths

			got := redactor.MessageExcerpt(c.Input)
			if c.LogLines > 0 {
				got = redactor.LogExcerpt(c.Input, c.LogLines)
			}
			want := Excerpt{Text: c.Want, Truncated: c.Truncated}
			if c.Withheld {
				want = Excerpt{Text: Withheld, Withheld: true}
			}
			if got != want {
				t.Fatalf("%s\n got %+v\nwant %+v", c.Why, got, want)
			}
			if warned := slices.Contains(redactor.Warnings(), ShortSecretWarning); warned != c.Warned {
				t.Errorf("short secret warning = %v, want %v", warned, c.Warned)
			}
			if c.Withheld {
				return
			}
			if !newLeakCheck(c.Secrets, Paths(c.Paths)).passes(got.Text) {
				t.Error("the expected text itself fails the remaining-secret check")
			}
		})
	}
}

// The cut must not leave a recognisable part of a secret behind.
func TestCutLeavesNoPartOfASecret(t *testing.T) {
	const secret = "SYNTHETIC-secret-that-spans-the-cut-0001"
	redactor := NewRedactor([]string{secret}, Paths{}, false)
	for lead := maxMessageBytes - len(secret) - 12; lead <= maxMessageBytes; lead++ {
		text := strings.Repeat("x", lead) + secret + " tail"
		got := redactor.MessageExcerpt(text)
		if len(got.Text) > maxMessageBytes {
			t.Fatalf("lead %d: %d bytes", lead, len(got.Text))
		}
		for i := 0; i+minSecretBytes <= len(secret); i++ {
			if strings.Contains(got.Text, secret[i:i+minSecretBytes]) {
				t.Fatalf("lead %d: %q is in the excerpt", lead, secret[i:i+minSecretBytes])
			}
		}
	}
}

func TestExcerptWithheldWhenTheCheckCannotFinish(t *testing.T) {
	redactor := NewRedactor([]string{"SYNTHETIC-unrelated"}, Paths{}, false)
	if got := redactor.MessageExcerpt("harmless"); got.Text != "harmless" {
		t.Fatalf("got %+v", got)
	}
	redactor.check.budget = 1
	if got := redactor.MessageExcerpt("harmless"); !got.Withheld || got.Text != Withheld {
		t.Fatalf("got %+v", got)
	}
}

func TestExcerptWithheldWhenSecretsAreIncomplete(t *testing.T) {
	redactor := NewRedactor(nil, Paths{}, true)
	for _, got := range []Excerpt{redactor.MessageExcerpt("harmless"), redactor.LogExcerpt("harmless", 5)} {
		if !got.Withheld || got.Text != Withheld {
			t.Errorf("got %+v", got)
		}
	}
}

func TestLogExcerptLimits(t *testing.T) {
	redactor := NewRedactor(nil, Paths{}, false)
	if got := redactor.LogExcerpt("one\ntwo", 0); got != (Excerpt{}) {
		t.Errorf("max_lines 0: got %+v", got)
	}
	if got := redactor.LogExcerpt("one\ntwo\nthree\n", 2); got != (Excerpt{Text: "two\nthree", Truncated: true}) {
		t.Errorf("two lines: got %+v", got)
	}
	got := redactor.LogExcerpt(strings.Repeat("line\n", 500), 500)
	if lines := strings.Count(got.Text, "\n") + 1; lines != maxLogLines || !got.Truncated {
		t.Errorf("line cap: %d lines, truncated %v", lines, got.Truncated)
	}
	got = redactor.LogExcerpt(strings.Repeat("é", maxLogBytes), 1)
	if len(got.Text) > maxLogBytes || strings.Trim(got.Text, "é") != "" || !got.Truncated {
		t.Errorf("size cap: %d bytes, truncated %v", len(got.Text), got.Truncated)
	}
}

func TestInvisibleCharactersDoNotHideASecret(t *testing.T) {
	const secret = "synthetic-known-secret"
	r := NewRedactor([]string{secret}, Paths{}, false)
	for _, mark := range []string{"\u200b", "\u00ad", "\ufeff", "\u202e"} {
		if got := r.MessageExcerpt("value synthetic-" + mark + "known-secret").Text; got != "value [redacted]" {
			t.Errorf("%+q: excerpt = %q", mark, got)
		}
	}
	// Masking does not decode, so the check has to find this one.
	if got := r.MessageExcerpt(`{"v":"synthetic-\u200bknown-secret"}`); !got.Withheld {
		t.Errorf("excerpt = %q", got.Text)
	}
	if got := r.LogExcerpt("one\u2028two\u2029three", 1).Text; got != "three" {
		t.Errorf("last line = %q", got)
	}
	hidden := NewRedactor([]string{"synthetic-\u200bknown-secret"}, Paths{}, false)
	if got := hidden.MessageExcerpt("value " + secret).Text; got != "value [redacted]" {
		t.Errorf("excerpt = %q", got)
	}
}
