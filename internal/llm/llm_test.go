package llm

import (
	"testing"
)

func TestParseResponse(t *testing.T) {
	input := `Here is your mockup:
<svg width="100" height="100">
  <rect width="100" height="100" fill="red" />
</svg>

Notes: I used red for visibility.
Styles: Minimalist, Bold, Red`

	svg, notes, styles, err := parseResponse(input)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if svg != `<svg width="100" height="100">
  <rect width="100" height="100" fill="red" />
</svg>` {
		t.Errorf("unexpected svg: %s", svg)
	}

	if notes != "I used red for visibility." {
		t.Errorf("unexpected notes: %s", notes)
	}

	if len(styles) != 3 || styles[0] != "Minimalist" || styles[2] != "Red" {
		t.Errorf("unexpected styles: %v", styles)
	}
}
