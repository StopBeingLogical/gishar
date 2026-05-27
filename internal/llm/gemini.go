package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type GeminiProvider struct {
	APIKey string
	Model  string
}

type geminiRequest struct {
	Contents []geminiContent `json:"contents"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func (p *GeminiProvider) Name() string {
	return "Gemini-" + p.Model
}

func (p *GeminiProvider) LimitGroup() string {
	return "gemini"
}

func (p *GeminiProvider) GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error) {
	systemPrompt := "You are a UI/UX designer. Generate an SVG mockup based on the user prompt. " +
		"Adhere to these criteria: " + strings.Join(criteria, ", ") + ". " +
		"Provide the SVG code and design notes including visual styles considered. " +
		"Format: <svg>...</svg>\nNotes: ...\nStyles: style1, style2"

	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", p.Model, p.APIKey)

	reqBody, _ := json.Marshal(geminiRequest{
		Contents: []geminiContent{
			{Parts: []geminiPart{{Text: systemPrompt + "\n\nUser prompt: " + prompt}}},
		},
	})

	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", nil, fmt.Errorf("gemini api error: %d", resp.StatusCode)
	}

	var geminiResp geminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return "", "", nil, err
	}

	if len(geminiResp.Candidates) == 0 || len(geminiResp.Candidates[0].Content.Parts) == 0 {
		return "", "", nil, fmt.Errorf("empty response from gemini")
	}

	return parseResponse(geminiResp.Candidates[0].Content.Parts[0].Text)
}

func (p *GeminiProvider) ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error) {
	prompt := fmt.Sprintf("Does this SVG adhere to these criteria: %s?\n\nSVG:\n%s\n\nReply with PASS or FAIL and a brief reason.", strings.Join(criteria, ", "), svg)

	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", p.Model, p.APIKey)

	reqBody, _ := json.Marshal(geminiRequest{
		Contents: []geminiContent{
			{Parts: []geminiPart{{Text: prompt}}},
		},
	})

	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var geminiResp geminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return "", "", err
	}

	if len(geminiResp.Candidates) == 0 || len(geminiResp.Candidates[0].Content.Parts) == 0 {
		return "FAIL", "Empty response from Gemini", nil
	}

	text := geminiResp.Candidates[0].Content.Parts[0].Text
	status := "FAIL"
	if strings.Contains(strings.ToUpper(text), "PASS") {
		status = "PASS"
	}

	return status, text, nil
}

func (p *GeminiProvider) Preheat(ctx context.Context) error {
	return nil
}

func NewGeminiProvider(apiKey string, model string) *GeminiProvider {
	if model == "" {
		model = "gemini-1.5-pro"
	}
	return &GeminiProvider{APIKey: apiKey, Model: model}
}
