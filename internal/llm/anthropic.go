package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type AnthropicProvider struct {
	APIKey string
	Model  string
}

type anthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	Messages  []anthropicMessage `json:"messages"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicResponse struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
}

func (p *AnthropicProvider) Name() string {
	return "Anthropic-" + p.Model
}

func (p *AnthropicProvider) GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error) {
	systemPrompt := "You are a UI/UX designer. Generate an SVG mockup based on the user prompt. " +
		"Adhere to these criteria: " + strings.Join(criteria, ", ") + ". " +
		"Provide the SVG code and design notes including visual styles considered. " +
		"Format: <svg>...</svg>\nNotes: ...\nStyles: style1, style2"

	reqBody, _ := json.Marshal(anthropicRequest{
		Model:     p.Model,
		MaxTokens: 4096,
		Messages: []anthropicMessage{
			{Role: "user", Content: systemPrompt + "\n\nUser prompt: " + prompt},
		},
	})

	req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.anthropic.com/v1/messages", bytes.NewBuffer(reqBody))
	req.Header.Set("x-api-key", p.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", nil, fmt.Errorf("anthropic api error: %d", resp.StatusCode)
	}

	var anthResp anthropicResponse
	if err := json.NewDecoder(resp.Body).Decode(&anthResp); err != nil {
		return "", "", nil, err
	}

	if len(anthResp.Content) == 0 {
		return "", "", nil, fmt.Errorf("empty response from anthropic")
	}

	return parseResponse(anthResp.Content[0].Text)
}

func (p *AnthropicProvider) ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error) {
	prompt := fmt.Sprintf("Does this SVG adhere to these criteria: %s?\n\nSVG:\n%s\n\nReply with PASS or FAIL and a brief reason.", strings.Join(criteria, ", "), svg)

	reqBody, _ := json.Marshal(anthropicRequest{
		Model:     p.Model,
		MaxTokens: 1024,
		Messages: []anthropicMessage{
			{Role: "user", Content: prompt},
		},
	})

	req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.anthropic.com/v1/messages", bytes.NewBuffer(reqBody))
	req.Header.Set("x-api-key", p.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", error(err)
	}
	defer resp.Body.Close()

	var anthResp anthropicResponse
	json.NewDecoder(resp.Body).Decode(&anthResp)

	text := anthResp.Content[0].Text
	status := "FAIL"
	if strings.Contains(strings.ToUpper(text), "PASS") {
		status = "PASS"
	}

	return status, text, nil
}

func parseResponse(text string) (string, string, []string, error) {
	// Simple parsing logic
	svgStart := strings.Index(text, "<svg")
	svgEnd := strings.Index(text, "</svg>")
	if svgStart == -1 || svgEnd == -1 {
		return "", "", nil, fmt.Errorf("svg not found in response")
	}
	svg := text[svgStart : svgEnd+6]

	lowerText := strings.ToLower(text)
	notesIdx := strings.Index(lowerText, "notes:")
	stylesIdx := strings.Index(lowerText, "styles:")

	notes := ""
	if notesIdx != -1 {
		end := len(text)
		if stylesIdx != -1 && stylesIdx > notesIdx {
			end = stylesIdx
		}
		notes = strings.TrimSpace(text[notesIdx+6 : end])
	}

	styles := []string{}
	if stylesIdx != -1 {
		stylesStr := text[stylesIdx+7:]
		parts := strings.Split(stylesStr, ",")
		for _, p := range parts {
			s := strings.TrimSpace(p)
			if s != "" {
				styles = append(styles, s)
			}
		}
	}

	return svg, notes, styles, nil
}

func NewAnthropicProvider(apiKey string, model string) *AnthropicProvider {
	if model == "" {
		model = "claude-3-5-sonnet-20240620"
	}
	return &AnthropicProvider{APIKey: apiKey, Model: model}
}
