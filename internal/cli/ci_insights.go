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

func receiptCounts(counts map[string]int) string {
	var entries []string
	for name, count := range counts {
		entries = append(entries, fmt.Sprintf("%s=%d", receiptText(name), count))
	}
	sort.Strings(entries)
	if len(entries) == 0 {
		return "none"
	}
	return strings.Join(entries, ", ")
}

func printHistoryTable(w io.Writer, s cirun.HistorySelection) error {
	t := newReceiptTable(w)
	t.println("STARTED\tSTATUS\tUNVERIFIED\tDURATION\tFINISHED\tRUN")
	for _, r := range s.Runs {
		d := "-"
		if !r.FinishedAt.IsZero() {
			d = r.Duration.Round(time.Millisecond).String()
		}
		finished := 0
		for _, step := range r.Steps {
			if !step.FinishedAt.IsZero() && !step.StartedAt.IsZero() {
				finished++
			}
		}
		t.printf("%s\t%s\t%d\t%s\t%d/%d\t%.12s\n", r.StartedAt.Local().Format("2006-01-02 15:04:05"), receiptText(r.Status), r.Verification().UnverifiedSteps, d, finished, len(r.Steps), r.ID)
	}
	t.printf("%d selected", len(s.Runs))
	if len(s.Excluded) > 0 {
		t.printf(" · read exclusions %s", receiptCounts(s.Excluded))
	}
	t.println()
	return t.Flush()
}

func printVerification(t *receiptTable, v cirun.VerificationCounts) {
	if v.UnverifiedRuns > 0 {
		t.printf("Recorded unverified steps %d across %d runs · other failed or timed-out steps %d\n", v.UnverifiedSteps, v.UnverifiedRuns, v.OtherFailedSteps)
	}
}

func printHistorySummary(w io.Writer, s cirun.HistorySummary) error {
	t := newReceiptTable(w)
	t.printf("%d selected · %s · read exclusions %v\n", s.SelectionCount, receiptCounts(s.StatusCounts), receiptCounts(s.ReadExclusions))
	printVerification(t, s.Verification)
	t.println("RUN\tSTEP\tRECORDED\tREUSE")
	for _, r := range s.CurrentLongestSteps {
		for _, step := range r.Steps {
			t.printf("%.12s\t%s\t%s\t%s\n", r.RunID, receiptText(step.Name), timingText(step.Duration), receiptText(step.ReuseDisposition))
		}
	}
	return t.Flush()
}

func printTimingStats(w io.Writer, s cirun.TimingStats) error {
	t := newReceiptTable(w)
	t.printf("%d selected · %s · excluded %v · read exclusions %v\n", s.Selected, receiptCounts(s.Status), receiptCounts(s.Excluded), receiptCounts(s.ReadExclusions))
	printVerification(t, s.Verification)
	if s.ProfileUnassigned > 0 {
		t.printf("%d matching profile receipts on this machine lack a repository ID (outside selection). Use --root with the recorded path.\n", s.ProfileUnassigned)
	}
	t.printf("Admission across selected runs · missing %d · IDs and policies shortened (full values in --json)\n", s.MissingAdmission)
	if len(s.Admission) > 0 {
		t.println("CLASS\tPRIORITY\tPOLICY\tOUTCOME\tRUNS\tDEVICE N\tMAX DEVICE\tRUN\tRESOURCE N\tMAX RESOURCE\tRUN")
		for _, a := range s.Admission {
			t.printf("%s\t%s\t%.12s\t%s\t%d\t%d\t%s\t%.12s\t%d\t%s\t%.12s\n",
				receiptText(a.Class), receiptText(a.Priority), receiptText(a.Policy), receiptText(a.Outcome), a.Attempts,
				a.Device.Count, timingText(a.Device.Max), receiptText(a.Device.RunID),
				a.Resource.Count, timingText(a.Resource.Max), receiptText(a.Resource.RunID))
		}
	}
	if s.Goal != nil {
		t.printf("Elapsed goal %s · %d of %d observed successful runs exceeded\n", s.Goal.Target, s.Goal.Exceeded, s.Goal.Samples)
	}
	t.printf("Native stage observations · excluded runs %v · cumulative time can overlap\n", receiptCounts(s.Native.Excluded))
	if len(s.Native.Ranking) > 0 {
		t.println("PARENT\tSTAGE\tRUNS\tCALLS\tCUMULATIVE\tMAX\tPEAK RUN")
		for _, c := range s.Native.Ranking {
			t.printf("%s\t%s\t%d\t%d\t%s\t%s\t%.12s\n", receiptText(c.Parent), receiptText(c.Name), c.Runs, c.Count, c.Total, c.Max, receiptText(c.PeakRun))
		}
	}
	t.println("Observed timings only · minimum samples P50=3 P95=20")
	for _, g := range s.Groups {
		t.printf("Group %.12s · latest %.12s · cache %s\n", g.Key, g.LatestRunID, receiptText(g.Cache))
		t.println("STEP\tN\tP50\tP95\tMEDIAN Δ (3 vs 3)")
		row := func(name string, d cirun.TimingDistribution) {
			t.printf("%s\t%d\t%s\t%s\t%s\n", receiptText(name), d.Count, timingText(d.P50), timingText(d.P95), timingText(d.RecentMedianChange))
		}
		row("[elapsed]", g.Total)
		row("[admission wait]", g.Wait)
		row("[execution]", g.Execution)
		for _, mix := range g.StageMixes {
			row(fmt.Sprintf("[observed mix %.12s · %d distinct stages]", receiptText(mix.LatestRunID), len(mix.Stages)), mix.Elapsed)
		}
		names := make([]string, 0, len(g.Steps))
		for n := range g.Steps {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			row(n, g.Steps[n])
		}
		if len(g.Resources) > 0 {
			t.println("Observed step process resources · worker budget in --json · minimum samples P50=3 P95=20")
			t.println("STEP\tWORKERS\tCPU N\tCPU P50\tCPU P95\tRSS N\tRSS P50 BYTES\tRSS P95 BYTES\tEXCLUDED")
			for _, resource := range g.Resources {
				bytes := func(v *int64) string {
					if v == nil {
						return "—"
					}
					return fmt.Sprint(*v)
				}
				t.printf("%s\t%.12s\t%d\t%s\t%s\t%d\t%s\t%s\t%v\n", receiptText(resource.Step), resource.WorkerKey,
					resource.CPU.Count, timingText(resource.CPU.P50), timingText(resource.CPU.P95), resource.RSS.Count,
					bytes(resource.RSS.P50), bytes(resource.RSS.P95), resource.Excluded)
			}
		}
	}
	return t.Flush()
}

type ciDetail struct {
	ID               string                        `json:"id"`
	Profile          string                        `json:"profile"`
	Status           string                        `json:"status"`
	Contract         string                        `json:"contract,omitempty"`
	ContractRevision string                        `json:"contract_revision,omitempty"`
	Entrypoint       string                        `json:"entrypoint,omitempty"`
	Scope            string                        `json:"scope,omitempty"`
	Satisfied        *bool                         `json:"satisfied,omitempty"`
	Duration         *string                       `json:"duration"`
	Admission        *cirun.AdmissionObservation   `json:"admission"`
	Native           *cirun.NativeStageObservation `json:"native_stages"`
	Steps            []cirun.HistoryStep           `json:"steps"`
	Path             *cirun.PathTiming             `json:"dependency_path"`
	reuse            map[string]*cirun.ReuseReport
}

func describeRun(r cirun.Report) ciDetail {
	h := cirun.AnalyzeHistory([]cirun.Report{r}, r.Root, r.Profile).Runs[0]
	reuse := make(map[string]*cirun.ReuseReport)
	for _, step := range r.Steps {
		if step.Reuse != nil {
			reuse[step.Name] = step.Reuse
		}
	}
	return ciDetail{
		ID: r.ID, Profile: r.Profile, Status: r.Status,
		Contract: r.Contract, ContractRevision: r.ContractRevision,
		Entrypoint: r.Entrypoint, Scope: r.Scope, Satisfied: r.Satisfied,
		Duration: h.Duration, Admission: r.Admission, Native: r.NativeStages,
		Steps: h.Steps, Path: cirun.DependencyPath(r), reuse: reuse,
	}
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
			t := newReceiptTable(cmd.OutOrStdout())
			t.printf("%.12s (%s, %s) → %.12s (%s, %s)\n", runs[0].ID, receiptText(runs[0].Status), timingText(runs[0].Duration), runs[1].ID, receiptText(runs[1].Status), timingText(runs[1].Duration))
			t.println("Recorded only · includes reused results where present")
			t.println("STEP\tBEFORE\tAFTER\tCHANGE\tREUSE KEY\tDVA ENGINE\tAFTER REUSE")
			for _, v := range delta {
				t.printf("%s\t%s\t%s\t%s\t%s\t%s\t%s\n", receiptText(v.Name), timingText(v.Before), timingText(v.After), timingText(v.Delta), v.ReuseKey, v.Engine, v.AfterReuse)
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
	Name       string  `json:"name"`
	Before     *string `json:"before"`
	After      *string `json:"after"`
	Delta      *string `json:"delta"`
	ReuseKey   string  `json:"reuse_key_comparison,omitempty"`
	Engine     string  `json:"dva_engine_comparison,omitempty"`
	AfterReuse string  `json:"after_reuse,omitempty"`
}

func compareDigest(a, b string) string {
	if !validSHA256(a) || !validSHA256(b) {
		return "unknown"
	}
	if a == b {
		return "same"
	}
	return "changed"
}

// Only render known outcomes. Older receipts and bypassed checks may lack
// either digest. A matching key alone does not establish a cache hit.
func (v *stepChange) compareReuse(before, after *cirun.ReuseReport) {
	if before == nil && after == nil {
		return
	}
	v.ReuseKey, v.Engine, v.AfterReuse = "unknown", "unknown", "unknown"
	if after == nil {
		return
	}
	if before != nil {
		v.ReuseKey = compareDigest(before.Key, after.Key)
		v.Engine = compareDigest(before.EngineSHA256, after.EngineSHA256)
	}
	switch after.Disposition {
	case "reused", "bypassed":
		v.AfterReuse = after.Disposition
	case "executed":
		v.AfterReuse = "executed"
		switch after.Reason {
		case "miss", "expired cache", "malformed cache", "unreadable cache", "future cache timestamp", "output mismatch":
			v.AfterReuse += ": " + after.Reason
		}
	}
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
		v.compareReuse(a.reuse[v.Name], b.reuse[v.Name])
		result = append(result, v)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func printDetail(w io.Writer, r ciDetail) error {
	t := newReceiptTable(w)
	t.printf("%s · %s · %s · %s\n", r.ID, receiptText(r.Profile), receiptText(r.Status), timingText(r.Duration))
	if a := r.Admission; a != nil {
		t.printf("Admission wait %s · device wait %s · execution %s\n", timingText(a.WaitDuration), timingText(a.DeviceWaitDuration), timingText(a.ExecutionDuration))
	}
	if r.Path != nil {
		t.printf("Dependency path %s · %s\n", r.Path.Duration, receiptText(strings.Join(r.Path.Steps, " → ")))
	}
	t.println("STEP\tSTATUS\tRECORDED\tREUSE")
	for _, s := range r.Steps {
		status := receiptText(s.Status)
		if s.UnverifiedExitCode != 0 {
			status += fmt.Sprintf(" (unverified exit %d)", s.UnverifiedExitCode)
		}
		t.printf("%s\t%s\t%s\t%s\n", receiptText(s.Name), status, timingText(s.Duration), receiptText(s.ReuseDisposition))
	}
	if r.Native != nil {
		t.println("PARENT\tNATIVE STAGE\tRECORDED")
		for _, n := range r.Native.Stages {
			t.printf("%s\t%s\t%s\n", receiptText(n.ParentStep), receiptText(n.StageName), timingText(n.DurationText))
		}
	}
	return t.Flush()
}

type receiptTable struct {
	writer *tabwriter.Writer
	err    error
}

func newReceiptTable(w io.Writer) *receiptTable {
	return &receiptTable{writer: tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)}
}

func (t *receiptTable) printf(format string, args ...any) {
	if t.err == nil {
		_, t.err = fmt.Fprintf(t.writer, format, args...)
	}
}
func (t *receiptTable) println(args ...any) {
	if t.err == nil {
		_, t.err = fmt.Fprintln(t.writer, args...)
	}
}
func (t *receiptTable) Flush() error {
	if t.err != nil {
		return t.err
	}
	return t.writer.Flush()
}
