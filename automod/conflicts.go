package automod

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/botlabs-gg/yagpdb/v2/automod/models"
	"github.com/gorilla/schema"
)

// RuleConflict points out a part of a rule that doesn't work together with the rest of it.
type RuleConflict struct {
	Kind RulePartType
	// Index is the position among the rule's parts of the same kind, or -1 when it's about the ruleset's conditions
	Index     int
	NeverRuns bool
	Text      string

	// dependsOnSettings is true when changing the part's settings could resolve it
	dependsOnSettings bool
}

type checkedPart struct {
	typeID   int
	settings any
	index    int
	shared   bool
}

func (p checkedPart) name() string {
	if part, ok := RulePartMap[p.typeID]; ok {
		return `"` + part.Name() + `"`
	}
	return "None"
}

type checkedRule struct {
	triggers, conditions, effects []checkedPart
	rulesetConditions             []checkedPart
}

func (r *checkedRule) parts(kind RulePartType) *[]checkedPart {
	switch kind {
	case RulePartTrigger:
		return &r.triggers
	case RulePartCondition:
		return &r.conditions
	default:
		return &r.effects
	}
}

type availability int

const (
	maybeAvailable availability = iota
	available
	unavailable
)

type triggerContext struct {
	message, channel availability
}

func contextOfTrigger(typeID int) triggerContext {
	switch RulePartMap[typeID].(type) {
	case nil, ViolationListener:
		return triggerContext{}
	case MessageTrigger:
		return triggerContext{message: available, channel: available}
	case AutomodListener:
		return triggerContext{channel: available}
	}
	return triggerContext{message: unavailable, channel: unavailable}
}

func isJoinTrigger(typeID int) bool {
	switch RulePartMap[typeID].(type) {
	case JoinListener, GlobalnameListener:
		return true
	}
	return false
}

const (
	needsMessage = "message"
	needsChannel = "channel"
)

func (c triggerContext) get(need string) availability {
	if need == needsMessage {
		return c.message
	}
	return c.channel
}

func (p checkedPart) needs() string {
	switch p.typeID {
	case 213, 214, 217, 218, 220, 300:
		return needsMessage
	case 202, 203, 211, 212, 215, 216, 308, 311:
		return needsChannel
	case 313, 315:
		if p.messageChannel() == 0 {
			return needsChannel
		}
	}
	return ""
}

func (p checkedPart) messageChannel() int64 {
	switch s := p.settings.(type) {
	case *SendChannelMessageEffectData:
		return s.LogChannel
	case *SendModeratorAlertMessageData:
		return s.LogChannel
	}
	return 0
}

func (p checkedPart) minutes() int {
	switch s := p.settings.(type) {
	case *AccountAgeConditionData:
		return s.Treshold
	case *MemberAgeConditionData:
		return s.Treshold
	}
	return 0
}

func (p checkedPart) role() int64 {
	switch s := p.settings.(type) {
	case *GiveRoleEffectData:
		return s.Role
	case *RemoveRoleEffectData:
		return s.Role
	}
	return 0
}

func (p checkedPart) selected() []int64 {
	switch s := p.settings.(type) {
	case *MemberRolesConditionData:
		return s.Roles
	case *ChannelsConditionData:
		return s.Channels
	case *ChannelCategoryConditionData:
		return s.Categories
	}
	return nil
}

type blockReason struct {
	parts             []checkedPart
	text              string
	dependsOnSettings bool
}

var oppositeConditions = []struct {
	a, b int
	need string
}{
	{213, 214, needsMessage},
	{217, 218, needsMessage},
	{215, 216, needsChannel},
	{219, 220, ""},
	{209, 210, ""},
}

// triggerBlockedBy returns why events from the trigger can never pass the conditions.
func triggerBlockedBy(trigger checkedPart, conditions []checkedPart) (reasons []blockReason) {
	ctx := contextOfTrigger(trigger.typeID)
	block := func(dependsOnSettings bool, text string, parts ...checkedPart) {
		if len(parts) > 1 && parts[0].shared != parts[1].shared {
			shared := parts[0]
			if parts[1].shared {
				shared = parts[1]
			}
			text += ", and " + shared.name() + " is set for the whole ruleset"
		}
		reasons = append(reasons, blockReason{parts, text, dependsOnSettings})
	}

	for _, c := range conditions {
		switch {
		case c.typeID == 219 && ctx.message == unavailable:
			block(false, fmt.Sprintf(`%s needs a message, and %s doesn't have one`, c.name(), trigger.name()), c)
		case c.typeID == 218 && slices.Contains([]int{22, 23, 32}, trigger.typeID):
			block(false, fmt.Sprintf(`%s needs an attachment, but %s rules them out`, trigger.name(), c.name()), c)
		case c.typeID == 217 && trigger.typeID == 31:
			block(false, fmt.Sprintf(`%s needs no attachment, but the condition requires one`, trigger.name()), c)
		case c.typeID == 206 && isJoinTrigger(trigger.typeID):
			block(false, "someone who just joined hasn't been a member for long enough", c)
		case c.typeID == 201 && len(c.selected()) == 0:
			block(true, fmt.Sprintf("%s has no roles picked", c.name()), c)
		case c.typeID == 203 && len(c.selected()) == 0 && ctx.channel == available:
			block(true, fmt.Sprintf("%s has no channels picked", c.name()), c)
		case c.typeID == 212 && len(c.selected()) == 0 && ctx.channel == available:
			block(true, fmt.Sprintf("%s has no categories picked", c.name()), c)
		}
	}

	for _, a := range conditions {
		for _, b := range conditions {
			for _, o := range oppositeConditions {
				if a.typeID == o.a && b.typeID == o.b && (o.need == "" || ctx.get(o.need) == available) {
					block(false, fmt.Sprintf("%s and %s can't both be true", a.name(), b.name()), a, b)
				}
			}

			impossibleAge := a.minutes() > 0 && b.minutes() > 0 && b.minutes() <= a.minutes()
			switch [2]int{a.typeID, b.typeID} {
			case [2]int{204, 205}:
				if impossibleAge {
					block(true, fmt.Sprintf("no account is both older than %d and newer than %d minutes", a.minutes(), b.minutes()), a, b)
				}
			case [2]int{206, 207}:
				if impossibleAge {
					block(true, fmt.Sprintf("nobody has been a member for both over %d and under %d minutes", a.minutes(), b.minutes()), a, b)
				}
			case [2]int{206, 205}:
				if impossibleAge {
					block(true, fmt.Sprintf("nobody can be a member for over %d minutes on an account newer than %d", a.minutes(), b.minutes()), a, b)
				}
			case [2]int{201, 200}:
				if everyRequiredRoleIgnored(a, b) {
					block(true, "the required roles are also ignored", a, b)
				}
			case [2]int{203, 202}:
				if ctx.channel == available && isNonEmptySubset(a.selected(), b.selected()) {
					block(true, "the channels it's active in are also ignored", a, b)
				}
			case [2]int{212, 211}:
				if ctx.channel == available && isNonEmptySubset(a.selected(), b.selected()) {
					block(true, "the categories it's active in are also ignored", a, b)
				}
			}
		}
	}
	return reasons
}

func isNonEmptySubset(set, of []int64) bool {
	return len(set) > 0 && !slices.ContainsFunc(set, func(v int64) bool { return !slices.Contains(of, v) })
}

func everyRequiredRoleIgnored(required, ignored checkedPart) bool {
	if s, ok := required.settings.(*MemberRolesConditionData); ok && s.RequireAllRoles {
		return slices.ContainsFunc(s.Roles, func(r int64) bool { return slices.Contains(ignored.selected(), r) })
	}
	return isNonEmptySubset(required.selected(), ignored.selected())
}

func findConflicts(rule checkedRule) []RuleConflict {
	conflicts := []RuleConflict{}
	add := func(kind RulePartType, part checkedPart, dependsOnSettings bool, text string) {
		conflicts = append(conflicts, RuleConflict{Kind: kind, Index: part.index, Text: text, dependsOnSettings: dependsOnSettings})
	}

	allConditions := slices.Concat(rule.conditions, rule.rulesetConditions)

	blocked := make([][]blockReason, len(rule.triggers))
	neverRuns := len(rule.triggers) > 0
	for i, trigger := range rule.triggers {
		blocked[i] = triggerBlockedBy(trigger, allConditions)
		neverRuns = neverRuns && len(blocked[i]) > 0
	}

	if neverRuns {
		seen := make(map[int]bool)
		for _, reason := range slices.Concat(blocked...) {
			indexes := []int{}
			for _, part := range reason.parts {
				if !part.shared {
					indexes = append(indexes, part.index)
				}
			}
			if len(indexes) == 0 {
				indexes = []int{-1}
			}
			for _, index := range indexes {
				if seen[index] {
					continue
				}
				seen[index] = true
				conflicts = append(conflicts, RuleConflict{
					Kind:              RulePartCondition,
					Index:             index,
					NeverRuns:         true,
					Text:              "This rule never runs, because " + reason.text + ".",
					dependsOnSettings: reason.dependsOnSettings,
				})
			}
		}
	} else {
		for i, trigger := range rule.triggers {
			if len(blocked[i]) > 0 {
				add(RulePartTrigger, trigger, blocked[i][0].dependsOnSettings, "This trigger never gets through, because "+blocked[i][0].text+".")
			}
		}
	}

	addMissingContext(rule, add)
	addEffectClashes(rule, allConditions, add)
	for _, kind := range []RulePartType{RulePartTrigger, RulePartCondition, RulePartEffect} {
		addDroppedDuplicates(kind, *rule.parts(kind), add)
	}
	return conflicts
}

type addConflictFunc func(kind RulePartType, part checkedPart, dependsOnSettings bool, text string)

func addMissingContext(rule checkedRule, add addConflictFunc) {
	for _, kind := range []RulePartType{RulePartCondition, RulePartEffect} {
		for _, part := range *rule.parts(kind) {
			need := part.needs()
			if need == "" {
				continue
			}

			var missing []string
			lacking := 0
			for _, trigger := range rule.triggers {
				if contextOfTrigger(trigger.typeID).get(need) != unavailable {
					continue
				}
				lacking++
				if !slices.Contains(missing, trigger.name()) {
					missing = append(missing, trigger.name())
				}
			}
			if lacking == 0 {
				continue
			}

			fix := ""
			if part.typeID == 313 || part.typeID == 315 {
				fix = " Pick a channel to fix this."
			}
			names := strings.Join(missing, " and ")
			if lacking == len(rule.triggers) {
				verb := "doesn't"
				if len(missing) > 1 {
					verb = "don't"
				}
				add(kind, part, false, fmt.Sprintf("Does nothing here, because %s %s come with a %s.%s", names, verb, need, fix))
			} else if kind == RulePartEffect {
				add(kind, part, false, fmt.Sprintf("Skipped when %s runs this rule, because there's no %s.%s", names, need, fix))
			}
		}
	}
}

func addEffectClashes(rule checkedRule, conditions []checkedPart, add addConflictFunc) {
	find := func(parts []checkedPart, typeID int) *checkedPart {
		for i := range parts {
			if parts[i].typeID == typeID {
				return &parts[i]
			}
		}
		return nil
	}

	ban := find(rule.effects, 303)
	kick := find(rule.effects, 302)
	removal := ban
	if removal == nil {
		removal = kick
	}
	hasMute := find(rule.effects, 304) != nil
	onlyBots := find(conditions, 210) != nil

	for _, effect := range rule.effects {
		switch effect.typeID {
		case 302:
			if ban != nil {
				add(RulePartEffect, effect, false, "Not needed, because banning already removes the member.")
			}
		case 304, 306, 309, 312, 314:
			if removal != nil {
				add(RulePartEffect, effect, false, fmt.Sprintf("May not happen, because %s removes the member and effects run at the same time.", removal.name()))
			}
		case 313, 315:
			if onlyBots {
				add(RulePartEffect, effect, false, "Does nothing here, because it is never sent for bots.")
			}
		case 301:
			added, _ := effect.settings.(*AddViolationEffectData)
			for _, trigger := range rule.triggers {
				listened, ok := trigger.settings.(*ViolationsTriggerData)
				if ok && added != nil && added.Name != "" && added.Name == listened.Name {
					add(RulePartEffect, effect, true, "This adds to the violations that trigger this rule, so it can set itself off again.")
					break
				}
			}
		}

		if effect.typeID == 314 && hasMute {
			add(RulePartEffect, effect, false, "Mute and timeout both stop the member talking, so you may only need one.")
		}
		if effect.typeID == 312 && effect.role() != 0 {
			for _, other := range rule.effects {
				if other.typeID == 309 && other.role() == effect.role() {
					add(RulePartEffect, effect, true, "This role is both given and removed, and effects run at the same time, so either could win.")
					break
				}
			}
		}
	}
}

func addDroppedDuplicates(kind RulePartType, parts []checkedPart, add addConflictFunc) {
	first := make(map[int]checkedPart)
	for _, part := range parts {
		mergeable, ok := RulePartMap[part.typeID].(MergeableRulePart)
		if !ok || part.settings == nil {
			continue
		}
		kept, ok := first[part.typeID]
		if !ok {
			first[part.typeID] = part
			continue
		}
		if !reflect.DeepEqual(kept.settings, part.settings) && mergeable.MergeDuplicates([]any{kept.settings, part.settings}) == kept.settings {
			add(kind, part, true, fmt.Sprintf("Only the first %s is kept when you save.", part.name()))
		}
	}
}

// pickerHints returns what would go wrong with each type of the given kind if it was added,
// or put in place of the part at replaceIndex when that is not -1.
func pickerHints(rule checkedRule, kind RulePartType, replaceIndex int) map[int]string {
	hints := make(map[int]string)
	current := *rule.parts(kind)
	for _, pair := range RulePartList {
		if pair.Part.Kind() != kind {
			continue
		}

		candidate := checkedPart{typeID: pair.ID, settings: defaultSettings(pair.Part), index: len(current)}
		parts := slices.Clone(current)
		if replaceIndex >= 0 && replaceIndex < len(parts) {
			candidate.index = replaceIndex
			parts[replaceIndex] = candidate
		} else {
			parts = append(parts, candidate)
		}

		if kind == RulePartTrigger {
			for _, reason := range triggerBlockedBy(candidate, slices.Concat(rule.conditions, rule.rulesetConditions)) {
				if !reason.dependsOnSettings {
					hints[pair.ID] = "Never gets through, because " + reason.text + "."
					break
				}
			}
			continue
		}

		changed := rule
		*changed.parts(kind) = parts
		for _, conflict := range findConflicts(changed) {
			if conflict.Kind == kind && conflict.Index == candidate.index && !conflict.dependsOnSettings {
				hints[pair.ID] = conflict.Text
				break
			}
		}
	}
	return hints
}

func defaultSettings(part RulePart) any {
	settings := part.DataType()
	if settings == nil {
		return nil
	}
	values := make(map[string][]string)
	for _, option := range part.UserSettings() {
		if option.Default != nil {
			values[option.Key] = []string{fmt.Sprint(option.Default)}
		}
	}
	decodeFormSettings(settings, values)
	return settings
}

func decodeFormSettings(dst any, values map[string][]string) {
	dec := schema.NewDecoder()
	dec.IgnoreUnknownKeys(true)
	// a half filled in form is still worth checking
	_ = dec.Decode(dst, values)
}

func checkedPartsFromForm(form url.Values, prefix string) []checkedPart {
	var parts []checkedPart
	for i := range MaxRuleParts {
		rowPrefix := prefix + "." + strconv.Itoa(i) + "."
		if !form.Has(rowPrefix + "Type") {
			break
		}

		typeID, _ := strconv.Atoi(form.Get(rowPrefix + "Type"))
		part := checkedPart{typeID: typeID, index: i}
		if rulePart, ok := RulePartMap[typeID]; ok {
			if settings := rulePart.DataType(); settings != nil {
				values := make(map[string][]string)
				for key, value := range form {
					if name, ok := strings.CutPrefix(key, rowPrefix+"Data."); ok {
						values[name] = value
					}
				}
				decodeFormSettings(settings, values)
				part.settings = settings
			}
		}
		parts = append(parts, part)
	}
	return parts
}

func checkedPartFromJSON(typeID, index int, raw []byte) checkedPart {
	part := checkedPart{typeID: typeID, index: index}
	if rulePart, ok := RulePartMap[typeID]; ok {
		if settings := rulePart.DataType(); settings != nil {
			_ = json.Unmarshal(raw, settings)
			part.settings = settings
		}
	}
	return part
}

func checkedRulesetConditions(ruleset *models.AutomodRuleset) []checkedPart {
	var parts []checkedPart
	for i, c := range ruleset.R.RulesetAutomodRulesetConditions {
		part := checkedPartFromJSON(c.TypeID, i, c.Settings)
		part.shared = true
		parts = append(parts, part)
	}
	return parts
}

func savedRuleConflicts(ruleset *models.AutomodRuleset, rule *models.AutomodRule) []RuleConflict {
	checked := checkedRule{rulesetConditions: checkedRulesetConditions(ruleset)}
	for _, datum := range rule.R.RuleAutomodRuleData {
		parts := checked.parts(RulePartType(datum.Kind))
		*parts = append(*parts, checkedPartFromJSON(datum.TypeID, len(*parts), datum.Settings))
	}
	return findConflicts(checked)
}
