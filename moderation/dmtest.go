package moderation

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/web"
)

const dmTestEvent = "moderation_dm_test"

// DMTest runs a punishment DM from the control panel on the member who asked for it
type DMTest struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
	UserID int64  `json:"user_id"`
}

type dmTestKind struct {
	action ModlogAction
	name   string
	source func(*Config) string
}

var dmTestKinds = map[string]dmTestKind{
	"ban":     {MABanned, "ban DM", func(c *Config) string { return c.BanMessage }},
	"kick":    {MAKick, "kick DM", func(c *Config) string { return c.KickMessage }},
	"mute":    {MAMute, "mute DM", func(c *Config) string { return c.MuteMessage }},
	"unmute":  {MAUnmute, "unmute DM", func(c *Config) string { return c.UnmuteMessage }},
	"timeout": {MATimeoutAdded, "timeout DM", func(c *Config) string { return c.TimeoutMessage }},
	"warn":    {MAWarned, "warn DM", func(c *Config) string { return c.WarnMessage }},
}

func handleDMTestPost(kind string) web.ControllerHandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
		ctx := r.Context()
		activeGuild, templateData := web.GetBaseCPContextData(ctx)
		form := ctx.Value(common.ContextKeyParsedForm).(*Config)

		user, ok := ctx.Value(common.ContextKeyUser).(*discordgo.User)
		if !ok {
			return templateData, nil
		}

		if ok, err := templates.ClaimTestSlot(activeGuild.ID, "moderation"); err != nil || !ok {
			return templateData.AddAlerts(web.ErrorAlert(fmt.Sprintf("You can send a test every %d seconds, try again in a moment", templates.TestCooldownSeconds))), err
		}

		test := &DMTest{Kind: kind, Source: dmTestKinds[kind].source(form), UserID: user.ID}
		if err := pubsub.Publish(dmTestEvent, activeGuild.ID, test); err != nil {
			return templateData.AddAlerts(web.ErrorAlert("Failed sending the test, try again")), err
		}

		return templateData.AddAlerts(web.SucessAlert(templates.TestSentToDMsMessage)), nil
	}
}

func handleDMTest(evt *pubsub.Event) {
	test := evt.Data.(*DMTest)
	kind, ok := dmTestKinds[test.Kind]
	if !ok {
		return
	}

	gs := bot.State.GetGuild(evt.TargetGuildInt)
	if gs == nil {
		return
	}

	member, err := bot.GetMember(gs.ID, test.UserID)
	if err != nil {
		logger.WithError(err).WithField("guild", gs.ID).Warn("Failed fetching member for a punishment DM test")
		return
	}

	config, err := BotCachedGetConfig(gs.ID)
	if err != nil {
		logger.WithError(err).WithField("guild", gs.ID).Error("Failed fetching config for a punishment DM test")
		return
	}

	duration, warningID := dmTestSample(config, test.Kind)
	reason := "Testing the " + strings.TrimSuffix(kind.name, " DM") + " message"

	dm := newPunishDM(config, test.Source, kind.action, gs, nil, nil, &member.User, member, duration, reason, warningID, false)
	executed, err := dm.execute(dm.source)
	if err != nil {
		channel, dmErr := common.BotSession.UserChannelCreate(test.UserID)
		if dmErr != nil {
			logger.WithError(dmErr).WithField("user", test.UserID).Warn("Failed opening DM for a punishment DM test")
			return
		}
		templates.SendTestFailure(channel.ID, kind.name, err)
		return
	}

	dm.deliver(executed)
}

// dmTestSample returns the duration and warning ID a real punishment of this kind would carry
func dmTestSample(config *Config, kind string) (time.Duration, int) {
	switch kind {
	case "mute":
		if config.DefaultMuteDuration.Int64 > 0 {
			return time.Duration(config.DefaultMuteDuration.Int64) * time.Minute, -1
		}
		return 10 * time.Minute, -1
	case "timeout":
		if config.DefaultTimeoutDuration.Int64 > 0 {
			return time.Duration(config.DefaultTimeoutDuration.Int64) * time.Minute, -1
		}
		return DefaultTimeoutDuration, -1
	case "warn":
		return -1, 1
	}
	return 0, -1
}
