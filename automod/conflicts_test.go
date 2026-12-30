package automod

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/automod/models"
)

func testParts(shared bool, parts ...starterRulePart) []checkedPart {
	var result []checkedPart
	for i, p := range parts {
		settings := p.settings
		if settings == nil {
			settings = defaultSettings(RulePartMap[p.typeID])
		}
		result = append(result, checkedPart{typeID: p.typeID, settings: settings, index: i, shared: shared})
	}
	return result
}

func testRule(parts ...starterRulePart) checkedRule {
	var byKind [3][]starterRulePart
	for _, p := range parts {
		kind := RulePartMap[p.typeID].Kind()
		byKind[kind] = append(byKind[kind], p)
	}
	return checkedRule{triggers: testParts(false, byKind[0]...), conditions: testParts(false, byKind[1]...), effects: testParts(false, byKind[2]...)}
}

func TestFindConflicts(t *testing.T) {
	roles := func(all bool, ids ...int64) *MemberRolesConditionData {
		return &MemberRolesConditionData{Roles: ids, RequireAllRoles: all}
	}
	p := func(typeID int, settings ...any) starterRulePart {
		if len(settings) > 0 {
			return starterRulePart{typeID, settings[0]}
		}
		return starterRulePart{typeID, nil}
	}

	cases := []struct {
		name  string
		rule  checkedRule
		never bool
		want  string
	}{
		{"new and edited", testRule(p(9), p(213), p(214), p(300)), true, "can't both be true"},
		{"new and edited without a message", testRule(p(30), p(213), p(214), p(302)), false, "Does nothing here"},
		{"new and edited, one trigger gets through", testRule(p(9), p(30), p(213), p(214), p(302)), false, "never gets through"},
		{"forward on join", testRule(p(30), p(219), p(302)), true, "needs a message"},
		{"join and member age", testRule(p(30), p(206, &MemberAgeConditionData{Treshold: 5}), p(302)), true, "just joined"},
		{"attachment trigger without attachment", testRule(p(32), p(218), p(300)), true, "rules them out"},
		{"impossible account age", testRule(p(9), p(204, &AccountAgeConditionData{Treshold: 10}), p(205, &AccountAgeConditionData{Treshold: 5}), p(300)), true, "no account"},
		{"possible account age", testRule(p(9), p(204, &AccountAgeConditionData{Treshold: 5}), p(205, &AccountAgeConditionData{Treshold: 10}), p(300)), false, ""},
		{"any role still possible", testRule(p(9), p(201, roles(false, 1, 2)), p(200, roles(false, 1)), p(300)), false, ""},
		{"all roles impossible", testRule(p(9), p(201, roles(true, 1, 2)), p(200, roles(false, 1)), p(300)), true, "also ignored"},
		{"no roles picked", testRule(p(9), p(201, roles(false)), p(300)), true, "no roles picked"},
		{"delete on join", testRule(p(30), p(300)), false, "Does nothing here"},
		{"delete on join or invite", testRule(p(30), p(9), p(300)), false, "Skipped when"},
		{"alert on join without channel", testRule(p(30), p(315)), false, "Pick a channel"},
		{"alert on join with channel", testRule(p(30), p(315, &SendModeratorAlertMessageData{LogChannel: 1})), false, ""},
		{"kick and ban", testRule(p(9), p(302), p(303)), false, "Not needed"},
		{"ban and timeout", testRule(p(9), p(303), p(314)), false, "May not happen"},
		{"give and remove role", testRule(p(9), p(309, &GiveRoleEffectData{Role: 1}), p(312, &RemoveRoleEffectData{Role: 1})), false, "either could win"},
		{"violation loop", testRule(p(4, &ViolationsTriggerData{Name: "a"}), p(301, &AddViolationEffectData{Name: "a"})), false, "set itself off"},
		{"violation trigger has unknown context", testRule(p(4), p(300), p(311)), false, ""},
		{"duplicate warn", testRule(p(9), p(305, &WarnUserEffectData{CustomReason: "a"}), p(305, &WarnUserEffectData{CustomReason: "b"})), false, "Only the first"},
		{"merged roles are not dropped", testRule(p(9), p(200, roles(false, 1)), p(200, roles(false, 2)), p(300)), false, ""},
	}
	for _, c := range cases {
		conflicts := findConflicts(c.rule)
		never, found := false, c.want == ""
		for _, conflict := range conflicts {
			never = never || conflict.NeverRuns
			found = found || strings.Contains(conflict.Text, c.want)
		}
		if never != c.never || !found || (c.want == "" && len(conflicts) > 0) {
			t.Errorf("%s: got %+v", c.name, conflicts)
		}
	}
}

func TestConflictWithRulesetCondition(t *testing.T) {
	rule := testRule(starterRulePart{9, nil}, starterRulePart{210, nil}, starterRulePart{300, nil})
	rule.rulesetConditions = testParts(true, starterRulePart{209, nil})
	conflicts := findConflicts(rule)
	if len(conflicts) != 1 || !conflicts[0].NeverRuns || conflicts[0].Index != 0 || !strings.Contains(conflicts[0].Text, `"Ignore bots" is set for the whole ruleset`) {
		t.Errorf("got %+v", conflicts)
	}

	rule.conditions = nil
	rule.rulesetConditions = testParts(true, starterRulePart{209, nil}, starterRulePart{210, nil})
	if conflicts := findConflicts(rule); len(conflicts) != 1 || conflicts[0].Index != -1 {
		t.Errorf("got %+v", conflicts)
	}
}

func TestPickerHints(t *testing.T) {
	rule := testRule(starterRulePart{30, nil}, starterRulePart{213, nil})
	conditions := pickerHints(rule, RulePartCondition, -1)
	if conditions[219] == "" || conditions[200] != "" || conditions[201] != "" {
		t.Errorf("unexpected condition hints: %v", conditions)
	}
	if effects := pickerHints(rule, RulePartEffect, -1); effects[300] == "" || effects[302] != "" {
		t.Errorf("unexpected effect hints: %v", effects)
	}

	rule = testRule(starterRulePart{9, nil}, starterRulePart{213, nil})
	if added, replaced := pickerHints(rule, RulePartCondition, -1), pickerHints(rule, RulePartCondition, 0); added[214] == "" || replaced[214] != "" {
		t.Errorf("replacing the condition should not conflict with itself: %q, %q", added[214], replaced[214])
	}
	if len(rule.conditions) != 1 || rule.conditions[0].typeID != 213 {
		t.Error("hints changed the rule")
	}
}

func TestCheckedPartsFromFormKeepsPositions(t *testing.T) {
	form := url.Values{
		"Triggers.0.Type": {"0"}, "Triggers.1.Type": {"2"}, "Triggers.1.Data.Treshold": {"7"},
		"Triggers.2.Type": {"9"}, "Triggers.4.Type": {"9"},
	}
	parts := checkedPartsFromForm(form, "Triggers")
	if len(parts) != 3 || parts[2].index != 2 || parts[1].settings.(*MentionsTriggerData).Treshold != 7 {
		t.Errorf("got %+v", parts)
	}
	findConflicts(checkedRule{triggers: parts})
}

func TestRuleTemplatesHaveNoConflicts(t *testing.T) {
	seen := make(map[string]bool)
	for _, group := range ruleTemplates() {
		for _, info := range group {
			if seen[info.Key] || info.Key == "" || info.Description == "" || len(info.Name) > 50 {
				t.Errorf("bad template %+v", info)
			}
			seen[info.Key] = true

			template, _ := findRuleTemplate(info.Key)
			data, err := template.prepared(5, false).models(1)
			if err != nil {
				t.Fatal(err)
			}
			rule := &models.AutomodRule{}
			rule.R = rule.R.NewStruct()
			rule.R.RuleAutomodRuleData = data
			ruleset := &models.AutomodRuleset{}
			ruleset.R = ruleset.R.NewStruct()
			conflicts := savedRuleConflicts(ruleset, rule)
			if info.Key == "honeypot" {
				if len(conflicts) != 1 || !conflicts[0].NeverRuns || !strings.Contains(conflicts[0].Text, "no channels picked") {
					t.Errorf("honeypot must not run until a channel is picked, got %+v", conflicts)
				}
				continue
			}
			if len(conflicts) > 0 {
				t.Errorf("%s: %+v", info.Key, conflicts)
			}
		}
	}
	if original, _ := findRuleTemplate("new_accounts"); original.parts[2].settings.(SendModeratorAlertMessageData).LogChannel != 0 {
		t.Error("preparing a template changed the original")
	}
}

func TestEveryRulePartIsDescribedAndGrouped(t *testing.T) {
	grouped := make(map[int]int)
	for _, group := range rulePartGroups {
		for _, id := range group.Types {
			grouped[id]++
			if part, ok := RulePartMap[id]; !ok || part.Kind() != group.Kind {
				t.Errorf("%d is in the wrong group %q", id, group.Name)
			}
		}
	}

	setting := regexp.MustCompile(`\{(\w+)\}`)
	for id, part := range RulePartMap {
		if grouped[id] != 1 {
			t.Errorf("%d (%s) is in %d picker groups, want 1", id, part.Name(), grouped[id])
		}
		if rulePartSummaries[id] == "" {
			t.Errorf("%d (%s) has no summary", id, part.Name())
		}
		keys := make(map[string]bool)
		for _, option := range part.UserSettings() {
			keys[option.Key] = true
		}
		for _, match := range setting.FindAllStringSubmatch(rulePartSummaries[id], -1) {
			if !keys[match[1]] {
				t.Errorf("%d (%s) summary uses unknown setting %s", id, part.Name(), match[1])
			}
		}
	}
}

func TestForwardConditionsWithoutMessage(t *testing.T) {
	for _, forward := range []bool{true, false} {
		if met, err := (&MessageForwardCondition{forward}).IsMet(&TriggeredRuleData{}, nil); err != nil || met == forward {
			t.Errorf("Forward %v: got %v, %v", forward, met, err)
		}
	}
}

func TestMergingKeepsSettings(t *testing.T) {
	merged := (&WarnUserEffect{}).MergeDuplicates([]any{&WarnUserEffectData{CustomReason: "a"}, &WarnUserEffectData{CustomReason: "b"}})
	if data, ok := merged.(*WarnUserEffectData); !ok || data.CustomReason != "a" {
		t.Errorf("lost the warning reason: %v", merged)
	}

	roles := (&MemberRolesCondition{}).MergeDuplicates([]any{&MemberRolesConditionData{Roles: []int64{1}}, &MemberRolesConditionData{Roles: []int64{2}, RequireAllRoles: true}})
	if data := roles.(*MemberRolesConditionData); !data.RequireAllRoles || len(data.Roles) != 2 {
		t.Errorf("got %+v", data)
	}
}

func TestDisabledRulesAreSkipped(t *testing.T) {
	ruleset := &models.AutomodRuleset{}
	ruleset.R = ruleset.R.NewStruct()
	for i, enabled := range []bool{false, true} {
		rule := &models.AutomodRule{ID: int64(i), Enabled: enabled}
		rule.R = rule.R.NewStruct()
		ruleset.R.RulesetAutomodRules = append(ruleset.R.RulesetAutomodRules, rule)
	}
	parsed, err := ParseRuleset(ruleset)
	if err != nil || len(parsed.Rules) != 1 || parsed.Rules[0].Model.ID != 1 {
		t.Errorf("got %+v, %v", parsed.Rules, err)
	}
}
