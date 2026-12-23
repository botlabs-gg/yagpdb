package mqueue

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/sirupsen/logrus"
)

type routeTransport map[string]struct {
	status int
	body   string
}

func (rt routeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for suffix, resp := range rt {
		if strings.HasSuffix(req.URL.Path, suffix) {
			return &http.Response{
				StatusCode: resp.status,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(resp.body)),
				Request:    req,
			}, nil
		}
	}
	return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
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

func TestFailedPublishDoesNotFailTheSend(t *testing.T) {
	useFakeBotSession(t, routeTransport{
		"/channels/5/messages":              {http.StatusOK, `{"id":"10","channel_id":"5"}`},
		"/channels/5/messages/10/crosspost": {http.StatusForbidden, `{"code":50013,"message":"Missing Permissions"}`},
	})

	err := trySendNormal(logrus.NewEntry(logrus.New()), &QueuedElement{
		GuildID:             1,
		ChannelID:           5,
		MessageStr:          "new video",
		PublishAnnouncement: true,
	})
	if err != nil {
		t.Fatalf("the message was sent, a failed publish must not be reported as a failed send: %v", err)
	}
}

func TestFailedSendIsStillReported(t *testing.T) {
	useFakeBotSession(t, routeTransport{
		"/channels/5/messages": {http.StatusForbidden, `{"code":50013,"message":"Missing Permissions"}`},
	})

	err := trySendNormal(logrus.NewEntry(logrus.New()), &QueuedElement{GuildID: 1, ChannelID: 5, MessageStr: "new video"})
	if code, _ := common.DiscordError(err); code != discordgo.ErrCodeMissingPermissions {
		t.Fatalf("expected the missing permissions error, got %v", err)
	}
}

func TestDisableReason(t *testing.T) {
	restErr := func(code int) error {
		return &discordgo.RESTError{Message: &discordgo.APIErrorMessage{Code: code}}
	}

	cases := map[string]error{
		"the bot is no longer in the server":                             ErrBotNotInGuild,
		"the channel was deleted":                                        restErr(discordgo.ErrCodeUnknownChannel),
		"the bot can't view the channel":                                 errors.WithMessage(restErr(discordgo.ErrCodeMissingAccess), "wrapped"),
		"the bot is missing permissions to send messages in the channel": restErr(discordgo.ErrCodeMissingPermissions),
		"the channel is a forum channel":                                 restErr(220001),
		"sending a message to the channel failed":                        errors.New("something else"),
	}
	for want, err := range cases {
		if got := DisableReason(err); got != want {
			t.Errorf("DisableReason(%v) = %q, want %q", err, got, want)
		}
	}
}
