package config

import (
	"slices"
	"strings"
	"testing"
)

func TestInterpolateMarkedReplacesWhatOnlyAShellCanFillIn(t *testing.T) {
	t.Setenv("DVA_TEST_MARK_PROCESS", "a$DVA_TEST_MARK_ABSENT")
	env := NewEnvironment(nil, "", "")
	env.Vars = map[string]string{
		"DVA_TEST_MARK_PLAIN":  "plain",
		"DVA_TEST_MARK_EMPTY":  "",
		"DVA_TEST_MARK_PRICE":  "a$ b",
		"DVA_TEST_MARK_NESTED": "x$DVA_TEST_MARK_ABSENT",
		"DVA_TEST_MARK_CHAIN":  "$DVA_TEST_MARK_NESTED",
		"DVA_TEST_MARK_CYCLE":  "$DVA_TEST_MARK_CYCLE",
	}
	for _, tc := range []struct{ value, want string }{
		{"no reference", "no reference"},
		{"$DVA_TEST_MARK_PLAIN-${DVA_TEST_MARK_PLAIN}", "plain-plain"},
		{"[$DVA_TEST_MARK_EMPTY]", "[]"},
		{"[$DVA_TEST_MARK_ABSENT]", "[?]"},
		{"[${DVA_TEST_MARK_ABSENT}]", "[?]"},
		{"${DVA_TEST_MARK_ABSENT:-$DVA_TEST_MARK_PLAIN}", "plain"},
		{"${DVA_TEST_MARK_ABSENT:-$DVA_TEST_MARK_ABSENT}", "?"},
		{"$DVA_TEST_MARK_PRICE", "a$ b"},
		{"$DVA_TEST_MARK_NESTED", "x?"},
		{"$DVA_TEST_MARK_CHAIN", "x?"},
		{"$DVA_TEST_MARK_CYCLE", "?"},
		{"$DVA_TEST_MARK_PROCESS", "a$DVA_TEST_MARK_ABSENT"},
		{"a$(one $(two) x)b", "a?b"},
		{"a`one two`b", "a?b"},
		{"a$1b", "a?b"},
		{"a${DVA_TEST_MARK_PLAIN:?no value}b", "a?b"},
		{"a$(one", "a?"},
		{"a$", "a$"},
		{"a$ b", "a$ b"},
	} {
		if got := strings.ReplaceAll(env.InterpolateMarked(tc.value), UnresolvedMark, "?"); got != tc.want {
			t.Errorf("%q = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestReferencedNamesIncludeThoseOfADefault(t *testing.T) {
	got := ReferencedNames("a$ONE ${TWO:-$THREE} $(x) $5 $")
	if want := []string{"ONE", "TWO", "THREE"}; !slices.Equal(got, want) {
		t.Errorf("names = %q, want %q", got, want)
	}
}

func TestHasReference(t *testing.T) {
	for value, want := range map[string]bool{
		"$A": true, "${A}": true, "$(x)": true, "`x`": true, "$1": true, "${1}": true,
		"": false, "$": false, "a$": false, "a$ b": false, "a$/b": false, "plain": false,
	} {
		if got := HasReference(value); got != want {
			t.Errorf("%q = %t, want %t", value, got, want)
		}
	}
}
