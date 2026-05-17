package orchestrator

import (
	"context"
	"fmt"
	"gishar/internal/llm"
	"gishar/internal/models"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Orchestrator struct {
	llmClient *llm.Client
}

func NewOrchestrator(llmClient *llm.Client) *Orchestrator {
	return &Orchestrator{llmClient: llmClient}
}

func (o *Orchestrator) SetProviders(p []llm.Provider) {
	o.llmClient.SetProviders(p)
}

func (o *Orchestrator) RunBatch(ctx context.Context, prompt string, count int, criteria []string, events chan<- models.OrchestratorEvent) (*models.BatchRequest, error) {
	batch := &models.BatchRequest{
		ID:                 uuid.New().String(),
		Prompt:             prompt,
		Count:              count,
		ValidationCriteria: criteria,
		CreatedAt:          time.Now(),
		Results:            make([]models.MockupResult, count),
	}

	sendEvent := func(evtType, msg, status string) {
		if events != nil {
			events <- models.OrchestratorEvent{
				Type:    evtType,
				Message: msg,
				Status:  status,
				Time:    time.Now(),
			}
		}
	}

	sendEvent("SYSTEM", fmt.Sprintf("Starting batch %s with %d candidates", batch.ID, count), "INFO")

	providers := o.llmClient.GetProviders()
	if len(providers) == 0 {
		sendEvent("SYSTEM", "No LLM providers configured", "ERROR")
		return nil, fmt.Errorf("no llm providers configured")
	}

	var wg sync.WaitGroup

	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			
			// Select generator model (round robin)
			genProvider := providers[idx%len(providers)]
			
			sendEvent("GENERATION", fmt.Sprintf("[%d] Generator %s starting...", idx, genProvider.Name()), "INFO")

			svg, notes, styles, err := genProvider.GenerateMockup(ctx, prompt, criteria)
			if err != nil {
				sendEvent("GENERATION", fmt.Sprintf("[%d] Error: %v", idx, err), "ERROR")
				return
			}

			sendEvent("GENERATION", fmt.Sprintf("[%d] Success by %s", idx, genProvider.Name()), "SUCCESS")

			result := models.MockupResult{
				ID:               uuid.New().String(),
				GeneratorModel:   genProvider.Name(),
				SVG:              svg,
				DesignNotes:      notes,
				StylesConsidered: styles,
				ValidationStatus: "Pending",
			}

			// Validation Quorum
			o.validateResult(ctx, &result, criteria, genProvider.Name(), sendEvent, idx)
			
			batch.Results[idx] = result
		}(i)
	}

	wg.Wait()
	sendEvent("SYSTEM", "Batch generation and validation complete", "SUCCESS")
	return batch, nil
}

func (o *Orchestrator) validateResult(ctx context.Context, result *models.MockupResult, criteria []string, generatorName string, sendEvent func(string, string, string), idx int) {
	var wg sync.WaitGroup
	var mu sync.Mutex

	passes := 0
	totalValidators := 0
	providers := o.llmClient.GetProviders()

	for _, provider := range providers {
		if provider.Name() == generatorName {
			continue // Skip the generator model
		}

		wg.Add(1)
		totalValidators++
		go func(p llm.Provider) {
			defer wg.Done()
			sendEvent("VALIDATION", fmt.Sprintf("[%d] Validator %s starting...", idx, p.Name()), "INFO")

			status, feedback, err := p.ValidateMockup(ctx, result.SVG, criteria)
			
			mu.Lock()
			defer mu.Unlock()
			
			report := models.ValidationReport{
				Model:    p.Name(),
				Status:   status,
				Feedback: feedback,
			}
			result.Validators = append(result.Validators, report)
			
			if status == "PASS" && err == nil {
				passes++
				sendEvent("VALIDATION", fmt.Sprintf("[%d] Validator %s: PASS", idx, p.Name()), "SUCCESS")
			} else {
				sendEvent("VALIDATION", fmt.Sprintf("[%d] Validator %s: FAIL", idx, p.Name()), "ERROR")
			}
		}(provider)
	}

	wg.Wait()

	if totalValidators > 0 && passes > totalValidators/2 {
		result.ValidationStatus = "Approved"
	} else {
		result.ValidationStatus = "Failed"
	}

	// Consolidate justification (simple version)
	for _, v := range result.Validators {
		result.JustificationAnalysis += fmt.Sprintf("[%s]: %s\n", v.Model, v.Feedback)
	}
}
