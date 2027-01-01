package main

import (
	"slices"
	"strings"
	"testing"
)

var (
	testSource   = strings.Repeat("a", 40)
	testTarget   = strings.Repeat("b", 40)
	testEvidence = strings.Repeat("c", 64)
)

func validArguments() []string {
	return []string{"--source-dir", "/w", "--source-sha", testSource, "--target-sha", testTarget, "--evidence-id", testEvidence}
}

func TestParseArgumentsAcceptsTheExactSet(t *testing.T) {
	got, err := parseArguments(validArguments(), true)
	if err != nil {
		t.Fatal(err)
	}
	want := arguments{sourceDir: "/w", sourceSHA: testSource, targetSHA: testTarget, evidenceID: testEvidence}
	if got != want {
		t.Fatalf("parseArguments = %+v, want %+v", got, want)
	}

	got, err = parseArguments(validArguments()[:6], false)
	if err != nil {
		t.Fatal(err)
	}
	want.evidenceID = ""
	if got != want {
		t.Fatalf("parseArguments without evidence = %+v, want %+v", got, want)
	}
}

func TestParseArgumentsRefusals(t *testing.T) {
	// with returns the valid arguments with the value at index i replaced.
	with := func(i int, value string) []string {
		argv := validArguments()
		argv[i] = value
		return argv
	}
	for _, tc := range []struct {
		name         string
		argv         []string
		wantEvidence bool
		want         string
	}{
		{"unknown flag", append(validArguments(), "--force", "1"), true, `unknown argument "--force"`},
		{"evidence ID given to run", validArguments(), false, `unknown argument "--evidence-id"`},
		{"duplicate flag", append(validArguments(), "--source-dir", "/x"), true, `duplicate argument "--source-dir"`},
		{"flag without a value", validArguments()[:7], true, "--evidence-id needs a value"},
		{"missing source dir", validArguments()[2:], true, "--source-dir is required"},
		{"missing evidence ID", validArguments()[:6], true, "--evidence-id is required"},
		{"empty source dir", with(1, ""), true, "--source-dir is required"},
		{"short source SHA", with(3, testSource[:39]), true, "full lowercase SHA-1"},
		{"uppercase target SHA", with(5, strings.ToUpper(testTarget)), true, "full lowercase SHA-1"},
		{"option in place of a SHA", with(5, "--all"), true, "full lowercase SHA-1"},
		{"short evidence ID", with(7, testEvidence[:63]), true, "lowercase SHA256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArguments(slices.Clone(tc.argv), tc.wantEvidence)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
			if got != (arguments{}) {
				t.Fatalf("a refusal returned arguments %+v", got)
			}
		})
	}
}
