package reddit

import (
	"errors"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/go-reddit"
	"github.com/botlabs-gg/yagpdb/v2/reddit/models"
	"github.com/volatiletech/sqlboiler/v4/types"
)

func renderedContainer(t *testing.T, post *reddit.Link, allowSpoilers, slow bool) discordgo.Container {
	t.Helper()

	components := createPostComponents(post, allowSpoilers, slow)
	if len(components) != 1 {
		t.Fatalf("expected a single container, got %d components", len(components))
	}
	return components[0].(discordgo.Container)
}

func TestLinkPostWithPreview(t *testing.T) {
	post := &reddit.Link{
		ID: "abc", Subreddit: "games", Author: "ann", Title: "Big [news] &amp; more", LinkFlairText: "News",
		URL: "https://example.com/article", CreatedUtc: 1700000000, Score: 42, NumComments: 7,
		Preview: &reddit.Preview{Images: []reddit.PreviewImage{{Source: reddit.PreviewSource{URL: "https://preview.redd.it/x.jpg?a=1&amp;b=2"}}}},
	}

	container := renderedContainer(t, post, true, true)
	if container.AccentColor != linkPostAccentColor {
		t.Errorf("unexpected accent color %x", container.AccentColor)
	}

	header := container.Components[0].(discordgo.TextDisplay).Content
	if header != "-# [r/games](https://reddit.com/r/games) · [u/ann](https://reddit.com/u/ann) · <t:1700000000:R>" {
		t.Errorf("unexpected header %q", header)
	}

	section := container.Components[1].(discordgo.Section)
	text := section.Components[0].(discordgo.TextDisplay).Content
	if text != "### [Big \\[news\\] & more](https://redd.it/abc)\n`News`" {
		t.Errorf("unexpected text %q", text)
	}
	if thumb := section.Accessory.(discordgo.Thumbnail); thumb.Media.URL != "https://preview.redd.it/x.jpg?a=1&b=2" || thumb.Spoiler {
		t.Errorf("unexpected thumbnail %+v", thumb)
	}

	if score := container.Components[2].(discordgo.TextDisplay).Content; score != "-# ⬆ 42 · 💬 7" {
		t.Errorf("unexpected score line %q", score)
	}

	row := container.Components[3].(discordgo.ActionsRow)
	if len(row.Components) != 2 || row.Components[1].(discordgo.Button).URL != "https://example.com/article" {
		t.Errorf("expected view and open link buttons, got %+v", row.Components)
	}
}

func TestGalleryPost(t *testing.T) {
	post := &reddit.Link{
		ID: "gal", Subreddit: "pics", Author: "[deleted]", Title: "Trip", IsGallery: true, Spoiler: true,
		URL:         "https://www.reddit.com/gallery/gal",
		GalleryData: &reddit.GalleryData{Items: []reddit.GalleryItem{{MediaID: "b", Caption: "second"}, {MediaID: "a"}, {MediaID: "missing"}}},
		MediaMetadata: map[string]reddit.MediaMetadata{
			"a": {Status: "valid", Source: reddit.MediaMetadataImage{GIF: "https://i.redd.it/a.gif"}},
			"b": {Status: "valid", Source: reddit.MediaMetadataImage{URL: "https://preview.redd.it/b.jpg"}},
		},
	}

	container := renderedContainer(t, post, true, false)
	if header := container.Components[0].(discordgo.TextDisplay).Content; !strings.Contains(header, "u/[deleted]") {
		t.Errorf("expected a deleted author, got %q", header)
	}

	gallery := container.Components[2].(discordgo.MediaGallery)
	if len(gallery.Items) != 2 || gallery.Items[0].Media.URL != "https://preview.redd.it/b.jpg" || gallery.Items[1].Media.URL != "https://i.redd.it/a.gif" {
		t.Errorf("unexpected gallery %+v", gallery.Items)
	}
	if !gallery.Items[0].Spoiler || gallery.Items[0].Description != "" {
		t.Error("expected spoiler images to be hidden, captions too")
	}

	post.Spoiler = false
	gallery = renderedContainer(t, post, true, false).Components[2].(discordgo.MediaGallery)
	if gallery.Items[0].Spoiler || gallery.Items[0].Description != "second" {
		t.Errorf("expected a visible image with its caption, got %+v", gallery.Items[0])
	}

	row := container.Components[3].(discordgo.ActionsRow)
	if len(row.Components) != 1 {
		t.Errorf("expected only the view button for a gallery, got %d", len(row.Components))
	}
}

func TestSelfPostSpoiler(t *testing.T) {
	post := &reddit.Link{ID: "s", Subreddit: "books", Author: "bo", Title: "Ending", IsSelf: true, Spoiler: true, Selftext: "they all die"}

	text := renderedContainer(t, post, true, false).Components[1].(discordgo.TextDisplay).Content
	if !strings.HasSuffix(text, "\n||they all die||") {
		t.Errorf("expected the body behind a spoiler, got %q", text)
	}

	text = renderedContainer(t, post, false, false).Components[1].(discordgo.TextDisplay).Content
	if !strings.HasSuffix(text, "\nthey all die") {
		t.Errorf("expected the body shown when spoiler tags are off, got %q", text)
	}
}

// A full NSFW post only goes to age restricted channels, so its images aren't blurred unless it's a spoiler.
func TestNSFWImagesAreShownUnlessSpoiler(t *testing.T) {
	post := &reddit.Link{ID: "n", Subreddit: "x", Author: "a", Title: "t", Over18: true, URL: "https://i.redd.it/n.png", PostHint: "image"}

	gallery := renderedContainer(t, post, true, false).Components[2].(discordgo.MediaGallery)
	if gallery.Items[0].Spoiler {
		t.Error("expected NSFW images to be shown")
	}

	post.Spoiler = true
	gallery = renderedContainer(t, post, true, false).Components[2].(discordgo.MediaGallery)
	if !gallery.Items[0].Spoiler {
		t.Error("expected NSFW spoiler images to be hidden")
	}
}

func TestPlainMessageShowsScore(t *testing.T) {
	post := &reddit.Link{ID: "p", Subreddit: "games", Author: "ann", Title: "Hi", URL: "https://example.com", Score: 10, NumComments: 3, Downs: 0}

	msg := createPlainMessage(post, true, true)
	if !strings.Contains(msg, "⬆ 10 · 💬 3") || strings.Contains(msg, "⬇") {
		t.Errorf("unexpected plain message %q", msg)
	}
}

func testFeed(id int64) *models.RedditFeed {
	return &models.RedditFeed{ID: id, GuildID: 1, ChannelID: id, FilterFlairs: types.StringArray{}, FilterKeywords: types.StringArray{}, FilterExcludedKeywords: types.StringArray{}}
}

func setFastHourlyLimit(t *testing.T, limit int) {
	original := confMaxPostsHourFast.LoadedValue
	t.Cleanup(func() { confMaxPostsHourFast.LoadedValue = original })
	confMaxPostsHourFast.LoadedValue = limit
}

func TestFilteredPostsDontUseTheHourlyLimit(t *testing.T) {
	setFastHourlyLimit(t, 1)
	handler := &PostHandlerImpl{ratelimiter: NewRatelimiter()}

	feed := testFeed(1)
	feed.FilterNSFW = FilterNSFWIgnore
	for range 5 {
		if got := handler.FilterFeeds(models.RedditFeedSlice{feed}, &reddit.Link{Over18: true}); len(got) != 0 {
			t.Fatal("expected the NSFW post to be skipped")
		}
	}

	if got := handler.FilterFeeds(models.RedditFeedSlice{feed}, &reddit.Link{}); len(got) != 1 {
		t.Error("expected skipped posts not to use up the hourly limit")
	}
}

func TestNSFWPostsAreRedactedOutsideAgeRestrictedChannels(t *testing.T) {
	original := channelAgeRestricted
	t.Cleanup(func() { channelAgeRestricted = original })
	channelAgeRestricted = func(feed *models.RedditFeed) (bool, bool) { return feed.ChannelID == 2, feed.ChannelID != 3 }
	setFastHourlyLimit(t, 10)

	handler := &PostHandlerImpl{ratelimiter: NewRatelimiter()}
	got := handler.FilterFeeds(models.RedditFeedSlice{testFeed(1), testFeed(2), testFeed(3)}, &reddit.Link{Over18: true})
	if len(got) != 2 || got[0].ChannelID != 1 || !got[0].RedactNSFW || got[1].ChannelID != 2 || got[1].RedactNSFW {
		t.Errorf("expected channel 1 redacted, channel 2 in full and channel 3 skipped, got %+v", got)
	}

	got = handler.FilterFeeds(models.RedditFeedSlice{testFeed(1)}, &reddit.Link{})
	if len(got) != 1 || got[0].RedactNSFW {
		t.Error("expected a non NSFW post in full")
	}
}

func TestRedactedPost(t *testing.T) {
	post := &reddit.Link{ID: "abc", Subreddit: "pics", Author: "ann", Title: "explicit title", Selftext: "explicit body", URL: "https://example.com/x.jpg", Over18: true}

	plain := createRedactedPlainMessage(post)
	container := createRedactedComponents(post)[0].(discordgo.Container)
	text := container.Components[0].(discordgo.TextDisplay).Content + container.Components[1].(discordgo.TextDisplay).Content
	for _, rendered := range []string{plain, text} {
		if strings.Contains(rendered, "explicit") || strings.Contains(rendered, "example.com") {
			t.Errorf("expected the post's content left out, got %q", rendered)
		}
		if !strings.Contains(rendered, nsfwRedactedNotice) {
			t.Errorf("expected the redacted notice in %q", rendered)
		}
	}
	if !strings.Contains(plain, "<https://redd.it/abc>") {
		t.Errorf("expected a link to the post in %q", plain)
	}
	button := container.Components[2].(discordgo.ActionsRow).Components[0].(discordgo.Button)
	if button.URL != "https://redd.it/abc" {
		t.Errorf("unexpected button %+v", button)
	}
}

func TestAccentColorFollowsPostType(t *testing.T) {
	self := renderedContainer(t, &reddit.Link{ID: "a", Subreddit: "x", Title: "t", IsSelf: true, Selftext: "body"}, false, false)
	link := renderedContainer(t, &reddit.Link{ID: "b", Subreddit: "x", Title: "t", URL: "https://example.com"}, false, false)
	if self.AccentColor != selfPostAccentColor || link.AccentColor != linkPostAccentColor {
		t.Errorf("unexpected accent colors %x and %x", self.AccentColor, link.AccentColor)
	}
}

func TestMatchesFilters(t *testing.T) {
	feed := testFeed(1)
	feed.FilterFlairs = types.StringArray{"news", "patch"}
	feed.FilterExcludedFlairs = types.StringArray{"patch"}
	feed.FilterKeywords = types.StringArray{"patch notes", "update"}
	feed.FilterExcludedKeywords = types.StringArray{"leak"}

	cases := []struct {
		flair, title string
		want         bool
	}{
		{":star: News", "New Update out", true},
		{"Discussion", "New update out", false},
		{"News", "Fan art", false},
		{"News", "Patch notes leak", false},
		{"News", "Patch Notes 1.2", true},
		{"Patch", "Patch notes 1.2", false},
		{"Newsletter", "update", false},
		{"News", "updated graphics", false},
	}
	for _, c := range cases {
		if got := matchesFilters(feed, &reddit.Link{LinkFlairText: c.flair, Title: c.title}); got != c.want {
			t.Errorf("flair %q title %q: got %v, want %v", c.flair, c.title, got, c.want)
		}
	}

	if !matchesFilters(testFeed(2), &reddit.Link{Title: "anything"}) {
		t.Error("expected a feed without filters to match everything")
	}
}

func TestContainsPhrase(t *testing.T) {
	cases := []struct {
		s, phrase string
		want      bool
	}{
		{"Fan art thread", "art", true},
		{"Party time", "art", false},
		{"art", "art", true},
		{"C++ tips", "c++", true},
		{"Patch notes: v2", "patch notes", true},
		{"Patch  notes", "patch notes", false},
		{"Café menu", "café", true},
		{"cafés", "café", false},
		{"artistic art", "art", true},
		{"anything", " ", false},
	}
	for _, c := range cases {
		if got := containsPhrase(c.s, c.phrase); got != c.want {
			t.Errorf("containsPhrase(%q, %q) = %v, want %v", c.s, c.phrase, got, c.want)
		}
	}
}

func TestIsRemoved(t *testing.T) {
	if !isRemoved(&reddit.Link{RemovedByCategory: "moderator", URL: "https://example.com"}) {
		t.Error("expected a link post removed by a moderator to be skipped")
	}
	if isRemoved(&reddit.Link{URL: "https://example.com"}) {
		t.Error("expected a normal post to be kept")
	}
}

func TestParseFilterTerms(t *testing.T) {
	terms, err := parseFilterTerms("Flairs", []string{" News", "news ", "", "Patch   notes, Discussion"})
	if err != nil || len(terms) != 3 || terms[0] != "News" || terms[1] != "Patch notes" || terms[2] != "Discussion" {
		t.Errorf("got %v, %v", terms, err)
	}

	if _, err := parseFilterTerms("Flairs", []string{strings.Repeat("x", 65)}); err == nil {
		t.Error("expected a term over the length limit to be rejected")
	}
}

func TestFormatBodySpoilers(t *testing.T) {
	cases := []struct {
		name                   string
		text                   string
		max                    int
		allowSpoilers, hideAll bool
		want                   string
	}{
		{"inline spoiler", "The killer is >!the butler!< obviously", 300, true, false, "The killer is ||the butler|| obviously"},
		{"inline spoiler with tags off", "The killer is >!the butler!<", 300, false, false, "The killer is the butler"},
		{"whole post hidden", "The killer is >!the butler!<", 300, true, true, "||The killer is the butler||"},
		{"pipes escaped", "a || b", 300, true, true, "||a \\|\\| b||"},
		{"cut inside a spoiler closes it", "Ending: >!everyone dies at the end!<", 15, true, false, "Ending: ||everyon||…"},
		{"cut at a spoiler's edge", "Ending: >!secret!<", 8, true, false, "Ending:…"},
		{"unclosed marker stays text", "half >!open", 300, true, false, "half >!open"},
		{"multiline spoiler", ">!line one\nline two!<", 300, true, false, "||line one\nline two||"},
	}

	for _, c := range cases {
		if got := formatBody(c.text, c.max, c.allowSpoilers, c.hideAll); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSpoilerTitlesAndLinksStayHidden(t *testing.T) {
	parent := &reddit.Link{ID: "p", Subreddit: "movies", Title: "Who | dies", IsSelf: true, Spoiler: true, Selftext: ">!everyone!<"}
	post := &reddit.Link{ID: "x", Subreddit: "games", Author: "a", Title: "Look", CrosspostParent: "t3_p", CrosspostParentList: []*reddit.Link{parent}}

	text := renderedContainer(t, post, true, false).Components[1].(discordgo.TextDisplay).Content
	if !strings.Contains(text, "||**Who \\| dies**||") || !strings.Contains(text, "||everyone||") {
		t.Errorf("expected the crossposted spoiler's title and text hidden, got %q", text)
	}

	link := &reddit.Link{ID: "l", Subreddit: "tv", Author: "a", Title: "Finale", Spoiler: true, URL: "https://example.com/finale"}
	if msg := createPlainMessage(link, true, false); !strings.HasSuffix(msg, "\n||<https://example.com/finale>||") {
		t.Errorf("expected a hidden link that doesn't unfurl, got %q", msg)
	}
	if msg := createPlainMessage(link, false, false); !strings.HasSuffix(msg, "\nhttps://example.com/finale") {
		t.Errorf("expected the link shown when spoiler tags are off, got %q", msg)
	}
}

func TestChannelUnreachable(t *testing.T) {
	restErr := func(code int) error {
		return &discordgo.RESTError{Message: &discordgo.APIErrorMessage{Code: code}}
	}

	cases := []struct {
		err  error
		want bool
	}{
		{restErr(discordgo.ErrCodeUnknownChannel), true},
		{restErr(discordgo.ErrCodeMissingAccess), true},
		{restErr(discordgo.ErrCodeMissingPermissions), false},
		{&discordgo.RESTError{}, false},
		{errors.New("timeout"), false},
	}
	for _, c := range cases {
		if got := channelUnreachable(c.err); got != c.want {
			t.Errorf("%v: got %v, want %v", c.err, got, c.want)
		}
	}
}
