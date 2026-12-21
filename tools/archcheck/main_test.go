package main

import (
	"reflect"
	"testing"
)

func TestCheckReportsForbiddenAndUndeclared(t *testing.T) {
	graph, err := parseGraph([]byte(`{"ImportPath":"` + modulePath + `internal/lifecycle","Imports":["fmt","` + modulePath + `internal/runner"]}
{"ImportPath":"` + modulePath + `internal/new"}`))
	if err != nil {
		t.Fatal(err)
	}
	got := check(graph, map[string][]string{"internal/lifecycle": {"internal/config"}, "internal/gone": {}})
	want := []string{
		"internal/gone: declared in allowedImports but no such package",
		"internal/lifecycle: must not import internal/runner",
		"internal/new: not declared in allowedImports",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCheckAcceptsAllowedImports(t *testing.T) {
	graph := map[string][]string{"internal/exec": {"internal/config"}}
	allowed := map[string][]string{"internal/exec": {"internal/config"}}
	if got := check(graph, allowed); len(got) != 0 {
		t.Fatalf("unexpected violations: %v", got)
	}
}

func TestCheckReportsRepeatedImportOnce(t *testing.T) {
	graph := map[string][]string{"internal/logger": {"internal/output", "internal/output", "internal/output"}}
	got := check(graph, map[string][]string{"internal/logger": {}})
	if want := []string{"internal/logger: must not import internal/output"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseGraphRejectsIncompleteListing(t *testing.T) {
	for _, listing := range []string{"", `{}`, `{"ImportPath":"cmd/dva"} {"ImportPath":`} {
		if _, err := parseGraph([]byte(listing)); err == nil {
			t.Errorf("accepted incomplete listing %q", listing)
		}
	}
}
