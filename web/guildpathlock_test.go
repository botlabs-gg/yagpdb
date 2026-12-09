package web

import (
	"strconv"
	"sync"
	"testing"
)

func TestGuildPathLocksAreRemovedWhenUnused(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := lockGuildPath("1:/path/" + strconv.Itoa(i%10))
			unlock()
		}()
	}
	wg.Wait()

	guildPathLocks.Lock()
	defer guildPathLocks.Unlock()
	if n := len(guildPathLocks.m); n != 0 {
		t.Fatalf("expected no locks left, got %d", n)
	}
}
