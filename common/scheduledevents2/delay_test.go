package scheduledevents2

import (
	"math"
	"testing"
	"time"
)

func TestDelayDoesNotOverflow(t *testing.T) {
	if got := Delay(90, time.Second); got != 90*time.Second {
		t.Fatalf("got %v", got)
	}
	if got := Delay(math.MaxInt64, time.Minute); got <= 0 {
		t.Fatalf("huge delay overflowed to %v", got)
	}
	if got := Delay(math.MinInt64, time.Second); got >= 0 {
		t.Fatalf("huge negative delay overflowed to %v", got)
	}
	if After(math.MaxInt64/2, time.Second).Before(time.Now().Add(100 * 365 * 24 * time.Hour)) {
		t.Fatal("huge delay scheduled in the near term")
	}
}
