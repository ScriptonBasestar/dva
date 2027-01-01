package config

import (
	"strings"
	"testing"
	"time"
)

func TestTrackerCommandPlaceholderPositions(t *testing.T) {
	command := func() *TrackerCommandConfig {
		return &TrackerCommandConfig{
			Check: []string{"bridge", "check"}, Find: []string{"bridge", "{fingerprint}"}, Create: []string{"bridge", "create"},
			Comment: []string{"bridge", "{id}"}, Timeout: "20s",
		}
	}
	for name, test := range map[string]struct {
		change func(*TrackerCommandConfig)
		want   string
	}{
		"valid":             {func(*TrackerCommandConfig) {}, ""},
		"program from id":   {func(c *TrackerCommandConfig) { c.Comment = []string{"{id}"} }, "tracker.command.comment.0"},
		"program from key":  {func(c *TrackerCommandConfig) { c.Check = []string{"bin/{project_key}"} }, "tracker.command.check.0"},
		"id of no item":     {func(c *TrackerCommandConfig) { c.Find = []string{"bridge", "--id={id}"} }, "has no {id}"},
		"id of a new issue": {func(c *TrackerCommandConfig) { c.Create = []string{"bridge", "{id}"} }, "has no {id}"},
	} {
		t.Run(name, func(t *testing.T) {
			v := &trackerValidation{}
			block := command()
			test.change(block)
			v.command(block)
			got := joinErrors(v.errs)
			if test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Errorf("errors = %q, want %q", got, test.want)
			}
		})
	}
	block := &TrackerConfig{Provider: TrackerProviderCommand, Command: command()}
	if got := block.OperationTimeout(); got != 20*time.Second {
		t.Errorf("timeout = %s", got)
	}
	block.Command.Timeout = ""
	if got := block.OperationTimeout(); got != 0 {
		t.Errorf("timeout = %s, want 0", got)
	}
}
