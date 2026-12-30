package automod

import (
	"context"
	"encoding/json"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/automod/models"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/featureflags"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

const StarterRulesetName = "Starter Protection"

// StarterProtections picks the rules of the starter ruleset. Moderators are
// alerted in AlertChannel when it is set.
type StarterProtections struct {
	ServerInvites bool
	MassMentions  bool
	Spam          bool
	PhishingLinks bool

	AlertChannel int64
}

type starterRulePart struct {
	typeID   int
	settings any
}

type starterRule struct {
	key         string
	name        string
	description string
	parts       []starterRulePart
}

func (r starterRule) models(guildID int64) ([]*models.AutomodRuleDatum, error) {
	result := make([]*models.AutomodRuleDatum, 0, len(r.parts))
	for _, part := range r.parts {
		settings := []byte("{}")
		if part.settings != nil {
			encoded, err := json.Marshal(part.settings)
			if err != nil {
				return nil, err
			}
			settings = encoded
		}

		result = append(result, &models.AutomodRuleDatum{
			GuildID:  guildID,
			Kind:     int(RulePartMap[part.typeID].Kind()),
			TypeID:   part.typeID,
			Settings: settings,
		})
	}
	return result, nil
}

func insertRule(ctx context.Context, exec boil.ContextExecutor, rule *models.AutomodRule, parts []*models.AutomodRuleDatum) error {
	if err := rule.Insert(ctx, exec, boil.Infer()); err != nil {
		return err
	}

	for _, part := range parts {
		part.RuleID = rule.ID
		if err := part.Insert(ctx, exec, boil.Infer()); err != nil {
			return err
		}
	}
	return nil
}

func (p StarterProtections) rules() []starterRule {
	var rules []starterRule

	add := func(enabled bool, key, name, description string, trigger starterRulePart, effects ...starterRulePart) {
		if !enabled {
			return
		}
		if p.AlertChannel != 0 {
			effects = append(effects, starterRulePart{315, SendModeratorAlertMessageData{LogChannel: p.AlertChannel}})
		}
		rules = append(rules, starterRule{key: key, name: name, description: description, parts: append([]starterRulePart{trigger}, effects...)})
	}

	deleteMessage := starterRulePart{300, nil}

	add(p.ServerInvites, "server_invites", "Block server invites", "Deletes the message and warns the member", starterRulePart{9, IncludeExtraTextTriggerData{}},
		deleteMessage, starterRulePart{305, WarnUserEffectData{CustomReason: "Posted a server invite"}})
	add(p.MassMentions, "mass_mentions", "Block mass mentions", "Deletes the message and times the member out for 10 minutes", starterRulePart{2, MentionsTriggerData{Treshold: 5}},
		deleteMessage, starterRulePart{314, TimeoutUserEffectData{Duration: 10, CustomReason: "Mass mentions"}})
	add(p.Spam, "spam", "Stop message spam", "Deletes the message and times the member out for 10 minutes", starterRulePart{11, SlowmodeTriggerData{Treshold: 5, Interval: 5}},
		deleteMessage, starterRulePart{314, TimeoutUserEffectData{Duration: 10, CustomReason: "Spamming messages"}})
	add(p.PhishingLinks, "phishing_links", "Block phishing links", "Deletes the message and warns the member", starterRulePart{33, IncludeExtraTextTriggerData{}},
		deleteMessage, starterRulePart{305, WarnUserEffectData{CustomReason: "Posted a phishing link"}})

	return rules
}

// CreateStarterRuleset adds an enabled ruleset with the chosen protections,
// ignoring bots, which can then be edited like any other ruleset.
func CreateStarterRuleset(ctx context.Context, guildID int64, protections StarterProtections) error {
	rules := protections.rules()
	if len(rules) == 0 {
		return nil
	}

	rulesets, err := models.AutomodRulesets(qm.Where("guild_id = ?", guildID)).CountG(ctx)
	if err != nil {
		return err
	}
	if rulesets >= int64(GuildMaxRulesets(guildID)) {
		return errors.New("this server already has the most rulesets it can have")
	}

	totalRules, err := models.AutomodRules(qm.Where("guild_id = ?", guildID)).CountG(ctx)
	if err != nil {
		return err
	}
	if int(totalRules)+len(rules) > GuildMaxTotalRules(guildID) {
		return errors.New("this server does not have room for the starter rules")
	}

	tx, err := common.PQ.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	if err := insertStarterRuleset(ctx, tx, guildID, rules); err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	pubsub.EvictCacheSet(cachedRulesets, guildID)
	featureflags.MarkGuildDirty(guildID)
	return nil
}

func insertStarterRuleset(ctx context.Context, exec boil.ContextExecutor, guildID int64, rules []starterRule) error {
	ruleset := &models.AutomodRuleset{GuildID: guildID, Name: StarterRulesetName, Enabled: true}
	if err := ruleset.Insert(ctx, exec, boil.Infer()); err != nil {
		return err
	}

	ignoreBots := &models.AutomodRulesetCondition{GuildID: guildID, RulesetID: ruleset.ID, Kind: int(RulePartCondition), TypeID: 209, Settings: []byte("{}")}
	if err := ignoreBots.Insert(ctx, exec, boil.Infer()); err != nil {
		return err
	}

	for _, rule := range rules {
		parts, err := rule.models(guildID)
		if err != nil {
			return err
		}
		if err := insertRule(ctx, exec, &models.AutomodRule{GuildID: guildID, RulesetID: ruleset.ID, Name: rule.name, Enabled: true}, parts); err != nil {
			return err
		}
	}

	return nil
}
