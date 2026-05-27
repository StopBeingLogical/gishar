package llm

import (
	"context"
	"fmt"
)

type MockProvider struct {
	ID string
}

func (p *MockProvider) Name() string {
	return "Mock-" + p.ID
}

func (p *MockProvider) LimitGroup() string {
	return "mock"
}

func (p *MockProvider) GenerateMockup(ctx context.Context, prompt string, criteria []string) (string, string, []string, error) {
	// 16:9 ratio: 1600x900
	svg := fmt.Sprintf(`<svg viewBox="0 0 1600 900" xmlns="http://www.w3.org/2000/svg">
  <rect width="1600" height="900" fill="#1e2030" rx="8" />
  
  <!-- Överkant (Top Action Bar) -->
  <rect width="1600" height="40" fill="#3b4261" rx="4" />
  <text x="20" y="26" fill="#89ddff" font-family="'Cascadia Code NF', monospace" font-size="16">File  Edit  View  Tools  Search  Help</text>
  <text x="1580" y="26" fill="#89ddff" font-family="'Cascadia Code NF', monospace" font-size="16" text-anchor="end">Gishur Ny Design Studio</text>
  
  <!-- Main Workspace -->
  <rect x="100" y="100" width="1400" height="700" fill="#212736" stroke="#89ddff" stroke-width="2" rx="4" />
  
  <!-- Window Title -->
  <rect x="100" y="100" width="1400" height="40" fill="#89ddff" rx="2" />
  <text x="120" y="126" fill="#1e2030" font-family="'Cascadia Code NF', monospace" font-size="16" font-weight="bold">Candidate [%s]: %s</text>
  
  <!-- Code Content -->
  <text x="130" y="180" fill="#c0caf5" font-family="'Cascadia Code NF', monospace" font-size="16">01 // Agentic Mockup Generation Loop</text>
  <text x="130" y="210" fill="#c0caf5" font-family="'Cascadia Code NF', monospace" font-size="16">02 func Generate() {</text>
  <text x="130" y="240" fill="#769ff0" font-family="'Cascadia Code NF', monospace" font-size="16">03     prompt := "%s"</text>
  <text x="130" y="270" fill="#c0caf5" font-family="'Cascadia Code NF', monospace" font-size="16">04     fmt.Println("Vibe coding in progress...")</text>
  <text x="130" y="300" fill="#c0caf5" font-family="'Cascadia Code NF', monospace" font-size="16">05 }</text>
  
  <!-- Bas (Bottom Status Bar) -->
  <rect y="860" width="1600" height="40" fill="#3b4261" rx="4" />
  <text x="20" y="886" fill="#89ddff" font-family="'Cascadia Code NF', monospace" font-size="16">F1 Help | Ln 1, Col 1 | UTF-8 | 16:9 1600x900</text>
</svg>`, p.ID, prompt, prompt)
	
	return svg, "Modern CUA layout with 16:9 ratio and Cascadia Code NF typography.", []string{"Modern CUA", "16:9", "Cascadia Code NF", "Tokyo Night"}, nil
}

func (p *MockProvider) ValidateMockup(ctx context.Context, svg string, criteria []string) (string, string, error) {
	return "PASS", "The mockup looks great (this is a mock validation).", nil
}

func (p *MockProvider) Preheat(ctx context.Context) error {
	return nil
}

func NewMockProvider(id string) *MockProvider {
	return &MockProvider{ID: id}
}
