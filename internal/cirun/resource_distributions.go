package cirun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// ResourceDistribution describes waited step usage. Child coverage is OS-dependent.
type ResourceDistribution struct {
	Step      string             `json:"step"`
	WorkerKey string             `json:"worker_key"`
	Workers   *WorkerBudget      `json:"worker_budget"`
	CPU       TimingDistribution `json:"cpu_time"`
	RSS       ByteDistribution   `json:"peak_rss_bytes"`
	Excluded  map[string]int     `json:"excluded_by_reason"`
}

type ByteDistribution struct {
	Count int    `json:"count"`
	P50   *int64 `json:"p50"`
	P95   *int64 `json:"p95"`
}

func byteDistribution(values []int64) ByteDistribution {
	slices.Sort(values)
	out := ByteDistribution{Count: len(values)}
	if len(values) >= 3 {
		v := values[(len(values)*50+99)/100-1]
		out.P50 = &v
	}
	if len(values) >= 20 {
		v := values[(len(values)*95+99)/100-1]
		out.P95 = &v
	}
	return out
}

func describeStepResources(runs []Report) []ResourceDistribution {
	type bucket struct {
		row ResourceDistribution
		cpu []time.Duration
		rss []int64
	}
	groups := map[string]*bucket{}
	var keys []string
	for _, r := range runs {
		for _, step := range r.Steps {
			var workerKey string
			if step.WorkerBudget != nil {
				b, _ := json.Marshal(step.WorkerBudget)
				sum := sha256.Sum256(b)
				workerKey = hex.EncodeToString(sum[:])
			} else {
				workerKey = "unknown"
			}
			key := step.Name + "\x00" + workerKey
			group := groups[key]
			if group == nil {
				group = &bucket{row: ResourceDistribution{Step: step.Name, WorkerKey: workerKey, Workers: step.WorkerBudget, Excluded: map[string]int{}}}
				groups[key] = group
				keys = append(keys, key)
			}
			if step.WorkerBudget == nil {
				group.row.Excluded["worker_budget_unknown"]++
				continue
			}
			// Ordinary steps without a reuse declaration still have wait evidence.
			if step.Reuse != nil && step.Reuse.Disposition != "executed" && step.Reuse.Disposition != "bypassed" {
				group.row.Excluded["execution_not_observed"]++
				continue
			}
			usage := step.OSWaitResources
			if usage == nil || usage.CollectionStatus != "available" {
				group.row.Excluded["resources_unavailable"]++
				continue
			}
			user, uerr := time.ParseDuration(usage.UserCPU)
			system, serr := time.ParseDuration(usage.SystemCPU)
			if uerr != nil || serr != nil || user < 0 || system < 0 || user+system < user {
				group.row.Excluded["cpu_unknown"]++
			} else {
				group.cpu = append(group.cpu, user+system)
			}
			if usage.PeakRSSBytes == nil || *usage.PeakRSSBytes < 0 {
				group.row.Excluded["rss_unknown"]++
			} else {
				group.rss = append(group.rss, *usage.PeakRSSBytes)
			}
		}
	}
	slices.Sort(keys)
	result := make([]ResourceDistribution, 0, len(keys))
	for _, key := range keys {
		group := groups[key]
		group.row.CPU = distribution(group.cpu)
		group.row.RSS = byteDistribution(group.rss)
		result = append(result, group.row)
	}
	return result
}
