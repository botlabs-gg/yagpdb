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

func TestEditableOverwritePerms(t *testing.T) {
	const guildID, channelID, roleID, botID = 1, 2, 3, 4
	const send, speak = discordgo.PermissionSendMessages, discordgo.PermissionVoiceSpeak
	const wanted = send | speak
	const viewAndManage = discordgo.PermissionViewChannel | discordgo.PermissionManageRoles

	const text, voice = discordgo.ChannelTypeGuildText, discordgo.ChannelTypeGuildVoice

	cases := []struct {
		name        string
		perms       int64
		allowed     int64
		denied      int64
		channelType discordgo.ChannelType
		hidden      bool
		expected    int64
	}{
		{"has everything", viewAndManage | wanted, 0, 0, text, false, wanted},
		{"not in state", viewAndManage | wanted, 0, 0, text, true, 0},
		{"not in state as admin", discordgo.PermissionAdministrator, 0, 0, text, true, 0},
		{"view denied", viewAndManage | wanted, 0, discordgo.PermissionViewChannel, text, false, 0},
		{"no manage roles", discordgo.PermissionViewChannel | wanted, 0, 0, text, false, 0},
		{"manage roles denied in channel", viewAndManage | wanted, 0, discordgo.PermissionManageRoles, text, false, 0},
		{"lacks speak", viewAndManage | send, 0, 0, text, false, send},
		{"send denied in channel", viewAndManage | wanted, 0, send, text, false, speak},
		{"speak only allowed in channel", viewAndManage | send, speak, 0, text, false, wanted},
		{"lacks speak but manage roles allowed in channel", viewAndManage | send, discordgo.PermissionManageRoles, 0, text, false, wanted},
		{"voice without connect", viewAndManage | wanted, 0, 0, voice, false, 0},
		{"voice with connect", viewAndManage | wanted | discordgo.PermissionVoiceConnect, 0, 0, voice, false, wanted},
		{"admin", discordgo.PermissionAdministrator, 0, discordgo.PermissionManageRoles, voice, false, wanted},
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
				PermissionOverwrites: []discordgo.PermissionOverwrite{{ID: guildID, Type: discordgo.PermissionOverwriteTypeRole, Allow: c.allowed, Deny: c.denied}},
			}
			gs := &dstate.GuildSet{
				GuildState: dstate.GuildState{ID: guildID},
				Roles:      []discordgo.Role{{ID: roleID, Permissions: c.perms}},
			}
			if !c.hidden {
				gs.Channels = []dstate.ChannelState{channel}
			}

			if got := editableOverwritePerms(gs, channel, wanted); got != c.expected {
				t.Errorf("got %d, expected %d", got, c.expected)
			}
		})
	}
}
