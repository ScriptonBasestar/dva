package tracker

import (
	"encoding/base64"
	"strings"
	"testing"
)

// One leading byte shifts the base64 text of the secret. With masking off, only the check before
// sending can find it.
func TestShiftedBase64SecretWithholdsOnlyTheLog(t *testing.T) {
	renderer := testRenderer(Options{IncludeMessage: true, LogLines: 50})
	renderer.redactor.skipMasking = true
	encoded := base64.StdEncoding.EncodeToString([]byte("x" + testSecret))
	problem := ciProblem()
	problem.Log = "KEEP-OUT one\nvalue " + encoded + "\nKEEP-OUT two"

	item := renderer.Render(problem)

	if strings.Contains(item.Body, encoded) || strings.Contains(item.Body, "KEEP-OUT") {
		t.Errorf("the log was sent:\n%s", item.Body)
	}
	if strings.Count(item.Body, Withheld) != 1 {
		t.Errorf("body:\n%s", item.Body)
	}
	if !strings.Contains(item.Title, "unit-test") || !strings.Contains(item.Body, problem.Message) || !strings.Contains(item.Body, problem.RunID) {
		t.Errorf("another field is missing: title = %q, body:\n%s", item.Title, item.Body)
	}
}
