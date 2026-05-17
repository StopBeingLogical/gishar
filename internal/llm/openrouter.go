package llm

import (
	"context"
	"encoding/json"
	"net/http"
)

type OpenRouterProvider struct {
	APIKey string
	Model  string
}

func (p *OpenRouterProvider) Name() string {
	return "OpenRouter-" + p.Model
}

func (p *OpenRouterProvider) GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error) {
	// OpenRouter is OpenAI-compatible
	provider := &OpenAIProvider{
		BaseURL: "https://openrouter.ai/api/v1",
		APIKey:  p.APIKey,
		Model:   p.Model,
		IsLocal: false,
	}
	return provider.GenerateMockup(ctx, prompt, criteria)
}

func (p *OpenRouterProvider) ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error) {
	provider := &OpenAIProvider{
		BaseURL: "https://openrouter.ai/api/v1",
		APIKey:  p.APIKey,
		Model:   p.Model,
		IsLocal: false,
	}
	return provider.ValidateMockup(ctx, svg, criteria)
}

func NewOpenRouterProvider(apiKey string, model string) *OpenRouterProvider {
	if model == "" {
		model = "google/gemma-2-9b-it:free" // Default reliable free model
	}
	return &OpenRouterProvider{APIKey: apiKey, Model: model}
}

type OpenRouterModel struct {
	ID            string
	Name          string
	ContextLength int
	Description   string
}

type openRouterModelsResponse struct {
	Data []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Description   string `json:"description"`
		ContextLength int    `json:"context_length"`
		Pricing       struct {
			Prompt     string `json:"prompt"`
			Completion string `json:"completion"`
		} `json:"pricing"`
	} `json:"data"`
}

func DiscoverFreeModels() ([]OpenRouterModel, error) {
	resp, err := http.Get("https://openrouter.ai/api/v1/models")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var data openRouterModelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	freeModels := []OpenRouterModel{}
	for _, m := range data.Data {
		if m.Pricing.Prompt == "0" && m.Pricing.Completion == "0" {
			freeModels = append(freeModels, OpenRouterModel{
				ID:            m.ID,
				Name:          m.Name,
				Description:   m.Description,
				ContextLength: m.ContextLength,
			})
		}
	}
	return freeModels, nil
}
