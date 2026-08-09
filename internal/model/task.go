package model

import "time"

// TaskStatus is the lifecycle state of a background organize job.
type TaskStatus string

const (
	TaskPending    TaskStatus = "pending"
	TaskRunning    TaskStatus = "running"
	TaskCancelling TaskStatus = "cancelling" // cancel requested, finishing current file first
	TaskCancelled  TaskStatus = "cancelled"
	TaskCompleted  TaskStatus = "completed"
	// TaskCompletedWithWarnings is a run that finished (not cancelled) but
	// some files failed to organize - fewer than the FailureRatioThreshold
	// fraction of them. See task.Manager.run for exactly how this is
	// decided.
	TaskCompletedWithWarnings TaskStatus = "completed_with_warnings"
	TaskFailed                TaskStatus = "failed"
)

// Task is one "organize this folder" background job.
type Task struct {
	ID             string     `json:"id"`
	FolderPath     string     `json:"folderPath"`
	SeriesTitle    string     `json:"seriesTitle,omitempty"`
	Status         TaskStatus `json:"status"`
	Error          string     `json:"error,omitempty"`
	TotalFiles     int        `json:"totalFiles"`
	ProcessedFiles int        `json:"processedFiles"`
	CurrentFile    string     `json:"currentFile,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	StartedAt      *time.Time `json:"startedAt,omitempty"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
}

// TaskLogEntry is one line of a task's progress log, persisted so the
// frontend can show what happened even after the task finishes.
type TaskLogEntry struct {
	ID        int64     `json:"id"`
	TaskID    string    `json:"taskId"`
	Timestamp time.Time `json:"timestamp"`
	Kind      string    `json:"kind"` // "info" | "file" | "warning" | "error"
	Message   string    `json:"message"`
	File      string    `json:"file,omitempty"`
}
