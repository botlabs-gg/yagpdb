package automod

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/botlabs-gg/yagpdb/v2/moderation"
)

var panelLogKeyDisabledEffect = cplogs.RegisterActionFormat(&cplogs.ActionFormat{Key: "automodv2_disabled_effect", FormatString: "Disabled the automod effect %s, because %s"})

const disabledReasonKey = "DisabledReason"

// DisableableEffect is implemented by effects that can be set up in a way that fails for everyone.
type DisableableEffect interface {
	// DisableReason is called when applying the effect failed. It returns an empty string unless the server's setup is
	// certain to be the cause, outages and problems with a single member or message must not disable the effect.
	DisableReason(ctxData *TriggeredRuleData, settings any, err error) string
}

func effectDisabledReason(rawSettings []byte) string {
	var s struct{ DisabledReason string }
	if err := json.Unmarshal(rawSettings, &s); err != nil {
		return ""
	}
	return s.DisabledReason
}

func (p *ParsedPart) applyEffect(ctxData *TriggeredRuleData) error {
	if p.disabled.Load() {
		return nil
	}

	ctxData.CurrentEffect = p
	err := p.Part.(Effect).Apply(ctxData, p.ParsedSettings)
	if err == nil {
		return nil
	}

	if d, ok := p.Part.(DisableableEffect); ok {
		if reason := d.DisableReason(ctxData, p.ParsedSettings, err); reason != "" {
			p.disable(ctxData.GS.ID, reason)
			return nil
		}
	}
	return err
}

func (p *ParsedPart) disable(guildID int64, reason string) {
	if !p.disabled.CompareAndSwap(false, true) {
		return
	}

	l := logger.WithField("guild", guildID).WithField("part_id", p.RuleModel.ID)

	const q = `UPDATE automod_rule_data SET settings = jsonb_set(settings, ARRAY[$1::text], to_jsonb($2::text))
WHERE id = $3 AND guild_id = $4 AND COALESCE(settings->>$1, '') = ''`
	result, err := common.PQ.ExecContext(context.Background(), q, disabledReasonKey, reason, p.RuleModel.ID, guildID)
	if err != nil {
		l.WithError(err).Error("failed saving disabled automod effect")
		return
	}
	cachedRulesets.Delete(guildID)

	// Saving a rule replaces its parts, so there is nothing to update if that happened in the meantime.
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return
	}

	l.Info("disabled automod effect, because ", reason)
	// Panel logs only store two parameters.
	effect := fmt.Sprintf("%q in the rule %q", p.Part.Name(), p.ParentRule.Model.Name)
	cplogs.AddBotEntry(guildID, panelLogKeyDisabledEffect, cplogs.StringParam(effect), cplogs.StringParam(reason))
}

// changeRole reports whether the role change may have gone through.
func (p *ParsedPart) changeRole(gs *dstate.GuildSet, ms *dstate.MemberState, roleID int64, request func(*dstate.MemberState, int64) error) bool {
	// Discord handles a server's role changes one at a time anyway, waiting here instead lets the ones
	// still in line stop as soon as one of them gets the effect disabled.
	p.roleMu.Lock()
	defer p.roleMu.Unlock()

	if p.disabled.Load() {
		return false
	}

	err := request(ms, roleID)
	if reason := roleErrorDisableReason(gs, roleID, err); reason != "" {
		p.disable(gs.ID, reason)
	}

	// Without a proper response from discord the change may still have been made.
	code, _ := common.DiscordError(err)
	return code == 0
}

func roleErrorDisableReason(gs *dstate.GuildSet, roleID int64, err error) string {
	switch code, _ := common.DiscordError(err); code {
	case discordgo.ErrCodeMissingPermissions:
		return cantManageRoleReason(gs.GetRole(roleID))
	case discordgo.ErrCodeUnknownRole:
		return "its role was deleted"
	}
	return ""
}

func cantManageRoleReason(role *discordgo.Role) string {
	name := "its role"
	if role != nil {
		name = fmt.Sprintf("the role %q", role.Name)
	}
	return "the bot can't manage " + name + ", it needs Manage Roles and a highest role above that role"
}

// channelErrorDisableReason only looks at channels picked in the settings, without one the effect
// uses the channel the rule was triggered in and may work fine in others.
func channelErrorDisableReason(gs *dstate.GuildSet, channelID int64, err error) string {
	if channelID == 0 {
		return ""
	}

	switch code, _ := common.DiscordError(err); code {
	case discordgo.ErrCodeMissingPermissions, discordgo.ErrCodeMissingAccess:
		name := "its channel"
		if cs := gs.GetChannelOrThread(channelID); cs != nil {
			name = "#" + cs.Name
		}
		return "the bot is missing permissions to send messages in " + name
	case discordgo.ErrCodeUnknownChannel:
		return "its channel was deleted"
	}
	return ""
}

// currentBotState returns nothing if the state is incomplete, as everything would look like a missing permission then.
func currentBotState(guildID int64) (*dstate.GuildSet, *dstate.MemberState) {
	if bot.State == nil {
		return nil, nil
	}
	gs := bot.State.GetGuild(guildID)
	if gs == nil || !gs.Available {
		return nil, nil
	}
	botMember, err := bot.GetMember(guildID, common.BotUser.ID)
	if err != nil {
		return nil, nil
	}
	return gs, botMember
}

func missingPermissionReason(gs *dstate.GuildSet, botMember *dstate.MemberState, permission int64, name string) string {
	if !hasLoadedRoles(gs, botMember) {
		return ""
	}

	perms, err := gs.GetMemberPermissions(0, botMember.User.ID, botMember.Member.Roles)
	if err != nil || perms&(permission|discordgo.PermissionAdministrator) != 0 {
		return ""
	}
	return "the bot is missing the " + name + " permission"
}

func hasLoadedRoles(gs *dstate.GuildSet, ms *dstate.MemberState) bool {
	if gs == nil || ms == nil || ms.Member == nil || gs.GetRole(gs.ID) == nil {
		return false
	}
	for _, r := range ms.Member.Roles {
		if gs.GetRole(r) == nil {
			return false
		}
	}
	return true
}

func (kick *KickUserEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	gs, botMember := currentBotState(ctxData.GS.ID)
	return missingPermissionReason(gs, botMember, discordgo.PermissionKickMembers, "Kick Members")
}

func (ban *BanUserEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	gs, botMember := currentBotState(ctxData.GS.ID)
	return missingPermissionReason(gs, botMember, discordgo.PermissionBanMembers, "Ban Members")
}

func (timeout *TimeoutUserEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	gs, botMember := currentBotState(ctxData.GS.ID)
	return missingPermissionReason(gs, botMember, discordgo.PermissionModerateMembers, "Timeout Members")
}

func (sn *SetNicknameEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	gs, botMember := currentBotState(ctxData.GS.ID)
	return missingPermissionReason(gs, botMember, discordgo.PermissionManageNicknames, "Manage Nicknames")
}

func (mute *MuteUserEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	gs, botMember := currentBotState(ctxData.GS.ID)
	if reason := missingPermissionReason(gs, botMember, discordgo.PermissionManageRoles, "Manage Roles"); reason != "" {
		return reason
	}

	config, confErr := moderation.BotCachedGetConfigIfNotSet(ctxData.GS.ID, nil)
	if confErr != nil {
		return ""
	}
	return muteRoleDisableReason(gs, botMember, config.MuteRole, err)
}

// muteRoleDisableReason checks the mute role itself, since the error can also come from the modlog channel or the
// member's other roles.
func muteRoleDisableReason(gs *dstate.GuildSet, botMember *dstate.MemberState, muteRole int64, err error) string {
	if muteRole == 0 || !hasLoadedRoles(gs, botMember) {
		return ""
	}
	if !common.IsDiscordErr(err, discordgo.ErrCodeMissingPermissions, discordgo.ErrCodeUnknownRole) {
		return ""
	}

	role := gs.GetRole(muteRole)
	if role == nil {
		return "the mute role was deleted"
	}
	if role.Managed || !bot.IsMemberAboveRole(gs, botMember, role) {
		return cantManageRoleReason(role)
	}
	return ""
}

func (send *SendChannelMessageEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	return channelErrorDisableReason(ctxData.GS, settings.(*SendChannelMessageEffectData).LogChannel, err)
}

func (send *SendModeratorAlertMessageEffect) DisableReason(ctxData *TriggeredRuleData, settings any, err error) string {
	return channelErrorDisableReason(ctxData.GS, settings.(*SendModeratorAlertMessageData).LogChannel, err)
}
