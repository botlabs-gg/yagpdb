package botrest

import (
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

func TestChannelAgeRestriction(t *testing.T) {
	guild := func(restricted bool) *dstate.GuildSet {
		gs := &dstate.GuildSet{
			GuildState: dstate.GuildState{ID: 1, Available: true},
			Channels: []dstate.ChannelState{
				{ID: 10, Type: discordgo.ChannelTypeGuildText},
				{ID: 11, Type: discordgo.ChannelTypeGuildText, NSFW: true},
			},
			Threads: []dstate.ChannelState{
				{ID: 20, Type: discordgo.ChannelTypeGuildPublicThread, ParentID: 11},
			},
		}
		if restricted {
			gs.NSFWLevel = discordgo.GuildNSFWLevelAgeRestricted
		}
		return gs
	}

	unavailable := guild(false)
	unavailable.Available = false

	cases := []struct {
		name    string
		gs      *dstate.GuildSet
		channel int64
		want    ChannelAgeRestriction
	}{
		{"guild not in state", nil, 10, ChannelAgeRestriction{}},
		{"guild unavailable", unavailable, 10, ChannelAgeRestriction{}},
		{"channel not in state", guild(false), 99, ChannelAgeRestriction{}},
		{"plain channel", guild(false), 10, ChannelAgeRestriction{Found: true}},
		{"age restricted channel", guild(false), 11, ChannelAgeRestriction{Found: true, Restricted: true}},
		{"age restricted server", guild(true), 10, ChannelAgeRestriction{Found: true, Restricted: true}},
		{"thread of an age restricted channel", guild(false), 20, ChannelAgeRestriction{Found: true, Restricted: true}},
	}
	for _, c := range cases {
		if got := channelAgeRestriction(c.gs, c.channel); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
