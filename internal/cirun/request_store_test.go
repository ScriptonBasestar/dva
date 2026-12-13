//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// newTestStore is a request store in a private temporary directory that does
// not exist yet, so the first write creates it as the host store would.
func newTestStore(t *testing.T) RequestStore {
	t.Helper()
	return RequestStore{Dir: filepath.Join(t.TempDir(), "requests")}
}

func testRecord(key string) QueueRequestRecord {
	return QueueRequestRecord{Key: key, Profile: "full", Root: "/r", Top: "/r", RelPath: ".", CommonDir: "/r/.git",
		Head: strings.Repeat("a", 40), ObjectFormat: "sha1", UID: os.Getuid(), ConfigPath: "dva.yml", KeyConfigPath: "dva.yml"}
}

// finishRequest moves a request to a finished state the way the drain will:
// under the exclusive lock, through writeRecord.
func finishRequest(t *testing.T, s RequestStore, id, state string) {
	t.Helper()
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseStoreLock(lock)
	rec, err := s.readRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	rec.State, rec.Attempts, rec.Receipt = state, 1, "/receipts/"+id+".json"
	if err := s.writeRecord(rec); err != nil {
		t.Fatal(err)
	}
}

func TestCancelPendingAndResubmit(t *testing.T) {
	s := newTestStore(t)
	first, err := s.submit(testRecord("key"), false)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := s.Cancel(first.Record.ID, "superseded")
	if err != nil || cancelled.State != RequestCancelled || cancelled.Reason != "cancelled_by_owner" || cancelled.CancelDetail != "superseded" || cancelled.FinishedAt.IsZero() {
		t.Fatalf("cancel: %+v %v", cancelled, err)
	}
	again, err := s.Cancel(first.Record.ID, "other")
	if err != nil || again.CancelDetail != "superseded" || !again.FinishedAt.Equal(cancelled.FinishedAt) {
		t.Fatalf("idempotence: %+v %v", again, err)
	}
	if _, err := s.markRunning(first.Record.ID, "claim", drainNote{}, time.Now()); !errors.Is(err, ErrRequestCancelled) {
		t.Fatalf("stale claim: %v", err)
	}
	if _, err := s.recordResult(first.Record.ID, drainResult{State: RequestPass}, 1, time.Now()); !errors.Is(err, ErrRequestCancelled) {
		t.Fatalf("stale result: %v", err)
	}
	if err := s.revertPending(first.Record.ID, "race", drainNote{}, time.Now()); !errors.Is(err, ErrRequestCancelled) {
		t.Fatalf("stale revert: %v", err)
	}
	second, err := s.submit(testRecord("key"), false)
	if err != nil || second.Outcome != submitRecorded || second.Record.ID == first.Record.ID {
		t.Fatalf("resubmit: %+v %v", second, err)
	}
	running, err := s.markRunning(second.Record.ID, "lease", drainNote{}, time.Now())
	if err != nil || running.State != RequestRunning {
		t.Fatalf("claim: %+v %v", running, err)
	}
	if _, err := s.Cancel(second.Record.ID, ""); !errors.Is(err, ErrRequestNotCancellable) {
		t.Fatalf("running cancellation: %v", err)
	}
}

func TestCancelPreservesCountedRetryBudget(t *testing.T) {
	s := newTestStore(t)
	for i := range maxRequestsPerKey {
		req, err := s.submit(testRecord("retry"), i > 0)
		if err != nil || req.Outcome != submitRecorded {
			t.Fatalf("submit %d: %+v %v", i, req, err)
		}
		id := req.Record.ID
		if _, err := s.markRunning(id, "lease", drainNote{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.recordResult(id, drainResult{State: RequestUnknown, Counted: true}, 2, time.Now()); err != nil {
			t.Fatal(err)
		}
		if rec, err := s.Cancel(id, "obsolete"); err != nil || rec.Attempts != 1 {
			t.Fatalf("cancel: %+v %v", rec, err)
		}
		got, err := s.submit(testRecord("retry"), false)
		if err != nil || got.Outcome != submitFinished || got.Record.ID != id || RequestStateExit(got.Record.State) != 1 {
			t.Fatalf("lost previous attempt: %+v %v", got, err)
		}
	}
	got, err := s.submit(testRecord("retry"), true)
	if err != nil || !got.RerunLimit || got.Outcome != submitFinished {
		t.Fatalf("retry budget reset: %+v %v", got, err)
	}
}

func TestCancelRefusesForeignAndFinished(t *testing.T) {
	s := newTestStore(t)
	foreign := testRecord("foreign")
	foreign.UID = os.Getuid() + 1
	r, err := s.submit(foreign, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cancel(r.Record.ID, ""); !errors.Is(err, ErrRequestNotCancellable) {
		t.Fatalf("foreign: %v", err)
	}
	f, err := s.submit(testRecord("finished"), false)
	if err != nil {
		t.Fatal(err)
	}
	finishRequest(t, s, f.Record.ID, RequestPass)
	if _, err := s.Cancel(f.Record.ID, ""); !errors.Is(err, ErrRequestNotCancellable) {
		t.Fatalf("finished: %v", err)
	}
	if _, err := s.Cancel("../other", ""); !errors.Is(err, ErrUnknownRequest) {
		t.Fatalf("invalid id: %v", err)
	}
}

func TestValidRequestID(t *testing.T) {
	for id, want := range map[string]bool{
		"20261205T010203Z-0123abcd": true,
		"20261205T010203Z-0123ABCD": false,
		"20261205T010203Z-0123abc":  false,
		"20261205T010203-0123abcd":  false,
		"../20261205T010203Z-01234": false,
		"":                          false,
	} {
		if got := ValidRequestID(id); got != want {
			t.Errorf("ValidRequestID(%q) = %v, want %v", id, got, want)
		}
	}
	id, err := newRequestID(time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC))
	if err != nil || !ValidRequestID(id) || !strings.HasPrefix(id, "20261205T010203Z-") {
		t.Fatalf("newRequestID = %q, %v", id, err)
	}
}

func TestRequestStoreReadsCreateNothing(t *testing.T) {
	s := newTestStore(t)
	if got, err := s.List(true); err != nil || len(got) != 0 {
		t.Fatalf("List on a missing store = %v, %v", got, err)
	}
	if got, err := s.LastByKey("k"); err != nil || got != nil {
		t.Fatalf("LastByKey on a missing store = %v, %v", got, err)
	}
	if _, err := s.Get("20261205T010203Z-0123abcd"); !errors.Is(err, ErrUnknownRequest) {
		t.Fatalf("Get on a missing store: err = %v, want ErrUnknownRequest", err)
	}
	if _, err := s.Get("not-an-id"); !errors.Is(err, ErrUnknownRequest) {
		t.Fatalf("Get of a malformed ID: err = %v, want ErrUnknownRequest", err)
	}
	if _, err := os.Lstat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a read created the store: %v", err)
	}
	// A store directory without the lock file is still an empty store.
	if err := os.Mkdir(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := s.List(false); err != nil || len(got) != 0 {
		t.Fatalf("List without a lock file = %v, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, "lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a read created the lock file: %v", err)
	}
}

func TestRequestStoreSubmitWritesPrivateRecord(t *testing.T) {
	s := newTestStore(t)
	res, err := s.submit(testRecord("k1"), false)
	if err != nil {
		t.Fatal(err)
	}
	rec := res.Record
	if res.Outcome != submitRecorded || !ValidRequestID(rec.ID) || rec.State != RequestPending || rec.Version != 1 || rec.RequestedAt.IsZero() {
		t.Fatalf("submit = %+v", res)
	}
	for path, want := range map[string]os.FileMode{s.Dir: os.ModeDir | 0o700, filepath.Join(s.Dir, "lock"): 0o600, filepath.Join(s.Dir, rec.ID+".json"): 0o600} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%s mode = %v, want %v", path, info.Mode(), want)
		}
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("store holds %v, want the lock and one record (no temporary file left)", entries)
	}
	got, err := s.Get(rec.ID)
	if err != nil || got.Key != "k1" || got.ID != rec.ID || got.EnvFiles == nil || got.DrainAttempts == nil {
		t.Fatalf("Get = %+v, %v", got, err)
	}
}

func TestLegacyRequestDoesNotInventObservations(t *testing.T) {
	s := newTestStore(t)
	first, err := s.submit(testRecord("legacy"), false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.update(first.Record.ID, func(r *QueueRequestRecord) error {
		r.LiveJoins = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.submit(testRecord("legacy"), false)
	if err != nil || again.Outcome != submitLive {
		t.Fatalf("legacy join: %+v, %v", again, err)
	}
	r, err := s.markRunning(first.Record.ID, "lease", drainNote{}, time.Now())
	if err != nil || r.LiveJoins != nil || !r.FirstClaimedAt.IsZero() {
		t.Fatalf("legacy observations: %+v, %v", r, err)
	}
}

func TestQueueObservationsSurviveRequeue(t *testing.T) {
	s := newTestStore(t)
	first, err := s.submit(testRecord("observed"), false)
	if err != nil {
		t.Fatal(err)
	}
	r := first.Record
	if r.LiveJoins == nil || *r.LiveJoins != 0 || !r.FirstClaimedAt.IsZero() {
		t.Fatalf("new request: %+v", r)
	}
	at := r.RequestedAt.Add(time.Second)
	for i := 0; i < 2; i++ {
		claim := at.Add(time.Duration(i) * time.Minute)
		if _, err := s.markRunning(r.ID, "lease", drainNote{}, claim); err != nil {
			t.Fatal(err)
		}
		if _, err := s.submit(testRecord("observed"), false); err != nil {
			t.Fatal(err)
		}
		if err := s.revertPending(r.ID, "busy", drainNote{}, claim); err != nil {
			t.Fatal(err)
		}
		if _, err := s.submit(testRecord("observed"), true); err != nil {
			t.Fatal(err)
		}
	}
	finishRequest(t, s, r.ID, RequestPass)
	got, err := s.submit(testRecord("observed"), false)
	if err != nil || got.Outcome != submitFinished || got.Record.LiveJoins == nil || *got.Record.LiveJoins != 4 || !got.Record.FirstClaimedAt.Equal(at) {
		t.Fatalf("completed lookup changed observations: %+v, %v", got, err)
	}
}

func TestRequestStoreDedupAndRerunLimit(t *testing.T) {
	s := newTestStore(t)
	first, err := s.submit(testRecord("k"), false)
	if err != nil {
		t.Fatal(err)
	}
	// A live request with the key is returned, with or without --rerun.
	for _, rerun := range []bool{false, true} {
		again, err := s.submit(testRecord("k"), rerun)
		if err != nil || again.Outcome != submitLive || again.Record.ID != first.Record.ID {
			t.Fatalf("rerun=%v: second submit = %+v, %v; want the live request", rerun, again, err)
		}
	}
	finishRequest(t, s, first.Record.ID, RequestFail)
	// A finished result is returned, not run again, without --rerun.
	res, err := s.submit(testRecord("k"), false)
	if err != nil || res.Outcome != submitFinished || res.Record.ID != first.Record.ID || res.Record.State != RequestFail || res.RerunLimit {
		t.Fatalf("submit after fail = %+v, %v", res, err)
	}
	// --rerun after a failure queues the second and last request.
	rerun, err := s.submit(testRecord("k"), true)
	if err != nil || rerun.Outcome != submitRecorded || rerun.Record.ID == first.Record.ID {
		t.Fatalf("rerun = %+v, %v", rerun, err)
	}
	if !rerun.Record.RequestedAt.After(first.Record.RequestedAt) {
		t.Fatalf("rerun requested at %v, not after %v", rerun.Record.RequestedAt, first.Record.RequestedAt)
	}
	finishRequest(t, s, rerun.Record.ID, RequestUnknown)
	limited, err := s.submit(testRecord("k"), true)
	if err != nil || limited.Outcome != submitFinished || !limited.RerunLimit || limited.Record.ID != rerun.Record.ID {
		t.Fatalf("third request = %+v, %v; want the last result with the rerun limit", limited, err)
	}
	all, err := s.List(true)
	if err != nil || len(all) != maxRequestsPerKey {
		t.Fatalf("store holds %d requests, %v; want %d", len(all), err, maxRequestsPerKey)
	}
	last, err := s.LastByKey("k")
	if err != nil || last == nil || last.ID != rerun.Record.ID {
		t.Fatalf("LastByKey = %+v, %v", last, err)
	}

	// --rerun after a pass returns the pass.
	passed, err := s.submit(testRecord("p"), false)
	if err != nil {
		t.Fatal(err)
	}
	finishRequest(t, s, passed.Record.ID, RequestPass)
	res, err = s.submit(testRecord("p"), true)
	if err != nil || res.Outcome != submitFinished || res.Record.State != RequestPass || res.RerunLimit {
		t.Fatalf("rerun after pass = %+v, %v", res, err)
	}
}

func TestRequestStoreListOrderAndLiveFilter(t *testing.T) {
	s := newTestStore(t)
	a, err := s.submit(testRecord("a"), false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.submit(testRecord("b"), false)
	if err != nil {
		t.Fatal(err)
	}
	finishRequest(t, s, a.Record.ID, RequestSkipped)
	live, err := s.List(false)
	if err != nil || len(live) != 1 || live[0].ID != b.Record.ID {
		t.Fatalf("List(false) = %+v, %v", live, err)
	}
	all, err := s.List(true)
	if err != nil || len(all) != 2 || all[0].ID != a.Record.ID || all[1].ID != b.Record.ID {
		t.Fatalf("List(true) = %+v, %v", all, err)
	}
	// An interrupted write's temporary file is not a record.
	if err := os.WriteFile(filepath.Join(s.Dir, "."+b.Record.ID+".tmp-00000000"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if all, err := s.List(true); err != nil || len(all) != 2 {
		t.Fatalf("List with a temporary file = %d, %v", len(all), err)
	}
}

func TestRequestStoreLockTimeoutIsStoreError(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.submit(testRecord("k"), false); err != nil {
		t.Fatal(err)
	}
	old := requestStoreLockWait
	requestStoreLockWait = 100 * time.Millisecond
	t.Cleanup(func() { requestStoreLockWait = old })
	holder, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(false); !isStoreError(err) {
		t.Errorf("List under a held lock: err = %v, want a store error", err)
	}
	if _, err := s.Get("20261205T010203Z-0123abcd"); !isStoreError(err) {
		t.Errorf("Get under a held lock: err = %v, want a store error", err)
	}
	if _, err := s.submit(testRecord("k2"), false); !isStoreError(err) {
		t.Errorf("submit under a held lock: err = %v, want a store error", err)
	}
	// A shared holder blocks writes only.
	if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(false); err != nil {
		t.Errorf("List beside a shared holder: %v", err)
	}
	if _, err := s.submit(testRecord("k2"), false); !isStoreError(err) {
		t.Errorf("submit beside a shared holder: err = %v, want a store error", err)
	}
}

func isStoreError(err error) bool {
	_, ok := errors.AsType[*RequestStoreError](err)
	return ok
}

func TestRequestStoreRefusesUnsafeFiles(t *testing.T) {
	s := newTestStore(t)
	res, err := s.submit(testRecord("k"), false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Dir, res.Record.ID+".json")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(res.Record.ID); !isStoreError(err) {
		t.Errorf("Get of a 0644 record: err = %v, want a store error", err)
	}
	if _, err := s.List(true); !isStoreError(err) {
		t.Errorf("List with a 0644 record: err = %v, want a store error", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	// A record name that is a symlink is not followed.
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o600); err != nil {
		t.Fatal(err)
	}
	linked := "20261205T010203Z-0123abcd"
	if err := os.Symlink(target, filepath.Join(s.Dir, linked+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(linked); !isStoreError(err) {
		t.Errorf("Get of a symlinked record: err = %v, want a store error", err)
	}
	if err := os.Remove(filepath.Join(s.Dir, linked+".json")); err != nil {
		t.Fatal(err)
	}

	// A store directory others can enter is refused.
	if err := os.Chmod(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.Dir, 0o700) })
	if _, err := s.List(false); !isStoreError(err) {
		t.Errorf("List of a 0755 store: err = %v, want a store error", err)
	}
	if _, err := s.submit(testRecord("k2"), false); !isStoreError(err) {
		t.Errorf("submit to a 0755 store: err = %v, want a store error", err)
	}
}

// TestRequestStoreBadRecordNamesItsFile pins the fail-closed recovery: one bad
// record fails every read and intake as a store error (exit 5) that names the
// record's path and the recovery that fits the cause, and that recovery
// restores the store: chmod 600 for a mode-only fault, removal otherwise. A
// record from a newer dva says not to remove it; the test removes it only to
// stand in for reading it with that newer dva.
func TestRequestStoreBadRecordNamesItsFile(t *testing.T) {
	removeRecord := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		damage  func(t *testing.T, path string)
		hint    func(path string) string
		recover func(t *testing.T, path string)
		// survives is whether the bad record is still listed after recovery.
		survives bool
	}{
		"mode": {
			damage: func(t *testing.T, path string) {
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			hint: func(path string) string { return "chmod 600 " + path },
			recover: func(t *testing.T, path string) {
				if err := os.Chmod(path, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			survives: true,
		},
		"malformed": {
			damage: func(t *testing.T, path string) {
				if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			hint:    func(string) string { return "remove that file" },
			recover: removeRecord,
		},
		"future version": {
			damage: func(t *testing.T, path string) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				newer := strings.Replace(string(data), `"version": 1,`, `"version": 3,`, 1)
				if newer == string(data) {
					t.Fatal("record has no version 1 field to replace")
				}
				if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			hint:    func(string) string { return "do not remove that file" },
			recover: removeRecord,
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			good, err := s.submit(testRecord("good"), false)
			if err != nil {
				t.Fatal(err)
			}
			bad, err := s.submit(testRecord("bad"), false)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.Dir, bad.Record.ID+".json")
			tc.damage(t, path)

			hint := tc.hint(path)
			wantRecordError := func(op string, err error) {
				t.Helper()
				rec, ok := errors.AsType[*RequestRecordError](err)
				if !isStoreError(err) || !ok || rec.Path != path || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), hint) {
					t.Errorf("%s: err = %v, want a store error naming %s and the recovery %q", op, err, path, hint)
				}
				if name != "malformed" && strings.Contains(err.Error(), "inspect it and remove") {
					t.Errorf("%s: err = %v offers removal for a %s fault", op, err, name)
				}
			}
			_, err = s.List(true)
			wantRecordError("List", err)
			_, err = s.LastByKey("good")
			wantRecordError("LastByKey", err)
			_, err = s.submit(testRecord("third"), false)
			wantRecordError("submit", err)
			_, err = s.Get(bad.Record.ID)
			wantRecordError("Get", err)
			if name == "future version" && !strings.Contains(err.Error(), "newer than this dva reads") {
				t.Errorf("future version error %q does not say the record is newer", err)
			}

			// The documented recovery for this cause.
			tc.recover(t, path)
			all, err := s.List(true)
			want := 1
			if tc.survives {
				want = 2
			}
			if err != nil || len(all) != want {
				t.Fatalf("List after recovering the bad record = %+v, %v; want %d records", all, err, want)
			}
			ids := map[string]bool{}
			for _, r := range all {
				ids[r.ID] = true
			}
			if !ids[good.Record.ID] || ids[bad.Record.ID] != tc.survives {
				t.Fatalf("List after recovering the bad record = %+v", all)
			}
		})
	}
}
