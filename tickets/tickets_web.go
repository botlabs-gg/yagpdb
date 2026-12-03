package tickets

import (
	"database/sql"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/tickets/models"
	"github.com/botlabs-gg/yagpdb/v2/web"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"goji.io"
	"goji.io/pat"
)

//go:embed assets/tickets_control_panel.html
var PageHTML string

type FormData struct {
	GuildID                            int64
	Enabled                            bool
	TicketsChannelCategory             int64 `valid:"channel,true"`
	TicketsTranscriptsChannel          int64 `valid:"channel,true"`
	TicketsTranscriptsChannelAdminOnly int64 `valid:"channel,true"`
	StatusChannel                      int64 `valid:"channel,true"`
	TicketsUseTXTTranscripts           bool
	DownloadAttachments                bool
	ModRoles                           []int64 `valid:"role"`
	AdminRoles                         []int64 `valid:"role"`
	TicketOpenMSG                      string  `valid:"template,10000"`
	AppendButtonsClose                 bool
	AppendButtonsCloseWithReason       bool
	UseThreadedTickets                 bool
	TicketsThreadChannelID             int64 `valid:"channel,true"`
	LockAndArchiveThreadOnClose        bool
}

var panelLogKey = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "tickets_updated_settings", FormatString: "Updated ticket settings"})

func (p *Plugin) InitWeb() {
	web.AddHTMLTemplate("tickets_control_panel.html", PageHTML)

	web.AddSidebarItem(web.SidebarCategoryTools, &web.SidebarItem{
		Name: "Ticket System",
		URL:  "tickets",
		Icon: "fas fa-ticket-alt",
	})

	getHandler := web.ControllerHandler(p.handleGetSettings, "cp_tickets_settings")
	postHandler := web.ControllerPostHandler(p.handlePostSettings, getHandler, FormData{})
	mux := goji.SubMux()
	web.CPMux.Handle(pat.New("/tickets/*"), mux)
	web.CPMux.Handle(pat.New("/tickets"), mux)
	mux.Use(web.RequireBotMemberMW)
	mux.Use(web.RequirePermMW(discordgo.PermissionManageChannels, discordgo.PermissionManageThreads, discordgo.PermissionUsePrivateThreads))
	mux.Use(premium.PremiumGuildMW)
	mux.Handle(pat.Get(""), getHandler)
	mux.Handle(pat.Get("/"), getHandler)
	mux.Handle(pat.Post(""), postHandler)
	mux.Handle(pat.Post("/test"), web.ControllerPostHandler(p.handleOpenMessageTest, getHandler, FormData{}))
}

func (p *Plugin) handleOpenMessageTest(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)
	form := ctx.Value(common.ContextKeyParsedForm).(*FormData)

	user, ok := ctx.Value(common.ContextKeyUser).(*discordgo.User)
	if !ok {
		return templateData, nil
	}

	if form.StatusChannel == 0 {
		return templateData.AddAlerts(web.ErrorAlert("Pick a ticket log channel first, tests are sent there instead of opening a real ticket")), nil
	}

	if msg, err := templates.TestChannelError(activeGuild, form.StatusChannel); err != nil || msg != "" {
		return templateData.AddAlerts(web.ErrorAlert(msg)), err
	}

	if ok, err := templates.ClaimTestSlot(activeGuild.ID, "tickets"); err != nil || !ok {
		return templateData.AddAlerts(web.ErrorAlert(fmt.Sprintf("You can send a test every %d seconds, try again in a moment", templates.TestCooldownSeconds))), err
	}

	var appendButtons int64
	if form.AppendButtonsClose {
		appendButtons |= AppendButtonsClose
	}
	if form.AppendButtonsCloseWithReason {
		appendButtons |= AppendButtonsCloseWithReason
	}

	err := pubsub.Publish(openMessageTestEvent, activeGuild.ID, &OpenMessageTest{
		Source:        form.TicketOpenMSG,
		AppendButtons: appendButtons,
		ChannelID:     form.StatusChannel,
		UserID:        user.ID,
	})
	if err != nil {
		return templateData.AddAlerts(web.ErrorAlert("Failed sending the test, try again")), err
	}

	return templateData.AddAlerts(web.SucessAlert(templates.TestSentMessage(activeGuild, form.StatusChannel))), nil
}

func (p *Plugin) handleGetSettings(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)

	settings, err := models.FindTicketConfigG(ctx, activeGuild.ID)
	if err != nil {
		if err != sql.ErrNoRows {
			return templateData, err
		}

		// return standard config
		settings = &models.TicketConfig{}
	}

	appendButtons := map[string]bool{}
	appendButtons["Close"] = settings.AppendButtons&AppendButtonsClose == AppendButtonsClose
	appendButtons["CloseWithReason"] = settings.AppendButtons&AppendButtonsCloseWithReason == AppendButtonsCloseWithReason

	templateData["DefaultTicketMessage"] = DefaultTicketMsg
	templateData["PluginSettings"] = settings
	templateData["PluginSettingsAppendButtons"] = appendButtons

	return templateData, nil
}

func (p *Plugin) handlePostSettings(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)

	formConfig := ctx.Value(common.ContextKeyParsedForm).(*FormData)

	var appendButtons int64
	if formConfig.AppendButtonsClose {
		appendButtons = appendButtons | AppendButtonsClose
	}
	if formConfig.AppendButtonsCloseWithReason {
		appendButtons = appendButtons | AppendButtonsCloseWithReason
	}
	// Check premium for custom announcements
	if !premium.ContextPremium(ctx) && formConfig.UseThreadedTickets {
		return templateData.AddAlerts(web.ErrorAlert("Threaded tickets are premium only")), nil
	}

	if formConfig.UseThreadedTickets {
		if formConfig.TicketsThreadChannelID == 0 {
			return templateData.AddAlerts(web.ErrorAlert("Threaded tickets require configuring a channel to open threads in")), nil
		}
	}

	model := &models.TicketConfig{
		GuildID:                            activeGuild.ID,
		Enabled:                            formConfig.Enabled,
		TicketsChannelCategory:             formConfig.TicketsChannelCategory,
		TicketsTranscriptsChannel:          formConfig.TicketsTranscriptsChannel,
		TicketsTranscriptsChannelAdminOnly: formConfig.TicketsTranscriptsChannelAdminOnly,
		AppendButtons:                      appendButtons,
		UseThreadedTickets:                 formConfig.UseThreadedTickets,
		TicketsThreadChannelID:             formConfig.TicketsThreadChannelID,
		LockAndArchiveThreadOnClose:        formConfig.LockAndArchiveThreadOnClose,
		StatusChannel:                      formConfig.StatusChannel,
		TicketsUseTXTTranscripts:           formConfig.TicketsUseTXTTranscripts,
		DownloadAttachments:                formConfig.DownloadAttachments,
		ModRoles:                           formConfig.ModRoles,
		AdminRoles:                         formConfig.AdminRoles,
		TicketOpenMSG:                      formConfig.TicketOpenMSG,
	}

	err := model.UpsertG(ctx, true, []string{"guild_id"}, boil.Infer(), boil.Infer())
	if err == nil {
		go cplogs.RetryAddEntry(web.NewLogEntryFromContext(r.Context(), panelLogKey))
	}

	return templateData, err
}

var _ web.PluginWithServerHomeWidget = (*Plugin)(nil)

func (p *Plugin) LoadServerHomeWidget(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	activeGuild, templateData := web.GetBaseCPContextData(r.Context())

	settings, err := models.FindTicketConfigG(r.Context(), activeGuild.ID)
	if err != nil && err != sql.ErrNoRows {
		return templateData, err
	}

	enabled := settings != nil && settings.Enabled

	templateData["WidgetTitle"] = "Tickets"
	templateData["SettingsPath"] = "/tickets"
	if enabled {
		templateData["WidgetEnabled"] = true
	} else {
		templateData["WidgetDisabled"] = true
	}

	const format = `<ul>
	<li>Tickets enabled: %s</li>
 </ul>`

	templateData["WidgetBody"] = template.HTML(fmt.Sprintf(format, web.EnabledDisabledSpanStatus(enabled)))

	return templateData, nil
}
