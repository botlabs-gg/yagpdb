package youtube

import (
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

func TestGuildFromReadyIsNotTreatedAsMissingChannel(t *testing.T) {
	gs := &dstate.GuildSet{GuildState: *dstate.GuildStateFromDgo(&discordgo.Guild{ID: 1, Unavailable: true})}

	cs, available := stateAnnouncementChannel(gs, 2)
	if available {
		t.Fatal("a guild stub from READY must be reported unavailable, its channels aren't loaded yet")
	}
	if cs != nil {
		t.Fatal("expected no channel for an unavailable guild")
	}
}

func TestAnnouncementChannelFromState(t *testing.T) {
	gs := &dstate.GuildSet{
		GuildState: *dstate.GuildStateFromDgo(&discordgo.Guild{ID: 1}),
		Channels:   []dstate.ChannelState{{ID: 2, GuildID: 1}},
		Threads:    []dstate.ChannelState{{ID: 3, GuildID: 1}},
	}

	for _, id := range []int64{2, 3} {
		cs, available := stateAnnouncementChannel(gs, id)
		if !available || cs == nil || cs.ID != id {
			t.Fatalf("channel %d: got %v, available %v", id, cs, available)
		}
	}

	cs, available := stateAnnouncementChannel(gs, 4)
	if !available || cs != nil {
		t.Fatalf("expected a missing channel in an available guild, got %v, available %v", cs, available)
	}
}
