package discordgo

import (
	"encoding/json"
	"testing"
)

func TestNewComponentsDecode(t *testing.T) {
	raw := `{"flags":32768,"components":[
		{"type":24,"items":[
			{"label":"New Content","expanded":true,"components":[{"type":10,"content":"heroes"}]},
			{"label":"Fixes","components":[{"type":1,"components":[{"type":25,"groups":[{"components":[{"type":26,"custom_id":"edit","label":"Edit"}]}]}]}]}
		]},
		{"type":9,"components":[{"type":10,"content":"text"}],"accessory":{"type":25,"groups":[
			{"label":"Additional Actions","components":[
				{"type":26,"custom_id":"ban","label":"Ban","style":2},
				{"type":26,"label":"History","style":3,"url":"https://example.com"}
			]}
		]}},
		{"type":9,"components":[{"type":10,"content":"text"}],"accessory":{"type":11,"size":4,"media":{"url":"https://example.com/a.png"}}}
	]}`

	var msg Message
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}

	collapsible, ok := msg.Components[0].(*Collapsible)
	if !ok || len(collapsible.Items) != 2 || !collapsible.Items[0].Expanded {
		t.Fatalf("unexpected collapsible %#v", msg.Components[0])
	}
	row := collapsible.Items[1].Components[0].(*ActionsRow)
	if menu, ok := row.Components[0].(*OverflowMenu); !ok || menu.Groups[0].Components[0].CustomID != "edit" {
		t.Errorf("unexpected overflow menu in collapsible %#v", row.Components[0])
	}

	menu, ok := msg.Components[1].(*Section).Accessory.(*OverflowMenu)
	if !ok {
		t.Fatalf("unexpected accessory %#v", msg.Components[1].(*Section).Accessory)
	}
	items := menu.Groups[0].Components
	if menu.Groups[0].Label != "Additional Actions" || items[0].Style != MenuActionItemStyleDanger || items[1].URL != "https://example.com" {
		t.Errorf("unexpected overflow menu %+v", menu)
	}

	if size := msg.Components[2].(*Section).Accessory.(*Thumbnail).Size; size != ThumbnailSizeSmall {
		t.Errorf("expected thumbnail size %d, got %d", ThumbnailSizeSmall, size)
	}

	if contents := GetTextDisplayContent(collapsible); len(contents) != 1 || contents[0] != "heroes" {
		t.Errorf("unexpected collapsible text %v", contents)
	}

	encoded, err := json.Marshal(msg.Components)
	if err != nil {
		t.Fatal(err)
	}
	var again Message
	if err := json.Unmarshal([]byte(`{"components":`+string(encoded)+`}`), &again); err != nil {
		t.Fatal(err)
	}
	reencoded, _ := json.Marshal(again.Components)
	if string(reencoded) != string(encoded) {
		t.Errorf("components changed on round trip\nfirst:  %s\nsecond: %s", encoded, reencoded)
	}
}

func TestColorPickerModalSubmit(t *testing.T) {
	raw := `{"custom_id":"team_setup","components":[
		{"type":18,"id":1,"component":{"type":28,"id":2,"custom_id":"accent_color","value":5763719}},
		{"type":18,"id":3,"component":{"type":28,"id":4,"custom_id":"banner_color","value":null}}
	]}`

	var data ModalSubmitInteractionData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}

	accent := data.Components[0].(*Label).Component.(*ColorPicker)
	if accent.Value == nil || *accent.Value != 5763719 {
		t.Errorf("unexpected accent value %v", accent.Value)
	}
	if banner := data.Components[1].(*Label).Component.(*ColorPicker); banner.Value != nil {
		t.Errorf("expected nil banner value, got %d", *banner.Value)
	}
}
