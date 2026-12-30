package bot

import (
	"encoding/json"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

type fakeGuildState struct {
	dstate.StateTracker
	gs *dstate.GuildSet
}

func (f *fakeGuildState) GetGuild(int64) *dstate.GuildSet {
	return f.gs
}

func TestAdminOrPermInteraction(t *testing.T) {
	const guildID, visibleChannel, hiddenChannel, roleID = 1, 2, 3, 4

	cases := []struct {
		name         string
		channelID    int64
		serverPerms  int64
		channelPerms int64
		needed       int64
		expected     bool
	}{
		{"hidden channel, admin", hiddenChannel, discordgo.PermissionAdministrator, 0, discordgo.PermissionBanMembers, true},
		{"hidden channel, server wide perm", hiddenChannel, discordgo.PermissionKickMembers, discordgo.PermissionKickMembers, discordgo.PermissionKickMembers, true},
		{"hidden channel, missing perm", hiddenChannel, 0, discordgo.PermissionSendMessages, discordgo.PermissionKickMembers, false},
		{"hidden channel, channel perm denied", hiddenChannel, discordgo.PermissionManageMessages, 0, discordgo.PermissionManageMessages, false},
		{"hidden channel, channel perm allowed", hiddenChannel, 0, discordgo.PermissionManageMessages, discordgo.PermissionManageMessages, true},
		{"hidden channel, manage roles denied in channel", hiddenChannel, discordgo.PermissionManageRoles, 0, discordgo.PermissionManageRoles, true},
		{"hidden channel, manage roles only allowed in channel", hiddenChannel, 0, discordgo.PermissionManageRoles, discordgo.PermissionManageRoles, false},
		{"visible channel uses state", visibleChannel, discordgo.PermissionManageMessages, 0, discordgo.PermissionManageMessages, true},
	}

	oldState := State
	defer func() { State = oldState }()

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			State = &fakeGuildState{gs: &dstate.GuildSet{
				GuildState: dstate.GuildState{ID: guildID},
				Channels:   []dstate.ChannelState{{ID: visibleChannel}},
				Roles:      []discordgo.Role{{ID: roleID, Permissions: c.serverPerms}},
			}}

			got, err := AdminOrPermInteraction(&discordgo.Interaction{
				GuildID:   guildID,
				ChannelID: c.channelID,
				Member:    &discordgo.Member{User: &discordgo.User{ID: 5}, Roles: []int64{roleID}, Permissions: c.channelPerms},
			}, c.needed)
			if err != nil {
				t.Fatal(err)
			}

			if got != c.expected {
				t.Errorf("got %t, expected %t", got, c.expected)
			}
		})
	}
}

func TestInteractionMemberPermissionsDecode(t *testing.T) {
	var member discordgo.Member
	if err := json.Unmarshal([]byte(`{"user":{"id":"5"},"roles":[],"permissions":"8192"}`), &member); err != nil {
		t.Fatal(err)
	}

	if member.Permissions != discordgo.PermissionManageMessages {
		t.Fatalf("unexpected permissions: %d", member.Permissions)
	}
}
