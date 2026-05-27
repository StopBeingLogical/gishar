package llm

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type Provider interface {
	Name() string
	LimitGroup() string
	GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error)
	ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error)
	Preheat(ctx context.Context) error
}

type Client struct {
	Providers []Provider
	mu        sync.Mutex
}

func NewClient(providers ...Provider) *Client {
	return &Client{Providers: providers}
}

func (c *Client) SetProviders(providers []Provider) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Providers = providers
}

func (c *Client) GetProviders() []Provider {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Return a copy to avoid race conditions during iteration
	p := make([]Provider, len(c.Providers))
	copy(p, c.Providers)
	return p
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
