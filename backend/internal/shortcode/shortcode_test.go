package shortcode

import (
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	const count = 10000
	seen := make(map[string]struct{}, count)

	for i := 0; i < count; i++ {
		code, err := Generate(DefaultLength)
		if err != nil {
			t.Fatalf("Generate failed: %v", err)
		}
		if len(code) != DefaultLength {
			t.Fatalf("expected length %d, got %d (%q)", DefaultLength, len(code), code)
		}
		for _, ch := range code {
			if !strings.ContainsRune(Alphabet, ch) {
				t.Fatalf("invalid character %q in generated code %q", ch, code)
			}
		}
		if _, dup := seen[code]; dup {
			t.Fatalf("unexpected collision after %d samples: %q", i, code)
		}
		seen[code] = struct{}{}
	}
}
