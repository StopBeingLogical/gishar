package llm

import (
	"context"
	"sync"
)

type Provider interface {
	Name() string
	GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error)
	ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error)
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
