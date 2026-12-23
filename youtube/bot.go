package youtube

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/analytics"
	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/feeds"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/botlabs-gg/yagpdb/v2/youtube/models"
	"github.com/mediocregopher/radix/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"google.golang.org/api/youtube/v3"
)

type CustomYoutubeAnnouncement struct {
	GuildID      int64                             `json:"guild_id"`
	Subscription models.YoutubeChannelSubscription `json:"subscription"`
	Video        youtube.Video                     `json:"video"`

	// set for a test from the control panel, which runs Message instead of the saved announcement
	IsTest  bool   `json:"is_test"`
	Message string `json:"message"`
}

func (p *Plugin) BotInit() {
	pubsub.AddHandler("custom_youtube_announcement", func(evt *pubsub.Event) {
		if evt.Data == nil {
			return
		}
		data := evt.Data.(*CustomYoutubeAnnouncement)
		gs := bot.State.GetGuild(data.GuildID)
		if gs == nil {
			return
		}
		p.handleCustomAnnouncement(data)
	}, CustomYoutubeAnnouncement{})
}

func (p *Plugin) Status() (string, string) {
	var unique int
	common.RedisPool.Do(radix.Cmd(&unique, "ZCARD", RedisKeyWebSubChannels))

	total, _ := models.YoutubeChannelSubscriptions().CountG(context.Background())

	return "Unique/Total", fmt.Sprintf("%d/%d", unique, total)
}

func (p *Plugin) OnRemovedPremiumGuild(guildID int64) error {
	toDisable, err := models.YoutubeChannelSubscriptions(
		models.YoutubeChannelSubscriptionWhere.GuildID.EQ(discordgo.StrID(guildID)),
		models.YoutubeChannelSubscriptionWhere.Enabled.EQ(true),

		qm.Offset(GuildMaxEnabledFeeds),
		qm.OrderBy("id DESC"),
	).AllG(context.Background())

	for _, f := range toDisable {
		f.Enabled = false
		f.UpdateG(context.Background(), boil.Infer())
	}

	if err != nil {
		logger.WithError(err).WithField("guild", guildID).Error("failed disabling excess feeds")
		return err
	}

	logger.WithField("guild", guildID).Infof("disabled %d excess feeds", len(toDisable))
	if len(toDisable) > 0 {
		cplogs.AddBotEntry(guildID, panelLogKeyDisabledExcessFeeds, cplogs.IntParam(int64(len(toDisable))))
	}
	return nil
}

// stateAnnouncementChannel returns the channel from state, a nil channel only means it's missing when the guild is
// available, as right after a READY the guild is in state without its channels until its GUILD_CREATE arrives
func stateAnnouncementChannel(gs *dstate.GuildSet, channelID int64) (cs *dstate.ChannelState, available bool) {
	if !gs.Available {
		return nil, false
	}
	return gs.GetChannelOrThread(channelID), true
}

// fetchAnnouncementChannel looks up a channel missing from state, such as an archived thread, and only
// disables the feeds when discord confirms the channel is gone or hidden from the bot
func (p *Plugin) fetchAnnouncementChannel(guildID, channelID int64) *dstate.ChannelState {
	l := logger.WithField("guild_id", guildID).WithField("channel_id", channelID)
	channel, err := common.BotSession.Channel(channelID)
	if err != nil {
		code, _ := common.DiscordError(err)
		switch code {
		case discordgo.ErrCodeUnknownChannel, discordgo.ErrCodeMissingAccess:
			p.DisableChannelFeeds(guildID, channelID, mqueue.DisableReason(err))
		default:
			l.WithError(err).Error("failed fetching channel for custom youtube announcement")
		}
		return nil
	}

	if channel.GuildID != guildID {
		l.Warn("channel for custom youtube announcement belongs to another server")
		return nil
	}

	cs := dstate.ChannelStateFromDgo(channel)
	return &cs
}

func (p *Plugin) handleCustomAnnouncement(notif *CustomYoutubeAnnouncement) {
	sub := notif.Subscription
	video := notif.Video

	logger.WithField("guild_id", sub.GuildID).WithField("channel_id", sub.ChannelID).WithField("video_id", video.Id).Info("handling custom youtube announcement")
	guildID, err := strconv.ParseInt(sub.GuildID, 10, 64)
	if err != nil {
		logger.WithError(err).WithField("guild_id", sub.GuildID).Error("failed parsing guild_id")
		return
	}

	channelID, err := strconv.ParseInt(sub.ChannelID, 10, 64)
	if err != nil {
		logger.WithError(err).WithField("channel_id", sub.ChannelID).Error("failed parsing channel_id")
		return
	}

	guildState := bot.State.GetGuild(guildID)
	if guildState == nil {
		return
	}

	channelState, available := stateAnnouncementChannel(guildState, channelID)
	if !available {
		logger.WithField("guild_id", guildID).Warn("guild unavailable, skipping custom youtube announcement")
		return
	}

	if channelState == nil {
		channelState = p.fetchAnnouncementChannel(guildID, channelID)
		if channelState == nil {
			return
		}
	}

	message := notif.Message
	if !notif.IsTest {
		announcement, err := models.FindYoutubeAnnouncementG(context.Background(), guildID)
		if err != nil {
			if err == sql.ErrNoRows {
				logger.WithError(err).Debugf("Custom announcement doesn't exist for guild_id %d", guildID)
			} else {
				logger.WithError(err).Errorf("Failed fetching custom announcement for guild_id %d", guildID)
			}
			return
		}
		message = announcement.Message
	}

	ctx := templates.NewContext(guildState, channelState, nil)
	ctx.Data["IsTest"] = notif.IsTest
	ctx.Data["Mentions"] = feeds.Mentions(sub.MentionEveryone, sub.MentionRoles)
	videoDurationString := strings.ToLower(strings.TrimPrefix(video.ContentDetails.Duration, "PT"))
	videoDuration, err := common.ParseDuration(videoDurationString)
	if err != nil {
		videoDuration = time.Duration(0)
	}

	videoUrl := "https://www.youtube.com/watch?v=" + video.Id
	ctx.Data["URL"] = videoUrl
	ctx.Data["ChannelName"] = sub.YoutubeChannelName
	ctx.Data["YoutubeChannelName"] = sub.YoutubeChannelName
	ctx.Data["YoutubeChannelID"] = sub.YoutubeChannelID
	ctx.Data["ChannelID"] = sub.ChannelID
	//should be true for upcoming too as upcoming is also technically a livestream
	ctx.Data["IsLiveStream"] = (video.Snippet.LiveBroadcastContent == "live" || video.Snippet.LiveBroadcastContent == "upcoming")
	ctx.Data["IsUpcoming"] = video.Snippet.LiveBroadcastContent == "upcoming"
	ctx.Data["VideoID"] = video.Id
	ctx.Data["VideoTitle"] = video.Snippet.Title
	ctx.Data["VideoThumbnail"] = fmt.Sprintf("https://img.youtube.com/vi/%s/maxresdefault.jpg", video.Id)
	ctx.Data["VideoDescription"] = video.Snippet.Description
	ctx.Data["VideoDurationSeconds"] = int(math.Round(videoDuration.Seconds()))
	//full video object in case people want to do more advanced stuff
	ctx.Data["Video"] = video
	publishAnnouncement := ctx.CurrentFrame.PublishResponse
	content, err := ctx.Execute(message)
	if err != nil {
		logger.WithError(err).WithField("guild", guildID).Errorf("custom announcement parsing failed")
		if notif.IsTest {
			templates.SendTestFailure(channelID, "custom YouTube announcement", err)
		}
		return
	}

	if notif.IsTest {
		templates.SendTestOutput(channelID, "custom YouTube announcement", content)
		return
	}

	go analytics.RecordActiveUnit(guildID, p, "posted_youtube_message")
	feeds.MetricPostedMessages.With(prometheus.Labels{"source": "youtube"}).Inc()
	if content == "" {
		return
	}

	parseMentions := []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeRoles, discordgo.AllowedMentionTypeEveryone}
	mqueue.QueueMessage(&mqueue.QueuedElement{
		GuildID:             guildID,
		ChannelID:           channelID,
		Source:              "youtube",
		SourceItemID:        "",
		MessageStr:          content,
		Priority:            2,
		PublishAnnouncement: publishAnnouncement,
		AllowedMentions: discordgo.AllowedMentions{
			Parse: parseMentions,
		},
	})
}
