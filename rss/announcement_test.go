package rss

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/rss/models"
	"github.com/mmcdole/gofeed"
)

func TestDefaultAnnouncementMatchesDefaultMessage(t *testing.T) {
	published := time.Unix(1700000000, 0)
	sub := &models.RSSFeedSubscription{FeedURL: "https://blog.example.com/feed", MentionRoles: []int64{42, 43}}
	feed := &gofeed.Feed{Title: "Example [Blog]", Link: "https://blog.example.com"}
	items := []*feedItem{
		{
			Item: &gofeed.Item{
				Title:       "First [draft]\npost",
				Link:        "https://blog.example.com/1",
				Description: "<p>Hello <b>there</b></p>",
				Authors:     []*gofeed.Person{{Name: "Ann"}},
				Image:       &gofeed.Image{URL: "https://blog.example.com/1.png"},
			},
			PublishedAt: &published,
		},
		{Item: &gofeed.Item{Link: "https://blog.example.com/2", Description: "only a summary"}},
		{Item: &gofeed.Item{Title: "Same", Description: "Same", Link: "https://blog.example.com/3"}, PublishedAt: &published},
	}

	want, err := json.Marshal(renderFeedContainer(sub, feed, items))
	if err != nil {
		t.Fatal(err)
	}

	announcement := roundTrip(t, newCustomAnnouncement(sub, feed, items))
	sent := executeAnnouncement(t, announcement)

	if sent.Flags&discordgo.MessageFlagsIsComponentsV2 == 0 {
		t.Error("expected a components v2 message")
	}
	if len(sent.Components) != 1 {
		t.Fatalf("expected a single container, got %d components", len(sent.Components))
	}

	got, err := json.Marshal(sent.Components[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("default template rendered\n%s\nwant\n%s", got, want)
	}
}

func roundTrip(t *testing.T, announcement *CustomRSSAnnouncement) *CustomRSSAnnouncement {
	encoded, err := json.Marshal(announcement)
	if err != nil {
		t.Fatal(err)
	}

	var decoded CustomRSSAnnouncement
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	return &decoded
}

func executeAnnouncement(t *testing.T, announcement *CustomRSSAnnouncement) *discordgo.MessageSend {
	ctx := templates.NewContext(nil, nil, nil)
	ctx.Data["Feeds"] = announcement.Feeds
	ctx.Data["FeedName"] = announcement.FeedName
	ctx.Data["FeedLink"] = announcement.FeedLink
	ctx.Data["Mentions"] = subscriptionMentions(&announcement.Subscription)

	if _, err := ctx.Parse(""); err != nil {
		t.Fatal(err)
	}

	var sent *discordgo.MessageSend
	ctx.ContextFuncs["sendMessageNoEscape"] = func(channel any, msg any) (any, error) {
		builder, ok := msg.(*templates.ComponentBuilder)
		if !ok {
			t.Fatalf("expected a component builder, got %T", msg)
		}
		var err error
		sent, err = builder.ToComplexMessage()
		return "", err
	}

	parsed, err := ctx.Parse(DefaultAnnouncementMessage)
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := parsed.Execute(&out, ctx.Data); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "" {
		t.Errorf("expected no text output, got %q", out.String())
	}
	if sent == nil {
		t.Fatal("the template didn't send a message")
	}
	return sent
}
