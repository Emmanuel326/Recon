package pipeline

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Emmanuel326/recon/internal/store"
)

// ── Diff Models ───────────────────────────────────────

type ChangeSignificance string

const (
	SignificanceHigh   ChangeSignificance = "high"
	SignificanceMedium ChangeSignificance = "medium"
	SignificanceLow    ChangeSignificance = "low"
)

type Change struct {
	Field       string             `json:"field"`
	Before      interface{}        `json:"before"`
	After       interface{}        `json:"after"`
	Delta       string             `json:"delta"`
	Significance ChangeSignificance `json:"significance"`
}

type TargetDiff struct {
	URL       string    `json:"url"`
	Changes   []Change  `json:"changes"`
	NoChanges bool      `json:"no_changes"`
}

type DiffResult struct {
	JobA        string       `json:"job_a"`
	JobB        string       `json:"job_b"`
	DiffedAt    time.Time    `json:"diffed_at"`
	Targets     []TargetDiff `json:"targets"`
	TotalChanges int         `json:"total_changes"`
}

// ── Diff Stage ────────────────────────────────────────

type DiffStage struct {
	st *store.Store
}

func NewDiffStage(st *store.Store) (*DiffStage, error) {
	if st == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}
	return &DiffStage{st: st}, nil
}

// Run compares extracted data between two jobs
// pure Go — no LLM required
// jobAID is the baseline, jobBID is the comparison
func (d *DiffStage) Run(jobAID, jobBID string) (*DiffResult, error) {
	if jobAID == "" {
		return nil, fmt.Errorf("jobAID cannot be empty")
	}
	if jobBID == "" {
		return nil, fmt.Errorf("jobBID cannot be empty")
	}
	if jobAID == jobBID {
		return nil, fmt.Errorf("jobAID and jobBID cannot be the same job")
	}

	// verify both jobs exist
	jobA, err := d.st.GetJob(jobAID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve job A (%s): %w", jobAID, err)
	}
	jobB, err := d.st.GetJob(jobBID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve job B (%s): %w", jobBID, err)
	}

	// load tasks for both jobs
	tasksA, err := d.st.GetTasksByJob(jobA.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve tasks for job A: %w", err)
	}
	tasksB, err := d.st.GetTasksByJob(jobB.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve tasks for job B: %w", err)
	}

	// index tasks by URL for fast lookup
	indexA, err := indexTasksByURL(tasksA)
	if err != nil {
		return nil, fmt.Errorf("failed to index job A tasks: %w", err)
	}
	indexB, err := indexTasksByURL(tasksB)
	if err != nil {
		return nil, fmt.Errorf("failed to index job B tasks: %w", err)
	}

	result := &DiffResult{
		JobA:     jobAID,
		JobB:     jobBID,
		DiffedAt: time.Now(),
	}

	// compare each URL present in job B against job A baseline
	for url, taskB := range indexB {
		taskA, exists := indexA[url]

		if !exists {
			// URL is new in job B — flag as new target
			result.Targets = append(result.Targets, TargetDiff{
				URL: url,
				Changes: []Change{
					{
						Field:        "target",
						Before:       nil,
						After:        url,
						Delta:        "new target added",
						Significance: SignificanceMedium,
					},
				},
			})
			result.TotalChanges++
			continue
		}

		// both jobs have this URL — compare extracted data
		targetDiff, err := d.compareTargets(url, taskA, taskB)
		if err != nil {
			return nil, fmt.Errorf("failed to diff target %s: %w", url, err)
		}

		result.Targets = append(result.Targets, targetDiff)
		result.TotalChanges += len(targetDiff.Changes)
	}

	// flag URLs present in job A but missing in job B
	for url := range indexA {
		if _, exists := indexB[url]; !exists {
			result.Targets = append(result.Targets, TargetDiff{
				URL: url,
				Changes: []Change{
					{
						Field:        "target",
						Before:       url,
						After:        nil,
						Delta:        "target removed",
						Significance: SignificanceMedium,
					},
				},
			})
			result.TotalChanges++
		}
	}

	return result, nil
}

// compareTargets diffs the extracted JSON of two tasks for the same URL
func (d *DiffStage) compareTargets(
	url string,
	taskA *store.Task,
	taskB *store.Task,
) (TargetDiff, error) {
	diff := TargetDiff{URL: url}

	// if neither has extracted data — nothing to diff
	if taskA.Extracted == "" && taskB.Extracted == "" {
		diff.NoChanges = true
		return diff, nil
	}

	// if only one side has extracted data
	if taskA.Extracted == "" {
		diff.Changes = append(diff.Changes, Change{
			Field:        "extracted",
			Before:       nil,
			After:        "data present",
			Delta:        "extraction added",
			Significance: SignificanceLow,
		})
		return diff, nil
	}
	if taskB.Extracted == "" {
		diff.Changes = append(diff.Changes, Change{
			Field:        "extracted",
			Before:       "data present",
			After:        nil,
			Delta:        "extraction missing in job B",
			Significance: SignificanceLow,
		})
		return diff, nil
	}

	// parse both extracted JSON blobs into flat maps
	mapA, err := flattenJSON(taskA.Extracted)
	if err != nil {
		return diff, fmt.Errorf("failed to flatten job A extracted data for %s: %w", url, err)
	}
	mapB, err := flattenJSON(taskB.Extracted)
	if err != nil {
		return diff, fmt.Errorf("failed to flatten job B extracted data for %s: %w", url, err)
	}

	// compare all keys in B against A
	for key, valB := range mapB {
		valA, exists := mapA[key]
		if !exists {
			diff.Changes = append(diff.Changes, Change{
				Field:        key,
				Before:       nil,
				After:        valB,
				Delta:        "field added",
				Significance: classifySignificance(key),
			})
			continue
		}

		strA := fmt.Sprintf("%v", valA)
		strB := fmt.Sprintf("%v", valB)

		if strA != strB {
			diff.Changes = append(diff.Changes, Change{
				Field:        key,
				Before:       valA,
				After:        valB,
				Delta:        computeDelta(strA, strB),
				Significance: classifySignificance(key),
			})
		}
	}

	// flag keys present in A but missing in B
	for key, valA := range mapA {
		if _, exists := mapB[key]; !exists {
			diff.Changes = append(diff.Changes, Change{
				Field:        key,
				Before:       valA,
				After:        nil,
				Delta:        "field removed",
				Significance: classifySignificance(key),
			})
		}
	}

	if len(diff.Changes) == 0 {
		diff.NoChanges = true
	}

	return diff, nil
}

// indexTasksByURL builds a URL → Task map for fast lookup
func indexTasksByURL(tasks []*store.Task) (map[string]*store.Task, error) {
	index := make(map[string]*store.Task, len(tasks))
	for _, t := range tasks {
		if t == nil {
			return nil, fmt.Errorf("nil task found in task list")
		}
		if t.Target.URL == "" {
			return nil, fmt.Errorf("task %s has empty URL", t.ID)
		}
		index[t.Target.URL] = t
	}
	return index, nil
}

// flattenJSON converts a JSON string into a flat key→value map
// nested keys are dot-separated e.g. "pricing.pro_tier"
func flattenJSON(raw string) (map[string]interface{}, error) {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse JSON for flattening: %w", err)
	}

	flat := make(map[string]interface{})
	flattenMap("", parsed, flat)
	return flat, nil
}

// flattenMap recursively flattens nested maps with dot notation
func flattenMap(prefix string, src map[string]interface{}, dst map[string]interface{}) {
	for k, v := range src {
		fullKey := k
		if prefix != "" {
			fullKey = prefix + "." + k
		}

		switch val := v.(type) {
		case map[string]interface{}:
			flattenMap(fullKey, val, dst)
		default:
			dst[fullKey] = val
		}
	}
}

// classifySignificance assigns significance based on field name keywords
func classifySignificance(field string) ChangeSignificance {
	lower := strings.ToLower(field)

	highKeywords := []string{"price", "pricing", "cost", "hire", "hiring", "jobs", "engineer"}
	for _, kw := range highKeywords {
		if strings.Contains(lower, kw) {
			return SignificanceHigh
		}
	}

	mediumKeywords := []string{"feature", "product", "launch", "announce", "partner"}
	for _, kw := range mediumKeywords {
		if strings.Contains(lower, kw) {
			return SignificanceMedium
		}
	}

	return SignificanceLow
}

// computeDelta produces a human readable change description
func computeDelta(before, after string) string {
	if before == "" {
		return fmt.Sprintf("added: %s", after)
	}
	if after == "" {
		return fmt.Sprintf("removed: %s", before)
	}
	return fmt.Sprintf("%s → %s", before, after)
}
