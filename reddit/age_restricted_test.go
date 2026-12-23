package reddit

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/bot/botrest"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/reddit/models"
)

type routeTransport map[string]string

func (rt routeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := rt[req.URL.Path]
	status := http.StatusOK
	if !ok {
		status, body = http.StatusInternalServerError, `{"message":"boom","code":0}`
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func useFakeBotSession(t *testing.T, rt routeTransport) {
	s, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	s.Client = &http.Client{Transport: rt}
	s.MaxRestRetries = 1

	old := common.BotSession
	common.BotSession = s
	t.Cleanup(func() { common.BotSession = old })
}

func useBotState(t *testing.T, lookup func(guildID, channelID int64) (botrest.ChannelAgeRestriction, error)) {
	old := botStateAgeRestriction
	botStateAgeRestriction = lookup
	t.Cleanup(func() { botStateAgeRestriction = old })
}

func TestChannelsOfAgeRestrictedServersAreAgeRestricted(t *testing.T) {
	useBotState(t, func(int64, int64) (botrest.ChannelAgeRestriction, error) {
		return botrest.ChannelAgeRestriction{}, errors.New("no bot node for this guild")
	})
	useFakeBotSession(t, routeTransport{
		"/api/v10/channels/101": `{"id":"101","type":0,"nsfw":false}`,
		"/api/v10/guilds/201":   `{"id":"201","nsfw":false,"nsfw_level":3}`,
		"/api/v10/channels/102": `{"id":"102","type":0,"nsfw":false}`,
		"/api/v10/guilds/202":   `{"id":"202","nsfw":true,"nsfw_level":0}`,
		"/api/v10/channels/103": `{"id":"103","type":0,"nsfw":false}`,
		"/api/v10/guilds/203":   `{"id":"203","nsfw":false,"nsfw_level":1}`,
		"/api/v10/channels/104": `{"id":"104","type":0,"nsfw":true}`,
		"/api/v10/channels/105": `{"id":"105","type":0,"nsfw":false}`,
	})

	cases := []struct {
		name             string
		guild, channel   int64
		restricted, sent bool
	}{
		{"age restricted level", 201, 101, true, true},
		{"age restricted flag", 202, 102, true, true},
		{"explicit level only", 203, 103, false, true},
		{"age restricted channel", 204, 104, true, true},
		{"failed server lookup", 205, 105, false, true},
	}
	for _, c := range cases {
		restricted, reachable := channelAgeRestricted(&models.RedditFeed{GuildID: c.guild, ChannelID: c.channel})
		if restricted != c.restricted || reachable != c.sent {
			t.Errorf("%s: got restricted=%v reachable=%v", c.name, restricted, reachable)
		}
	}
}

func TestBotStateIsAskedBeforeDiscord(t *testing.T) {
	useFakeBotSession(t, routeTransport{
		"/api/v10/channels/302": `{"id":"302","type":0,"nsfw":true}`,
	})

	useBotState(t, func(guildID, channelID int64) (botrest.ChannelAgeRestriction, error) {
		if channelID == 301 {
			return botrest.ChannelAgeRestriction{Found: true, Restricted: true}, nil
		}
		return botrest.ChannelAgeRestriction{}, nil
	})

	if restricted, reachable := channelAgeRestricted(&models.RedditFeed{GuildID: 401, ChannelID: 301}); !restricted || !reachable {
		t.Errorf("expected the bot state's answer, got restricted=%v reachable=%v", restricted, reachable)
	}
	if restricted, reachable := channelAgeRestricted(&models.RedditFeed{GuildID: 402, ChannelID: 302}); !restricted || !reachable {
		t.Errorf("expected discord asked when the bot state doesn't know the channel, got restricted=%v reachable=%v", restricted, reachable)
	}
}
