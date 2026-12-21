package messagecreator

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

const newComponentsPayload = `{"components":[
	{"type":24,"items":[
		{"label":"Rules","expanded":true,"components":[{"type":10,"content":"Be nice"}]},
		{"label":"Roles","components":[{"type":1,"components":[
			{"type":2,"style":1,"label":"Pick","custom_id":"templates-pick"},
			{"type":25,"groups":[{"components":[{"type":26,"label":"More","custom_id":""}]}]}
		]}]}
	]},
	{"type":9,"components":[{"type":10,"content":"Actions"}],"accessory":{"type":25,"groups":[
		{"label":"Mod","components":[
			{"type":26,"label":"Kick","style":2,"custom_id":"templates-kick"},
			{"type":26,"label":"Docs","style":3,"url":"https://example.com","custom_id":"stray"}
		]}
	]}},
	{"type":9,"components":[{"type":10,"content":"Pic"}],"accessory":{"type":11,"size":4,"media":{"url":"https://example.com/a.png"}}}
]}`

func TestParsePayloadNewComponents(t *testing.T) {
	msg, err := parsePayload(ModeComponentsV2, []byte(newComponentsPayload))
	if err != nil {
		t.Fatal(err)
	}

	encoded, _ := json.Marshal(msg.Components)
	got := string(encoded)
	for _, want := range []string{`"type":24`, `"type":25`, `"custom_id":"templates-kick"`, `"size":4`, `"url":"https://example.com"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %s in %s", want, got)
		}
	}
	if strings.Contains(got, "stray") {
		t.Errorf("link item kept its custom id: %s", got)
	}

	more := msg.Components[0].(*discordgo.Collapsible).Items[1].Components[0].(*discordgo.ActionsRow).Components[1].(*discordgo.OverflowMenu)
	if id := more.Groups[0].Components[0].CustomID; !strings.HasPrefix(id, "templates-") {
		t.Errorf("expected an auto generated custom id, got %q", id)
	}

	// collapsible + text + row + button + menu + item = 6, section + text + menu + 2 items = 5, section + text + thumbnail = 3
	if n := countComponents(msg.Components); n != 14 {
		t.Errorf("expected 14 components, got %d", n)
	}
}

func TestParsePayloadRejectsInvalidNewComponents(t *testing.T) {
	nineItems := strings.Repeat(`{"type":26,"label":"x"},`, 8) + `{"type":26,"label":"x"}`
	cases := map[string]struct {
		mode    string
		payload string
	}{
		"overflow in normal message":     {ModeNormal, `{"components":[{"type":1,"components":[{"type":25,"groups":[{"components":[{"type":26,"label":"x"}]}]}]}]}`},
		"collapsible in normal message":  {ModeNormal, `{"content":"x","components":[{"type":24,"items":[{"label":"x","components":[{"type":10,"content":"x"}]}]}]}`},
		"too many overflow items":        {ModeComponentsV2, `{"components":[{"type":1,"components":[{"type":25,"groups":[{"components":[` + nineItems + `]}]}]}]}`},
		"link item without url":          {ModeComponentsV2, `{"components":[{"type":1,"components":[{"type":25,"groups":[{"components":[{"type":26,"label":"x","style":3}]}]}]}]}`},
		"empty overflow group":           {ModeComponentsV2, `{"components":[{"type":1,"components":[{"type":25,"groups":[{"components":[]}]}]}]}`},
		"select sharing a row":           {ModeComponentsV2, `{"components":[{"type":1,"components":[{"type":25,"groups":[{"components":[{"type":26,"label":"x"}]}]},{"type":3,"options":[{"label":"a","value":"a"}]}]}]}`},
		"collapsible item without label": {ModeComponentsV2, `{"components":[{"type":24,"items":[{"components":[{"type":10,"content":"x"}]}]}]}`},
		"container in collapsible":       {ModeComponentsV2, `{"components":[{"type":24,"items":[{"label":"x","components":[{"type":17,"components":[{"type":10,"content":"x"}]}]}]}]}`},
		"empty collapsible item":         {ModeComponentsV2, `{"components":[{"type":24,"items":[{"label":"x","components":[]}]}]}`},
		"invalid thumbnail size":         {ModeComponentsV2, `{"components":[{"type":9,"components":[{"type":10,"content":"x"}],"accessory":{"type":11,"size":9,"media":{"url":"https://example.com/a.png"}}}]}`},
	}

	for name, c := range cases {
		if _, err := parsePayload(c.mode, []byte(c.payload)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
