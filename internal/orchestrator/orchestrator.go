package orchestrator

import (
	"context"
	"fmt"
	"gishar/internal/llm"
	"gishar/internal/models"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Orchestrator struct {
	llmClient *llm.Client
	sems      map[string]chan struct{}
	mu        sync.Mutex
}

func NewOrchestrator(llmClient *llm.Client) *Orchestrator {
	return &Orchestrator{
		llmClient: llmClient,
		sems:      make(map[string]chan struct{}),
	}
}

func (o *Orchestrator) getSem(group string) chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	if s, ok := o.sems[group]; ok {
		return s
	}

	// Define limits per group
	limit := 2 // Default for cloud/OpenRouter
	switch group {
	case "kratos", "ergaster":
		limit = 1
	case "openrouter":
		limit = 2
	case "anthropic", "gemini", "openai":
		limit = 5 // Higher limits for paid cloud direct
	}

	s := make(chan struct{}, limit)
	o.sems[group] = s
	return s
}

func (o *Orchestrator) SetProviders(p []llm.Provider) {
	o.llmClient.SetProviders(p)
}

func (o *Orchestrator) RunBatch(ctx context.Context, prompt string, count int, criteria []string, events chan<- models.OrchestratorEvent, serial bool) (*models.BatchRequest, error) {
	batch := &models.BatchRequest{
		ID:                 uuid.New().String(),
		Prompt:             prompt,
		Count:              count,
		ValidationCriteria: criteria,
		CreatedAt:          time.Now(),
		Results:            make([]models.MockupResult, 0),
		ApprovedModels:     []string{},
		ModelStats:         make(map[string]models.ModelStats),
	}

	sendEvent := func(evtType, msg, status string, candidateIdx int, progress float64, stage string) {
		log.Printf("[%s] %s (%s)", evtType, msg, status)
		if events != nil {
			events <- models.OrchestratorEvent{
				Type:          evtType,
				Message:       msg,
				Status:        status,
				Time:          time.Now(),
				CandidateID:   candidateIdx,
				Progress:      progress,
				TotalApproved: batch.ApprovedCount,
				Stage:         stage,
			}
		}
	}

	sendEvent("SYSTEM", fmt.Sprintf("Starting batch %s - Target: %d approved candidates (Serial: %v)", batch.ID, count, serial), "INFO", -1, 0, "INIT")
	sendEvent("PROGRESS", "BATCH_INIT", "INFO", count, 0, "INIT")

	providers := o.llmClient.GetProviders()
	if len(providers) == 0 {
		sendEvent("SYSTEM", "No LLM providers configured", "ERROR", -1, 0, "ERROR")
		return nil, fmt.Errorf("no llm providers configured")
	}

	if serial {
		// Serial mode: generate and validate each candidate until we have 'count' approved
		for batch.ApprovedCount < count {
			idx := len(batch.Results)
			// Only emit NEW_CANDIDATE for new candidates (not retries)
			if idx == batch.ApprovedCount {
				sendEvent("PROGRESS", "NEW_CANDIDATE", "INFO", idx, 0, "GENERATING")
			}
			result := o.processSerialCandidate(ctx, idx, providers, prompt, criteria, sendEvent)
			if result != nil {
				// Only add to Results if approved (serial mode keeps trying until approval)
				if result.ValidationStatus == "Approved" {
					batch.Results = append(batch.Results, *result)
					batch.ApprovedCount++
					batch.ApprovedModels = append(batch.ApprovedModels, result.GeneratorModel)
					sendEvent("SYSTEM", fmt.Sprintf("Progress: %d/%d approved candidates", batch.ApprovedCount, count), "INFO", -1, float64(batch.ApprovedCount)/float64(count), "COMPLETE")
				}
			}
			time.Sleep(1 * time.Second) // Cooldown between attempts
		}
	} else {
		// Parallel mode: generate all candidates concurrently, then validate
		var wg sync.WaitGroup
		var mu sync.Mutex

		// Launch generation for all candidates
		for i := 0; i < count; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				result := o.processParallelCandidate(ctx, idx, providers, prompt, criteria, sendEvent)
				mu.Lock()
				if result != nil {
					batch.Results = append(batch.Results, *result)
				}
				mu.Unlock()
			}(i)
		}
		wg.Wait()

		// Calculate approved count
		for _, r := range batch.Results {
			if r.ValidationStatus == "Approved" {
				batch.ApprovedCount++
			}
		}
	}

	sendEvent("SYSTEM", fmt.Sprintf("Batch complete: %d/%d candidates approved", batch.ApprovedCount, count), "SUCCESS", -1, 1.0, "COMPLETE")
	return batch, nil
}

// processSerialCandidate generates and validates a single candidate for serial mode
func (o *Orchestrator) processSerialCandidate(ctx context.Context, idx int, providers []llm.Provider, prompt string, criteria []string, sendEvent func(string, string, string, int, float64, string)) *models.MockupResult {
	genProvider := providers[idx%len(providers)]
	maxAttempts := 3
	startTime := time.Now()
	
	result := &models.MockupResult{
		ID:             uuid.New().String(),
		GeneratorModel: genProvider.Name(),
		Transcript:     []models.TranscriptEntry{},
		Attempts:       0,
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		// Check for cancellation
		select {
		case <-ctx.Done():
			result.Transcript = append(result.Transcript, models.TranscriptEntry{
				Timestamp: time.Now(),
				Stage:     "CANCEL",
				Model:     genProvider.Name(),
				Status:    "CANCELLED",
			})
			return result
		default:
		}

		// Generate mockup
		var svg, notes string
		var styles []string
		var err error

		attemptStart := time.Now()
		sem := o.getSem(genProvider.LimitGroup())
		select {
		case <-ctx.Done():
			return result
		case sem <- struct{}{}:
		}

		result.Transcript = append(result.Transcript, models.TranscriptEntry{
			Timestamp:   attemptStart,
			Stage:       "GENERATE",
			Model:       genProvider.Name(),
			Status:      "START",
			Message:     fmt.Sprintf("Attempt %d", attempt+1),
		})
		sendEvent("GENERATION", fmt.Sprintf("[%d] Attempt %d: %s generating...", idx, attempt+1, genProvider.Name()), "INFO", idx, 0.2, "GENERATING")
		svg, notes, styles, err = genProvider.GenerateMockup(ctx, prompt, criteria)
		<-sem

		if err != nil {
			result.Transcript = append(result.Transcript, models.TranscriptEntry{
				Timestamp:   time.Now(),
				Stage:       "GENERATE",
				Model:       genProvider.Name(),
				Status:      "FAIL",
				Message:     err.Error(),
				DurationSec: time.Since(attemptStart).Seconds(),
			})
			sendEvent("GENERATION", fmt.Sprintf("[%d] Generation failed: %v", idx, err), "ERROR", idx, 0, "ERROR")
			continue
		}
		result.Attempts++

		result.Transcript = append(result.Transcript, models.TranscriptEntry{
			Timestamp:   time.Now(),
			Stage:       "GENERATE",
			Model:       genProvider.Name(),
			Status:      "SUCCESS",
			DurationSec: time.Since(attemptStart).Seconds(),
		})
		sendEvent("GENERATION", fmt.Sprintf("[%d] Mockup generated", idx), "SUCCESS", idx, 0.5, "VALIDATING")

		result.SVG = svg
		result.DesignNotes = notes
		result.StylesConsidered = styles
		result.ValidationStatus = "Pending"

		// Validate
		status := o.validateSingleCandidate(ctx, result, criteria, genProvider.Name(), sendEvent, idx)
		if status == "PASS" {
			result.Transcript = append(result.Transcript, models.TranscriptEntry{
				Timestamp:   time.Now(),
				Stage:       "VALIDATE",
				Model:       "quorum",
				Status:      "PASS",
				DurationSec: time.Since(attemptStart).Seconds(),
			})
			result.ValidationStatus = "Approved"
			sendEvent("SYSTEM", fmt.Sprintf("[%d] APPROVED by quorum", idx), "SUCCESS", idx, 1.0, "COMPLETE")
			result.TotalTime = time.Since(startTime).Seconds()
			return result
		}
		sendEvent("SYSTEM", fmt.Sprintf("[%d] Validation failed, retrying...", idx), "INFO", idx, 0.3, "GENERATING")
	}

	// All attempts exhausted
	result.Transcript = append(result.Transcript, models.TranscriptEntry{
		Timestamp: time.Now(),
		Stage:     "VALIDATE",
		Model:     "quorum",
		Status:    "FAIL",
		Message:   fmt.Sprintf("All %d attempts exhausted", maxAttempts),
	})
	result.ValidationStatus = "Failed"
	result.TotalTime = time.Since(startTime).Seconds()
	sendEvent("SYSTEM", fmt.Sprintf("[%d] All attempts exhausted, marking as failed", idx), "ERROR", idx, 1.0, "COMPLETE")
	return result
}

// processParallelCandidate generates a single candidate for parallel mode
func (o *Orchestrator) processParallelCandidate(ctx context.Context, idx int, providers []llm.Provider, prompt string, criteria []string, sendEvent func(string, string, string, int, float64, string)) *models.MockupResult {
	genProvider := providers[idx%len(providers)]
	startTime := time.Now()

	// Check for cancellation
	select {
	case <-ctx.Done():
		return nil
	default:
	}

	// Jittered delay
	select {
	case <-time.After(time.Duration(idx) * 300 * time.Millisecond):
	case <-ctx.Done():
		return nil
	}

	var svg, notes string
	var styles []string
	var err error

	maxRetries := 3
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*attempt) * 5 * time.Second)
		}

		sem := o.getSem(genProvider.LimitGroup())
		select {
		case <-ctx.Done():
			return nil
		case sem <- struct{}{}:
		}

		svg, notes, styles, err = genProvider.GenerateMockup(ctx, prompt, criteria)
		<-sem

		if err == nil {
			break
		}
		if strings.Contains(err.Error(), "429") {
			continue
		}
		if attempt >= 1 {
			return nil
		}
	}

	sendEvent("GENERATION", fmt.Sprintf("[%d] Generated by %s", idx, genProvider.Name()), "SUCCESS", idx, 0.5, "VALIDATING")

	result := &models.MockupResult{
		ID:            uuid.New().String(),
		GeneratorModel: genProvider.Name(),
		SVG:           svg,
		DesignNotes:   notes,
		StylesConsidered: styles,
		ValidationStatus: "Pending",
		Transcript: []models.TranscriptEntry{
			{Timestamp: startTime, Stage: "GENERATE", Model: genProvider.Name(), Status: "SUCCESS"},
		},
		Attempts: 1,
	}

	o.validateResult(ctx, result, criteria, genProvider.Name(), sendEvent, idx)
	result.TotalTime = time.Since(startTime).Seconds()
	return result
}

// validateSingleCandidate validates a candidate and returns the final decision
func (o *Orchestrator) validateSingleCandidate(ctx context.Context, result *models.MockupResult, criteria []string, generatorName string, sendEvent func(string, string, string, int, float64, string), idx int) string {
	passCount := 0
	totalValidators := 0
	providers := o.llmClient.GetProviders()

	for _, provider := range providers {
		if provider.Name() == generatorName {
			continue
		}

		status, _, err := o.callValidator(ctx, provider, result.SVG, criteria, sendEvent, idx)
		totalValidators++

		if err == nil && strings.Contains(strings.ToUpper(status), "PASS") {
			passCount++
			sendEvent("VALIDATION", fmt.Sprintf("[%d] %s: PASS", idx, provider.Name()), "SUCCESS", idx, float64(passCount)/float64(totalValidators+1), "VALIDATING")
		} else {
			sendEvent("VALIDATION", fmt.Sprintf("[%d] %s: FAIL", idx, provider.Name()), "ERROR", idx, float64(passCount)/float64(totalValidators+1), "VALIDATING")
		}
	}

	if totalValidators > 0 && passCount > totalValidators/2 {
		return "PASS"
	}
	return "FAIL"
}

// validateResult runs concurrent validation for parallel mode
func (o *Orchestrator) validateResult(ctx context.Context, result *models.MockupResult, criteria []string, generatorName string, sendEvent func(string, string, string, int, float64, string), idx int) {
	passCount := 0
	var mu sync.Mutex
	providers := o.llmClient.GetProviders()

	for _, provider := range providers {
		if provider.Name() == generatorName {
			continue
		}

		go func(p llm.Provider) {
			status, feedback, err := o.callValidator(ctx, p, result.SVG, criteria, sendEvent, idx)
			mu.Lock()
			defer mu.Unlock()

			report := models.ValidationReport{
				Model:    p.Name(),
				Status:   "FAIL",
				Feedback: feedback,
			}
			if err == nil && strings.Contains(strings.ToUpper(status), "PASS") {
				report.Status = "PASS"
				passCount++
			}
			result.Validators = append(result.Validators, report)
		}(provider)
	}

	// Wait briefly for validation to start
	time.Sleep(500 * time.Millisecond)

	if passCount > 0 {
		result.ValidationStatus = "Approved"
	} else {
		result.ValidationStatus = "Pending" // Will be finalized when validators complete
	}
}

func (o *Orchestrator) callValidator(ctx context.Context, provider llm.Provider, svg string, criteria []string, sendEvent func(string, string, string, int, float64, string), idx int) (string, string, error) {
	maxRetries := 2
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 3 * time.Second)
		}

		sem := o.getSem(provider.LimitGroup())
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case sem <- struct{}{}:
		}

		status, feedback, err := provider.ValidateMockup(ctx, svg, criteria)
		<-sem

		if err == nil || !strings.Contains(err.Error(), "429") {
			return status, feedback, err
		}
	}
	return "", "", fmt.Errorf("max retries exceeded")
}