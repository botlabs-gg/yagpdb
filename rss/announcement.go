package rss

import (
	"context"
	"database/sql"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/rss/models"
	"github.com/mmcdole/gofeed"
)

const announcementPubsubEvent = "custom_rss_announcement"

const DefaultAnnouncementMessage = `{{$header := print "-# " .FeedName}}
{{with .FeedLink}}{{$header = printf "-# [%s](%s)" $.FeedName .}}{{end}}
{{with .Mentions}}{{$header = print . "\n" $header}}{{end}}
{{$parts := componentBuilder "text" $header}}

{{$items := cslice}}
{{range .Feeds}}
	{{$text := printf "**[%s](%s)**" .Title .Link}}
	{{with .Description}}{{$text = print $text "\n" .}}{{end}}

	{{$meta := cslice}}
	{{with .Author}}{{$meta = $meta.Append .}}{{end}}
	{{with .Published}}{{$meta = $meta.Append (printf "<t:%d:R>" .Unix)}}{{end}}
	{{with $meta}}{{$text = print $text "\n-# " (joinStr " · " .)}}{{end}}

	{{$body := componentBuilder "text" $text}}
	{{if .Image}}{{$body = componentBuilder "section" (sdict "text" $text "thumbnail" (sdict "media" .Image))}}{{end}}

	{{$item := sdict "label" .ShortTitle "components" $body "expanded" (eq (len $.Feeds) 1)}}
	{{with .Author}}{{$item.Set "description" .}}{{end}}
	{{$items = $items.Append $item}}
{{end}}
{{$parts.Add "collapsible" (sdict "items" $items)}}

{{sendMessageNoEscape nil (componentBuilder "container" (sdict "color" 0x2b7cff "components" $parts))}}`

// FeedPost is one published feed item as custom announcement templates see it
type FeedPost struct {
	Title       string     `json:"title"`
	ShortTitle  string     `json:"short_title"`
	Link        string     `json:"link"`
	Description string     `json:"description"`
	Author      string     `json:"author"`
	Image       string     `json:"image"`
	Categories  []string   `json:"categories"`
	Published   *time.Time `json:"published"`
}

type CustomRSSAnnouncement struct {
	GuildID      int64                      `json:"guild_id"`
	Subscription models.RSSFeedSubscription `json:"subscription"`
	FeedName     string                     `json:"feed_name"`
	FeedLink     string                     `json:"feed_link"`
	Feeds        []*FeedPost                `json:"feeds"`

	// set for a test from the control panel, which runs Message instead of the saved announcement
	IsTest  bool   `json:"is_test"`
	Message string `json:"message"`
}

func newCustomAnnouncement(sub *models.RSSFeedSubscription, feed *gofeed.Feed, items []*feedItem) *CustomRSSAnnouncement {
	feedName := cleanFeedText(feed.Title, 100)
	if feedName == "" {
		feedName = feedDomain(sub.FeedURL)
	}

	feedLink := ""
	if isPostableLink(feed.Link) {
		feedLink = feed.Link
	}

	posts := make([]*FeedPost, 0, len(items))
	for _, item := range items {
		posts = append(posts, newFeedPost(item))
	}

	return &CustomRSSAnnouncement{
		GuildID:      sub.GuildID,
		Subscription: *sub,
		FeedName:     escapeLinkText(feedName),
		FeedLink:     feedLink,
		Feeds:        posts,
	}
}

func newFeedPost(item *feedItem) *FeedPost {
	title := itemTitle(item, 200)

	description := cleanFeedText(item.Description, 200)
	if description == title {
		description = ""
	}

	image := itemImageURL(item.Item)
	if !isPostableLink(image) {
		image = ""
	}

	return &FeedPost{
		Title:       escapeLinkText(title),
		ShortTitle:  itemTitle(item, 100),
		Link:        item.Link,
		Description: description,
		Author:      itemAuthor(item.Item),
		Image:       image,
		Categories:  item.Categories,
		Published:   item.PublishedAt,
	}
}

// enabledAnnouncement returns the guild's custom announcement, or nil when it doesn't use one or isn't premium
func enabledAnnouncement(guildID int64) (*models.RSSAnnouncement, error) {
	isPremium, err := premium.IsGuildPremium(guildID)
	if err != nil || !isPremium {
		return nil, err
	}

	announcement, err := models.FindRSSAnnouncementG(context.Background(), guildID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if !announcement.Enabled || announcement.Message == "" {
		return nil, nil
	}
	return announcement, nil
}

func publishCustomAnnouncement(announcement *CustomRSSAnnouncement) error {
	return pubsub.Publish(announcementPubsubEvent, announcement.GuildID, announcement)
}
