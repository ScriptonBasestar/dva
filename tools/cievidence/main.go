// Command cievidence turns a GitHub Actions CI run into CE v3 verification
// evidence and verifies that evidence for `ce task run-finish`.
//
//	cievidence run   --source-dir W --source-sha S --target-sha T
//	cievidence check --source-dir W --source-sha S --target-sha T --evidence-id ID
//
// `run` observes the CI run GitHub recorded for S, writes a v3 report and its
// artifacts to a private temporary directory and stores them with
// `ce task gate-evidence`. `check` is the target's declared
// integration-ci-verifier: it queries GitHub again, builds the expectation
// from the target's own policy, and asks `ce validate gate-evidence` whether
// the stored evidence matches. Neither subcommand runs a test or a CI job.
//
// Every error is fail-closed: the cause goes to stderr, nothing goes to
// stdout, and this program exits 2. When CE gives a verdict, `check` prints it
// on stdout and exits 0 for ready or 1 for not_ready.
//
// `go run` exits 1 for every non-zero status of the program it runs, so a
// caller of the launcher .ce/readiness/ci-evidence sees 1 for errors too. Only
// stdout tells them apart: a verdict for not_ready, empty for an error. CE
// refuses on any non-zero status.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"
)

const (
	exitError = 2
	// CE gives the verifier one minute (finish_ci.go); keep headroom for
	// `go run` compiling this command.
	verifyBudget = 45 * time.Second
	produceTime  = 2 * time.Minute
)

var (
	commitPattern     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	evidenceIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type arguments struct {
	sourceDir  string
	sourceSHA  string
	targetSHA  string
	evidenceID string
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(argv []string) int {
	if len(argv) == 0 {
		fmt.Fprintln(os.Stderr, "cievidence: usage: cievidence run|check --source-dir W --source-sha S --target-sha T [--evidence-id ID]")
		return exitError
	}
	command, rest := argv[0], argv[1:]
	switch command {
	case "run":
		args, err := parseArguments(rest, false)
		if err != nil {
			return fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), produceTime)
		defer cancel()
		out, err := produce(ctx, args)
		if err != nil {
			return fail(err)
		}
		fmt.Println(string(out))
		return 0
	case "check":
		args, err := parseArguments(rest, true)
		if err != nil {
			return fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), verifyBudget)
		defer cancel()
		verdict, code, err := verify(ctx, args)
		if err != nil {
			return fail(err)
		}
		fmt.Println(string(verdict))
		return code
	default:
		return fail(fmt.Errorf("unknown subcommand %q (want run or check)", command))
	}
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "cievidence: %v\n", err)
	return exitError
}

// parseArguments accepts exactly the CE verifier argument set: each flag once,
// each with a value, nothing else.
func parseArguments(argv []string, wantEvidence bool) (arguments, error) {
	values := map[string]string{}
	allowed := map[string]bool{"--source-dir": true, "--source-sha": true, "--target-sha": true, "--evidence-id": wantEvidence}
	for i := 0; i < len(argv); i += 2 {
		key := argv[i]
		if !allowed[key] {
			return arguments{}, fmt.Errorf("unknown argument %q", key)
		}
		if _, seen := values[key]; seen {
			return arguments{}, fmt.Errorf("duplicate argument %q", key)
		}
		if i+1 >= len(argv) {
			return arguments{}, fmt.Errorf("%s needs a value", key)
		}
		values[key] = argv[i+1]
	}
	for key, want := range allowed {
		if want && values[key] == "" {
			return arguments{}, fmt.Errorf("%s is required", key)
		}
	}
	args := arguments{sourceDir: values["--source-dir"], sourceSHA: values["--source-sha"], targetSHA: values["--target-sha"], evidenceID: values["--evidence-id"]}
	if !commitPattern.MatchString(args.sourceSHA) || !commitPattern.MatchString(args.targetSHA) {
		return arguments{}, errors.New("--source-sha and --target-sha must be full lowercase SHA-1 commit IDs")
	}
	if wantEvidence && !evidenceIDPattern.MatchString(args.evidenceID) {
		return arguments{}, errors.New("--evidence-id must be a lowercase SHA256 digest")
	}
	return args, nil
}
