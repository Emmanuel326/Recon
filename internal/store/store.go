package store

import (
	"encoding/json"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

// ── Bucket Names ──────────────────────────────────────

var (
	bucketJobs  = []byte("jobs")
	bucketTasks = []byte("tasks")
	bucketBrief = []byte("briefs")
)

// ── Store ─────────────────────────────────────────────

type Store struct {
	db *bolt.DB
}

func New(path string) (*Store, error) {
	db, err := bolt.Open(path, 0600, &bolt.Options{
		Timeout: 1 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to open store at %s: %w", path, err)
	}

	// if bucket setup fails, close db before returning
	// to prevent file descriptor leak
	err = db.Update(func(tx *bolt.Tx) error {
		for _, bucket := range [][]byte{bucketJobs, bucketTasks, bucketBrief} {
			if _, err := tx.CreateBucketIfNotExists(bucket); err != nil {
				return fmt.Errorf("failed to create bucket %s: %w", bucket, err)
			}
		}
		return nil
	})
	if err != nil {
		// explicit close — do not leak fd if setup fails
		if closeErr := db.Close(); closeErr != nil {
			return nil, fmt.Errorf("store setup failed: %w, also failed to close db: %v", err, closeErr)
		}
		return nil, fmt.Errorf("failed to initialise buckets: %w", err)
	}

	return &Store{db: db}, nil
}

// Close must always be deferred by the caller
func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("failed to close store: %w", err)
	}
	return nil
}

// ── Job Operations ────────────────────────────────────

func (s *Store) SaveJob(job *Job) error {
	if job == nil {
		return fmt.Errorf("cannot save nil job")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketJobs)
		data, err := json.Marshal(job)
		if err != nil {
			return fmt.Errorf("failed to marshal job %s: %w", job.ID, err)
		}
		if err := b.Put([]byte(job.ID), data); err != nil {
			return fmt.Errorf("failed to write job %s to store: %w", job.ID, err)
		}
		return nil
	})
}

func (s *Store) GetJob(id string) (*Job, error) {
	if id == "" {
		return nil, fmt.Errorf("job id cannot be empty")
	}
	var job Job
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketJobs)
		data := b.Get([]byte(id))
		if data == nil {
			return fmt.Errorf("job %s not found", id)
		}
		if err := json.Unmarshal(data, &job); err != nil {
			return fmt.Errorf("failed to unmarshal job %s: %w", id, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (s *Store) ListJobs() ([]*Job, error) {
	var jobs []*Job
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketJobs)
		return b.ForEach(func(k, v []byte) error {
			var job Job
			if err := json.Unmarshal(v, &job); err != nil {
				// log corrupt record but do not halt full list
				return fmt.Errorf("corrupt job record %s: %w", k, err)
			}
			jobs = append(jobs, &job)
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list jobs: %w", err)
	}
	return jobs, nil
}

// ── Task Operations ───────────────────────────────────

func (s *Store) SaveTask(task *Task) error {
	if task == nil {
		return fmt.Errorf("cannot save nil task")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketTasks)
		data, err := json.Marshal(task)
		if err != nil {
			return fmt.Errorf("failed to marshal task %s: %w", task.ID, err)
		}
		if err := b.Put([]byte(task.ID), data); err != nil {
			return fmt.Errorf("failed to write task %s to store: %w", task.ID, err)
		}
		return nil
	})
}

func (s *Store) GetTask(id string) (*Task, error) {
	if id == "" {
		return nil, fmt.Errorf("task id cannot be empty")
	}
	var task Task
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketTasks)
		data := b.Get([]byte(id))
		if data == nil {
			return fmt.Errorf("task %s not found", id)
		}
		if err := json.Unmarshal(data, &task); err != nil {
			return fmt.Errorf("failed to unmarshal task %s: %w", id, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &task, nil
}

func (s *Store) GetTasksByJob(jobID string) ([]*Task, error) {
	if jobID == "" {
		return nil, fmt.Errorf("jobID cannot be empty")
	}
	var tasks []*Task
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketTasks)
		return b.ForEach(func(k, v []byte) error {
			var task Task
			if err := json.Unmarshal(v, &task); err != nil {
				// skip corrupt record, do not halt full scan
				return fmt.Errorf("corrupt task record %s: %w", k, err)
			}
			if task.JobID == jobID {
				tasks = append(tasks, &task)
			}
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get tasks for job %s: %w", jobID, err)
	}
	return tasks, nil
}

// ── Brief Operations ──────────────────────────────────

func (s *Store) SaveBrief(session *BriefSession) error {
	if session == nil {
		return fmt.Errorf("cannot save nil brief session")
	}
	if session.JobID == "" {
		return fmt.Errorf("brief session must have a jobID")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketBrief)
		data, err := json.Marshal(session)
		if err != nil {
			return fmt.Errorf("failed to marshal brief for job %s: %w", session.JobID, err)
		}
		if err := b.Put([]byte(session.JobID), data); err != nil {
			return fmt.Errorf("failed to write brief for job %s to store: %w", session.JobID, err)
		}
		return nil
	})
}

func (s *Store) GetBrief(jobID string) (*BriefSession, error) {
	if jobID == "" {
		return nil, fmt.Errorf("jobID cannot be empty")
	}
	var session BriefSession
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketBrief)
		data := b.Get([]byte(jobID))
		if data == nil {
			return fmt.Errorf("brief for job %s not found", jobID)
		}
		if err := json.Unmarshal(data, &session); err != nil {
			return fmt.Errorf("failed to unmarshal brief for job %s: %w", jobID, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &session, nil
}
