package rss

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"fmt"
	"html"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/mqueue"
	"github.com/botlabs-gg/yagpdb/v2/feeds"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/rss/models"
	"github.com/botlabs-gg/yagpdb/v2/web"
	"github.com/mediocregopher/radix/v3"
	"github.com/microcosm-cc/bluemonday"
	"github.com/mmcdole/gofeed"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

const (
	PollInterval       = time.Minute
	maxConcurrentFeeds = 25
	// each attempt gets feedFetchTimeout, and a fetch may make a direct one and one through the proxy
	feedFetchTimeout  = 30 * time.Second
	feedFetchDeadline = 2 * feedFetchTimeout

	// feeds on one domain are fetched one at a time with at least this long between requests
	domainRequestGap = 2 * time.Second
	// feeds a domain didn't get to within this much of a cycle wait for the next one, so a domain with
	// thousands of feeds can't hold up every other domain
	pollCycleBudget = PollInterval * 4 / 5

	// items older than this are never posted, so a feed that was unreachable for a
	// while doesn't dump its whole backlog once it comes back
	maxItemAge = 24 * time.Hour

	// a feed that fails for this long without a single successful fetch in between is
	// disabled. transient outages are far shorter than this, so anything that reaches
	// it is broken for good.
	feedFailureGracePeriod = 12 * time.Hour

	// how long we leave a host alone after it asks us to back off
	defaultFeedCooldown = 30 * time.Minute
	maxFeedCooldown     = 6 * time.Hour
	// some hosts ask for a retry within a minute and rate limit us again on the next poll
	minFeedCooldown = 15 * time.Minute

	// a failing feed is retried after minFailureBackoff, doubling up to maxFailureBackoff, instead of every
	// poll for the whole grace period
	minFailureBackoff = 5 * time.Minute
	maxFailureBackoff = 2 * time.Hour

	maxFeedSize  = 8 << 20
	feedStateTTL = 30 * 24 * time.Hour

	feedUserAgent = "YAGPDB.xyz (+https://yagpdb.xyz; https://github.com/botlabs-gg/yagpdb)"
	feedAccept    = "application/atom+xml, application/rss+xml, application/feed+json, application/xml;q=0.9, text/xml;q=0.9, */*;q=0.5"

	itemsPerMessage = 5
)

var metricFeedFetches = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "yagpdb_rss_fetches_total",
	Help: "RSS feed fetches by result",
}, []string{"result"})

var logger = common.GetPluginLogger(&Plugin{})

var descriptionSanitizer = bluemonday.StrictPolicy()

type Plugin struct {
	Stop chan *sync.WaitGroup
}

func (p *Plugin) StartFeed() {
	p.Stop = make(chan *sync.WaitGroup)
	go p.runFeedLoop()
}

func (p *Plugin) StopFeed(wg *sync.WaitGroup) {
	if p.Stop != nil {
		p.Stop <- wg
	} else {
		wg.Done()
	}
}

func (p *Plugin) Status() (string, string) {
	total, _ := models.RSSFeedSubscriptions().CountG(context.Background())
	return "Total RSS Feeds", fmt.Sprintf("%d", total)
}

func (p *Plugin) runFeedLoop() {
	ticker := time.NewTicker(PollInterval)
	p.pollFeeds()
	defer ticker.Stop()
	for {
		select {
		case wg := <-p.Stop:
			wg.Done()
			return
		case <-ticker.C:
			p.pollFeeds()
		}
	}
}

func (p *Plugin) pollFeeds() {
	ctx := context.Background()

	subs, err := models.RSSFeedSubscriptions(
		models.RSSFeedSubscriptionWhere.Enabled.EQ(true),
	).AllG(ctx)

	if err != nil {
		logger.WithError(err).Error("Failed to load RSS feed subscriptions")
		return
	}

	// many guilds subscribe to the same popular feeds, fetching each url once per cycle
	// keeps us off the host's rate limiter
	groups := make(map[string][]*models.RSSFeedSubscription)
	for _, sub := range subs {
		feedURL := strings.TrimSpace(sub.FeedURL)
		if feedURL == "" {
			continue
		}
		groups[feedURL] = append(groups[feedURL], sub)
	}

	domains := make(map[string][]string)
	for feedURL := range groups {
		domain := feedDomain(feedURL)
		domains[domain] = append(domains[domain], feedURL)
	}

	logger.Infof("Polling %d RSS feeds across %d unique urls on %d domains", len(subs), len(groups), len(domains))
	deadline := time.Now().Add(pollCycleBudget)
	sem := make(chan struct{}, maxConcurrentFeeds)

	var wg sync.WaitGroup
	for domain, urls := range domains {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.pollDomain(domain, urls, groups, sem, deadline)
		}()
	}
	wg.Wait()
}

// pollDomain fetches the feeds of one domain in turn and stops early when the domain pushes back. The order
// is shuffled so the feeds left over when the cycle runs out of time differ from cycle to cycle.
func (p *Plugin) pollDomain(domain string, urls []string, groups map[string][]*models.RSSFeedSubscription, sem chan struct{}, deadline time.Time) {
	if err := checkFeedDomainAllowed(urls[0]); err != nil {
		for _, feedURL := range urls {
			logger.WithField("url", feedURL).Info("Disabling RSS feed on a site with a dedicated feed")
			p.disableSubscriptions(feedURL, groups[feedURL], err.Error())
		}
		return
	}

	rand.Shuffle(len(urls), func(i, j int) { urls[i], urls[j] = urls[j], urls[i] })

	var lastRequest time.Time
	for i, feedURL := range urls {
		if wait := time.Until(lastRequest.Add(domainRequestGap)); wait > 0 {
			time.Sleep(wait)
		}

		if time.Now().After(deadline) {
			metricFeedFetches.With(prometheus.Labels{"result": "deferred"}).Add(float64(len(urls) - i))
			return
		}

		if domainCooldownUntil(domain).After(time.Now()) {
			metricFeedFetches.With(prometheus.Labels{"result": "cooldown"}).Add(float64(len(urls) - i))
			return
		}

		sem <- struct{}{}
		lastRequest = time.Now()
		backedOff := p.pollFeedURLSafe(feedURL, groups[feedURL])
		<-sem

		if backedOff {
			return
		}
	}
}

// pollFeedURLSafe recovers from panics so one bad feed can't take down the whole feeds process
func (p *Plugin) pollFeedURLSafe(feedURL string, subs []*models.RSSFeedSubscription) (backedOff bool) {
	defer func() {
		if r := recover(); r != nil {
			logger.WithField("url", feedURL).Errorf("recovered from panic while polling rss feed\n%v\n%s", r, debug.Stack())
		}
	}()

	return p.pollFeedURL(feedURL, subs)
}

// pollFeedURL reports whether the feed's domain asked us to back off
func (p *Plugin) pollFeedURL(feedURL string, subs []*models.RSSFeedSubscription) bool {
	state, err := LoadFeedState(feedURL)
	if err != nil {
		logger.WithError(err).WithField("url", feedURL).Warn("Failed loading RSS feed state, fetching without it")
	}

	if state.CooldownUntil.After(time.Now()) {
		metricFeedFetches.With(prometheus.Labels{"result": "cooldown"}).Inc()
		return false
	}

	if state.RetryAt.After(time.Now()) {
		metricFeedFetches.With(prometheus.Labels{"result": "backoff"}).Inc()
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), feedFetchDeadline)
	defer cancel()

	res, err := fetchFeed(ctx, feedURL, state)
	if err != nil {
		return p.handleFetchFailure(feedURL, subs, state, err)
	}

	recordFetchSuccess(feedURL, res)
	if res.NotModified {
		metricFeedFetches.With(prometheus.Labels{"result": "not_modified"}).Inc()
		return false
	}
	metricFeedFetches.With(prometheus.Labels{"result": "ok"}).Inc()

	items := collectPostableItems(res.Feed)
	if len(items) == 0 {
		return false
	}

	for _, sub := range subs {
		p.processFeed(sub, res.Feed, items)
	}
	return false
}

// handleFetchFailure decides what a failed fetch means for the subscriptions behind it:
// back off when the host asks us to, disable right away on a permanent status, and
// otherwise give the feed feedFailureGracePeriod to recover before disabling it. A back off applies to the
// whole domain, and the return value reports whether there was one.
func (p *Plugin) handleFetchFailure(feedURL string, subs []*models.RSSFeedSubscription, state *feedState, err error) bool {
	l := logger.WithError(err).WithField("url", feedURL)
	now := time.Now()

	fErr, _ := err.(*fetchError)

	if cooldown := cooldownFor(fErr); cooldown > 0 {
		metricFeedFetches.With(prometheus.Labels{"result": "rate_limited"}).Inc()
		until := now.Add(cooldown)
		l.Warnf("RSS feed host asked us to back off, not fetching its domain again until %s", until.UTC().Format(time.RFC1123))
		setDomainCooldown(feedDomain(feedURL), until)
		saveFeedState(feedURL, map[string]string{
			"cooldown_until": formatUnix(until),
			"last_error":     fmt.Sprintf("%s (retrying in %s)", publicFeedError(err), common.HumanizeDuration(common.DurationPrecisionMinutes, cooldown)),
		})
		return true
	}

	metricFeedFetches.With(prometheus.Labels{"result": "error"}).Inc()

	if fErr != nil && isPermanentStatus(fErr.StatusCode) {
		l.Warnf("Disabling RSS feed, the url returned %d", fErr.StatusCode)
		p.disableSubscriptions(feedURL, subs, publicFeedError(err))
		return false
	}

	firstFailure := state.FirstFailure
	if firstFailure.IsZero() {
		firstFailure = now
	}

	if now.Sub(firstFailure) >= feedFailureGracePeriod {
		l.Warnf("Disabling RSS feed, it has been failing since %s", firstFailure.UTC().Format(time.RFC1123))
		p.disableSubscriptions(feedURL, subs, fmt.Sprintf("it kept failing for %s, the last error was: %s", common.HumanizeDuration(common.DurationPrecisionHours, feedFailureGracePeriod), publicFeedError(err)))
		return false
	}

	failures := state.Failures + 1
	retryAt := now.Add(failureBackoff(failures))
	l.Warnf("Failed fetching RSS feed %d times in a row, first failed %s, retrying %s", failures, common.HumanizeTime(common.DurationPrecisionMinutes, firstFailure), common.HumanizeTime(common.DurationPrecisionMinutes, retryAt))
	saveFeedState(feedURL, map[string]string{
		"first_failure": formatUnix(firstFailure),
		"failures":      strconv.Itoa(failures),
		"retry_at":      formatUnix(retryAt),
		"last_error":    publicFeedError(err),
	})
	return false
}

// disableSubscriptions turns the feed off for every subscription behind it and tells each channel why. reason
// is shown to server admins, so it must not carry network details.
func (p *Plugin) disableSubscriptions(feedURL string, subs []*models.RSSFeedSubscription, reason string) {
	ids := make([]int, 0, len(subs))
	for _, sub := range subs {
		ids = append(ids, sub.ID)
	}

	if len(ids) > 0 {
		_, err := models.RSSFeedSubscriptions(
			models.RSSFeedSubscriptionWhere.ID.IN(ids),
		).UpdateAllG(context.Background(), models.M{"enabled": false, "updated_at": time.Now()})
		if err != nil {
			logger.WithError(err).WithField("url", feedURL).Error("Failed disabling RSS feed subscriptions")
			return
		}
	}

	// the failure clock is reset so re-enabling the feed gives it a fresh grace period,
	// the error is kept around so the control panel can explain what happened
	saveFeedState(feedURL, map[string]string{"last_error": reason}, "first_failure", "failures", "retry_at")

	for _, sub := range subs {
		cplogs.AddBotEntry(sub.GuildID, panelLogKeyDisabledFeed, cplogs.StringParam(sub.FeedURL), cplogs.StringParam(reason))
		notifyFeedDisabled(sub, reason)
	}
}

func notifyFeedDisabled(sub *models.RSSFeedSubscription, reason string) {
	err := mqueue.QueueMessage(&mqueue.QueuedElement{
		GuildID:      sub.GuildID,
		ChannelID:    sub.ChannelID,
		Source:       "rss",
		SourceItemID: strconv.Itoa(sub.ID),
		MessageSend: &discordgo.MessageSend{
			Content:         feedDisabledMessage(sub, reason),
			Flags:           discordgo.MessageFlagsSuppressEmbeds,
			AllowedMentions: discordgo.AllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		},
		AllowedMentions: discordgo.AllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		Priority:        2,
	})
	if err != nil {
		logger.WithError(err).WithField("feed_id", sub.ID).Warn("Failed queueing RSS feed disabled notice")
	}
}

func feedDisabledMessage(sub *models.RSSFeedSubscription, reason string) string {
	return fmt.Sprintf("⚠️ **RSS feed disabled**\nThe feed <%s> was turned off because %s.\nOnce it works again, turn it back on in the [control panel](<%s/rss>).",
		strings.TrimSpace(sub.FeedURL), reason, web.ManageServerURL(sub.GuildID))
}

// the 4xx responses that can clear up on their own, so they get the same grace period
// as a 5xx instead of disabling the feed
var transientClientStatuses = []int{
	http.StatusRequestTimeout, // the origin gave up waiting on us, not a broken feed
	http.StatusTooEarly,       // asked to replay the request later
	http.StatusTooManyRequests,
}

// isPermanentStatus reports whether a status means the feed is broken rather than
// having a bad day. the rest of the 4xx range says the request itself is wrong, and
// repeating it every poll won't make it right.
func isPermanentStatus(status int) bool {
	return status >= 400 && status < 500 && !slices.Contains(transientClientStatuses, status)
}

// cooldownFor returns how long to leave a host alone after it pushed back, or 0 if it didn't
func cooldownFor(err *fetchError) time.Duration {
	if err == nil {
		return 0
	}
	if err.StatusCode != http.StatusTooManyRequests && err.StatusCode != http.StatusServiceUnavailable {
		return 0
	}

	cooldown := err.RetryAfter
	if cooldown <= 0 {
		if err.StatusCode != http.StatusTooManyRequests {
			return 0
		}
		cooldown = defaultFeedCooldown
	}

	return min(max(cooldown, minFeedCooldown), maxFeedCooldown)
}

// failureBackoff returns how long to wait before retrying a feed that has failed this many times in a row
func failureBackoff(failures int) time.Duration {
	backoff := minFailureBackoff
	for i := 1; i < failures && backoff < maxFailureBackoff; i++ {
		backoff *= 2
	}
	return min(backoff, maxFailureBackoff)
}

var (
	panelLogKeyDisabledFeed         = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "rss_disabled_feed", FormatString: "Disabled the RSS feed %s, because %s"})
	panelLogKeyDisabledExcessFeeds  = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "rss_disabled_excess_feeds", FormatString: "Disabled %d RSS feeds over the free limit, because premium was removed from the server"})
	panelLogKeyDisabledAnnouncement = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "rss_disabled_custom_announcement", FormatString: "Disabled the custom RSS announcement, because premium was removed from the server"})
)

func (p *Plugin) DisableFeed(elem *mqueue.QueuedElement, err error) {
	logger.WithError(err).WithField("source_id", elem.SourceItemID).Error("Disabling RSS feed via mqueue")
	id, convErr := strconv.ParseInt(elem.SourceItemID, 10, 64)
	if convErr != nil {
		logger.WithError(convErr).WithField("source_id", elem.SourceItemID).Error("Invalid SourceItemID for disabling RSS feed")
		return
	}

	sub, findErr := models.RSSFeedSubscriptions(
		models.RSSFeedSubscriptionWhere.ID.EQ(int(id)),
		models.RSSFeedSubscriptionWhere.Enabled.EQ(true),
	).OneG(context.Background())
	if findErr != nil {
		if findErr != sql.ErrNoRows {
			logger.WithError(findErr).WithField("feed_id", id).Error("Failed finding RSS feed to disable")
		}
		return
	}

	sub.Enabled = false
	if _, updateErr := sub.UpdateG(context.Background(), boil.Whitelist("enabled")); updateErr != nil {
		logger.WithError(updateErr).WithField("feed_id", id).Error("Failed to disable RSS feed")
		return
	}
	cplogs.AddBotEntry(sub.GuildID, panelLogKeyDisabledFeed, cplogs.StringParam(sub.FeedURL), cplogs.StringParam(mqueue.DisableReason(err)))
}

// Helper to compute MD5 hash of a string
func md5Hash(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

// Returns the Redis key for the seen set for a feed subscription
func seenSetKey(feedID int) string {
	return fmt.Sprintf("rss:seen:%d", feedID)
}

func itemScore(published *time.Time) int64 {
	if published != nil {
		return published.Unix()
	}
	return time.Now().Unix()
}

// claimItem marks an item as seen and reports whether this caller was the one that
// claimed it. the add is atomic so two pollers can never post the same item twice.
func claimItem(feedID int, link string, published *time.Time) (bool, error) {
	var added int
	err := common.RedisPool.Do(radix.FlatCmd(&added, "ZADD", seenSetKey(feedID), "NX", itemScore(published), md5Hash(link)))
	return added == 1, err
}

// releaseItems undoes claimItem for items we ended up not posting, so they get
// another chance on the next poll instead of being silently dropped
func releaseItems(feedID int, links []string) {
	if len(links) == 0 {
		return
	}

	args := make([]string, 0, len(links)+1)
	args = append(args, seenSetKey(feedID))
	for _, link := range links {
		args = append(args, md5Hash(link))
	}

	if err := common.RedisPool.Do(radix.Cmd(nil, "ZREM", args...)); err != nil {
		logger.WithError(err).WithField("feed_id", feedID).Warn("Failed releasing unposted RSS items")
	}
}

// SeedSeenItems marks everything currently in the feed as seen, so a newly added
// subscription starts quiet instead of posting the existing backlog
func SeedSeenItems(feedID int, feed *gofeed.Feed) error {
	args := make([]string, 0, len(feed.Items)*2+1)
	args = append(args, seenSetKey(feedID))
	for _, item := range feed.Items {
		if !isPostableLink(item.Link) {
			continue
		}
		args = append(args, strconv.FormatInt(itemScore(publishedAt(item)), 10), md5Hash(item.Link))
	}

	if len(args) == 1 {
		return nil
	}

	return common.RedisPool.Do(radix.Cmd(nil, "ZADD", args...))
}

// Cleans up items older than 90 days for this feed
func cleanupOldItems(feedID int) error {
	key := seenSetKey(feedID)
	oldest := time.Now().Add(-90 * 24 * time.Hour).Unix()
	return common.RedisPool.Do(radix.Cmd(nil, "ZREMRANGEBYSCORE", key, "0", fmt.Sprintf("%d", oldest)))
}

func (p *Plugin) processFeed(sub *models.RSSFeedSubscription, feed *gofeed.Feed, items []*feedItem) {
	posted := 0

	announcement, err := enabledAnnouncement(sub.GuildID)
	if err != nil {
		logger.WithError(err).WithField("guild_id", sub.GuildID).Error("Failed loading custom RSS announcement, posting the default message")
	}

	for i := 0; i < len(items); i += itemsPerMessage {
		batch := items[i:min(i+itemsPerMessage, len(items))]

		claimedItems, claimed := claimItems(sub, batch)
		if len(claimed) == 0 {
			continue
		}

		if announcement != nil {
			if err := publishCustomAnnouncement(newCustomAnnouncement(sub, feed, claimedItems)); err != nil {
				logger.WithError(err).WithField("feed_id", sub.ID).Error("Failed publishing custom RSS announcement")
				releaseItems(sub.ID, claimed)
				continue
			}
			posted += len(claimed)
			continue
		}

		container := renderFeedContainer(sub, feed, claimedItems)

		parseMentions := []discordgo.AllowedMentionType{}
		if sub.MentionEveryone {
			parseMentions = append(parseMentions, discordgo.AllowedMentionTypeEveryone)
		} else if len(sub.MentionRoles) > 0 {
			parseMentions = append(parseMentions, discordgo.AllowedMentionTypeRoles)
		}

		msgSend := &discordgo.MessageSend{
			Components:      []discordgo.TopLevelComponent{container},
			Flags:           discordgo.MessageFlagsIsComponentsV2,
			AllowedMentions: discordgo.AllowedMentions{Parse: parseMentions},
		}

		err := mqueue.QueueMessage(&mqueue.QueuedElement{
			GuildID:      sub.GuildID,
			ChannelID:    sub.ChannelID,
			Source:       "rss",
			SourceItemID: strconv.Itoa(sub.ID),
			MessageSend:  msgSend,
			Priority:     2,
			AllowedMentions: discordgo.AllowedMentions{
				Parse: parseMentions,
			},
		})
		if err != nil {
			logger.WithError(err).WithField("feed_id", sub.ID).Error("Failed queueing RSS message")
			releaseItems(sub.ID, claimed)
			continue
		}

		feeds.MetricPostedMessages.With(prometheus.Labels{"source": "rss"}).Inc()
		posted += len(claimed)
	}

	if posted == 0 {
		return
	}

	logger.Infof("Posted %d new items for feed %s", posted, sub.FeedURL)

	if err := cleanupOldItems(sub.ID); err != nil {
		logger.WithError(err).WithField("feed_id", sub.ID).Warn("Failed to cleanup old RSS deduplication entries")
	}
}

// claimItems claims a batch of items for this subscription and returns the ones it claimed with their links,
// items already claimed by an earlier poll are skipped
func claimItems(sub *models.RSSFeedSubscription, batch []*feedItem) ([]*feedItem, []string) {
	claimedItems := make([]*feedItem, 0, len(batch))
	claimed := make([]string, 0, len(batch))
	for _, item := range batch {
		claimedItem, err := claimItem(sub.ID, item.Link, item.PublishedAt)
		if err != nil {
			logger.WithError(err).WithField("feed_id", sub.ID).Warn("Failed to check RSS deduplication set")
			continue
		}
		if !claimedItem {
			continue
		}

		claimedItems = append(claimedItems, item)
		claimed = append(claimed, item.Link)
	}

	return claimedItems, claimed
}

// renderFeedContainer shows the feed's name and any mentions on top, then one collapsible entry per item
func renderFeedContainer(sub *models.RSSFeedSubscription, feed *gofeed.Feed, items []*feedItem) discordgo.Container {
	container := discordgo.Container{AccentColor: 0x2b7cff}

	header := "-# " + feedSourceLine(sub, feed)
	if mentions := subscriptionMentions(sub); mentions != "" {
		header = mentions + "\n" + header
	}
	container.Components = append(container.Components, discordgo.TextDisplay{Content: header})

	collapsible := discordgo.Collapsible{}
	for _, item := range items {
		collapsible.Items = append(collapsible.Items, renderCollapsibleItem(item, len(items) == 1))
	}
	container.Components = append(container.Components, collapsible)

	return container
}

func renderCollapsibleItem(item *feedItem, expanded bool) discordgo.CollapsibleItem {
	return discordgo.CollapsibleItem{
		Label:       itemTitle(item, 100),
		Description: itemAuthor(item.Item),
		Expanded:    expanded,
		Components:  []discordgo.TopLevelComponent{renderItem(item)},
	}
}

func subscriptionMentions(sub *models.RSSFeedSubscription) string {
	return feeds.Mentions(sub.MentionEveryone, sub.MentionRoles)
}

// feedSourceLine names the feed, linked to its site when it has one
func feedSourceLine(sub *models.RSSFeedSubscription, feed *gofeed.Feed) string {
	name := cleanFeedText(feed.Title, 100)
	if name == "" {
		name = feedDomain(sub.FeedURL)
	}

	if isPostableLink(feed.Link) {
		return fmt.Sprintf("[%s](%s)", escapeLinkText(name), feed.Link)
	}
	return name
}

// renderItem shows an item as its linked title, a short summary and when it was published, with its image
// on the side when it has one
func renderItem(item *feedItem) discordgo.TopLevelComponent {
	title := itemTitle(item, 200)

	lines := []string{fmt.Sprintf("**[%s](%s)**", escapeLinkText(title), item.Link)}
	if summary := cleanFeedText(item.Description, 200); summary != "" && summary != title {
		lines = append(lines, summary)
	}

	var meta []string
	if author := itemAuthor(item.Item); author != "" {
		meta = append(meta, author)
	}
	if item.PublishedAt != nil {
		meta = append(meta, fmt.Sprintf("<t:%d:R>", item.PublishedAt.Unix()))
	}
	if len(meta) > 0 {
		lines = append(lines, "-# "+strings.Join(meta, " · "))
	}

	text := discordgo.TextDisplay{Content: strings.Join(lines, "\n")}

	thumbURL := itemImageURL(item.Item)
	if !isPostableLink(thumbURL) {
		return text
	}

	return discordgo.Section{
		Components: []discordgo.SectionComponentPart{text},
		Accessory:  discordgo.Thumbnail{Media: discordgo.UnfurledMediaItem{URL: thumbURL}},
	}
}

func itemTitle(item *feedItem, maxLen int) string {
	if title := cleanFeedText(item.Title, maxLen); title != "" {
		return title
	}
	return "Untitled"
}

func itemAuthor(item *gofeed.Item) string {
	for _, author := range item.Authors {
		if author != nil {
			if name := cleanFeedText(author.Name, 60); name != "" {
				return name
			}
		}
	}
	return ""
}

// cleanFeedText strips html from feed text and folds it onto one line, so it can't break the markdown around it
func cleanFeedText(s string, maxLen int) string {
	text := html.UnescapeString(descriptionSanitizer.Sanitize(s))
	text = strings.Join(strings.Fields(text), " ")
	return common.CutStringShort(text, maxLen)
}

var linkTextEscaper = strings.NewReplacer("[", "\\[", "]", "\\]")

func escapeLinkText(s string) string {
	return linkTextEscaper.Replace(s)
}

func itemImageURL(item *gofeed.Item) string {
	if item.Image != nil && item.Image.URL != "" {
		return item.Image.URL
	}

	for _, enc := range item.Enclosures {
		if strings.HasPrefix(enc.Type, "image/") && enc.URL != "" {
			return enc.URL
		}
	}

	if url := extractImageFromMediaExtensions(item); url != "" {
		return url
	}
	if url := extractFirstImageFromHTML(item.Content); url != "" {
		return url
	}
	return extractFirstImageFromHTML(item.Description)
}

// feedItem is a feed entry that passed the link and age checks, with its publish time
// resolved once so every subscriber of the same url reuses it
type feedItem struct {
	*gofeed.Item
	PublishedAt *time.Time
}

func publishedAt(item *gofeed.Item) *time.Time {
	if item.PublishedParsed != nil {
		return item.PublishedParsed
	}
	return item.UpdatedParsed
}

func isPostableLink(link string) bool {
	if link == "" {
		return false
	}
	u, err := url.ParseRequestURI(link)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

// collectPostableItems returns the items worth posting, oldest first
func collectPostableItems(feed *gofeed.Feed) []*feedItem {
	cutoff := time.Now().Add(-maxItemAge)

	items := make([]*feedItem, 0, len(feed.Items))
	for _, item := range slices.Backward(feed.Items) {

		if !isPostableLink(item.Link) {
			continue
		}

		published := publishedAt(item)
		if published != nil && published.Before(cutoff) {
			continue
		}

		items = append(items, &feedItem{Item: item, PublishedAt: published})
	}

	return items
}

// Helper: extract first <img src=...> from HTML
var imgSrcRegexp = regexp.MustCompile(`<img[^>]+src=["']([^"']+)["']`)

func extractFirstImageFromHTML(html string) string {
	matches := imgSrcRegexp.FindStringSubmatch(html)
	if len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// Helper: extract first image from media extensions (media:content, media:thumbnail, media:group)
func extractImageFromMediaExtensions(item *gofeed.Item) string {
	// Check <media:content> and <media:thumbnail> at the top level
	for _, ext := range []string{"content", "thumbnail"} {
		if mediaExts, ok := item.Extensions["media"][ext]; ok {
			for _, extVal := range mediaExts {
				if url, ok := extVal.Attrs["url"]; ok && url != "" {
					if t, ok := extVal.Attrs["type"]; !ok || strings.HasPrefix(t, "image/") {
						return url
					}
				}
			}
		}
	}
	// Check <media:group>
	if groups, ok := item.Extensions["media"]["group"]; ok {
		for _, group := range groups {
			for _, ext := range []string{"content", "thumbnail"} {
				if children, ok := group.Children["media:"+ext]; ok {
					for _, extVal := range children {
						if url, ok := extVal.Attrs["url"]; ok && url != "" {
							if t, ok := extVal.Attrs["type"]; !ok || strings.HasPrefix(t, "image/") {
								return url
							}
						}
					}
				}
			}
		}
	}
	return ""
}

func (p *Plugin) PluginInfo() *common.PluginInfo {
	return &common.PluginInfo{
		Name:     "RSS",
		SysName:  "rss",
		Category: common.PluginCategoryFeeds,
	}
}

func (p *Plugin) OnRemovedPremiumGuild(guildID int64) error {
	logger.WithField("guild_id", guildID).Infof("Enforcing free RSS feed limits after premium removal")
	ctx := context.Background()

	numDisabled, err := models.RSSAnnouncements(
		models.RSSAnnouncementWhere.GuildID.EQ(guildID),
		models.RSSAnnouncementWhere.Enabled.EQ(true),
	).UpdateAllG(ctx, models.M{"enabled": false})
	if err != nil {
		logger.WithError(err).WithField("guild_id", guildID).Error("failed disabling custom RSS announcement after premium removal")
	} else if numDisabled > 0 {
		cplogs.AddBotEntry(guildID, panelLogKeyDisabledAnnouncement)
	}

	toDisable, err := models.RSSFeedSubscriptions(
		models.RSSFeedSubscriptionWhere.GuildID.EQ(guildID),
		models.RSSFeedSubscriptionWhere.Enabled.EQ(true),
		qm.OrderBy("id DESC"),
		qm.Offset(GuildMaxRSSFeedsFree),
	).AllG(ctx)

	if err != nil {
		logger.WithError(err).WithField("guild_id", guildID).Error("failed disabling excess feeds after premium removal")
		return err
	}

	disabled := 0
	for _, feed := range toDisable {
		feed.Enabled = false
		if _, err := feed.UpdateG(ctx, boil.Infer()); err != nil {
			logger.WithError(err).WithField("guild_id", guildID).WithField("feed_id", feed.ID).Error("failed disabling excess feed after premium removal")
			continue
		}
		disabled++
	}
	if disabled > 0 {
		cplogs.AddBotEntry(guildID, panelLogKeyDisabledExcessFeeds, cplogs.IntParam(int64(disabled)))
	}

	return nil
}

func RegisterPlugin() {
	common.InitSchemas("rss", DBSchemas...)
	plugin := &Plugin{}
	common.RegisterPlugin(plugin)
	mqueue.RegisterSource("rss", plugin)
}
