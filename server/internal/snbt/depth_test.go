package snbt

import (
	"strings"
	"testing"
)

func TestParseCompoundArgumentDepthCap(t *testing.T) {
	// Valid moderate nesting succeeds.
	valid := strings.Repeat("{a:", 32) + "1" + strings.Repeat("}", 32)
	if _, _, err := ParseCompoundArgument(valid, 0); err != nil {
		t.Fatalf("moderate nesting failed: %v", err)
	}

	cases := []struct {
		name  string
		input string
	}{
		{"deep_compounds", strings.Repeat("{a:", maxSNBTDepth+16) + "1" + strings.Repeat("}", maxSNBTDepth+16)},
		{"deep_lists", "{a:" + strings.Repeat("[", maxSNBTDepth+16) + "1" + strings.Repeat("]", maxSNBTDepth+16) + "}"},
		{"deep_operations", "{a:" + strings.Repeat("bool(", maxSNBTDepth+16) + "1" + strings.Repeat(")", maxSNBTDepth+16) + "}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ParseCompoundArgument(tc.input, 0); err == nil {
				t.Fatalf("%s unexpectedly succeeded", tc.name)
			}
		})
	}
}
