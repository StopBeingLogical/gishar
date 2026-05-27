package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type OpenAIProvider struct {
	BaseURL   string
	APIKey    string
	Model     string
	IsLocal   bool
	GroupName string
}

func (p *OpenAIProvider) LimitGroup() string {
	if p.GroupName != "" {
		return p.GroupName
	}
	if p.IsLocal {
		return "local"
	}
	return "openai"
}

type openaiRequest struct {
	Model    string          `json:"model"`
	Messages []openaiMessage `json:"messages"`
}

type openaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openaiResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func (p *OpenAIProvider) Name() string {
	if p.IsLocal {
		return p.Model
	}
	return "OpenAI-" + p.Model
}

func (p *OpenAIProvider) GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error) {
	systemPrompt := "You are a UI/UX designer. Generate an SVG mockup based on the user prompt. " +
		"Adhere to these criteria: " + strings.Join(criteria, ", ") + ". " +
		"Provide the SVG code and design notes including visual styles considered. " +
		"Format: <svg>...</svg>\nNotes: ...\nStyles: style1, style2"

	url := p.BaseURL + "/chat/completions"

	reqBody, _ := json.Marshal(openaiRequest{
		Model: p.Model,
		Messages: []openaiMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: prompt},
		},
	})

	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&errResp)
		if errResp.Error.Message != "" {
			return "", "", nil, fmt.Errorf("openai api error %d: %s", resp.StatusCode, errResp.Error.Message)
		}
		return "", "", nil, fmt.Errorf("openai api error: %d", resp.StatusCode)
	}

	var oaResp openaiResponse
	if err := json.NewDecoder(resp.Body).Decode(&oaResp); err != nil {
		return "", "", nil, err
	}

	if len(oaResp.Choices) == 0 {
		return "", "", nil, fmt.Errorf("empty response from openai")
	}

	return parseResponse(oaResp.Choices[0].Message.Content)
}

func (p *OpenAIProvider) ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error) {
	prompt := fmt.Sprintf("Does this SVG adhere to these criteria: %s?\n\nSVG:\n%s\n\nReply with PASS or FAIL and a brief reason.", strings.Join(criteria, ", "), svg)

	url := p.BaseURL + "/chat/completions"

	reqBody, _ := json.Marshal(openaiRequest{
		Model: p.Model,
		Messages: []openaiMessage{
			{Role: "user", Content: prompt},
		},
	})

	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var oaResp openaiResponse
	if err := json.NewDecoder(resp.Body).Decode(&oaResp); err != nil {
		return "", "", err
	}

	if len(oaResp.Choices) == 0 {
		return "FAIL", "Empty response from OpenAI", nil
	}

	text := oaResp.Choices[0].Message.Content
	status := "FAIL"
	if strings.Contains(strings.ToUpper(text), "PASS") {
		status = "PASS"
	}

	return status, text, nil
}

func (p *OpenAIProvider) Preheat(ctx context.Context) error {
	if !p.IsLocal {
		return nil
	}
	url := p.BaseURL + "/chat/completions"
	reqBody, _ := json.Marshal(openaiRequest{
		Model: p.Model,
		Messages: []openaiMessage{
			{Role: "user", Content: "preheat"},
		},
	})
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")
	
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func NewOpenAIProvider(baseURL, apiKey, model string, isLocal bool, groupName string) *OpenAIProvider {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return &OpenAIProvider{BaseURL: baseURL, APIKey: apiKey, Model: model, IsLocal: isLocal, GroupName: groupName}
}
