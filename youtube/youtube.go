package youtube

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/config"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/youtube/models"
	"google.golang.org/api/youtube/v3"
)

//go:generate sqlboiler --no-hooks psql

const (
	RedisChannelsLockKey       = "youtube_subbed_channel_lock"
	RedisKeyPublishedVideoList = "youtube_published_videos"
	RedisKeyWebSubChannels     = "youtube_registered_websub_channels"
	GoogleWebsubHub            = "https://pubsubhubbub.appspot.com/subscribe"
)

var (
	confWebsubVerifytoken     = config.RegisterOption("yagpdb.youtube.verify_token", "Youtube websub push verify token, set it to a random string and never change it", "asdkpoasdkpaoksdpako")
	confResubBatchSize        = config.RegisterOption("yagpdb.youtube.resub_batch_size", "Number of Websubs to resubscribe to concurrently", 1)
	confYoutubeVideoCacheDays = config.RegisterOption("yagpdb.youtube.video_cache_duration", "Duration in days to cache youtube video data", 1)
	logger                    = common.GetPluginLogger(&Plugin{})
)

func KeyLastVidTime(channel string) string { return "youtube_last_video_time:" + channel }
func KeyLastVidID(channel string) string   { return "youtube_last_video_id:" + channel }

type Plugin struct {
	YTService *youtube.Service
	Stop      chan *sync.WaitGroup
}

func (p *Plugin) PluginInfo() *common.PluginInfo {
	return &common.PluginInfo{
		Name:     "Youtube",
		SysName:  "youtube",
		Category: common.PluginCategoryFeeds,
	}
}

func RegisterPlugin() {
	p := &Plugin{}

	mqueue.RegisterSource("youtube", p)

	err := p.SetupClient()
	if err != nil {
		logger.WithError(err).Error("Failed setting up youtube plugin, youtube plugin will not be enabled.")
		return
	}
	common.RegisterPlugin(p)

	common.InitSchemas("youtube", DBSchemas...)
}

var _ mqueue.PluginWithSourceDisabler = (*Plugin)(nil)

var (
	panelLogKeyDisabledChannelFeeds = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "youtube_disabled_channel_feeds", FormatString: "Disabled YouTube feeds posting in channel %d, because %s"})
	panelLogKeyDisabledExcessFeeds  = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "youtube_disabled_excess_feeds", FormatString: "Disabled %d YouTube feeds over the free limit, because premium was removed from the server"})
)

func (p *Plugin) DisableFeed(elem *mqueue.QueuedElement, err error) {
	p.DisableChannelFeeds(elem.GuildID, elem.ChannelID, mqueue.DisableReason(err))
}

// DisableChannelFeeds disables every feed posting in the channel, reason is shown to server admins in the panel logs
func (p *Plugin) DisableChannelFeeds(guildID, channelID int64, reason string) error {
	numDisabled, err := models.YoutubeChannelSubscriptions(
		models.YoutubeChannelSubscriptionWhere.ChannelID.EQ(discordgo.StrID(channelID)),
		models.YoutubeChannelSubscriptionWhere.Enabled.EQ(true),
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

// http.DefaultClient has no timeout, and a stalled request otherwise pins a
// resubscribe worker indefinitely.
var websubClient = &http.Client{Timeout: time.Second * 30}

func (p *Plugin) websubRequest(ytChannelID, mode string) error {
	values := url.Values{
		"hub.callback":     {"https://" + common.ConfHost.GetString() + "/yt_new_upload/" + confWebsubVerifytoken.GetString()},
		"hub.topic":        {"https://www.youtube.com/xml/feeds/videos.xml?channel_id=" + ytChannelID},
		"hub.verify":       {"sync"},
		"hub.mode":         {mode},
		"hub.verify_token": {confWebsubVerifytoken.GetString()},
	}

	resp, err := websubClient.PostForm(GoogleWebsubHub, values)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("bad status code: %d (%s) %s", resp.StatusCode, resp.Status, string(body))
	}

	return nil
}

func (p *Plugin) WebSubSubscribe(ytChannelID string) error {
	if err := p.websubRequest(ytChannelID, "subscribe"); err != nil {
		logger.WithError(err).Errorf("Failed to subscribe to youtube channel with id %s", ytChannelID)
		return err
	}

	logger.Info("Websub: Subscribed to channel ", ytChannelID)
	return nil
}

func (p *Plugin) WebSubUnsubscribe(ytChannelID string) error {
	if err := p.websubRequest(ytChannelID, "unsubscribe"); err != nil {
		return err
	}

	logger.Info("Websub: Unsubscribed from channel ", ytChannelID)
	return nil
}

type XMLFeed struct {
	Xmlns        string `xml:"xmlns,attr"`
	Link         []Link `xml:"link"`
	ChannelID    string `xml:"entry>channelId"`
	Published    string `xml:"entry>published"`
	VideoId      string `xml:"entry>videoId"`
	Yt           string `xml:"yt,attr"`
	LinkEntry    Link   `xml:"entry>link"`
	AuthorUri    string `xml:"entry>author>uri"`
	AuthorName   string `xml:"entry>author>name"`
	UpdatedEntry string `xml:"entry>updated"`
	Title        string `xml:"title"`
	TitleEntry   string `xml:"entry>title"`
	Id           string `xml:"entry>id"`
	Updated      string `xml:"updated"`
}

type Link struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}
type LinkEntry struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

const (
	GuildMaxFeeds               = 300
	GuildMaxEnabledFeeds        = 10
	GuildMaxEnabledFeedsPremium = 250
)

func MaxFeedsEnabledForContext(ctx context.Context) int {
	if premium.ContextPremium(ctx) {
		return GuildMaxEnabledFeedsPremium
	}
	return GuildMaxEnabledFeeds
}
