package moderation

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

type fakeBotState struct {
	dstate.StateTracker
	gs     *dstate.GuildSet
	member *dstate.MemberState
}

func (f *fakeBotState) GetGuild(int64) *dstate.GuildSet {
	return f.gs
}

func (f *fakeBotState) GetMember(int64, int64) *dstate.MemberState {
	return f.member
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestRefreshMuteOverrideForChannel(t *testing.T) {
	const guildID, channelID, roleID, botID, muteRoleID, categoryID = 1, 2, 3, 4, 5, 6
	const send = discordgo.PermissionSendMessages
	const embed = discordgo.PermissionEmbedLinks
	const viewAndManage = discordgo.PermissionViewChannel | discordgo.PermissionManageRoles
	const all = MuteDeniedChannelPerms

	type update struct{ Allow, Deny int64 }

	cases := []struct {
		name           string
		perms          int64
		denied         int64
		deniedCategory int64
		hiddenCategory bool
		hidden         bool
		current        *update
		rejectDeny     int64 // updates denying any of these are rejected
		expected       []update
	}{
		{name: "accepted", perms: viewAndManage | all, expected: []update{{0, all}}},
		{name: "accepted without having the perms", perms: viewAndManage, expected: []update{{0, all}}},
		{name: "retries with the perms the bot has", perms: viewAndManage | send, rejectDeny: all &^ send, expected: []update{{0, all}, {0, send}}},
		{name: "retries without the perms denied in the category", perms: viewAndManage | all, deniedCategory: send, rejectDeny: send, expected: []update{{0, all}, {0, all &^ send}}},
		{name: "category not in state", perms: viewAndManage | send, hiddenCategory: true, rejectDeny: all &^ send, expected: []update{{0, all}, {0, send}}},
		{name: "retry already applied", perms: viewAndManage | send, current: &update{0, send}, rejectDeny: all &^ send, expected: []update{{0, all}}},
		{name: "nothing to retry with", perms: viewAndManage, rejectDeny: all, expected: []update{{0, all}}},
		{name: "rejected despite having the perms", perms: viewAndManage | all, rejectDeny: all, expected: []update{{0, all}}},
		{name: "already up to date", perms: viewAndManage | all, current: &update{embed, all}},
		{name: "keeps unrelated perms", perms: viewAndManage | all, current: &update{embed | send, discordgo.PermissionVoiceConnect}, expected: []update{{embed, all | discordgo.PermissionVoiceConnect}}},
		{name: "not in state", perms: viewAndManage | all, hidden: true},
		{name: "no view", perms: discordgo.PermissionManageRoles | all},
		{name: "manage roles denied in channel", perms: viewAndManage | all, denied: discordgo.PermissionManageRoles},
		{name: "admin ignores denies", perms: discordgo.PermissionAdministrator, denied: discordgo.PermissionManageRoles, expected: []update{{0, all}}},
	}

	oldState, oldUser, oldSession := bot.State, common.BotUser, common.BotSession
	defer func() { bot.State, common.BotUser, common.BotSession = oldState, oldUser, oldSession }()

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			channel := dstate.ChannelState{
				ID: channelID, GuildID: guildID, ParentID: categoryID,
				PermissionOverwrites: []discordgo.PermissionOverwrite{{ID: guildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: c.denied}},
			}
			if c.current != nil {
				channel.PermissionOverwrites = append(channel.PermissionOverwrites, discordgo.PermissionOverwrite{
					ID: muteRoleID, Type: discordgo.PermissionOverwriteTypeRole, Allow: c.current.Allow, Deny: c.current.Deny,
				})
			}

			gs := &dstate.GuildSet{
				GuildState: dstate.GuildState{ID: guildID},
				Roles:      []discordgo.Role{{ID: roleID, Permissions: c.perms}},
			}
			if !c.hidden {
				gs.Channels = []dstate.ChannelState{channel}
			}
			if !c.hiddenCategory {
				gs.Channels = append(gs.Channels, dstate.ChannelState{
					ID: categoryID, GuildID: guildID, Type: discordgo.ChannelTypeGuildCategory,
					PermissionOverwrites: []discordgo.PermissionOverwrite{{ID: guildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: c.deniedCategory}},
				})
			}

			common.BotUser = &discordgo.User{ID: botID}
			bot.State = &fakeBotState{gs: gs, member: &dstate.MemberState{
				GuildID: guildID,
				User:    discordgo.User{ID: botID},
				Member:  &dstate.MemberFields{Roles: []int64{roleID}},
			}}

			session, err := discordgo.New("Bot test")
			if err != nil {
				t.Fatal(err)
			}

			var updates []update
			session.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var u update
				if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
					return nil, err
				}
				updates = append(updates, u)

				status, body := http.StatusNoContent, ""
				if u.Deny&c.rejectDeny != 0 {
					status, body = http.StatusForbidden, `{"message": "Missing Permissions", "code": 50013}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			common.BotSession = session

			RefreshMuteOverrideForChannel(&Config{MuteRole: muteRoleID}, channel)
			if !slices.Equal(updates, c.expected) {
				t.Errorf("got updates %v, expected %v", updates, c.expected)
			}
		})
	}
}
