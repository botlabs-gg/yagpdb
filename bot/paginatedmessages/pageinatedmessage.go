package paginatedmessages

import (
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/bot/eventsystem"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

var (
	logger                  = common.GetPluginLogger(&Plugin{})
	activePaginatedMessages []*PaginatedMessage
	menusLock               sync.Mutex
)

var ErrNoResults = errors.New("no results")

type Plugin struct{}

func (p *Plugin) PluginInfo() *common.PluginInfo {
	return &common.PluginInfo{
		Name:     "Paginated Messages",
		SysName:  "paginatedmessages",
		Category: common.PluginCategoryMisc,
	}
}

func RegisterPlugin() {
	common.RegisterPlugin(&Plugin{})
}

var _ bot.BotInitHandler = (*Plugin)(nil)

func (p *Plugin) BotInit() {
	eventsystem.AddHandlerAsyncLastLegacy(p, handleInteractionCreate, eventsystem.EventInteractionCreate)

	// this just handles interaction events from DMS
	pubsub.AddHandler("dm_interaction", func(evt *pubsub.Event) {
		dataCast := evt.Data.(*discordgo.InteractionCreate)
		if dataCast.Type != discordgo.InteractionMessageComponent {
			return
		}
		switch dataCast.MessageComponentData().CustomID {
		case paginationNext:
			handlePageChange(dataCast, 1)
		case paginationPrev:
			handlePageChange(dataCast, -1)
		}
	}, discordgo.InteractionCreate{})
}

type PaginatedMessage struct {
	// immutable fields, safe to access without a lock, don't write to these, i dont see why you would need to either...
	MessageID int64
	ChannelID int64
	GuildID   int64

	// mutable fields
	CurrentPage  int
	MaxPage      int
	LastResponse *discordgo.MessageEmbed
	Navigate     func(p *PaginatedMessage, newPage int) (*discordgo.MessageEmbed, error)
	Broken       bool

	// Footer the command put on its embeds. The page counter is combined with it
	// instead of replacing it, which would otherwise throw away things like
	// source attribution. Written once before the message goes live.
	baseFooter *discordgo.MessageEmbedFooter

	// Ephemeral messages can only be edited through an interaction token, so
	// slash command responses and clicked messages are edited through the
	// latest one instead of the channel.
	appID          int64
	token          string
	tokenFromClick bool

	stopped        bool
	stopCh         chan bool
	lastUpdateTime time.Time
	mu             sync.Mutex
}

// pageFooter renders the page counter, keeping whatever footer the command set.
func (p *PaginatedMessage) pageFooter(page int) *discordgo.MessageEmbedFooter {
	text := "Page " + strconv.Itoa(page)
	if p.MaxPage > 0 {
		text += "/" + strconv.Itoa(p.MaxPage)
	}

	footer := &discordgo.MessageEmbedFooter{Text: text}
	if p.baseFooter != nil {
		if p.baseFooter.Text != "" {
			footer.Text += " | " + p.baseFooter.Text
		}
		footer.IconURL = p.baseFooter.IconURL
	}

	return footer
}

type PagerFunc func(p *PaginatedMessage, page int) (*discordgo.MessageEmbed, error)

func (p *PaginatedMessage) edit(embed *discordgo.MessageEmbed, components []discordgo.TopLevelComponent) error {
	if p.token == "" {
		_, err := common.BotSession.ChannelMessageEditComplex(&discordgo.MessageEdit{
			Embeds:     []*discordgo.MessageEmbed{embed},
			Components: components,
			Channel:    p.ChannelID,
			ID:         p.MessageID,
		})
		return err
	}

	params := &discordgo.WebhookParams{
		Embeds:     []*discordgo.MessageEmbed{embed},
		Components: components,
	}

	var err error
	if p.tokenFromClick {
		_, err = common.BotSession.EditOriginalInteractionResponse(p.appID, p.token, params)
	} else {
		_, err = common.BotSession.EditFollowupMessage(p.appID, p.token, p.MessageID, params)
	}
	return err
}

func (p *PaginatedMessage) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stopped {
		return
	}

	p.stopped = true
	close(p.stopCh)
}
