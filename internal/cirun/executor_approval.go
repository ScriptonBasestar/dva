package cirun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type executorRefs struct{ plan, digest, approval string }

func (r executorRefs) valid() bool {
	return executorName.MatchString(r.plan) && hexObjectName["sha256"].MatchString(r.digest) && executorName.MatchString(r.approval)
}

func executorPrivateJSON(path string) (executorObject, error) {
	f, err := openPrivateFile(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return executorDecode(f)
}

func readExecutorConfig(path string) (executorConfig, error) {
	cfg, err := executorPrivateJSON(path)
	c := executorConfig{strField(cfg, "target"), strField(cfg, "root"), strField(cfg, "profile"), path}
	if err != nil || len(cfg) != 3 || !executorName.MatchString(c.Target) || !executorName.MatchString(c.Profile) || !filepath.IsAbs(c.Root) || filepath.Clean(c.Root) != c.Root {
		return executorConfig{}, errExecutorMessage
	}
	return c, nil
}

// The queue key includes the canonical checkout, profile, head, base and
// environment inputs. A retry additionally names the exact failed request.
func (c executorConfig) planSlot(rec QueueRequestRecord, retry string) string {
	return "executor-plan-" + executorDigest(executorVersion, executorID, executorOperation, c.revision(), rec.Key, retry)
}

type executorPlan struct{ ref, expiry string }

func (p executorPlan) digest(slot string) string {
	return executorDigest(slot, p.ref, p.expiry)
}

// Called with the queue lock held. Only plan may issue or renew a plan.
// A truncated record is ambiguous and must never act as a renewal request.
func (s RequestStore) loadExecutorPlan(slot string, issue bool) (executorPlan, string) {
	raw, err := s.executorFile(slot)
	now := time.Now().UTC()
	if err == nil {
		ref, expiry, ok := strings.Cut(raw, " ")
		until, e := time.Parse(time.RFC3339, expiry)
		if !ok || e != nil || !executorName.MatchString(ref) {
			return executorPlan{}, "unknown"
		}
		if now.Before(until) {
			return executorPlan{ref, expiry}, ""
		}
		if !issue {
			return executorPlan{}, "expired"
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return executorPlan{}, "unknown"
	}
	if !issue {
		return executorPlan{}, "conflict"
	}
	nonce, err := randomHex(16)
	if err != nil {
		return executorPlan{}, "unknown"
	}
	p := executorPlan{"plan-" + nonce, now.Add(15 * time.Minute).Format(time.RFC3339)}
	if s.writePrivate(slot, []byte(p.ref+" "+p.expiry)) != nil {
		return executorPlan{}, "unknown"
	}
	return p, ""
}

func (c executorConfig) plan(s RequestStore, m executorObject, rec QueueRequestRecord, retry string) executorObject {
	lock, err := s.lock(true)
	if err != nil {
		return executorError(m, "unknown")
	}
	defer releaseStoreLock(lock)
	slot := c.planSlot(rec, retry)
	p, code := s.loadExecutorPlan(slot, true)
	if code != "" {
		return executorError(m, code)
	}
	m["kind"] = "planned"
	m["plan_ref"], m["plan_digest"], m["expires_at"] = p.ref, p.digest(slot), p.expiry
	m["scope"] = []string{c.Target}
	return m
}

// authorize runs inside submitLocked's binding callback, before the first
// persistent effect, including when joining or reusing another request.
func (c executorConfig) authorize(ctx context.Context, s RequestStore, in IntakeRequest, rec QueueRequestRecord, retry string, refs executorRefs, key string, fence int64) string {
	fresh, refusal, err := prepareQueueRequest(ctx, in, nil)
	if err != nil {
		return "unknown"
	}
	if refusal != nil || fresh.Root != c.Root || fresh.Key != rec.Key {
		return "conflict"
	}
	current, err := readExecutorConfig(c.Path)
	if err != nil || current != c {
		return "denied"
	}
	slot := c.planSlot(rec, retry)
	p, code := s.loadExecutorPlan(slot, false)
	if code != "" {
		return code
	}
	if refs.plan != p.ref || refs.digest != p.digest(slot) {
		return "conflict"
	}
	// No caller-supplied path or principal. The installation owner publishes
	// one decision atomically, independently of plan issuance and registration.
	g, err := executorPrivateJSON(c.Path + ".approval")
	if err != nil || len(g) != 7 || g["principal"] != "uid:"+strconv.Itoa(os.Geteuid()) ||
		g["plan_ref"] != refs.plan || g["plan_digest"] != refs.digest || g["approval_ref"] != refs.approval ||
		g["key"] != key || g["fence"] != fence {
		return "denied"
	}
	until, err := time.Parse(time.RFC3339, strField(g, "expires_at"))
	limit, _ := time.Parse(time.RFC3339, p.expiry)
	now := time.Now()
	if err != nil || until.After(limit) {
		return "denied"
	}
	if !now.Before(until) || !now.Before(limit) {
		return "expired"
	}
	if ctx.Err() != nil {
		return "unknown"
	}
	return ""
}
