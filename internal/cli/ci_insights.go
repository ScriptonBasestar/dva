package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

func receiptText(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, s)
}

func timingText(v *string) string {
	if v == nil {
		return "-"
	}
	if d, e := time.ParseDuration(*v); e == nil {
		return d.Round(time.Millisecond).String()
	}
	return receiptText(*v)
}

func printHistoryTable(w io.Writer, s cirun.HistorySelection) error {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "STARTED\tSTATUS\tDURATION\tSTEPS\tRUN")
	for _, r := range s.Runs {
		d := "-"
		if !r.FinishedAt.IsZero() {
			d = r.Duration.Round(time.Millisecond).String()
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%d\t%.12s\n", r.StartedAt.Local().Format("2006-01-02 15:04:05"), receiptText(r.Status), d, len(r.Steps), r.ID)
	}
	fmt.Fprintf(t, "%d selected", len(s.Runs))
	if len(s.Excluded) > 0 {
		fmt.Fprintf(t, " · read exclusions %v", s.Excluded)
	}
	fmt.Fprintln(t)
	return t.Flush()
}

func printHistorySummary(w io.Writer, s cirun.HistorySummary) error {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(t, "%d selected · %s · read exclusions %v\n", s.SelectionCount, receiptText(fmt.Sprint(s.StatusCounts)), s.ReadExclusions)
	fmt.Fprintln(t, "RUN\tSTEP\tRECORDED\tREUSE")
	for _, r := range s.CurrentLongestSteps {
		for _, step := range r.Steps {
			fmt.Fprintf(t, "%.12s\t%s\t%s\t%s\n", r.RunID, receiptText(step.Name), timingText(step.Duration), receiptText(step.ReuseDisposition))
		}
	}
	return t.Flush()
}

func printTimingStats(w io.Writer, s cirun.TimingStats) error {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(t, "%d selected · %s · excluded %v · read exclusions %v\n", s.Selected, receiptText(fmt.Sprint(s.Status)), s.Excluded, s.ReadExclusions)
	fmt.Fprintln(t, "Observed timings only · minimum samples P50=3 P95=20")
	for _, g := range s.Groups {
		fmt.Fprintf(t, "Group %.12s · cache %s\n", g.Key, receiptText(g.Cache))
		fmt.Fprintln(t, "STEP\tN\tP50\tP95")
		row := func(name string, d cirun.TimingDistribution) {
			fmt.Fprintf(t, "%s\t%d\t%s\t%s\n", receiptText(name), d.Count, timingText(d.P50), timingText(d.P95))
		}
		row("[elapsed]", g.Total)
		names := make([]string, 0, len(g.Steps))
		for n := range g.Steps {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			row(n, g.Steps[n])
		}
	}
	return t.Flush()
}

type ciDetail struct {
	ID        string                        `json:"id"`
	Profile   string                        `json:"profile"`
	Status    string                        `json:"status"`
	Duration  *string                       `json:"duration"`
	Admission *cirun.AdmissionObservation   `json:"admission"`
	Native    *cirun.NativeStageObservation `json:"native_stages"`
	Steps     []cirun.HistoryStep           `json:"steps"`
	Path      *cirun.PathTiming             `json:"dependency_path"`
}

func describeRun(r cirun.Report) ciDetail {
	h := cirun.AnalyzeHistory([]cirun.Report{r}, r.Root, r.Profile).Runs[0]
	return ciDetail{r.ID, r.Profile, r.Status, h.Duration, r.Admission, r.NativeStages, h.Steps, cirun.DependencyPath(r)}
}

func ciDetailCommand(compare bool) *cobra.Command {
	cmd := &cobra.Command{Use: "show <run-id>", Short: "Inspect one local CI run", Long: "Read one local receipt by full ID or unique prefix (at least eight characters). Missing observations remain unknown. Dependency path excludes scheduler waits.", Args: cobra.ExactArgs(1)}
	if compare {
		cmd.Use = "compare <before-id> <after-id>"
		cmd.Short = "Compare two recorded CI runs"
		cmd.Long = "Align recorded step names across two local runs. Differences are observations, not evidence of a performance regression."
		cmd.Args = cobra.ExactArgs(2)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		var runs []ciDetail
		for _, id := range args {
			r, err := cirun.ReadRun(cmd.Context(), "", id)
			if err != nil {
				return err
			}
			runs = append(runs, describeRun(r))
		}
		table := !jsonOutput && isTerminal(os.Stdout)
		if compare {
			delta := compareSteps(runs[0], runs[1])
			if !table {
				return output.PrintJSON(struct {
					Before  ciDetail     `json:"before"`
					After   ciDetail     `json:"after"`
					Changes []stepChange `json:"changes"`
				}{runs[0], runs[1], delta})
			}
			t := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(t, "Recorded only · includes reused results where present")
			fmt.Fprintln(t, "STEP\tBEFORE\tAFTER\tCHANGE")
			for _, v := range delta {
				fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", receiptText(v.Name), timingText(v.Before), timingText(v.After), timingText(v.Delta))
			}
			return t.Flush()
		}
		if !table {
			return output.PrintJSON(runs[0])
		}
		return printDetail(cmd.OutOrStdout(), runs[0])
	}
	return cmd
}

type stepChange struct {
	Name   string  `json:"name"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	Delta  *string `json:"delta"`
}

func compareSteps(a, b ciDetail) []stepChange {
	rows := map[string]stepChange{}
	for _, s := range a.Steps {
		rows[s.Name] = stepChange{Name: s.Name, Before: s.Duration}
	}
	for _, s := range b.Steps {
		v := rows[s.Name]
		v.Name = s.Name
		v.After = s.Duration
		if v.Before != nil && v.After != nil {
			x, ex := time.ParseDuration(*v.Before)
			y, ey := time.ParseDuration(*v.After)
			if ex == nil && ey == nil {
				d := (y - x).String()
				v.Delta = &d
			}
		}
		rows[s.Name] = v
	}
	result := make([]stepChange, 0, len(rows))
	for _, v := range rows {
		result = append(result, v)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func printDetail(w io.Writer, r ciDetail) error {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(t, "%s · %s · %s · %s\n", r.ID, receiptText(r.Profile), receiptText(r.Status), timingText(r.Duration))
	if a := r.Admission; a != nil {
		fmt.Fprintf(t, "Admission wait %s · device wait %s · execution %s\n", timingText(a.WaitDuration), timingText(a.DeviceWaitDuration), timingText(a.ExecutionDuration))
	}
	if r.Path != nil {
		fmt.Fprintf(t, "Dependency path %s · %s\n", r.Path.Duration, receiptText(strings.Join(r.Path.Steps, " → ")))
	}
	fmt.Fprintln(t, "STEP\tSTATUS\tRECORDED\tREUSE")
	for _, s := range r.Steps {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", receiptText(s.Name), receiptText(s.Status), timingText(s.Duration), receiptText(s.ReuseDisposition))
	}
	if r.Native != nil {
		fmt.Fprintln(t, "PARENT\tNATIVE STAGE\tRECORDED")
		for _, n := range r.Native.Stages {
			fmt.Fprintf(t, "%s\t%s\t%s\n", receiptText(n.ParentStep), receiptText(n.StageName), timingText(n.DurationText))
		}
	}
	return t.Flush()
}
