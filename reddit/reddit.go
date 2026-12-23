package reddit

//go:generate sqlboiler psql

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"sync"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/lib/go-reddit"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/reddit/models"
)

const (
	FilterNSFWNone    = 0 // allow both nsfw and non nsfw content
	FilterNSFWIgnore  = 1 // only allow non-nsfw content
	FilterNSFWRequire = 2 // only allow nsfw content
)

var logger = common.GetPluginLogger(&Plugin{})

type Plugin struct {
	stopFeedChan chan *sync.WaitGroup
	redditClient *reddit.Client
}

func (p *Plugin) PluginInfo() *common.PluginInfo {
	return &common.PluginInfo{
		Name:     "Reddit",
		SysName:  "reddit",
		Category: common.PluginCategoryFeeds,
	}
}

var _ mqueue.PluginWithSourceDisabler = (*Plugin)(nil)

// Remove feeds if they don't point to a proper channel
func (p *Plugin) DisableFeed(elem *mqueue.QueuedElement, err error) {
	if strings.Contains(elem.SourceItemID, ":") {
		// legacy format leftover, ignore...
		return
	}

	feedID, parseErr := strconv.ParseInt(elem.SourceItemID, 10, 64)
	if parseErr != nil {
		logger.WithError(parseErr).WithField("source_id", elem.SourceItemID).Error("failed parsing sourceID!??!")
		return
	}

	feed, findErr := models.FindRedditFeedG(context.Background(), feedID)
	if findErr != nil {
		if findErr != sql.ErrNoRows {
			logger.WithError(findErr).WithField("feed_id", feedID).Error("failed finding reddit feed to disable")
		}
		return
	}

	disableFeed(feed, mqueue.DisableReason(err))
}

var (
	panelLogKeyDisabledFeed        = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_disabled_feed", FormatString: "Disabled the Reddit feed for r/%s, because %s"})
	panelLogKeyDisabledExcessFeeds = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_disabled_excess_feeds", FormatString: "Disabled %d Reddit feeds over the free limit, because premium was removed from the server"})
	panelLogKeyClearedFilters      = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_cleared_filters", FormatString: "Cleared the flair and keyword filters of %d Reddit feeds, because premium was removed from the server"})
	panelLogKeyDisabledAllFeeds    = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_disabled_all_feeds", FormatString: "Disabled %d Reddit feeds, because the bot was removed from the server"})
)

// disableFeed also makes the feed reload its settings, as it would otherwise keep posting from its cached copy.
// reason is shown to server admins in the panel logs.
func disableFeed(feed *models.RedditFeed, reason string) {
	numDisabled, err := models.RedditFeeds(
		models.RedditFeedWhere.ID.EQ(feed.ID),
		models.RedditFeedWhere.Disabled.EQ(false),
	).UpdateAllG(context.Background(), models.M{"disabled": true})
	if err != nil {
		logger.WithError(err).WithField("feed_id", feed.ID).Error("failed disabling reddit feed")
		return
	}

	if numDisabled > 0 {
		cplogs.AddBotEntry(feed.GuildID, panelLogKeyDisabledFeed, cplogs.StringParam(feed.Subreddit), cplogs.StringParam(reason))
	}

	err = pubsub.Publish("reddit_clear_subreddit_cache", -1, PubSubSubredditEventData{Subreddit: feed.Subreddit, Slow: feed.Slow})
	if err != nil {
		logger.WithError(err).WithField("feed_id", feed.ID).Error("failed clearing reddit feed cache")
	}
}

var _ mqueue.PluginWithWebhookAvatar = (*Plugin)(nil)

func (p *Plugin) WebhookAvatar() string {
	return RedditLogoPNGB64
}

func RegisterPlugin() {
	common.InitSchemas("reddit", DBSchemas...)

	plugin := &Plugin{
		stopFeedChan: make(chan *sync.WaitGroup),
	}

	if confClientID.GetString() == "" || confClientSecret.GetString() == "" || confRefreshToken.GetString() == "" {
		logger.Warn("Missing reddit config, not enabling plugin")
		return
	}

	plugin.redditClient = setupClient()

	common.RegisterPlugin(plugin)
	mqueue.RegisterSource("reddit", plugin)

	pubsub.AddHandler("reddit_clear_subreddit_cache", func(evt *pubsub.Event) {
		dataCast := evt.Data.(*PubSubSubredditEventData)
		if dataCast.Slow {
			configCache.Delete(KeySlowFeeds(strings.ToLower(dataCast.Subreddit)))
		} else {
			configCache.Delete(KeyFastFeeds(strings.ToLower(dataCast.Subreddit)))
		}
	}, PubSubSubredditEventData{})
}

type PubSubSubredditEventData struct {
	Subreddit string `json:"subreddit"`
	Slow      bool   `json:"slow"`
}

const (
	// Max feeds per guild
	GuildMaxFeedsNormal  = 20
	GuildMaxFeedsPremium = 1000
)

func MaxFeedForCtx(ctx context.Context) int {
	if premium.ContextPremium(ctx) {
		return GuildMaxFeedsPremium
	}

	return GuildMaxFeedsNormal
}
