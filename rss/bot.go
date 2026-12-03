package rss

import (
	"strconv"
	"strings"

	"github.com/botlabs-gg/yagpdb/v2/analytics"
	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/feeds"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/prometheus/client_golang/prometheus"
)

var _ bot.BotInitHandler = (*Plugin)(nil)

func (p *Plugin) BotInit() {
	pubsub.AddHandler(announcementPubsubEvent, func(evt *pubsub.Event) {
		if evt.Data == nil {
			return
		}
		p.handleCustomAnnouncement(evt.Data.(*CustomRSSAnnouncement))
	}, CustomRSSAnnouncement{})
}

func (p *Plugin) handleCustomAnnouncement(notif *CustomRSSAnnouncement) {
	sub := notif.Subscription
	l := logger.WithField("guild_id", sub.GuildID).WithField("feed_id", sub.ID)

	guildState := bot.State.GetGuild(sub.GuildID)
	if guildState == nil {
		return
	}

	channelState := guildState.GetChannel(sub.ChannelID)
	if channelState == nil {
		return
	}

	message := notif.Message
	if !notif.IsTest {
		announcement, err := enabledAnnouncement(sub.GuildID)
		if err != nil {
			l.WithError(err).Error("Failed loading custom RSS announcement")
			return
		}
		if announcement == nil {
			return
		}
		message = announcement.Message
	}

	ctx := templates.NewContext(guildState, channelState, nil)
	ctx.Data["Feeds"] = notif.Feeds
	ctx.Data["FeedName"] = notif.FeedName
	ctx.Data["FeedLink"] = notif.FeedLink
	ctx.Data["FeedURL"] = sub.FeedURL
	ctx.Data["Mentions"] = subscriptionMentions(&sub)
	ctx.Data["IsTest"] = notif.IsTest

	content, err := ctx.Execute(message)
	if err != nil {
		l.WithError(err).Info("Custom RSS announcement failed to execute")
		if notif.IsTest {
			templates.SendTestFailure(sub.ChannelID, "custom RSS announcement", err)
		}
		return
	}
	content = strings.TrimSpace(content)

	if notif.IsTest {
		templates.SendTestOutput(sub.ChannelID, "custom RSS announcement", content)
		return
	}

	go analytics.RecordActiveUnit(sub.GuildID, p, "posted_rss_message")
	feeds.MetricPostedMessages.With(prometheus.Labels{"source": "rss"}).Inc()

	if content == "" {
		return
	}

	parseMentions := []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeRoles, discordgo.AllowedMentionTypeEveryone}
	err = mqueue.QueueMessage(&mqueue.QueuedElement{
		GuildID:         sub.GuildID,
		ChannelID:       sub.ChannelID,
		Source:          "rss",
		SourceItemID:    strconv.Itoa(sub.ID),
		MessageStr:      content,
		Priority:        2,
		AllowedMentions: discordgo.AllowedMentions{Parse: parseMentions},
	})
	if err != nil {
		l.WithError(err).Error("Failed queueing custom RSS announcement")
	}
}
