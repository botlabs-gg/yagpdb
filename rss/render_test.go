package rss

import (
	"strings"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/rss/models"
	"github.com/mmcdole/gofeed"
)

func TestRenderFeedContainer(t *testing.T) {
	published := time.Unix(1700000000, 0)
	sub := &models.RSSFeedSubscription{FeedURL: "https://blog.example.com/feed", MentionRoles: []int64{42}}
	feed := &gofeed.Feed{Title: "Example [Blog]", Link: "https://blog.example.com"}
	items := []*feedItem{
		{
			Item: &gofeed.Item{
				Title:       "First\npost",
				Link:        "https://blog.example.com/1",
				Description: "<p>Hello <b>there</b></p>\n<p>second paragraph</p>",
				Authors:     []*gofeed.Person{{Name: "Ann"}},
				Image:       &gofeed.Image{URL: "https://blog.example.com/1.png"},
			},
			PublishedAt: &published,
		},
		{Item: &gofeed.Item{Link: "https://blog.example.com/2"}},
	}

	container := renderFeedContainer(sub, feed, items)
	if len(container.Components) != 2 {
		t.Fatalf("expected a header and a collapsible, got %d components", len(container.Components))
	}

	header := container.Components[0].(discordgo.TextDisplay).Content
	if header != "<@&42>\n-# [Example \\[Blog\\]](https://blog.example.com)" {
		t.Errorf("unexpected header %q", header)
	}

	collapsible, ok := container.Components[1].(discordgo.Collapsible)
	if !ok {
		t.Fatalf("expected the items in a collapsible, got %T", container.Components[1])
	}
	if len(collapsible.Items) != 2 {
		t.Fatalf("expected one collapsible entry per item, got %d", len(collapsible.Items))
	}

	firstItem := collapsible.Items[0]
	if firstItem.Label != "First post" || firstItem.Description != "Ann" || firstItem.Expanded {
		t.Errorf("unexpected first entry label %q, description %q, expanded %v", firstItem.Label, firstItem.Description, firstItem.Expanded)
	}
	first, ok := firstItem.Components[0].(discordgo.Section)
	if !ok {
		t.Fatalf("expected an item with an image to be a section, got %T", firstItem.Components[0])
	}
	want := "**[First post](https://blog.example.com/1)**\nHello there second paragraph\n-# Ann · <t:1700000000:R>"
	if got := first.Components[0].(discordgo.TextDisplay).Content; got != want {
		t.Errorf("first item rendered as %q, want %q", got, want)
	}

	secondItem := collapsible.Items[1]
	if secondItem.Label != "Untitled" || secondItem.Description != "" {
		t.Errorf("unexpected second entry label %q, description %q", secondItem.Label, secondItem.Description)
	}
	second, ok := secondItem.Components[0].(discordgo.TextDisplay)
	if !ok {
		t.Fatalf("expected an item without an image to be plain text, got %T", secondItem.Components[0])
	}
	if second.Content != "**[Untitled](https://blog.example.com/2)**" {
		t.Errorf("second item rendered as %q", second.Content)
	}
}

func TestRenderFeedContainerExpandsSingleItem(t *testing.T) {
	sub := &models.RSSFeedSubscription{FeedURL: "https://blog.example.com/feed"}
	items := []*feedItem{{Item: &gofeed.Item{Title: "Only", Link: "https://blog.example.com/1"}}}

	collapsible := renderFeedContainer(sub, &gofeed.Feed{}, items).Components[1].(discordgo.Collapsible)
	if !collapsible.Items[0].Expanded {
		t.Error("expected a lone item to start expanded")
	}
}

func TestFeedSourceLineFallsBackToDomain(t *testing.T) {
	sub := &models.RSSFeedSubscription{FeedURL: "https://news.example.co.uk/rss"}
	if got := feedSourceLine(sub, &gofeed.Feed{}); got != "example.co.uk" {
		t.Errorf("got %q, want the feed's domain", got)
	}
}

func TestCleanFeedTextCutsLongText(t *testing.T) {
	if got := cleanFeedText(strings.Repeat("word ", 100), 50); len([]rune(got)) > 50 {
		t.Errorf("expected at most 50 characters, got %d", len([]rune(got)))
	}
}

func TestFeedDisabledMessage(t *testing.T) {
	sub := &models.RSSFeedSubscription{GuildID: 7, FeedURL: " https://example.com/feed "}
	msg := feedDisabledMessage(sub, "the feed URL no longer exists (404 Not Found)")

	for _, want := range []string{"<https://example.com/feed>", "because the feed URL no longer exists (404 Not Found).", "/manage/7/rss>"} {
		if !strings.Contains(msg, want) {
			t.Errorf("expected %q in %q", want, msg)
		}
	}
}
