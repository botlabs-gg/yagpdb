package reddit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/botlabs-gg/yagpdb/v2/analytics"
	"github.com/botlabs-gg/yagpdb/v2/bot/botrest"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/config"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/feeds"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/go-reddit"
	"github.com/botlabs-gg/yagpdb/v2/reddit/models"
	"github.com/mediocregopher/radix/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"golang.org/x/oauth2"
)

var (
	confClientID         = config.RegisterOption("yagpdb.reddit.clientid", "Client ID for the reddit api application", "")
	confClientSecret     = config.RegisterOption("yagpdb.reddit.clientsecret", "Client Secret for the reddit api application", "")
	confRedirectURI      = config.RegisterOption("yagpdb.reddit.redirect", "Redirect URI for the reddit api application", "")
	confRefreshToken     = config.RegisterOption("yagpdb.reddit.refreshtoken", "RefreshToken for the reddit api application, you need to ackquire this manually, should be set to permanent", "")
	confDevUsername      = config.RegisterOption("yagpdb.reddit.devusername", "Username for the reddit api application", "")
	confMaxPostsHourFast = config.RegisterOption("yagpdb.reddit.fast_max_posts_hour", "Max posts per hour per guild for fast feed", 60)
	confMaxPostsHourSlow = config.RegisterOption("yagpdb.reddit.slow_max_posts_hour", "Max posts per hour per guild for slow feed", 120)

	feedLock sync.Mutex
	fastFeed *PostFetcher
	slowFeed *PostFetcher
)

const feedStallTimeout = 10 * time.Minute

func (p *Plugin) StartFeed() {
	go p.runBot()
	go p.checkFeed()
}

func (p *Plugin) StopFeed(wg *sync.WaitGroup) {
	// feeds.Stop registers one count for this plugin and nothing else releases it
	defer wg.Done()

	stopFetchers(wg)

	wg.Add(1)
	go func() {
		p.stopFeedChan <- wg
	}()
}

// stopFetchers signals the running fetchers to wind down, adding one count to wg each.
func stopFetchers(wg *sync.WaitGroup) {
	feedLock.Lock()
	defer feedLock.Unlock()

	for _, feed := range runningFeedsLocked() {
		wg.Add(1)
		go func() {
			feed.StopChan <- wg
		}()
	}

	fastFeed = nil
	slowFeed = nil
}

func runningFeeds() []*PostFetcher {
	feedLock.Lock()
	defer feedLock.Unlock()

	return runningFeedsLocked()
}

func runningFeedsLocked() []*PostFetcher {
	feeds := make([]*PostFetcher, 0, 2)
	if fastFeed != nil {
		feeds = append(feeds, fastFeed)
	}

	if slowFeed != nil {
		feeds = append(feeds, slowFeed)
	}

	return feeds
}

func (p *Plugin) checkFeed() {
	ticker := time.NewTicker(time.Minute * 1)
	for {
		select {
		case <-ticker.C:
			for _, feed := range runningFeeds() {
				since := time.Since(feed.LastProgress())
				logger.Infof("Checking Feed Status, %s feed last progressed %s ago", feed.Name, since)
				if since > feedStallTimeout {
					logger.Warnf("%s feed has not progressed in %s, restarting", feed.Name, since)
					p.restartFeeds(feed)
					break
				}
			}
		case wg := <-p.stopFeedChan:
			wg.Done()
			return
		}
	}
}

func UserAgent() string {
	return fmt.Sprintf("YAGPDB:%s:%s (by /u/%s)", confClientID.GetString(), common.VERSION, confDevUsername.GetString())
}

func setupClient() *reddit.Client {
	authenticator := reddit.NewAuthenticator(UserAgent(), confClientID.GetString(), confClientSecret.GetString(), confRedirectURI.GetString(),
		"a", reddit.ScopeEdit+" "+reddit.ScopeRead)
	redditClient := authenticator.GetAuthClient(&oauth2.Token{RefreshToken: confRefreshToken.GetString()}, UserAgent())
	return redditClient
}

// restartFeeds cycles the fetchers only: the watchdog has to outlive them, or its stop
// signal has no receiver.
func (p *Plugin) restartFeeds(stalled *PostFetcher) {
	go func() {
		wg := new(sync.WaitGroup)
		stopFetchers(wg)
		wg.Wait()
		// only the wedged feed's, the other would skip everything up to the front page
		common.RedisPool.Do(radix.Cmd(nil, "DEL", stalled.LastScannedPostIDKey))
		p.runBot()
	}()
}

func (p *Plugin) runBot() {
	feedLock.Lock()

	if os.Getenv("YAGPDB_REDDIT_FAST_FEED_DISABLED") == "" {
		fastFeed = NewPostFetcher(p.redditClient, false, NewPostHandler(false))
		go fastFeed.Run()
	}

	slowFeed = NewPostFetcher(p.redditClient, true, NewPostHandler(true))
	go slowFeed.Run()

	feedLock.Unlock()
}

type KeySlowFeeds string
type KeyFastFeeds string

var configCache sync.Map

type PostHandlerImpl struct {
	Slow        bool
	ratelimiter *Ratelimiter
}

func NewPostHandler(slow bool) PostHandler {
	rl := NewRatelimiter()
	go rl.RunGCLoop()

	return &PostHandlerImpl{
		Slow:        slow,
		ratelimiter: rl,
	}
}

func (p *PostHandlerImpl) HandleRedditPosts(links []*reddit.Link) {
	for _, v := range links {
		if isRemoved(v) {
			continue
		}

		if !v.IsRobotIndexable {
			continue
		}

		since := time.Since(time.Unix(int64(v.CreatedUtc), 0))
		logger.Debugf("[%5.2fs %6s] /r/%-20s: %s", since.Seconds(), v.ID, v.Subreddit, v.Title)
		go p.handlePost(v, 0)
	}
}

func (p *PostHandlerImpl) getConfigs(subreddit string) ([]*models.RedditFeed, error) {
	var key any
	key = KeySlowFeeds(subreddit)
	if !p.Slow {
		key = KeyFastFeeds(subreddit)
	}

	v, ok := configCache.Load(key)
	if ok {
		return v.(models.RedditFeedSlice), nil
	}

	qms := []qm.QueryMod{
		models.RedditFeedWhere.Subreddit.EQ(strings.ToLower(subreddit)),
		models.RedditFeedWhere.Slow.EQ(p.Slow),
		models.RedditFeedWhere.Disabled.EQ(false),
	}

	config, err := models.RedditFeeds(qms...).AllG(context.Background())
	if err != nil {
		logger.WithError(err).Error("failed retrieving reddit feeds for subreddit")
		return nil, err
	}

	configCache.Store(key, config)

	return config, nil
}

func (p *PostHandlerImpl) handlePost(post *reddit.Link, filterGuild int64) error {

	createdSince := time.Since(time.Unix(int64(post.CreatedUtc), 0))
	logger.Debugf("[%5.1fs] /r/%-15s: %s, %s", createdSince.Seconds(), post.Subreddit, post.Title, post.ID)

	config, err := p.getConfigs(strings.ToLower(post.Subreddit))
	if err != nil {
		logger.WithError(err).Error("failed retrieving reddit feeds for subreddit")
		return err
	}

	if filterGuild > 0 {
		filtered := make([]*models.RedditFeed, 0)
		for _, v := range config {
			if v.GuildID == filterGuild {
				filtered = append(filtered, v)
			}
		}

		config = filtered
	}

	// Get the configs that listens to this subreddit, if any
	filteredItems := p.FilterFeeds(config, post)

	// No channels nothing to do...
	if len(filteredItems) < 1 {
		return nil
	}

	logger.WithFields(logrus.Fields{
		"num_channels": len(filteredItems),
		"subreddit":    post.Subreddit,
	}).Debug("Found matched reddit post")

	for _, item := range filteredItems {
		idStr := strconv.FormatInt(item.ID, 10)

		webhookUsername := "Reddit • YAGPDB"

		qm := &mqueue.QueuedElement{
			GuildID:         item.GuildID,
			ChannelID:       item.ChannelID,
			Source:          "reddit",
			SourceItemID:    idStr,
			UseWebhook:      true,
			WebhookUsername: webhookUsername,
			AllowedMentions: discordgo.AllowedMentions{
				Parse: []discordgo.AllowedMentionType{},
			},
		}

		switch {
		case item.RedactNSFW && item.UseEmbeds:
			qm.MessageSend = &discordgo.MessageSend{
				Components:      createRedactedComponents(post),
				Flags:           discordgo.MessageFlagsIsComponentsV2,
				AllowedMentions: discordgo.AllowedMentions{Parse: []discordgo.AllowedMentionType{}},
			}
		case item.RedactNSFW:
			qm.MessageStr = createRedactedPlainMessage(post)
		case item.UseEmbeds:
			qm.MessageSend = &discordgo.MessageSend{
				Components:      createPostComponents(post, item.SpoilersEnabled, p.Slow),
				Flags:           discordgo.MessageFlagsIsComponentsV2,
				AllowedMentions: discordgo.AllowedMentions{Parse: []discordgo.AllowedMentionType{}},
			}
		default:
			qm.MessageStr = createPlainMessage(post, item.SpoilersEnabled, p.Slow)
		}

		mqueue.QueueMessage(qm)

		feeds.MetricPostedMessages.With(prometheus.Labels{"source": "reddit"}).Inc()
		go analytics.RecordActiveUnit(item.GuildID, &Plugin{}, "posted_reddit_message")
	}

	return nil
}

// matchedFeed is a feed a post goes to. RedactNSFW is set for an NSFW post in a channel that isn't age restricted.
type matchedFeed struct {
	*models.RedditFeed
	RedactNSFW bool
}

func (p *PostHandlerImpl) FilterFeeds(feeds []*models.RedditFeed, post *reddit.Link) []matchedFeed {
	filteredItems := make([]matchedFeed, 0, len(feeds))

	limit := confMaxPostsHourFast.GetInt()
	if p.Slow {
		limit = confMaxPostsHourSlow.GetInt()
	}

OUTER:
	for _, c := range feeds {
		// remove duplicates
		for _, v := range filteredItems {
			if v.ChannelID == c.ChannelID {
				continue OUTER
			}
		}

		if post.Over18 && c.FilterNSFW == FilterNSFWIgnore {
			continue
		} else if !post.Over18 && c.FilterNSFW == FilterNSFWRequire {
			continue
		}

		if p.Slow && post.Score < c.MinUpvotes {
			continue
		}

		if !matchesFilters(c, post) {
			continue
		}

		redact := false
		if post.Over18 {
			restricted, reachable := channelAgeRestricted(c)
			if !reachable {
				continue
			}
			redact = !restricted
		}

		// Checked last, so posts the feed skips don't use up its hourly limit
		if !p.ratelimiter.CheckIncrement(time.Now(), c.GuildID, limit) {
			continue
		}

		filteredItems = append(filteredItems, matchedFeed{RedditFeed: c, RedactNSFW: redact})
	}

	return filteredItems
}

// matchesFilters applies a feed's flair and title filters, which only premium servers can set. Each
// term is a word or phrase matched as a whole, ignoring case.
func matchesFilters(feed *models.RedditFeed, post *reddit.Link) bool {
	flair := unescape(post.LinkFlairText)
	if len(feed.FilterFlairs) > 0 && !containsAnyPhrase(flair, feed.FilterFlairs) {
		return false
	}
	if containsAnyPhrase(flair, feed.FilterExcludedFlairs) {
		return false
	}

	title := unescape(post.Title)
	if len(feed.FilterKeywords) > 0 && !containsAnyPhrase(title, feed.FilterKeywords) {
		return false
	}

	return !containsAnyPhrase(title, feed.FilterExcludedKeywords)
}

func containsAnyPhrase(s string, phrases []string) bool {
	for _, phrase := range phrases {
		if containsPhrase(s, phrase) {
			return true
		}
	}
	return false
}

// containsPhrase reports whether the phrase is in s as whole words, so "art" doesn't match "party".
func containsPhrase(s, phrase string) bool {
	s = strings.ToLower(s)
	phrase = strings.ToLower(strings.TrimSpace(phrase))
	if phrase == "" {
		return false
	}

	for offset := 0; ; {
		i := strings.Index(s[offset:], phrase)
		if i < 0 {
			return false
		}

		start, end := offset+i, offset+i+len(phrase)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if (start == 0 || !isWordRune(before)) && (end == len(s) || !isWordRune(after)) {
			return true
		}

		_, size := utf8.DecodeRuneInString(s[start:])
		offset = start + size
	}
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isRemoved(post *reddit.Link) bool {
	if post.RemovedByCategory != "" {
		return true
	}

	return strings.EqualFold(post.Selftext, "[removed]") || strings.EqualFold(post.Selftext, "[deleted]")
}

var nsfwChannelCache = common.CacheSet.RegisterSlot("reddit_nsfw_channel", func(key any) (any, error) {
	channel, err := common.BotSession.Channel(key.(int64))
	if err != nil {
		return false, err
	}
	return channel.NSFW, nil
}, int64(0))

var ageRestrictedGuildCache = common.CacheSet.RegisterSlot("reddit_age_restricted_guild", func(key any) (any, error) {
	guild, err := common.BotSession.Guild(key.(int64))
	if err != nil {
		return false, err
	}
	return guild.AgeRestricted(), nil
}, int64(0))

var botStateAgeRestriction = botrest.GetChannelAgeRestricted

// channelAgeRestricted asks the bot's state first, which is current and costs no discord requests, and asks
// discord when the bot node can't answer. Every channel of an age restricted server counts as age restricted,
// though its own nsfw flag stays false. A failed lookup counts as not age restricted, so the post is redacted
// rather than posted somewhere it shouldn't be. A feed whose channel is gone or out of reach is disabled and
// reported unreachable, as sending to it would.
var channelAgeRestricted = func(feed *models.RedditFeed) (restricted, reachable bool) {
	state, err := botStateAgeRestriction(feed.GuildID, feed.ChannelID)
	if err == nil && state.Found {
		return state.Restricted, true
	}
	if err != nil {
		logger.WithError(err).WithField("guild_id", feed.GuildID).Debug("bot state couldn't tell if the reddit feed channel is age restricted, asking discord")
	}

	nsfw, err := nsfwChannelCache.Get(feed.ChannelID)
	if err != nil {
		if channelUnreachable(err) {
			logger.WithError(err).WithField("guild_id", feed.GuildID).WithField("feed_id", feed.ID).Warn("disabling reddit feed, channel is gone or out of reach")
			disableFeed(feed, mqueue.DisableReason(err))
			return false, false
		}

		logger.WithError(err).WithField("guild_id", feed.GuildID).WithField("channel_id", feed.ChannelID).Warn("failed checking if reddit feed channel is age restricted")
		return false, true
	}
	if nsfw.(bool) {
		return true, true
	}

	guildRestricted, err := ageRestrictedGuildCache.Get(feed.GuildID)
	if err != nil {
		logger.WithError(err).WithField("guild_id", feed.GuildID).Warn("failed checking if reddit feed server is age restricted")
		return false, true
	}
	return guildRestricted.(bool), true
}

func channelUnreachable(err error) bool {
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Message == nil {
		return false
	}
	return restErr.Message.Code == discordgo.ErrCodeUnknownChannel || restErr.Message.Code == discordgo.ErrCodeMissingAccess
}

type RedditIdSlice []string

// Len is the number of elements in the collection.
func (r RedditIdSlice) Len() int {
	return len(r)
}

// Less reports whether the element with
// index i should sort before the element with index j.
func (r RedditIdSlice) Less(i, j int) bool {
	a, err1 := strconv.ParseInt(r[i], 36, 64)
	b, err2 := strconv.ParseInt(r[j], 36, 64)
	if err1 != nil {
		logger.WithError(err1).Error("Failed parsing id")
	}
	if err2 != nil {
		logger.WithError(err2).Error("Failed parsing id")
	}

	return a > b
}

// Swap swaps the elements with indexes i and j.
func (r RedditIdSlice) Swap(i, j int) {
	temp := r[i]
	r[i] = r[j]
	r[j] = temp
}
