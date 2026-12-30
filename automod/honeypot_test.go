package automod

import (
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/karlseguin/ccache"
)

func TestHoneypotOnlyCatchesItsChannel(t *testing.T) {
	previousCache := RegexCache
	RegexCache = ccache.New(ccache.Configure())
	defer func() { RegexCache = previousCache }()

	template, _ := findRuleTemplate("honeypot")

	regex := template.parts[0].settings.(BaseRegexTriggerData)
	trigger := RulePartMap[template.parts[0].typeID].(MessageTrigger)
	for _, content := range []string{"", "hello", "two\nlines"} {
		matched, err := trigger.CheckMessage(&TriggerContext{Data: &regex}, nil, &discordgo.Message{Content: content})
		if err != nil || !matched {
			t.Errorf("message %q was not caught: %v", content, err)
		}
	}

	condition := RulePartMap[template.parts[1].typeID].(Condition)
	event := &TriggeredRuleData{CS: &dstate.ChannelState{ID: 1}}
	for _, c := range []struct {
		channels []int64
		want     bool
	}{{nil, false}, {[]int64{2}, false}, {[]int64{1}, true}} {
		if met, err := condition.IsMet(event, &ChannelsConditionData{Channels: c.channels}); err != nil || met != c.want {
			t.Errorf("channels %v: got %v, %v, want %v", c.channels, met, err, c.want)
		}
	}
}
