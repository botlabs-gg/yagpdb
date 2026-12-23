package reddit

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/reddit/models"
	"github.com/botlabs-gg/yagpdb/v2/web"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"github.com/volatiletech/sqlboiler/v4/types"
	"goji.io"
	"goji.io/pat"
)

//go:embed assets/reddit.html
var PageHTML string

type CtxKey int

const (
	CurrentConfig CtxKey = iota
)

type CreateForm struct {
	Subreddit       string `schema:"subreddit" valid:",1,100"`
	Slow            bool   `schema:"slow"`
	Channel         int64  `schema:"channel" valid:"channel,true"`
	ID              int64  `schema:"id"`
	PlainText       bool   `schema:"plain_text"`
	NSFWMode        int    `schema:"nsfw_filter"`
	SpoilersEnabled bool   `schema:"spoilers_enabled"`
	MinUpvotes      int    `schema:"min_upvotes" valid:"0,"`
	FeedFilters
}

type UpdateForm struct {
	Channel         int64 `schema:"channel" valid:"channel,true"`
	ID              int64 `schema:"id"`
	PlainText       bool  `schema:"plain_text"`
	NSFWMode        int   `schema:"nsfw_filter"`
	SpoilersEnabled bool  `schema:"spoilers_enabled"`
	MinUpvotes      int   `schema:"min_upvotes" valid:"0,"`
	FeedEnabled     bool  `schema:"feed_enabled"`
	FeedFilters
}

// FeedFilters are the premium only filters, each tag in the dashboard sent as its own value.
type FeedFilters struct {
	Flairs           []string `schema:"filter_flairs"`
	ExcludedFlairs   []string `schema:"filter_excluded_flairs"`
	Keywords         []string `schema:"filter_keywords"`
	ExcludedKeywords []string `schema:"filter_excluded_keywords"`
}

const (
	MaxFlairsPerFeed    = 10
	MaxPhrasesPerList   = 20
	maxFilterTermLength = 64
)

// apply sets the filters on the feed, for premium servers only.
func (f FeedFilters) apply(ctx context.Context, feed *models.RedditFeed) error {
	if !premium.ContextPremium(ctx) {
		return nil
	}

	flairs, err := parseFilterTerms("Flairs", f.Flairs)
	if err != nil {
		return err
	}
	excludedFlairs, err := parseFilterTerms("Flairs", f.ExcludedFlairs)
	if err != nil {
		return err
	}
	if len(flairs)+len(excludedFlairs) > MaxFlairsPerFeed {
		return fmt.Errorf("At most %d flairs per feed, counting the ones to include and the ones to skip", MaxFlairsPerFeed)
	}

	keywords, err := parseFilterTerms("Words and phrases", f.Keywords)
	if err != nil {
		return err
	}
	excludedKeywords, err := parseFilterTerms("Words and phrases", f.ExcludedKeywords)
	if err != nil {
		return err
	}
	if len(keywords) > MaxPhrasesPerList || len(excludedKeywords) > MaxPhrasesPerList {
		return fmt.Errorf("At most %d words and phrases to include, and %d to skip, per feed", MaxPhrasesPerList, MaxPhrasesPerList)
	}

	feed.FilterFlairs = flairs
	feed.FilterExcludedFlairs = excludedFlairs
	feed.FilterKeywords = keywords
	feed.FilterExcludedKeywords = excludedKeywords
	return nil
}

// parseFilterTerms tidies the tags, also splitting any typed with commas in one go.
func parseFilterTerms(name string, values []string) (types.StringArray, error) {
	terms := types.StringArray{}
	seen := make(map[string]bool)
	for _, value := range values {
		for _, term := range strings.Split(value, ",") {
			term = strings.Join(strings.Fields(term), " ")
			if term == "" || seen[strings.ToLower(term)] {
				continue
			}
			if utf8.RuneCountInString(term) > maxFilterTermLength {
				return nil, fmt.Errorf("%s can be at most %d characters each", name, maxFilterTermLength)
			}

			seen[strings.ToLower(term)] = true
			terms = append(terms, term)
		}
	}

	return terms, nil
}

// nsfwChannelWarning warns about a feed that only posts NSFW posts into a channel that can't receive them.
func nsfwChannelWarning(guild *dstate.GuildSet, channelID int64, nsfwMode int) *web.Alert {
	if nsfwMode != FilterNSFWRequire {
		return nil
	}
	if channel := guild.GetChannel(channelID); channel == nil || channel.NSFW || guild.AgeRestricted() {
		return nil
	}

	return web.WarningAlert("This channel isn't age-restricted, so this feed's NSFW posts will only show a link to Reddit with their content redacted. Mark the channel age-restricted to see them in full.")
}

var (
	panelLogKeyAddedFeed   = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_added_feed", FormatString: "Added reddit feed from %s"})
	panelLogKeyUpdatedFeed = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_updated_feed", FormatString: "Updated reddit feed from %s"})
	panelLogKeyRemovedFeed = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "reddit_removed_feed", FormatString: "Removed reddit feed from %s"})
)

func (p *Plugin) InitWeb() {
	web.AddHTMLTemplate("reddit/assets/reddit.html", PageHTML)
	web.AddSidebarItem(web.SidebarCategoryFeeds, &web.SidebarItem{
		Name: "Reddit",
		URL:  "reddit",
		Icon: "fab fa-reddit",
	})

	redditMux := goji.SubMux()
	web.CPMux.Handle(pat.New("/reddit/*"), redditMux)
	web.CPMux.Handle(pat.New("/reddit"), redditMux)

	// All handlers here require guild channels present
	redditMux.Use(web.RequireBotMemberMW)
	redditMux.Use(web.RequirePermMW(discordgo.PermissionManageWebhooks))
	redditMux.Use(baseData)

	redditMux.Handle(pat.Get("/"), web.RenderHandler(HandleReddit, "cp_reddit"))
	redditMux.Handle(pat.Get(""), web.RenderHandler(HandleReddit, "cp_reddit"))

	// If only html forms allowed patch and delete.. if only
	redditMux.Handle(pat.Post(""), web.FormParserMW(web.RenderHandler(HandleNew, "cp_reddit"), CreateForm{}))
	redditMux.Handle(pat.Post("/"), web.FormParserMW(web.RenderHandler(HandleNew, "cp_reddit"), CreateForm{}))
	redditMux.Handle(pat.Post("/:item/update"), web.FormParserMW(web.RenderHandler(HandleModify, "cp_reddit"), UpdateForm{}))
	redditMux.Handle(pat.Post("/:item/delete"), web.RenderHandler(HandleRemove, "cp_reddit"))
}

// Adds the current config to the context
func baseData(inner http.Handler) http.Handler {
	mw := func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		activeGuild, templateData := web.GetBaseCPContextData(ctx)
		templateData["VisibleURL"] = "/manage/" + discordgo.StrID(activeGuild.ID) + "/reddit/"
		templateData["MaxFlairsPerFeed"] = MaxFlairsPerFeed
		templateData["MaxPhrasesPerList"] = MaxPhrasesPerList

		feeds, err := models.RedditFeeds(models.RedditFeedWhere.GuildID.EQ(activeGuild.ID)).AllG(ctx)
		if web.CheckErr(templateData, err, "Failed retrieving config, message support in the yagpdb server", web.CtxLogger(ctx).Error) {
			web.LogIgnoreErr(web.Templates.ExecuteTemplate(w, "cp_reddit", templateData))
		} else {
			sort.Slice(feeds, func(i, j int) bool {
				return feeds[i].Subreddit < feeds[j].Subreddit
			})
		}

		inner.ServeHTTP(w, r.WithContext(context.WithValue(ctx, CurrentConfig, feeds)))
	}

	return http.HandlerFunc(mw)
}

func HandleReddit(w http.ResponseWriter, r *http.Request) any {
	ctx := r.Context()
	_, templateData := web.GetBaseCPContextData(ctx)

	currentConfig := ctx.Value(CurrentConfig).(models.RedditFeedSlice)
	templateData["RedditConfig"] = currentConfig
	templateData["FreeLimit"] = GuildMaxFeedsNormal
	templateData["PremiumLimit"] = GuildMaxFeedsPremium

	return templateData
}

func HandleNew(w http.ResponseWriter, r *http.Request) any {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)

	currentConfig := ctx.Value(CurrentConfig).(models.RedditFeedSlice)

	templateData["RedditConfig"] = currentConfig
	templateData["FreeLimit"] = GuildMaxFeedsNormal
	templateData["PremiumLimit"] = GuildMaxFeedsPremium

	newElem := ctx.Value(common.ContextKeyParsedForm).(*CreateForm)
	ok := ctx.Value(common.ContextKeyFormOk).(bool)
	if !ok {
		return templateData
	}

	maxFeeds := MaxFeedForCtx(ctx)
	if len(currentConfig) >= maxFeeds {
		return templateData.AddAlerts(web.ErrorAlert(fmt.Sprintf("Max %d feeds allowed (or %d for premium servers)", GuildMaxFeedsNormal, GuildMaxFeedsPremium)))
	}

	subreddit := strings.TrimSpace(newElem.Subreddit)
	subreddit = strings.ToLower(subreddit)
	subreddit = strings.TrimPrefix(subreddit, "/")
	subreddit = strings.TrimPrefix(subreddit, "r/")

	watchItem := &models.RedditFeed{
		GuildID:                activeGuild.ID,
		ChannelID:              newElem.Channel,
		Subreddit:              subreddit,
		UseEmbeds:              !newElem.PlainText,
		FilterNSFW:             newElem.NSFWMode,
		SpoilersEnabled:        newElem.SpoilersEnabled,
		Disabled:               false,
		FilterFlairs:           types.StringArray{},
		FilterKeywords:         types.StringArray{},
		FilterExcludedKeywords: types.StringArray{},
		FilterExcludedFlairs:   types.StringArray{},
	}

	if newElem.Slow {
		watchItem.Slow = true
		watchItem.MinUpvotes = newElem.MinUpvotes
	}

	if err := newElem.FeedFilters.apply(ctx, watchItem); err != nil {
		return templateData.AddAlerts(web.ErrorAlert(err.Error()))
	}

	err := watchItem.InsertG(ctx, boil.Infer())
	if web.CheckErr(templateData, err, "Failed saving item :'(", web.CtxLogger(ctx).Error) {
		return templateData
	}

	currentConfig = append(currentConfig, watchItem)
	sort.Slice(currentConfig, func(i, j int) bool {
		return currentConfig[i].Subreddit < currentConfig[j].Subreddit
	})

	templateData["RedditConfig"] = currentConfig
	templateData["FreeLimit"] = GuildMaxFeedsNormal
	templateData["PremiumLimit"] = GuildMaxFeedsPremium
	templateData.AddAlerts(web.SucessAlert("Sucessfully added subreddit feed for /r/" + watchItem.Subreddit))
	if warning := nsfwChannelWarning(activeGuild, watchItem.ChannelID, watchItem.FilterNSFW); warning != nil {
		templateData.AddAlerts(warning)
	}

	go cplogs.RetryAddEntry(web.NewLogEntryFromContext(r.Context(), panelLogKeyAddedFeed, &cplogs.Param{Type: cplogs.ParamTypeString, Value: watchItem.Subreddit}))
	go pubsub.Publish("reddit_clear_subreddit_cache", -1, PubSubSubredditEventData{
		Subreddit: newElem.Subreddit,
		Slow:      newElem.Slow,
	})

	return templateData
}

func HandleModify(w http.ResponseWriter, r *http.Request) any {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)

	currentConfig := ctx.Value(CurrentConfig).(models.RedditFeedSlice)
	templateData["RedditConfig"] = currentConfig
	templateData["FreeLimit"] = GuildMaxFeedsNormal
	templateData["PremiumLimit"] = GuildMaxFeedsPremium

	updated := ctx.Value(common.ContextKeyParsedForm).(*UpdateForm)
	ok := ctx.Value(common.ContextKeyFormOk).(bool)
	if !ok {
		return templateData
	}

	item := FindFeed(currentConfig, updated.ID)
	if item == nil {
		return templateData.AddAlerts(web.ErrorAlert("Unknown id"))
	}

	if err := updated.FeedFilters.apply(ctx, item); err != nil {
		return templateData.AddAlerts(web.ErrorAlert(err.Error()))
	}

	item.ChannelID = updated.Channel
	item.UseEmbeds = !updated.PlainText
	item.FilterNSFW = updated.NSFWMode
	item.SpoilersEnabled = updated.SpoilersEnabled
	item.Disabled = !updated.FeedEnabled
	if item.Slow {
		item.MinUpvotes = updated.MinUpvotes
	}

	_, err := item.UpdateG(ctx, boil.Whitelist("channel_id", "use_embeds", "filter_nsfw", "min_upvotes", "disabled", "spoilers_enabled",
		"filter_flairs", "filter_excluded_flairs", "filter_keywords", "filter_excluded_keywords"))
	if web.CheckErr(templateData, err, "Failed saving item :'(", web.CtxLogger(ctx).Error) {
		return templateData
	}

	templateData.AddAlerts(web.SucessAlert("Sucessfully updated reddit feed! :D"))
	if warning := nsfwChannelWarning(activeGuild, item.ChannelID, item.FilterNSFW); warning != nil {
		templateData.AddAlerts(warning)
	}

	go cplogs.RetryAddEntry(web.NewLogEntryFromContext(r.Context(), panelLogKeyUpdatedFeed, &cplogs.Param{Type: cplogs.ParamTypeString, Value: item.Subreddit}))
	go pubsub.Publish("reddit_clear_subreddit_cache", -1, PubSubSubredditEventData{
		Subreddit: item.Subreddit,
		Slow:      item.Slow,
	})

	return templateData
}

func HandleRemove(w http.ResponseWriter, r *http.Request) any {
	ctx := r.Context()
	_, templateData := web.GetBaseCPContextData(ctx)

	currentConfig := ctx.Value(CurrentConfig).(models.RedditFeedSlice)
	templateData["RedditConfig"] = currentConfig
	templateData["FreeLimit"] = GuildMaxFeedsNormal
	templateData["PremiumLimit"] = GuildMaxFeedsPremium

	id := pat.Param(r, "item")
	idInt, err := strconv.ParseInt(id, 10, 32)
	if err != nil {
		return templateData.AddAlerts(web.ErrorAlert("Failed parsing id", err))
	}

	// Get tha actual watch item from the config
	item := FindFeed(currentConfig, idInt)
	if item == nil {
		return templateData.AddAlerts(web.ErrorAlert("Unknown id"))
	}

	_, err = item.DeleteG(ctx)
	if web.CheckErr(templateData, err, "Failed removing item :'(", web.CtxLogger(ctx).Error) {
		return templateData
	}

	templateData.AddAlerts(web.SucessAlert("Sucessfully removed subreddit feed for /r/" + item.Subreddit))

	// Remove it form the displayed list
	for k, c := range currentConfig {
		if c.ID == idInt {
			currentConfig = append(currentConfig[:k], currentConfig[k+1:]...)
		}
	}

	templateData["RedditConfig"] = currentConfig
	templateData["FreeLimit"] = GuildMaxFeedsNormal
	templateData["PremiumLimit"] = GuildMaxFeedsPremium

	go cplogs.RetryAddEntry(web.NewLogEntryFromContext(r.Context(), panelLogKeyRemovedFeed, &cplogs.Param{Type: cplogs.ParamTypeString, Value: item.Subreddit}))
	go pubsub.Publish("reddit_clear_subreddit_cache", -1, PubSubSubredditEventData{
		Subreddit: item.Subreddit,
		Slow:      item.Slow,
	})

	return templateData
}

func FindFeed(feeds []*models.RedditFeed, id int64) *models.RedditFeed {
	for _, v := range feeds {
		if v.ID == id {
			return v
		}
	}

	return nil
}

var _ web.PluginWithServerHomeWidget = (*Plugin)(nil)

func (p *Plugin) LoadServerHomeWidget(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ag, templateData := web.GetBaseCPContextData(r.Context())

	templateData["WidgetTitle"] = "Reddit feeds"
	templateData["SettingsPath"] = "/reddit"

	rows, err := models.RedditFeeds(qm.Where("guild_id = ?", ag.ID), qm.GroupBy("slow"), qm.OrderBy("slow asc"), qm.Select("count(*), slow")).QueryContext(r.Context(), common.PQ)
	if err != nil {
		return templateData, err
	}
	defer rows.Close()

	var slow int
	var fast int
	var isSlow bool

	for rows.Next() {
		var err error
		var val int
		err = rows.Scan(&val, &isSlow)
		if err != nil {
			return templateData, err
		}
		if isSlow {
			slow = val
		} else {
			fast = val
		}
	}

	if slow > 0 || fast > 0 {
		templateData["WidgetEnabled"] = true
	} else {
		templateData["WidgetDisabled"] = true
	}

	format := `<ul>
	<li>Fast feeds: <code>%d</code></li>
	<li>Slow feeds: <code>%d</code></li>
</ul>`

	templateData["WidgetBody"] = template.HTML(fmt.Sprintf(format, fast, slow))

	return templateData, nil
}
