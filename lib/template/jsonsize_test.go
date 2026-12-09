package template

import (
	"strings"
	"testing"
)

func TestEstimateDecodedJSONSize(t *testing.T) {
	tiny := "[" + strings.Repeat(`{"a":1},`, 999) + `{"a":1}]`
	if got := estimateDecodedJSONSize(tiny); got < 1000*(decodedObjectSize+decodedFirstEntrySize) {
		t.Fatalf("expected tiny objects to be charged for their maps, got %d", got)
	}

	text := `{"s":"` + strings.Repeat("x", 100000) + `"}`
	if got := estimateDecodedJSONSize(text); got > len(text)+1000 {
		t.Fatalf("expected a long string to cost about its length, got %d for %d bytes", got, len(text))
	}

	quoted := `{"s":"[{:,\"}]"}`
	if got := estimateDecodedJSONSize(quoted); got != len(quoted)+decodedObjectSize+decodedFirstEntrySize {
		t.Fatalf("expected structure inside strings to be ignored, got %d", got)
	}
}
