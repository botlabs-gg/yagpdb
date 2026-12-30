package moderation

import (
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

type fakeBotState struct {
	dstate.StateTracker
	member *dstate.MemberState
}

func (f *fakeBotState) GetMember(int64, int64) *dstate.MemberState {
	return f.member
}

func TestCanEditOverwrites(t *testing.T) {
	const guildID, channelID, roleID, botID = 1, 2, 3, 4
	const viewAndManage = discordgo.PermissionViewChannel | discordgo.PermissionManageRoles

	cases := []struct {
		name        string
		perms       int64
		denied      int64
		channelType discordgo.ChannelType
		hidden      bool
		expected    bool
	}{
		{"text", viewAndManage, 0, discordgo.ChannelTypeGuildText, false, true},
		{"not in state", viewAndManage, 0, discordgo.ChannelTypeGuildText, true, false},
		{"not in state as admin", discordgo.PermissionAdministrator, 0, discordgo.ChannelTypeGuildText, true, false},
		{"view denied", viewAndManage, discordgo.PermissionViewChannel, discordgo.ChannelTypeGuildCategory, false, false},
		{"no manage roles", discordgo.PermissionViewChannel, 0, discordgo.ChannelTypeGuildText, false, false},
		{"voice without connect", viewAndManage, 0, discordgo.ChannelTypeGuildVoice, false, false},
		{"voice with connect", viewAndManage | discordgo.PermissionVoiceConnect, 0, discordgo.ChannelTypeGuildVoice, false, true},
		{"admin", discordgo.PermissionAdministrator, discordgo.PermissionViewChannel, discordgo.ChannelTypeGuildVoice, false, true},
	}

	oldState, oldUser := bot.State, common.BotUser
	defer func() { bot.State, common.BotUser = oldState, oldUser }()

	common.BotUser = &discordgo.User{ID: botID}
	bot.State = &fakeBotState{member: &dstate.MemberState{
		GuildID: guildID,
		User:    discordgo.User{ID: botID},
		Member:  &dstate.MemberFields{Roles: []int64{roleID}},
	}}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			channel := dstate.ChannelState{
				ID: channelID, GuildID: guildID, Type: c.channelType,
				PermissionOverwrites: []discordgo.PermissionOverwrite{{ID: guildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: c.denied}},
			}
			gs := &dstate.GuildSet{
				GuildState: dstate.GuildState{ID: guildID},
				Roles:      []discordgo.Role{{ID: roleID, Permissions: c.perms}},
			}
			if !c.hidden {
				gs.Channels = []dstate.ChannelState{channel}
			}

			if got := canEditOverwrites(gs, channel); got != c.expected {
				t.Errorf("got %t, expected %t", got, c.expected)
			}
		})
	}
}
