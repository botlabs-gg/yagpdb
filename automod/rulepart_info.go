package automod

// rulePartGroup is a heading in the editor's picker with the types listed under it.
type rulePartGroup struct {
	Kind  RulePartType
	Name  string
	Types []int
}

var rulePartGroups = []rulePartGroup{
	{RulePartTrigger, "Message content", []int{15, 16, 5, 6, 1, 34, 35, 31, 32}},
	{RulePartTrigger, "Links and invites", []int{9, 3, 7, 8}},
	{RulePartTrigger, "Scams and harmful content", []int{33, 10, 39, 38}},
	{RulePartTrigger, "Spam and mentions", []int{11, 12, 17, 2, 13, 14, 36, 37, 22, 23}},
	{RulePartTrigger, "Members and names", []int{30, 18, 19, 21, 20, 26, 27, 25, 24, 29}},
	{RulePartTrigger, "Violations", []int{4}},
	{RulePartCondition, "Who", []int{200, 201, 209, 210, 205, 204, 207, 206}},
	{RulePartCondition, "Where", []int{202, 203, 211, 212, 216, 215}},
	{RulePartCondition, "Which messages", []int{213, 214, 217, 218, 220, 219}},
	{RulePartEffect, "Messages", []int{300, 308}},
	{RulePartEffect, "Punishments", []int{305, 314, 304, 302, 303}},
	{RulePartEffect, "Roles and nickname", []int{309, 312, 306}},
	{RulePartEffect, "Tell someone", []int{315, 313}},
	{RulePartEffect, "Violations", []int{301, 307}},
	{RulePartEffect, "Channel", []int{311}},
}

// rulePartSummaries describes each type in the one-line rule summary. {Key} is replaced with that setting,
// and a part in square brackets is left out when its setting is empty.
var rulePartSummaries = map[int]string{
	1:   "message is {Percentage}% capitals",
	2:   "message has {Treshold}+ mentions",
	3:   "message has a link",
	4:   `{Treshold} "{Name}" violations in {Interval} minutes`,
	5:   "message has a word from {ListID}",
	6:   "message has a word not in {ListID}",
	7:   "message links to a site in {ListID}",
	8:   "message links to a site not in {ListID}",
	9:   "message has a server invite",
	10:  "message has a link Google flagged",
	11:  "member sends {Treshold} messages in {Interval}s",
	12:  "channel gets {Treshold} messages in {Interval}s",
	13:  "member sends {Treshold} mentions in {Interval}s",
	14:  "channel gets {Treshold} mentions in {Interval}s",
	15:  "message matches {Regex}",
	16:  "message doesn't match {Regex}",
	17:  "{Treshold} identical messages in a row",
	18:  "nickname matches {Regex}",
	19:  "nickname doesn't match {Regex}",
	20:  "nickname has a word not in {ListID}",
	21:  "nickname has a word from {ListID}",
	22:  "member sends {Treshold} attachments in {Interval}s",
	23:  "channel gets {Treshold} attachments in {Interval}s",
	24:  "someone joins with a name word not in {ListID}",
	25:  "someone joins with a name word from {ListID}",
	26:  "someone joins with a name matching {Regex}",
	27:  "someone joins with a name not matching {Regex}",
	29:  "someone joins with an invite in their name",
	30:  "someone joins",
	31:  "message has no attachment",
	32:  "message has an attachment",
	33:  "message has a known scam link",
	34:  "message is longer than {Length} characters",
	35:  "message is shorter than {Length} characters",
	36:  "member sends {Treshold} links in {Interval}s",
	37:  "channel gets {Treshold} links in {Interval}s",
	38:  "Discord's automod catches a message",
	39:  "message has media Discord flagged",
	200: "member doesn't have {Roles}",
	201: "member has {Roles}",
	202: "not in {Channels}",
	203: "in {Channels}",
	204: "account is older than {Treshold} minutes",
	205: "account is newer than {Treshold} minutes",
	206: "member for over {Treshold} minutes",
	207: "member for under {Treshold} minutes",
	209: "not a bot",
	210: "is a bot",
	211: "not in category {Categories}",
	212: "in category {Categories}",
	213: "message is new",
	214: "message was edited",
	215: "in a thread",
	216: "not in a thread",
	217: "message has an attachment",
	218: "message has no attachment",
	219: "message is a forward",
	220: "message is not a forward",
	300: "delete message",
	301: `add violation "{Name}"`,
	302: "kick",
	303: "ban[ for {Duration} minutes]",
	304: "mute[ for {Duration} minutes]",
	305: "warn",
	306: "set nickname[ to {NewName}]",
	307: `reset "{Name}" violations`,
	308: "delete their last {NumMessages} messages",
	309: "give {Role}[ for {Duration} seconds]",
	311: "set slowmode to {Ratelimit}s[ for {Duration} seconds]",
	312: "remove {Role}[ for {Duration} seconds]",
	313: "send a message[ in {LogChannel}]",
	314: "time out for {Duration} minutes",
	315: "alert[ {LogChannel}]",
}

type editorPart struct {
	Name        string
	Description string
	Kind        RulePartType
	Summary     string
	Options     []*SettingDef
}

func editorParts() map[int]editorPart {
	parts := make(map[int]editorPart, len(RulePartMap))
	for id, part := range RulePartMap {
		parts[id] = editorPart{
			Name:        part.Name(),
			Description: part.Description(),
			Kind:        part.Kind(),
			Summary:     rulePartSummaries[id],
			Options:     part.UserSettings(),
		}
	}
	return parts
}
