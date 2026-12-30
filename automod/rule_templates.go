package automod

import "slices"

// RuleTemplate is a ready-made rule that can be picked when adding a rule.
type RuleTemplate struct {
	Key         string
	Name        string
	Description string
}

const templateViolationName = "automod"

// advancedRuleTemplates only has rules that the basic automoderator can't do.
var advancedRuleTemplates = []starterRule{
	{
		key:         "new_member_links",
		name:        "No links from new members",
		description: "Deletes links from anyone who joined less than a day ago",
		parts: []starterRulePart{
			{3, IncludeExtraTextTriggerData{}},
			{207, MemberAgeConditionData{Treshold: 1440}},
			{300, nil},
			{301, AddViolationEffectData{Name: templateViolationName}},
		},
	},
	{
		key:         "honeypot",
		name:        "Honeypot channel",
		description: "Bans anyone who posts in a trap channel, staff included, and deletes their last day of messages. Does nothing until you pick the channel",
		parts: []starterRulePart{
			{15, BaseRegexTriggerData{Regex: ".*"}},
			{203, ChannelsConditionData{}},
			{213, nil},
			{303, BanUserEffectData{CustomReason: "Posted in the honeypot channel", MessageDeleteDays: 1}},
		},
	},
	{
		key:         "copy_paste",
		name:        "Stop copy-pasted spam",
		description: "Catches the same message sent 4 times in 30 seconds, even across channels",
		parts: []starterRulePart{
			{17, SpamTriggerData{Treshold: 4, TimeLimit: 30, CrossChannelMatch: true}},
			{300, nil},
			{314, TimeoutUserEffectData{Duration: 10, CustomReason: "Sending the same message repeatedly"}},
		},
	},
	{
		key:         "attachment_spam",
		name:        "Limit attachment spam",
		description: "Deletes files and images once someone sends 6 within 20 seconds",
		parts: []starterRulePart{
			{22, SlowmodeTriggerData{Treshold: 6, Interval: 20, SingleMessageAttachments: true}},
			{300, nil},
			{301, AddViolationEffectData{Name: templateViolationName}},
		},
	},
	{
		key:         "all_caps",
		name:        "No shouting",
		description: "Deletes messages of 15 characters or more that are at least 80% capitals",
		parts: []starterRulePart{
			{1, AllCapsTriggerData{MinLength: 15, Percentage: 80}},
			{300, nil},
			{301, AddViolationEffectData{Name: templateViolationName}},
		},
	},
	{
		key:         "busy_channel",
		name:        "Slow down busy channels",
		description: "Turns on 10 second slowmode for 5 minutes when a channel gets 30 messages in 10 seconds",
		parts: []starterRulePart{
			{12, SlowmodeTriggerData{Treshold: 30, Interval: 10}},
			{311, EnableChannelSlowmodeEffectData{Duration: 300, Ratelimit: 10}},
		},
	},
	{
		key:         "invite_names",
		name:        "Rename members with invites in their name",
		description: "Gives them a plain nickname when they join",
		parts: []starterRulePart{
			{29, nil},
			{306, SetNicknameEffectData{NewName: "New member"}},
		},
	},
	{
		key:         "new_accounts",
		name:        "Watch new accounts",
		description: "Alerts your moderators when an account less than a week old joins",
		parts: []starterRulePart{
			{30, nil},
			{205, AccountAgeConditionData{Treshold: 10080}},
			{315, SendModeratorAlertMessageData{}},
		},
	},
	{
		key:         "repeat_offenders",
		name:        "Time out repeat offenders",
		description: `Times members out for an hour after 3 "automod" violations in an hour, which other rules add with +Violation`,
		parts: []starterRulePart{
			{4, ViolationsTriggerData{Name: templateViolationName, Treshold: 3, Interval: 60, IgnoreIfLesser: true}},
			{314, TimeoutUserEffectData{Duration: 60, CustomReason: "Breaking the rules repeatedly"}},
		},
	},
}

func commonRuleTemplates() []starterRule {
	return StarterProtections{ServerInvites: true, MassMentions: true, Spam: true, PhishingLinks: true}.rules()
}

// ruleTemplates starts with the rules that only the advanced automoderator can do, followed by the common ones.
func ruleTemplates() [][]RuleTemplate {
	var groups [][]RuleTemplate
	for _, rules := range [][]starterRule{advancedRuleTemplates, commonRuleTemplates()} {
		var group []RuleTemplate
		for _, rule := range rules {
			group = append(group, RuleTemplate{Key: rule.key, Name: rule.name, Description: rule.description})
		}
		groups = append(groups, group)
	}
	return groups
}

func findRuleTemplate(key string) (starterRule, bool) {
	for _, rule := range slices.Concat(advancedRuleTemplates, commonRuleTemplates()) {
		if rule.key == key {
			return rule, true
		}
	}
	return starterRule{}, false
}

// prepared returns a copy that alerts in the given channel and ignores bots when it checks messages.
func (r starterRule) prepared(alertChannel int64, botsAlreadyIgnored bool) starterRule {
	checksMessages := false
	parts := make([]starterRulePart, 0, len(r.parts)+1)
	for _, part := range r.parts {
		if _, ok := RulePartMap[part.typeID].(MessageTrigger); ok {
			checksMessages = true
		}
		if alert, ok := part.settings.(SendModeratorAlertMessageData); ok && alert.LogChannel == 0 {
			alert.LogChannel = alertChannel
			part.settings = alert
		}
		parts = append(parts, part)
	}
	if checksMessages && !botsAlreadyIgnored {
		parts = append(parts, starterRulePart{209, nil})
	}
	r.parts = parts
	return r
}
