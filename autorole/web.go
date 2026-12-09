package autorole

import (
	"context"
	_ "embed"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/web"
	"github.com/mediocregopher/radix/v3"
	"goji.io"
	"goji.io/pat"
)

//go:embed assets/autorole.html
var PageHTML string

type Form struct {
	AutoroleConfig `valid:"traverse"`
	Roles          []int64 `valid:"role,true" grantable:"true"`
}

func (f *Form) SavedRoles(ctx context.Context, guildID int64) ([]int64, error) {
	conf, err := GetAutoroleConfig(guildID)
	if err != nil {
		return nil, err
	}
	return conf.AllRoles(), nil
}

var _ web.SimpleConfigSaver = (*Form)(nil)
var _ web.CustomValidator = (*Form)(nil)

func (f *Form) Validate(tmpl web.TemplateData, guildID int64) bool {
	roles := slices.DeleteFunc(f.Roles, func(r int64) bool { return r == 0 })
	if len(roles) > 1 {
		isPremium, err := premium.IsGuildPremium(guildID)
		if err != nil {
			tmpl.AddAlerts(web.ErrorAlert("Failed checking premium status, try again"))
			return false
		}

		if !isPremium {
			tmpl.AddAlerts(web.ErrorAlert("Assigning multiple autoroles is a premium feature"))
			return false
		}

		if len(roles) > MaxAutorolesPremium {
			tmpl.AddAlerts(web.ErrorAlert(fmt.Sprintf("You can assign at most %d autoroles", MaxAutorolesPremium)))
			return false
		}

		if current, err := GetAutoroleConfig(guildID); err == nil {
			if i := slices.Index(roles, current.Role); i > 0 {
				roles[0], roles[i] = roles[i], roles[0]
			}
		}
	}

	f.Role = 0
	f.AdditionalRoles = nil
	if len(roles) > 0 {
		f.Role = roles[0]
		f.AdditionalRoles = roles[1:]
	}

	return true
}

var (
	panelLogKeyUpdatedSettings = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "autorole_settings_updated", FormatString: "Updated autorole settings"})
	panelLogKeyStartedFullScan = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "autorole_full_scan", FormatString: "Started full retroactive autorole scan"})
)

func (f Form) Save(guildID int64) error {
	err := common.SetRedisJson(KeyGeneral(guildID), f.AutoroleConfig)
	if err != nil {
		return err
	}

	pubsub.EvictCacheSet(configCache, guildID)
	return nil
}

func (f Form) Name() string {
	return "Autorole"
}

func (p *Plugin) InitWeb() {
	web.AddHTMLTemplate("autorole/assets/autorole.html", PageHTML)

	web.AddSidebarItem(web.SidebarCategoryRoles, &web.SidebarItem{
		Name: "Autorole",
		URL:  "autorole",
		Icon: "fas fa-user-plus",
	})

	muxer := goji.SubMux()

	web.CPMux.Handle(pat.New("/autorole"), muxer)
	web.CPMux.Handle(pat.New("/autorole/*"), muxer)

	muxer.Use(web.RequireBotMemberMW) // need the bot's role
	muxer.Use(web.RequirePermMW(discordgo.PermissionManageRoles))

	getHandler := web.RenderHandler(handleGetAutoroleMainPage, "cp_autorole")

	muxer.Handle(pat.Get(""), getHandler)
	muxer.Handle(pat.Get("/"), getHandler)

	muxer.Handle(pat.Post("/fullscan"), web.ControllerPostHandler(handlePostFullScan, getHandler, nil))
	muxer.Handle(pat.Post("/fullscan/cancel"), web.ControllerPostHandler(handleCancelFullScan, getHandler, nil))

	muxer.Handle(pat.Post(""), web.SimpleConfigSaverHandler(Form{}, getHandler, panelLogKeyUpdatedSettings))
	muxer.Handle(pat.Post("/"), web.SimpleConfigSaverHandler(Form{}, getHandler, panelLogKeyUpdatedSettings))
}

func handleGetAutoroleMainPage(w http.ResponseWriter, r *http.Request) any {
	ctx := r.Context()
	activeGuild, tmpl := web.GetBaseCPContextData(ctx)

	general, err := GetAutoroleConfig(activeGuild.ID)
	web.CheckErr(tmpl, err, "Failed retrieving general config (contact support)", web.CtxLogger(r.Context()).Error)
	tmpl["Autorole"] = general

	var status int
	fullScanActive := false
	common.RedisPool.Do(radix.Cmd(&status, "GET", RedisKeyFullScanStatus(activeGuild.ID)))
	if status > 0 {
		fullScanActive = true
		var fullScanStatus string
		switch status {
		case FullScanStarted:
			fullScanStatus = "Started"
		case FullScanIterating:
			fullScanStatus = "Iterating through the members"
		case FullScanIterationDone:
			fullScanStatus = "Iteration completed"
		case FullScanAssigningRole:
			fullScanStatus = "Assigning roles"
			var assignedRoles string
			common.RedisPool.Do(radix.Cmd(&assignedRoles, "GET", RedisKeyFullScanAssignedRoles(activeGuild.ID)))
			tmpl["AssignedRoles"] = assignedRoles
		case FullScanCancelled:
			fullScanStatus = "Cancelled"
		}
		tmpl["FullScanStatus"] = fullScanStatus
	}
	tmpl["FullScanActive"] = fullScanActive

	var proc int
	common.RedisPool.Do(radix.Cmd(&proc, "GET", KeyProcessing(activeGuild.ID)))
	tmpl["Processing"] = proc
	tmpl["ProcessingETA"] = int(proc / 60)
	tmpl["MaxAutoroles"] = 1
	if premium.ContextPremium(ctx) {
		tmpl["MaxAutoroles"] = MaxAutorolesPremium
	}

	return tmpl

}

func handlePostFullScan(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ctx := r.Context()
	activeGuild, tmpl := web.GetBaseCPContextData(ctx)

	if premium.ContextPremiumTier(ctx) != premium.PremiumTierPremium {
		return tmpl.AddAlerts(web.ErrorAlert("Full scan is paid premium only")), nil
	}

	err := botRestPostFullScan(activeGuild.ID)
	if err != nil {
		if err == ErrAlreadyProcessingFullGuild {
			return tmpl.AddAlerts(web.ErrorAlert("Already processing, please wait.")), nil
		}

		return tmpl, errors.WithMessage(err, "botrest")
	}

	go cplogs.RetryAddEntry(web.NewLogEntryFromContext(r.Context(), panelLogKeyStartedFullScan))

	return tmpl, nil
}

func handleCancelFullScan(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ctx := r.Context()
	activeGuild, tmpl := web.GetBaseCPContextData(ctx)

	var status int64
	common.RedisPool.Do(radix.Cmd(&status, "GET", RedisKeyFullScanStatus(activeGuild.ID)))
	if status == 0 {
		return tmpl.AddAlerts(web.ErrorAlert("Full scan is not active. Please refresh the page.")), nil
	}

	err := common.RedisPool.Do(radix.Cmd(nil, "SETEX", RedisKeyFullScanStatus(activeGuild.ID), "10", strconv.Itoa(FullScanCancelled)))
	if err != nil {
		logger.WithError(err).Error("Failed marking Full scan as cancelled")
	}

	return tmpl, nil
}

var _ web.PluginWithServerHomeWidget = (*Plugin)(nil)

func (p *Plugin) LoadServerHomeWidget(w http.ResponseWriter, r *http.Request) (web.TemplateData, error) {
	ag, templateData := web.GetBaseCPContextData(r.Context())

	templateData["WidgetTitle"] = "Autorole"
	templateData["SettingsPath"] = "/autorole"

	general, err := GetAutoroleConfig(ag.ID)
	if err != nil {
		return templateData, err
	}

	enabledDisabled := ""
	autoroleRole := "none"

	if ag.GetRole(general.Role) != nil {
		templateData["WidgetEnabled"] = true
		enabledDisabled = web.EnabledDisabledSpanStatus(true)
		var names []string
		for _, roleID := range general.AllRoles() {
			if role := ag.GetRole(roleID); role != nil {
				names = append(names, html.EscapeString(role.Name))
			}
		}
		autoroleRole = strings.Join(names, ", ")
	} else {
		templateData["WidgetDisabled"] = true
		enabledDisabled = web.EnabledDisabledSpanStatus(false)
	}

	format := `<ul>
	<li>Autorole status: %s</li>
	<li>Autorole role: <code>%s</code></li>
</ul>`

	templateData["WidgetBody"] = template.HTML(fmt.Sprintf(format, enabledDisabled, autoroleRole))

	return templateData, nil
}
