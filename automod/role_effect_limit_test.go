package automod

import (
	"sync/atomic"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

func TestIsRoleEffectType(t *testing.T) {
	cases := map[int]bool{309: true, 312: true, 302: false, 1: false, 999999: false}
	for typeID, want := range cases {
		if got := isRoleEffectType(typeID); got != want {
			t.Errorf("isRoleEffectType(%d) = %v, want %v", typeID, got, want)
		}
	}
}

func TestGiveRoleSkipsRoleTheMemberAlreadyHas(t *testing.T) {
	ctx := &TriggeredRuleData{MS: &dstate.MemberState{Member: &dstate.MemberFields{Roles: []int64{5}}}}

	// with no discord session, any request would panic, so returning cleanly means none was made
	if err := (&GiveRoleEffect{}).Apply(ctx, &GiveRoleEffectData{Role: 5}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRoleEffectCounterIsSharedAcrossClones(t *testing.T) {
	ctx := &TriggeredRuleData{RoleEffectsApplied: new(atomic.Int32)}
	clone := ctx.Clone()
	clone.RoleEffectsApplied.Add(3)

	if got := ctx.RoleEffectsApplied.Load(); got != 3 {
		t.Fatalf("clones must count against the same event limit, got %d", got)
	}
}
