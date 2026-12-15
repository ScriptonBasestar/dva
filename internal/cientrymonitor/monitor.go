// Package cientrymonitor produces one redacted MON-001 observation per checkout.
package cientrymonitor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

type finding struct {
	Source string    `json:"source"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	First  time.Time `json:"first_seen"`
	Last   time.Time `json:"last_seen"`
	Count  int       `json:"observations"`
	Issue  string    `json:"issue,omitempty"`
}
type guard struct {
	Observed      bool           `json:"observed"`
	From          time.Time      `json:"from"`
	To            time.Time      `json:"to"`
	Counts        map[string]int `json:"counts,omitempty"`
	WrapperCauses map[string]int `json:"wrapper_causes,omitempty"`
}
type report struct {
	Schema             string    `json:"schema"`
	Device             string    `json:"device"`
	Repository         string    `json:"repository"`
	Commit             string    `json:"commit,omitempty"`
	Branch             string    `json:"branch,omitempty"`
	At                 time.Time `json:"observed_at"`
	Observed           bool      `json:"observed"`
	Findings           []finding `json:"findings"`
	UnmatchedLinkCount int       `json:"unmatched_link_count,omitempty"`
	Guard              guard     `json:"guard"`
}

const schema = "MON-001/v1"

var token = regexp.MustCompile("^[a-zA-Z0-9_.:-]+$")
var sha = regexp.MustCompile("^([0-9a-f]{40}|[0-9a-f]{64})$")
var issueID = regexp.MustCompile("^(ISSUE|TASK)-[0-9]+$")

func key(source, name string) string { return source + "/" + name }

// Only accept named candidates, never prose, commands, targets or CLI errors.
func warnings(data []byte) (map[string]finding, bool) {
	var input struct {
		Valid    bool `json:"valid"`
		Warnings []struct {
			Category string                        `json:"category"`
			Fields   struct{ Source, Name string } `json:"fields"`
		} `json:"warnings"`
	}
	if json.Unmarshal(data, &input) != nil || !input.Valid || input.Warnings == nil {
		return nil, false
	}
	out := map[string]finding{}
	for _, w := range input.Warnings {
		if w.Category != "ci_entrypoint" {
			continue
		}
		s, n := w.Fields.Source, w.Fields.Name
		if !token.MatchString(s) || !token.MatchString(n) {
			return nil, false
		}
		out[key(s, n)] = finding{Source: s, Name: n}
	}
	return out, true
}

func reconcile(r *report, previous []finding, current map[string]finding, links map[string]string) error {
	byID := map[string]finding{}
	for _, f := range previous {
		id := key(f.Source, f.Name)
		if _, duplicate := byID[id]; duplicate || !token.MatchString(f.Source) || !token.MatchString(f.Name) ||
			(f.Issue != "" && !issueID.MatchString(f.Issue)) || f.Count < 1 || f.First.IsZero() || f.Last.Before(f.First) || f.Last.After(r.At) {
			return errors.New("invalid previous finding")
		}
		f.Status = "unobserved"
		if r.Observed {
			f.Status = "resolved-candidate"
		}
		byID[id] = f
	}
	if r.Observed {
		for id, f := range current {
			if old, ok := byID[id]; ok {
				f = old
				f.Status = "repeat"
			} else {
				f.First = r.At
				f.Status = "new"
			}
			f.Last = r.At
			f.Count++
			byID[id] = f
		}
	}
	// Count requests, not new findings. Never echo unobserved names from argv.
	for id := range links {
		if _, exists := byID[id]; !exists {
			r.UnmatchedLinkCount++
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		f := byID[id]
		if issue, ok := links[id]; ok {
			f.Issue = issue
		}
		r.Findings = append(r.Findings, f)
	}
	return nil
}

// Count only the two known local reason codes in the retained log window.
// A missing, empty or damaged log cannot establish a zero count.
func events(in io.Reader) guard {
	g := guard{
		Counts: map[string]int{"ci-entrypoint": 0, "wrapper-unknown": 0},
		WrapperCauses: map[string]int{
			"dynamic": 0, "missing": 0, "unsupported-make": 0, "limit": 0, "other": 0, "unclassified": 0,
		},
	}
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		var item struct {
			TS           time.Time       `json:"ts"`
			Reason       string          `json:"reason"`
			WrapperCause json.RawMessage `json:"wrapper_cause"`
		}
		if json.Unmarshal(scanner.Bytes(), &item) != nil || item.TS.IsZero() {
			return guard{}
		}
		if !g.Observed || item.TS.Before(g.From) {
			g.From = item.TS
		}
		if !g.Observed || item.TS.After(g.To) {
			g.To = item.TS
		}
		g.Observed = true
		if _, ok := g.Counts[item.Reason]; ok {
			g.Counts[item.Reason]++
		}
		if item.Reason == "wrapper-unknown" {
			// Never use an arbitrary log value as an output key. Older events
			// and malformed optional classifications still count exactly once.
			var cause string
			err := json.Unmarshal(item.WrapperCause, &cause)
			if _, known := g.WrapperCauses[cause]; err != nil || !known {
				cause = "unclassified"
			}
			g.WrapperCauses[cause]++
		}
	}
	if scanner.Err() != nil || !g.Observed {
		return guard{}
	}
	return g
}

func observe(ctx context.Context, dir, executable string, r *report) map[string]finding {
	run := func(name string, args ...string) []byte {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		// A parent project may set DVA_FILE. The observed checkout owns its
		// config discovery, not the process that launched the monitor.
		for _, value := range os.Environ() {
			if !strings.HasPrefix(value, "DVA_FILE=") {
				cmd.Env = append(cmd.Env, value)
			}
		}
		data, err := cmd.Output()
		if err != nil {
			return nil
		}
		return data
	}
	head := func() (string, string) {
		status := run("git", "status", "--porcelain", "--untracked-files=normal")
		if status == nil || len(status) > 0 {
			return "", ""
		}
		commit := strings.TrimSpace(string(run("git", "rev-parse", "HEAD")))
		branch := strings.TrimSpace(string(run("git", "rev-parse", "--abbrev-ref", "HEAD")))
		if branch == "" || len(branch) > 1024 {
			return "", ""
		}
		return commit, branch
	}
	before, branch := head()
	if !sha.MatchString(before) {
		return nil
	}
	data := run(executable, "config", "validate", "--json")
	after, afterBranch := head()
	if before != after || branch != afterBranch {
		return nil
	}
	r.Commit = before
	if branch != "HEAD" {
		r.Branch = branch
	}
	current, ok := warnings(data)
	r.Observed = ok
	return current
}

// Closure requires a previous resolution candidate and a second clean observation.
func closeFinding(r *report, prior []finding, id string) error {
	for _, old := range prior {
		if old.Status != "resolved-candidate" || key(old.Source, old.Name) != id {
			continue
		}
		for i, f := range r.Findings {
			if f.Status == "resolved-candidate" && key(f.Source, f.Name) == id {
				r.Findings = append(r.Findings[:i], r.Findings[i+1:]...)
				return nil
			}
		}
	}
	return errors.New("closure requires a previously reviewed candidate still absent from a valid observation")
}

// Run processes the same flags for the standalone tool and installed CLI.
// executable is the DVA executable used to validate the observed checkout.
func Run(args []string, input io.Reader, output, errorsOut io.Writer, executable string) error {
	flags := flag.NewFlagSet("monitor", flag.ContinueOnError)
	flags.SetOutput(errorsOut)
	closeID := flags.String("close", "", "owner-confirmed resolution of a previous source/name")
	dir := flags.String("checkout", "", "clean repository root")
	prior := flags.String("previous", "", "previous report from this checkout and device")
	log := flags.String("events", "", "local CE guard JSONL file")
	r := report{Schema: schema, At: time.Now().UTC(), Findings: []finding{}}
	flags.StringVar(&r.Repository, "repo", "", "stable repository ID")
	flags.StringVar(&r.Device, "device", "", "device ID")
	links := map[string]string{}
	flags.Func("link", "source/name=ISSUE-N or source/name=TASK-N", func(v string) error {
		id, issue, ok := strings.Cut(v, "=")
		source, name, hasName := strings.Cut(id, "/")
		if !ok || !hasName || !token.MatchString(source) || !token.MatchString(name) || !issueID.MatchString(issue) {
			return errors.New("invalid issue link")
		}
		if _, duplicate := links[id]; duplicate {
			return errors.New("duplicate issue link")
		}
		links[id] = issue
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if _, conflict := links[*closeID]; conflict {
		return errors.New("cannot link and close the same finding")
	}
	if *dir == "" || !token.MatchString(r.Device) || !token.MatchString(r.Repository) || flags.NArg() != 0 {
		return errors.New("expected -repo ID -device ID -checkout DIR")
	}
	var previous report
	if *prior != "" {
		reader := input
		var previousFile *os.File
		if *prior != "-" {
			file, err := os.Open(*prior)
			if err != nil {
				return errors.New("invalid or unrelated previous report")
			}
			previousFile = file
			reader = file
		}
		const maxPrevious = 4 << 20
		data, err := io.ReadAll(io.LimitReader(reader, maxPrevious+1))
		if previousFile != nil {
			if closeErr := previousFile.Close(); closeErr != nil {
				return errors.New("cannot close previous report")
			}
		}
		if len(data) > maxPrevious {
			return errors.New("previous report exceeds size limit")
		}
		if err != nil || json.Unmarshal(data, &previous) != nil || previous.Schema != schema || previous.Device != r.Device ||
			previous.Repository != r.Repository || previous.At.IsZero() || previous.At.After(r.At) || previous.Findings == nil {
			return errors.New("invalid or unrelated previous report")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	current := observe(ctx, *dir, executable, &r)
	priorFindings := previous.Findings
	if r.Observed && (r.Branch == "" || previous.Branch == "" || r.Branch != previous.Branch) {
		priorFindings = nil
	}
	if !r.Observed && r.Branch != previous.Branch {
		// The prior evidence remains unobserved, but is not bound to a new branch.
		r.Branch = ""
	}
	if err := reconcile(&r, priorFindings, current, links); err != nil {
		return err
	}
	if *closeID != "" {
		if err := closeFinding(&r, priorFindings, *closeID); err != nil {
			return err
		}
	}
	if *log != "" {
		if file, err := os.Open(*log); err == nil {
			r.Guard = events(file)
			_ = file.Close()
		}
	}
	if err := json.NewEncoder(output).Encode(r); err != nil {
		return err
	}
	if !r.Observed || (*log != "" && !r.Guard.Observed) {
		return errors.New("incomplete observation")
	}
	if r.UnmatchedLinkCount != 0 {
		return errors.New("issue link did not match a current or previous finding")
	}
	return nil
}
