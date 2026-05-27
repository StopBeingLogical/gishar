package models

import "time"

type BatchRequest struct {
	ID                    string             `json:"id"`
	Prompt                string             `json:"prompt"`
	Count                 int                `json:"count"`
	ValidationCriteria    []string           `json:"validation_criteria"`
	CreatedAt             time.Time          `json:"created_at"`
	Results               []MockupResult     `json:"results"`
	ApprovedCount         int                `json:"approved_count"`    // Number of approved candidates
	ApprovedModels        []string           `json:"approved_models"`   // Models that produced approved results
	// Settings used for this batch
	LocalOnly             bool               `json:"local_only"`
	EnablePaid            bool               `json:"enable_paid"`
	Serial                bool               `json:"serial"`
	BenchmarkProvider     string             `json:"benchmark_provider"`
	TotalDuration         float64            `json:"total_duration"`    // Total batch time in seconds
	ModelStats            map[string]ModelStats `json:"model_stats,omitempty"` // Stats per model
}

type MockupResult struct {
	ID                    string             `json:"id"`
	GeneratorModel        string             `json:"generator_model"`
	SVG                   string             `json:"svg"`
	DesignNotes           string             `json:"design_notes"`
	StylesConsidered      []string           `json:"styles_considered"`
	ValidationStatus      string             `json:"validation_status"` // "Pending", "Approved", "Failed"
	JustificationAnalysis string             `json:"justification_analysis"`
	Validators            []ValidationReport `json:"validators"`
	Progress              float64            `json:"progress"`      // 0.0 to 1.0
	Attempts              int                `json:"attempts"`      // Number of generation attempts
	TotalTime             float64            `json:"total_time"`    // Total time in seconds
	Transcript            []TranscriptEntry  `json:"transcript"`    // Detailed log of operations
}

// TranscriptEntry records each operation for a candidate
type TranscriptEntry struct {
	Timestamp   time.Time `json:"timestamp"`
	Stage       string    `json:"stage"`        // "GENERATE", "VALIDATE", "RETRY"
	Model       string    `json:"model"`
	Status      string    `json:"status"`       // "START", "SUCCESS", "FAIL", "PASS", "RETRY"
	Message     string    `json:"message"`
	DurationSec float64   `json:"duration_sec"`
}

// ModelStats tracks performance metrics for a model
type ModelStats struct {
	UsageCount    int     `json:"usage_count"`
	PassCount     int     `json:"pass_count"`
	FailCount     int     `json:"fail_count"`
	TotalDuration float64 `json:"total_duration"`
	TotalTokens   int     `json:"total_tokens"`
}

type ValidationReport struct {
	Model    string `json:"model"`
	Status   string `json:"status"` // "PASS", "FAIL"
	Feedback string `json:"feedback"`
}

// OrchestratorEvent is now enhanced with Stage for finer-grained progress
type OrchestratorEvent struct {
	Type         string    `json:"type"`          // "GENERATION", "VALIDATION", "SYSTEM", "PROGRESS"
	Message      string    `json:"message"`
	Status       string    `json:"status"`        // "INFO", "SUCCESS", "ERROR"
	Time         time.Time `json:"time"`
	CandidateID  int       `json:"candidate_idx"` // Index of the candidate (0 to count-1)
	Progress     float64   `json:"progress"`      // Overall progress for this candidate
	TotalApproved int      `json:"total_approved"`  // Running total of approved candidates
	Stage        string    `json:"stage"`         // "INIT", "GENERATING", "VALIDATING", "COMPLETE"
}

type Settings struct {
	OpenRouterKey string `json:"open_router_key"`
}

type QueuedJob struct {
	ID                string    `json:"id"`
	Prompt            string    `json:"prompt"`
	Count             int       `json:"count"`
	Criteria          []string  `json:"criteria"`
	LocalOnly         bool      `json:"local_only"`
	EnablePaid        bool      `json:"enable_paid"`
	Serial            bool      `json:"serial"`
	BenchmarkProvider string    `json:"benchmark_provider"` // "none", "kratos", "ergaster", "openrouter_random"
	Status            string    `json:"status"`             // "Pending", "Active", "Cancelled"
	CreatedAt         time.Time `json:"created_at"`
	ApprovedCount     int       `json:"approved_count"`     // Running count for serial mode
}

// JobState tracks an active generation for UI persistence
type JobState struct {
	Active         bool      `json:"active"`
	BatchID        string    `json:"batch_id"`
	Prompt         string    `json:"prompt"`
	TargetCount    int       `json:"target_count"`
	Approved       int       `json:"approved"`
	CandidateIdx   int       `json:"candidate_idx"`
	StartedAt      time.Time `json:"started_at"`
	// Current candidate info
	CurrentModel   string    `json:"current_model,omitempty"`
	CurrentStage   string    `json:"current_stage,omitempty"`
	CurrentProgress float64  `json:"current_progress,omitempty"`
	Attempts       int       `json:"attempts,omitempty"`
}