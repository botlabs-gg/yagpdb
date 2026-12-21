package reddit

import (
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/go-reddit"
)

const (
	selfPostAccentColor = 0xc3fc7e
	linkPostAccentColor = 0x718aed
	redactedAccentColor = 0x99aab5
	maxBodyLength       = 300
	maxGalleryItems     = 10
	nsfwRedactedNotice  = "NSFW post content redacted because this channel is not age-restricted."
)

// createRedactedPlainMessage stands in for an NSFW post in a channel that isn't age restricted. The title is
// left out too, as it can be as explicit as the post.
func createRedactedPlainMessage(post *reddit.Link) string {
	return fmt.Sprintf("**r/[%s](<%s>)**: %s\n<%s>", post.Subreddit, subredditURL(post.Subreddit), nsfwRedactedNotice, postURL(post))
}

func createRedactedComponents(post *reddit.Link) []discordgo.TopLevelComponent {
	return []discordgo.TopLevelComponent{discordgo.Container{
		AccentColor: redactedAccentColor,
		Components: []discordgo.TopLevelComponent{
			discordgo.TextDisplay{Content: "-# " + postHeader(post)},
			discordgo.TextDisplay{Content: nsfwRedactedNotice},
			discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{
				discordgo.Button{Style: discordgo.LinkButton, Label: "View on Reddit", URL: postURL(post)},
			}},
		},
	}}
}

// createPlainMessage is the message for feeds set to plain text.
func createPlainMessage(post *reddit.Link, allowSpoilers, slow bool) string {
	msg := fmt.Sprintf("**r/[%s](<%s>): [%s](<%s>)**\n*by %s*",
		post.Subreddit, subredditURL(post.Subreddit), unescape(post.Title), postURL(post), post.Author)
	if slow {
		msg += " • " + scoreLine(post)
	}
	msg += "\n"

	spoiler := post.Spoiler
	content := post
	if parent := crosspostParent(post); parent != nil {
		content = parent
		spoiler = spoiler || parent.Spoiler
	}
	hide := allowSpoilers && spoiler

	body := ""
	switch {
	case content != post:
		title := "**" + escapeSpoilerText(unescape(content.Title)) + "**"
		if hide {
			title = "||" + title + "||"
		}
		body = title + "\n"
		if content.IsSelf {
			body += formatBody(content.Selftext, 250, allowSpoilers, hide)
		} else {
			body += plainLink(content.URL, hide)
		}
	case post.IsSelf:
		body = formatBody(post.Selftext, 250, allowSpoilers, hide)
	default:
		body = plainLink(post.URL, hide)
	}

	return msg + body
}

// plainLink is a link post's url, kept from unfurling when the post is a spoiler, as the preview would show it.
func plainLink(link string, hide bool) string {
	link = unescape(link)
	if hide {
		return "||<" + link + ">||"
	}
	return link
}

// createPostComponents lays a post out as a components v2 message: where it was posted, the linked title
// with its flair and text, its images, and buttons to open it.
func createPostComponents(post *reddit.Link, allowSpoilers, slow bool) []discordgo.TopLevelComponent {
	content := post
	if parent := crosspostParent(post); parent != nil {
		content = parent
	}
	hideSpoiler := allowSpoilers && (post.Spoiler || content.Spoiler)

	container := discordgo.Container{AccentColor: linkPostAccentColor}
	if content.IsSelf {
		container.AccentColor = selfPostAccentColor
	}
	container.Components = append(container.Components, discordgo.TextDisplay{Content: "-# " + postHeader(post)})

	text := postText(post, content, allowSpoilers, hideSpoiler)
	images := postImages(content)
	thumbnail := ""
	if len(images) == 0 {
		thumbnail = previewImage(content)
	}

	if thumbnail != "" {
		container.Components = append(container.Components, discordgo.Section{
			Components: []discordgo.SectionComponentPart{discordgo.TextDisplay{Content: text}},
			Accessory:  discordgo.Thumbnail{Media: discordgo.UnfurledMediaItem{URL: thumbnail}, Spoiler: hideSpoiler},
		})
	} else {
		container.Components = append(container.Components, discordgo.TextDisplay{Content: text})
	}

	if len(images) > 0 {
		gallery := discordgo.MediaGallery{}
		for _, image := range images {
			item := discordgo.MediaGalleryItem{Media: discordgo.UnfurledMediaItem{URL: image.url}, Spoiler: hideSpoiler}
			// A caption is shown without revealing its image, so a hidden image keeps its caption hidden too
			if !hideSpoiler {
				item.Description = common.CutStringShort(image.caption, 1000)
			}
			gallery.Items = append(gallery.Items, item)
		}
		container.Components = append(container.Components, gallery)
	}

	if slow {
		container.Components = append(container.Components, discordgo.TextDisplay{Content: "-# " + scoreLine(post)})
	}

	container.Components = append(container.Components, postButtons(post, content))
	return []discordgo.TopLevelComponent{container}
}

func postHeader(post *reddit.Link) string {
	parts := []string{fmt.Sprintf("[r/%s](%s)", post.Subreddit, subredditURL(post.Subreddit))}
	if isDeletedAuthor(post.Author) {
		parts = append(parts, "u/[deleted]")
	} else {
		parts = append(parts, fmt.Sprintf("[u/%s](https://reddit.com/u/%s)", escapeLinkText(post.Author), post.Author))
	}
	if post.CreatedUtc > 0 {
		parts = append(parts, fmt.Sprintf("<t:%d:R>", int64(post.CreatedUtc)))
	}
	if post.Over18 {
		parts = append(parts, "NSFW")
	}
	return strings.Join(parts, " · ")
}

func postText(post, content *reddit.Link, allowSpoilers, hideSpoiler bool) string {
	lines := []string{fmt.Sprintf("### [%s](%s)", escapeLinkText(unescape(post.Title)), postURL(post))}
	if flair := strings.TrimSpace(unescape(post.LinkFlairText)); flair != "" {
		lines = append(lines, "`"+strings.ReplaceAll(flair, "`", "'")+"`")
	}

	if content != post {
		title := "**" + escapeSpoilerText(unescape(content.Title)) + "**"
		if hideSpoiler {
			title = "||" + title + "||"
		}
		lines = append(lines, fmt.Sprintf("Crossposted from [r/%s](%s): %s", content.Subreddit, postURL(content), title))
	}

	if content.IsSelf {
		if body := formatBody(content.Selftext, maxBodyLength, allowSpoilers, hideSpoiler); body != "" {
			lines = append(lines, body)
		}
	}

	return strings.Join(lines, "\n")
}

var redditSpoilerRegex = regexp.MustCompile(`(?s)>!(.+?)!<`)

type textSegment struct {
	text    string
	spoiler bool
}

// spoilerSegments splits text on reddit's inline >!spoiler!< markup.
func spoilerSegments(s string) []textSegment {
	var segments []textSegment
	last := 0
	for _, match := range redditSpoilerRegex.FindAllStringSubmatchIndex(s, -1) {
		if match[0] > last {
			segments = append(segments, textSegment{text: s[last:match[0]]})
		}
		segments = append(segments, textSegment{text: s[match[2]:match[3]], spoiler: true})
		last = match[1]
	}
	if last < len(s) {
		segments = append(segments, textSegment{text: s[last:]})
	}
	return segments
}

// formatBody cuts a post's text to maxLen characters and carries its spoilers over to discord. Reddit's
// inline spoilers become discord ones, all of it is hidden when hideAll is set, and with spoiler tags
// turned off the markers are dropped. A cut never leaves a spoiler open, and stray pipes are escaped so
// the text can't close a spoiler early.
func formatBody(s string, maxLen int, allowSpoilers, hideAll bool) string {
	segments := spoilerSegments(strings.TrimSpace(unescape(s)))
	if hideAll || !allowSpoilers {
		for i := range segments {
			segments[i].spoiler = false
		}
	}

	var b strings.Builder
	remaining := maxLen
	cut := false
	for _, segment := range segments {
		if remaining <= 0 {
			cut = true
			break
		}

		runes := []rune(segment.text)
		if len(runes) > remaining {
			runes = runes[:remaining]
			cut = true
		}
		remaining -= len(runes)

		text := escapeSpoilerText(string(runes))
		if segment.spoiler && strings.TrimSpace(text) != "" {
			text = "||" + text + "||"
		}
		b.WriteString(text)

		if cut {
			break
		}
	}

	out := strings.TrimSpace(b.String())
	if cut {
		out += "…"
	}
	if hideAll && out != "" {
		out = "||" + out + "||"
	}
	return out
}

var spoilerTextEscaper = strings.NewReplacer("|", "\\|")

func escapeSpoilerText(s string) string {
	return spoilerTextEscaper.Replace(s)
}

func postButtons(post, content *reddit.Link) discordgo.ActionsRow {
	row := discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{
		discordgo.Button{Style: discordgo.LinkButton, Label: "View on Reddit", URL: postURL(post)},
	}}

	if link := externalLink(content); link != "" {
		row.Components = append(row.Components, discordgo.Button{Style: discordgo.LinkButton, Label: "Open link", URL: link})
	}

	return row
}

// externalLink is where a link post leads, when that is outside reddit and its own media hosts.
func externalLink(post *reddit.Link) string {
	if post.IsSelf || post.IsGallery || post.IsVideo {
		return ""
	}

	parsed, err := url.Parse(unescape(post.URL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || len(parsed.String()) > 512 {
		return ""
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "redd.it" || strings.HasSuffix(host, ".redd.it") || host == "reddit.com" || strings.HasSuffix(host, ".reddit.com") {
		return ""
	}

	return parsed.String()
}

type postImage struct {
	url     string
	caption string
}

// postImages are the images to show large: every image of a gallery, an image post's image, or a video's
// preview frame.
func postImages(post *reddit.Link) []postImage {
	if post.IsGallery && post.GalleryData != nil {
		var images []postImage
		for _, item := range post.GalleryData.Items {
			media, ok := post.MediaMetadata[item.MediaID]
			if !ok || media.Status != "valid" {
				continue
			}

			src := media.Source.URL
			if src == "" {
				src = media.Source.GIF
			}
			if !isWebURL(unescape(src)) {
				continue
			}

			images = append(images, postImage{url: unescape(src), caption: unescape(item.Caption)})
			if len(images) == maxGalleryItems {
				break
			}
		}
		return images
	}

	if isImagePost(post) {
		return []postImage{{url: unescape(post.URL)}}
	}

	if post.IsVideo {
		if preview := previewImage(post); preview != "" {
			return []postImage{{url: preview}}
		}
	}

	return nil
}

func isImagePost(post *reddit.Link) bool {
	if post.IsSelf || post.Media.Type != "" || !isWebURL(unescape(post.URL)) {
		return false
	}
	if post.PostHint == "image" {
		return true
	}

	parsed, err := url.Parse(unescape(post.URL))
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(parsed.Path)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}

// previewImage is the image reddit generated for a post, such as an article's header image.
func previewImage(post *reddit.Link) string {
	if post.Preview == nil || len(post.Preview.Images) == 0 {
		return ""
	}

	src := unescape(post.Preview.Images[0].Source.URL)
	if !isWebURL(src) {
		return ""
	}
	return src
}

func crosspostParent(post *reddit.Link) *reddit.Link {
	if post.CrosspostParent == "" || len(post.CrosspostParentList) == 0 {
		return nil
	}
	return post.CrosspostParentList[0]
}

func scoreLine(post *reddit.Link) string {
	return fmt.Sprintf("⬆ %d · 💬 %d", post.Score, post.NumComments)
}

func postURL(post *reddit.Link) string {
	return "https://redd.it/" + post.ID
}

func subredditURL(subreddit string) string {
	return "https://reddit.com/r/" + subreddit
}

func isDeletedAuthor(author string) bool {
	return author == "" || author == "[deleted]"
}

func isWebURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// unescape undoes the html escaping reddit applies to text and urls when raw_json isn't requested.
func unescape(s string) string {
	return html.UnescapeString(s)
}

var linkTextEscaper = strings.NewReplacer("[", "\\[", "]", "\\]")

func escapeLinkText(s string) string {
	return linkTextEscaper.Replace(s)
}
