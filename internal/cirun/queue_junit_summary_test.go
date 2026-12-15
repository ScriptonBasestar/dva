package cirun

import (
	"strings"
	"testing"
)

func TestCountJUnit(t *testing.T) {
	const suite = `<testsuite tests="4" failures="1" skipped="1" errors="1">
 <testcase name="a"/><testcase name="b"><failure>details</failure></testcase>
 <testcase name="c"><error/></testcase><testcase name="d"><skipped/></testcase>
 <system-out>private</system-out></testsuite>`
	for _, xml := range []string{suite, `<testsuites tests="4"><testsuite>` + suite + `</testsuite></testsuites>`} {
		if got, ok := countJUnit([]byte(xml)); !ok || got != (JUnitCounts{Tests: 4, Failures: 1, Errors: 1, Skipped: 1}) {
			t.Fatalf("counts: %+v %t", got, ok)
		}
	}
	for _, input := range []string{
		"", suite + suite, suite + "junk", "<testsuite>", "<unexpected/>",
		strings.Replace(suite, `tests="4"`, `tests="5"`, 1),
		strings.Replace(suite, `errors="1"`, `errors="0"`, 1),
		strings.Replace(suite, `failures="1"`, `failures="x"`, 1),
		strings.Replace(suite, `skipped="1"`, `skipped="0"`, 1),
		strings.Replace(suite, "<error/>", "<error/><failure/>", 1),
		strings.Repeat("<testsuite>", 65) + strings.Repeat("</testsuite>", 65),
		`<testsuite><testcase name="x" status="notrun"/></testsuite>`,
		`<testsuite><testcase/></testsuite>`,
		`<testsuite><failure/></testsuite>`,
	} {
		if _, ok := countJUnit([]byte(input)); ok {
			t.Errorf("accepted %s", input)
		}
	}
}
