package notifications

import (
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/web"
	"goji.io/pat"
)

//go:embed assets/notifications_general.html
var PageHTML string

var panelLogKey = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "notifications_settings", FormatString: "Updated server notification settings"})

func (p *Plugin) InitWeb() {
	web.AddHTMLTemplate("notifications/assets/notifications_general.html", PageHTML)
	web.AddSidebarItem(web.SidebarCategoryFeeds, &web.SidebarItem{
		Name: "Join & Leave Messages",
		URL:  "notifications/general",
		Icon: "fas fa-bell",
	})

	getHandler := web.RenderHandler(HandleNotificationsGet, "cp_notifications_general")
	postHandler := web.ControllerPostHandler(HandleNotificationsPost, getHandler, Config{})

	web.CPMux.Handle(pat.Get("/notifications/general"), getHandler)
	web.CPMux.Handle(pat.Get("/notifications/general/"), getHandler)

	web.CPMux.Handle(pat.Post("/notifications/general"), postHandler)
	web.CPMux.Handle(pat.Post("/notifications/general/"), postHandler)

	for _, kind := range []string{TestJoinServer, TestJoinDM, TestLeave} {
		web.CPMux.Handle(pat.Post("/notifications/general/test/"+kind), web.ControllerPostHandler(handleTemplateTestPost(kind), getHandler, Config{}))
	}
}

func handleTemplateTestPost(kind string) web.ControllerHandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
		ctx := r.Context()
		activeGuild, templateData := web.GetBaseCPContextData(ctx)
		form := ctx.Value(common.ContextKeyParsedForm).(*Config)

		user, ok := ctx.Value(common.ContextKeyUser).(*discordgo.User)
		if !ok {
			return templateData, nil
		}

		test := &TemplateTest{Kind: kind, UserID: user.ID, CensorInvites: form.CensorInvites}
		index, _ := strconv.Atoi(r.FormValue("TestIndex"))
		switch kind {
		case TestJoinServer:
			test.Source, test.ChannelID = pickTestMessage(form.JoinServerMsgs, index), form.JoinServerChannel
		case TestLeave:
			test.Source, test.ChannelID = pickTestMessage(form.LeaveMsgs, index), form.LeaveChannel
		case TestJoinDM:
			test.Source = form.JoinDMMsg
		}

		if strings.TrimSpace(test.Source) == "" {
			return templateData.AddAlerts(web.ErrorAlert("Write a message to test first")), nil
		}
		if kind != TestJoinDM && test.ChannelID == 0 {
			return templateData.AddAlerts(web.ErrorAlert("Pick a channel to test in first")), nil
		}

		if kind != TestJoinDM {
			if msg, err := templates.TestChannelError(activeGuild, test.ChannelID); err != nil || msg != "" {
				return templateData.AddAlerts(web.ErrorAlert(msg)), err
			}
		}

		if ok, err := templates.ClaimTestSlot(activeGuild.ID, "notifications"); err != nil || !ok {
			return templateData.AddAlerts(web.ErrorAlert(fmt.Sprintf("You can send a test every %d seconds, try again in a moment", templates.TestCooldownSeconds))), err
		}

		if err := pubsub.Publish(templateTestEvent, activeGuild.ID, test); err != nil {
			return templateData.AddAlerts(web.ErrorAlert("Failed sending the test, try again")), err
		}

		if kind == TestJoinDM {
			return templateData.AddAlerts(web.SucessAlert(templates.TestSentToDMsMessage)), nil
		}
		return templateData.AddAlerts(web.SucessAlert(templates.TestSentMessage(activeGuild, test.ChannelID))), nil
	}
}

func pickTestMessage(msgs []string, index int) string {
	if index < 0 || index >= len(msgs) {
		return ""
	}
	return msgs[index]
}

func HandleNotificationsGet(w http.ResponseWriter, r *http.Request) any {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)

	formConfig, ok := ctx.Value(common.ContextKeyParsedForm).(*Config)
	if ok {
		templateData["NotifyConfig"] = formConfig
	} else {
		conf, err := FetchConfig(activeGuild.ID)
		if err != nil {
			web.CtxLogger(r.Context()).WithError(err).Error("failed retrieving config")
		}

		templateData["NotifyConfig"] = conf
	}

	return templateData
}

func HandleNotificationsPost(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ctx := r.Context()
	activeGuild, templateData := web.GetBaseCPContextData(ctx)
	templateData["VisibleURL"] = "/manage/" + discordgo.StrID(activeGuild.ID) + "/notifications/general/"

	newConfig := ctx.Value(common.ContextKeyParsedForm).(*Config)

	newConfig.GuildID = activeGuild.ID
	err := SaveConfig(newConfig)
	if err != nil {
		return templateData, nil
	}

	go cplogs.RetryAddEntry(web.NewLogEntryFromContext(r.Context(), panelLogKey))

	return templateData, nil
}

var _ web.PluginWithServerHomeWidget = (*Plugin)(nil)

func (p *Plugin) LoadServerHomeWidget(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ag, templateData := web.GetBaseCPContextData(r.Context())

	templateData["WidgetTitle"] = "General notifications"
	templateData["SettingsPath"] = "/notifications/general"

	config, err := FetchConfig(ag.ID)
	if err != nil {
		return templateData, err
	}

	format := `<ul>
	<li>Join Server message: %s</li>
	<li>Join DM message: %s</li>
	<li>Leave message: %s</li>
	<li>Topic change message: %s</li>
</ul>`

	if config.JoinServerEnabled || config.JoinDMEnabled || config.LeaveEnabled || config.TopicEnabled {
		templateData["WidgetEnabled"] = true
	} else {
		templateData["WidgetDisabled"] = true
	}

	templateData["WidgetBody"] = template.HTML(fmt.Sprintf(format,
		web.EnabledDisabledSpanStatus(config.JoinServerEnabled), web.EnabledDisabledSpanStatus(config.JoinDMEnabled),
		web.EnabledDisabledSpanStatus(config.LeaveEnabled), web.EnabledDisabledSpanStatus(config.TopicEnabled)))

	return templateData, nil
}

func enabledDisabled(b bool) string {
	if b {
		return "enabled"
	}

	return "disabled"
}
