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

func (p *OpenRouterProvider) LimitGroup() string {
	return "openrouter"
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

func (p *OpenRouterProvider) Preheat(ctx context.Context) error {
	return nil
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
	Pricing       struct {
		Prompt     string `json:"prompt"`
		Completion string `json:"completion"`
	}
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
	models, err := DiscoverAllModels()
	if err != nil {
		return nil, err
	}
	freeModels := []OpenRouterModel{}
	for _, m := range models {
		if m.Pricing.Prompt == "0" && m.Pricing.Completion == "0" {
			freeModels = append(freeModels, m)
		}
	}
	return freeModels, nil
}

func DiscoverAllModels() ([]OpenRouterModel, error) {
	resp, err := http.Get("https://openrouter.ai/api/v1/models")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var data openRouterModelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	result := []OpenRouterModel{}
	for _, m := range data.Data {
		result = append(result, OpenRouterModel{
			ID:            m.ID,
			Name:          m.Name,
			Description:   m.Description,
			ContextLength: m.ContextLength,
			Pricing:       m.Pricing,
		})
	}
	return result, nil
}
