package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Emmanuel326/recon/internal/store"
	"gopkg.in/yaml.v3"
)

// JobFile is the raw YAML structure before $file resolution
type JobFile struct {
	Job struct {
		Name        string                  `yaml:"name"`
		Workers     int                     `yaml:"workers"`
		Synthesizer store.SynthesizerConfig `yaml:"synthesizer"`
	} `yaml:"job"`
	Targets []RawTarget `yaml:"targets"`
}

// RawTarget allows either an inline target or a $file pointer
type RawTarget struct {
	// $file pointer
	File string `yaml:"$file"`

	// inline target fields
	URL     string            `yaml:"url"`
	Goal    string            `yaml:"goal"`
	Output  store.OutputSchema   `yaml:"output"`
	Browser store.BrowserProfile `yaml:"browser"`
}

// Parse reads, validates and resolves a recon YAML config file
func Parse(path string) (*store.JobConfig, error) {
	if path == "" {
		return nil, fmt.Errorf("config path cannot be empty")
	}

	// clean path to prevent directory traversal
	cleanPath := filepath.Clean(path)

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file %s: %w", cleanPath, err)
	}

	var raw JobFile
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse YAML config %s: %w", cleanPath, err)
	}

	if err := validateJobFile(&raw); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	// resolve all targets including $file pointers
	targets, err := resolveTargets(raw.Targets, filepath.Dir(cleanPath))
	if err != nil {
		return nil, fmt.Errorf("failed to resolve targets: %w", err)
	}

	config := &store.JobConfig{
		Name:        strings.TrimSpace(raw.Job.Name),
		Workers:     raw.Job.Workers,
		Targets:     targets,
		Synthesizer: raw.Job.Synthesizer,
	}

	return config, nil
}

// validateJobFile checks required fields before any processing
func validateJobFile(raw *JobFile) error {
	if strings.TrimSpace(raw.Job.Name) == "" {
		return fmt.Errorf("job.name is required")
	}
	if raw.Job.Workers <= 0 {
		return fmt.Errorf("job.workers must be greater than 0")
	}
	if raw.Job.Workers > 50 {
		return fmt.Errorf("job.workers cannot exceed 50")
	}
	if len(raw.Targets) == 0 {
		return fmt.Errorf("at least one target is required")
	}
	return nil
}

// resolveTargets expands $file pointers into inline targets
// basDir is the directory of the parent config file
func resolveTargets(raw []RawTarget, baseDir string) ([]store.Target, error) {
	var targets []store.Target

	for i, rt := range raw {
		if rt.File != "" {
			// $file pointer — load and merge
			resolved, err := resolveFilePointer(rt.File, baseDir)
			if err != nil {
				return nil, fmt.Errorf("target[%d] $file error: %w", i, err)
			}
			targets = append(targets, resolved...)
			continue
		}

		// inline target — validate and add
		if err := validateTarget(rt, i); err != nil {
			return nil, err
		}

		targets = append(targets, store.Target{
			URL:     strings.TrimSpace(rt.URL),
			Goal:    strings.TrimSpace(rt.Goal),
			Output:  rt.Output,
			Browser: rt.Browser,
		})
	}

	if len(targets) == 0 {
		return nil, fmt.Errorf("no valid targets found after resolving all $file pointers")
	}

	return targets, nil
}

// resolveFilePointer loads an external target list YAML file
func resolveFilePointer(filePath string, baseDir string) ([]store.Target, error) {
	if filePath == "" {
		return nil, fmt.Errorf("$file path cannot be empty")
	}

	// resolve relative to parent config location
	fullPath := filepath.Clean(filepath.Join(baseDir, filePath))

	// prevent directory traversal outside baseDir
	if !strings.HasPrefix(fullPath, filepath.Clean(baseDir)) {
		return nil, fmt.Errorf("$file path %s escapes base directory — possible path traversal", filePath)
	}

	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read $file %s: %w", fullPath, err)
	}

	var targets []store.Target
	if err := yaml.Unmarshal(data, &targets); err != nil {
		return nil, fmt.Errorf("failed to parse $file %s: %w", fullPath, err)
	}

	if len(targets) == 0 {
		return nil, fmt.Errorf("$file %s contains no targets", fullPath)
	}

	// validate each resolved target
	for i, t := range targets {
		rt := RawTarget{
			URL:     t.URL,
			Goal:    t.Goal,
			Output:  t.Output,
			Browser: t.Browser,
		}
		if err := validateTarget(rt, i); err != nil {
			return nil, fmt.Errorf("$file %s — %w", fullPath, err)
		}
	}

	return targets, nil
}

// validateTarget checks a single target has required fields
func validateTarget(rt RawTarget, index int) error {
	if strings.TrimSpace(rt.URL) == "" {
		return fmt.Errorf("target[%d] url is required", index)
	}
	if strings.TrimSpace(rt.Goal) == "" {
		return fmt.Errorf("target[%d] goal is required", index)
	}
	return nil
}
