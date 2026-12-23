package twitch

import (
	"context"
	"sync"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/config"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/twitch/models"
	"github.com/nicklaw5/helix/v2"
)

//go:generate sqlboiler --no-hooks psql

var (
	confClientId     = config.RegisterOption("yagpdb.twitch.clientid", "Twitch Client ID", "")
	confClientSecret = config.RegisterOption("yagpdb.twitch.clientsecret", "Twitch Client Secret", "")
	logger           = common.GetPluginLogger(&Plugin{})
)

const (
	GuildMaxFeeds               = 30
	GuildMaxEnabledFeeds        = 5
	GuildMaxEnabledFeedsPremium = 25
)

func MaxFeedsForContext(ctx context.Context) int {
	if premium.ContextPremium(ctx) {
		return GuildMaxEnabledFeedsPremium
	}
	return GuildMaxEnabledFeeds
}

type Plugin struct {
	HelixClient *helix.Client
	Stop        chan *sync.WaitGroup
}

func (p *Plugin) PluginInfo() *common.PluginInfo {
	return &common.PluginInfo{
		Name:     "Twitch",
		SysName:  "twitch",
		Category: common.PluginCategoryFeeds,
	}
}

func RegisterPlugin() {
	p := &Plugin{}

	mqueue.RegisterSource("twitch", p)

	err := p.SetupClient()
	if err != nil {
		logger.WithError(err).Error("Failed setting up twitch plugin, twitch plugin will not be enabled.")
		return
	}
	common.RegisterPlugin(p)

	common.InitSchemas("twitch", DBSchemas...)
}

var _ mqueue.PluginWithSourceDisabler = (*Plugin)(nil)

var (
	panelLogKeyDisabledChannelFeeds = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "twitch_disabled_channel_feeds", FormatString: "Disabled Twitch feeds posting in channel %d, because %s"})
	panelLogKeyDisabledExcessFeeds  = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "twitch_disabled_excess_feeds", FormatString: "Disabled %d Twitch feeds over the free limit, because premium was removed from the server"})
	panelLogKeyDisabledAnnouncement = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "twitch_disabled_custom_announcement", FormatString: "Disabled the custom Twitch announcement, because premium was removed from the server"})
)

func (p *Plugin) DisableFeed(elem *mqueue.QueuedElement, err error) {
	p.DisableChannelFeeds(elem.GuildID, elem.ChannelID, mqueue.DisableReason(err))
}

// DisableChannelFeeds disables every feed posting in the channel, reason is shown to server admins in the panel logs
func (p *Plugin) DisableChannelFeeds(guildID, channelID int64, reason string) error {
	numDisabled, err := models.TwitchChannelSubscriptions(
		models.TwitchChannelSubscriptionWhere.ChannelID.EQ(discordgo.StrID(channelID)),
		models.TwitchChannelSubscriptionWhere.Enabled.EQ(true),
	).UpdateAllG(context.Background(), models.M{"enabled": false})
	if err != nil {
		logger.WithError(err).WithField("channel", channelID).Error("failed disabling feeds in channel")
		return err
	}

	logger.WithField("guild", guildID).WithField("channel", channelID).Infof("disabled %d feeds in channel, because %s", numDisabled, reason)
	if numDisabled > 0 {
		cplogs.AddBotEntry(guildID, panelLogKeyDisabledChannelFeeds, cplogs.IntParam(channelID), cplogs.StringParam(reason))
	}
	return nil
}

func (p *Plugin) DisableGuildFeeds(guildID int64) error {
	_, err := models.TwitchChannelSubscriptions(models.TwitchChannelSubscriptionWhere.GuildID.EQ(discordgo.StrID(guildID))).UpdateAllG(context.Background(), models.M{"enabled": false})
	if err != nil {
		logger.WithError(err).WithField("guild", guildID).Error("failed disabling feeds in guild")
	}
	return err
}

func (p *Plugin) RefreshAccessToken() error {
	isValid, _, _ := p.HelixClient.ValidateToken(p.HelixClient.GetAppAccessToken())
	if !isValid {
		resp, err := p.HelixClient.RequestAppAccessToken([]string{})
		if err != nil {
			logger.WithError(err).Error("Failed refreshing twitch token")
			return err
		}
		p.HelixClient.SetAppAccessToken(resp.Data.AccessToken)
	}
	return nil
}
