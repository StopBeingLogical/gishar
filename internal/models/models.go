package models

import "time"

type BatchRequest struct {
	ID                 string             `json:"id"`
	Prompt             string             `json:"prompt"`
	Count              int                `json:"count"`
	ValidationCriteria []string           `json:"validation_criteria"`
	CreatedAt          time.Time          `json:"created_at"`
	Results            []MockupResult     `json:"results"`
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
}

type ValidationReport struct {
	Model    string `json:"model"`
	Status   string `json:"status"` // "PASS", "FAIL"
	Feedback string `json:"feedback"`
}

type OrchestratorEvent struct {
	Type    string    `json:"type"`    // "GENERATION", "VALIDATION", "SYSTEM"
	Message string    `json:"message"`
	Status  string    `json:"status"`  // "INFO", "SUCCESS", "ERROR"
	Time    time.Time `json:"time"`
}

type Settings struct {
	OpenRouterKey string `json:"open_router_key"`
}
