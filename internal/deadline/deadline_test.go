package deadline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func withEnv(t *testing.T, value string, present bool) {
	t.Helper()
	previous := lookupEnv
	lookupEnv = func(key string) (string, bool) {
		if key != Env {
			return previous(key)
		}
		return value, present
	}
	t.Cleanup(func() { lookupEnv = previous })
}

func TestParseAcceptsRFC3339Forms(t *testing.T) {
	want := time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		want  time.Time
	}{
		{"2026-11-28T09:30:00Z", want},
		{"2026-11-28T09:30:00.250Z", want.Add(250 * time.Millisecond)},
		{"2026-11-28T18:30:00+09:00", want},
		{"2026-11-28T04:30:00.000000-05:00", want},
	} {
		value, expected := tc.value, tc.want
		got, err := Parse(value)
		if err != nil {
			t.Fatalf("Parse(%q): %v", value, err)
		}
		if !got.Equal(expected) || got.Location() != time.UTC {
			t.Fatalf("Parse(%q) = %v, want %v in UTC", value, got, expected)
		}
	}
}

func TestParseRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", " ", "2026-11-28", "2026-11-28 09:30:00Z", "2026-11-28T09:30:00", "1732786200", " 2026-11-28T09:30:00Z", "tomorrow"} {
		_, err := Parse(value)
		invalid, ok := errors.AsType[*InvalidError](err)
		if !ok {
			t.Fatalf("Parse(%q) error = %v, want *InvalidError", value, err)
		}
		if !strings.Contains(invalid.Error(), Env) {
			t.Fatalf("Parse(%q) message %q does not name %s", value, invalid.Error(), Env)
		}
	}
}

func TestFromEnvironmentUnsetSetAndInvalid(t *testing.T) {
	withEnv(t, "", false)
	if d, err := FromEnvironment(); d != nil || err != nil {
		t.Fatalf("unset: got %v, %v", d, err)
	}
	withEnv(t, "", true)
	if _, err := FromEnvironment(); err == nil {
		t.Fatal("explicitly empty value must fail, not be ignored")
	}
	withEnv(t, "not-a-time", true)
	if _, err := FromEnvironment(); err == nil {
		t.Fatal("unparseable value must fail, not be ignored")
	}
	withEnv(t, "2026-11-28T09:30:00+09:00", true)
	d, err := FromEnvironment()
	if err != nil || d == nil || d.Value != "2026-11-28T09:30:00+09:00" || d.Canonical() != "2026-11-28T00:30:00Z" {
		t.Fatalf("valid: got %+v, %v", d, err)
	}
}

func TestStartRefusesExpiredDeadline(t *testing.T) {
	withEnv(t, "2026-11-28T09:30:00Z", true)
	at := time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC)
	if _, err := Start(at.Add(-time.Second)); err != nil {
		t.Fatalf("live deadline refused: %v", err)
	}
	for _, now := range []time.Time{at, at.Add(time.Minute)} {
		_, err := Start(now)
		if _, ok := errors.AsType[*ExpiredError](err); !ok {
			t.Fatalf("Start(%v) error = %v, want *ExpiredError", now, err)
		}
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), Env) {
			t.Fatalf("expired error %q must name %s and match DeadlineExceeded", err, Env)
		}
	}
}

func TestMinSelectsEarlierLimitAndNeverLengthens(t *testing.T) {
	base := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	d := &Deadline{At: base.Add(5 * time.Minute), Value: "x"}
	cases := []struct {
		name         string
		own          time.Time
		ownSet       bool
		ext          *Deadline
		want         time.Time
		wantBounded  bool
		wantExternal bool
	}{
		{"no external keeps own", base.Add(time.Minute), true, nil, base.Add(time.Minute), true, false},
		{"no external unbounded stays unbounded", time.Time{}, false, nil, time.Time{}, false, false},
		{"external shortens a longer budget", base.Add(10 * time.Minute), true, d, d.At, true, true},
		{"external never lengthens a shorter budget", base.Add(time.Minute), true, d, base.Add(time.Minute), true, false},
		{"tie keeps the DVA limit binding", d.At, true, d, d.At, true, false},
		{"external bounds an unbounded path", time.Time{}, false, d, d.At, true, true},
	}
	for _, tc := range cases {
		got, bounded, external := Min(tc.own, tc.ownSet, tc.ext)
		if !got.Equal(tc.want) || bounded != tc.wantBounded || external != tc.wantExternal {
			t.Fatalf("%s: Min = %v,%v,%v want %v,%v,%v", tc.name, got, bounded, external, tc.want, tc.wantBounded, tc.wantExternal)
		}
	}
}

func TestBoundReportsExternalDeadlineAsBindingCause(t *testing.T) {
	d := &Deadline{At: time.Now().Add(20 * time.Millisecond), Value: "soon"}
	ctx, cancel := d.Bound(context.Background())
	defer cancel()
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("ctx.Err() = %v, want DeadlineExceeded", ctx.Err())
	}
	if !Binding(ctx, nil) {
		t.Fatalf("cause %v does not identify DVA_DEADLINE as binding", context.Cause(ctx))
	}
	// A derived step timeout that is longer keeps the external cause.
	step, stepCancel := context.WithTimeout(ctx, time.Hour)
	defer stepCancel()
	if !Binding(step, nil) || !strings.Contains(context.Cause(step).Error(), "binding limit") {
		t.Fatalf("derived step cause = %v", context.Cause(step))
	}
	if FromContext(step) != d {
		t.Fatal("FromContext lost the external deadline")
	}
}

func TestBoundWithoutDeadlineReturnsContextUnchanged(t *testing.T) {
	var d *Deadline
	parent := context.Background()
	ctx, cancel := d.Bound(parent)
	cancel()
	if ctx != parent || ctx.Done() != nil {
		t.Fatalf("Bound(nil) = %v, want the parent itself (nil Done channel kept)", ctx)
	}
}

func TestBoundKeepsEarlierDVALimitBinding(t *testing.T) {
	parent, parentCancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer parentCancel()
	d := &Deadline{At: time.Now().Add(time.Hour), Value: "later"}
	ctx, cancel := d.Bound(parent)
	defer cancel()
	<-ctx.Done()
	if Binding(ctx, nil) {
		t.Fatal("a later external deadline claimed a limit it did not set")
	}
	if got, _ := ctx.Deadline(); got.After(time.Now().Add(time.Minute)) {
		t.Fatal("external deadline lengthened the DVA limit")
	}
}

func TestEnvironReplacesInheritedValue(t *testing.T) {
	env := []string{"A=1", Env + "=stale", "B=2"}
	got := Environ(env, &Deadline{Value: "2026-11-28T09:30:00Z"})
	if strings.Join(got, ",") != "A=1,B=2,"+Env+"=2026-11-28T09:30:00Z" {
		t.Fatalf("Environ = %v", got)
	}
	if out := Environ(env, nil); len(out) != len(env) {
		t.Fatalf("nil deadline changed env: %v", out)
	}
}

// withEnvMap backs every environment seam with vars and forgets any budget a
// previous test resolved.
func withEnvMap(t *testing.T, vars map[string]string) {
	t.Helper()
	previousLookup, previousSet, previousUnset := lookupEnv, setEnv, unsetEnv
	lookupEnv = func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
	setEnv = func(key, value string) error { vars[key] = value; return nil }
	unsetEnv = func(key string) error { delete(vars, key); return nil }
	resolved = nil
	t.Cleanup(func() {
		lookupEnv, setEnv, unsetEnv = previousLookup, previousSet, previousUnset
		resolved = nil
	})
}

func TestParseBudgetAcceptsOnlyPositiveWholeSeconds(t *testing.T) {
	if got, err := ParseBudget("600"); err != nil || got != 10*time.Minute {
		t.Fatalf("ParseBudget(600) = %v, %v", got, err)
	}
	for _, value := range []string{"", "0", "-5", "+5", " 5", "5 ", "1.5", "10s", "1e3", "99999999999999999999"} {
		_, err := ParseBudget(value)
		invalid, ok := errors.AsType[*InvalidBudgetError](err)
		if !ok || !strings.Contains(invalid.Error(), BudgetEnv) {
			t.Fatalf("ParseBudget(%q) error = %v, want *InvalidBudgetError naming %s", value, err, BudgetEnv)
		}
	}
}

func TestResolveBudgetExportsAbsoluteDeadlineAndRemovesBudget(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	vars := map[string]string{BudgetEnv: "300"}
	withEnvMap(t, vars)
	if err := ResolveBudget(now); err != nil {
		t.Fatal(err)
	}
	if _, left := vars[BudgetEnv]; left {
		t.Fatal("children would inherit the relative budget and restart the clock")
	}
	if vars[Env] != "2026-11-28T09:05:00Z" {
		t.Fatalf("exported %s = %q, want now+300s", Env, vars[Env])
	}
	// A second resolution (a later path in the same process) changes nothing.
	if err := ResolveBudget(now.Add(time.Minute)); err != nil || vars[Env] != "2026-11-28T09:05:00Z" {
		t.Fatalf("second resolve moved the deadline: %q, %v", vars[Env], err)
	}
	d, err := FromEnvironment()
	if err != nil || d.SourceName() != BudgetSource || d.Budget != "300" {
		t.Fatalf("FromEnvironment = %+v, %v; want the budget source", d, err)
	}
	expired := d.Check(d.At)
	if !strings.Contains(expired.Error(), BudgetEnv+"=300") || !strings.Contains(expired.Error(), Env) {
		t.Fatalf("expiry message %q must name both the budget and %s", expired, Env)
	}
	ctx, cancel := (&Deadline{At: time.Now().Add(10 * time.Millisecond), Value: d.Value, Source: BudgetSource, Budget: "300"}).Bound(context.Background())
	defer cancel()
	<-ctx.Done()
	if cause := context.Cause(ctx); !Binding(ctx, nil) || !strings.Contains(cause.Error(), BudgetEnv) {
		t.Fatalf("binding cause %v does not name %s", cause, BudgetEnv)
	}
	if got := strings.Join(Environ([]string{BudgetEnv + "=300", "A=1"}, d), ","); got != "A=1,"+Env+"="+d.Value {
		t.Fatalf("Environ = %s", got)
	}
}

func TestResolveBudgetTakesEarlierOfBudgetAndAbsolute(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, absolute, want, source string
	}{
		{"earlier absolute stays", "2026-11-28T18:01:00+09:00", "2026-11-28T18:01:00+09:00", Source},
		{"tie keeps the absolute value", "2026-11-28T09:05:00Z", "2026-11-28T09:05:00Z", Source},
		{"earlier budget wins", "2026-11-28T10:00:00Z", "2026-11-28T09:05:00Z", BudgetSource},
	} {
		vars := map[string]string{BudgetEnv: "300", Env: tc.absolute}
		withEnvMap(t, vars)
		if err := ResolveBudget(now); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		d, err := FromEnvironment()
		if err != nil || vars[Env] != tc.want || d.SourceName() != tc.source {
			t.Fatalf("%s: %s=%q source=%v err=%v", tc.name, Env, vars[Env], d, err)
		}
	}
}

func TestResolveBudgetFailsFastOnInvalidInput(t *testing.T) {
	vars := map[string]string{BudgetEnv: "ten minutes"}
	withEnvMap(t, vars)
	if _, err := FromEnvironment(); err == nil {
		t.Fatal("invalid budget was ignored")
	}
	if vars[BudgetEnv] != "ten minutes" || vars[Env] != "" {
		t.Fatalf("a failed resolution changed the environment: %v", vars)
	}
	vars = map[string]string{BudgetEnv: "60", Env: "later"}
	withEnvMap(t, vars)
	if _, ok := errors.AsType[*InvalidError](ResolveBudget(time.Now())); !ok {
		t.Fatal("an invalid DVA_DEADLINE beside a budget must fail")
	}
}
