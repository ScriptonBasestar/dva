package cirun

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// metricsRepositoryID keeps enough of the clone hash to tell clones of one name apart.
const metricsRepositoryID = 12

type metricLabel struct{ name, value string }

// metricSamples renders a finished run in the Prometheus text format, one sample per line.
// Each run is one point at its finish time, so a query counts runs with count_over_time. Run
// IDs, commits, branches, paths and error texts never become labels: they would start a new
// time series per run, and some of them can carry private text.
func metricSamples(r Report) []string {
	var samples []string
	add := func(name string, labels []metricLabel, d time.Duration, at time.Time) {
		if d <= 0 || at.IsZero() {
			return // Not measured, which is different from zero.
		}
		samples = append(samples, name+"{"+renderLabels(labels)+"} "+
			strconv.FormatFloat(d.Seconds(), 'f', -1, 64)+" "+strconv.FormatInt(at.UnixMilli(), 10))
	}
	run := runLabels(r)
	with := func(extra ...metricLabel) []metricLabel { return append(slices.Clip(run), extra...) }

	verdict := with(metricLabel{"status", r.Status})
	add("dva_ci_run_duration_seconds", verdict, r.Duration, r.FinishedAt)
	if a := r.Admission; a != nil {
		add("dva_ci_run_resource_wait_seconds", verdict, recordedDuration(a.WaitDuration), r.FinishedAt)
		add("dva_ci_run_execution_seconds", verdict, recordedDuration(a.ExecutionDuration), r.FinishedAt)
	}
	for _, s := range r.Steps {
		if s.Status == "skipped" {
			continue
		}
		// The label answers one question, whether this run did the work. A receipt also tells
		// why a reuse was bypassed, and that step did run.
		reuse := "executed"
		if s.Reuse != nil && s.Reuse.Disposition == "reused" {
			reuse = "reused"
		}
		add("dva_ci_step_duration_seconds",
			with(metricLabel{"step", s.Name}, metricLabel{"status", s.Status}, metricLabel{"reuse", reuse}),
			s.Duration, s.FinishedAt)
	}
	return samples
}

func runLabels(r Report) []metricLabel {
	labels := []metricLabel{{"profile", r.Profile}, {"subproject", r.Subproject}}
	if r.Provenance != nil {
		labels = append(labels, metricLabel{"trigger", r.Provenance.Trigger})
	}
	if o := r.Observability; o != nil {
		id := o.RepositoryLocalID
		if len(id) > metricsRepositoryID {
			id = id[:metricsRepositoryID]
		}
		labels = append(labels, metricLabel{"repository", o.RepositoryName}, metricLabel{"repository_id", id},
			metricLabel{"host", o.Host}, metricLabel{"os", o.OS}, metricLabel{"arch", o.Arch})
	}
	return labels
}

func recordedDuration(text *string) time.Duration {
	if text == nil {
		return 0
	}
	d, err := time.ParseDuration(*text)
	if err != nil {
		return 0
	}
	return d
}

var metricLabelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// renderLabels omits empty values, which Prometheus treats as an absent label.
func renderLabels(labels []metricLabel) string {
	var parts []string
	for _, l := range labels {
		if l.value != "" {
			parts = append(parts, l.name+`="`+metricLabelEscaper.Replace(strings.ToValidUTF8(l.value, "\uFFFD"))+`"`)
		}
	}
	return strings.Join(parts, ",")
}
