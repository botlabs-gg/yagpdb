package templates

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

func TestThumbnailSize(t *testing.T) {
	cases := []struct {
		size any
		want discordgo.ThumbnailSize
	}{
		{"small", discordgo.ThumbnailSizeSmall},
		{"Medium Responsive", discordgo.ThumbnailSizeMediumResponsive},
		{"large_responsive", discordgo.ThumbnailSizeLargeResponsive},
		{3, discordgo.ThumbnailSizeMedium},
		{"1", discordgo.ThumbnailSizeLarge},
	}
	for _, c := range cases {
		section, err := CreateSection(SDict{"text": "hi", "thumbnail": SDict{"media": "https://example.com/a.png", "size": c.size}})
		if err != nil {
			t.Fatalf("size %v: %v", c.size, err)
		}
		if got := section.Accessory.(*discordgo.Thumbnail).Size; got != c.want {
			t.Errorf("size %v: got %d, want %d", c.size, got, c.want)
		}
	}

	for _, invalid := range []any{"huge", 5, -1} {
		if _, err := CreateSection(SDict{"text": "hi", "thumbnail": SDict{"media": "https://example.com/a.png", "size": invalid}}); err == nil {
			t.Errorf("size %v: expected an error", invalid)
		}
	}

	encoded, _ := json.Marshal(discordgo.Thumbnail{Size: discordgo.ThumbnailSizeLarge})
	if !strings.Contains(string(encoded), `"size":1`) {
		t.Errorf("size missing from %s", encoded)
	}
}

func mustOverflowMenu(t *testing.T, values ...any) *discordgo.OverflowMenu {
	t.Helper()
	menu, err := CreateOverflowMenu(values...)
	if err != nil {
		t.Fatal(err)
	}
	return menu
}

func TestOverflowMenu(t *testing.T) {
	menu := mustOverflowMenu(t, "groups", Slice{
		SDict{"label": "Moderation", "items": Slice{
			SDict{"label": "Kick", "custom_id": "kick"},
			SDict{"label": "Ban", "custom_id": "ban", "style": "danger", "description": "Permanent"},
		}},
		SDict{"items": SDict{"label": "History", "style": "link", "link": "https://example.com", "custom_id": "ignored"}},
	})

	builder, err := CreateComponentBuilder(
		"text", "Choose an action",
		"interactive_components", Slice{mustButton(t, "Warn", "warn"), menu},
		"section", SDict{"text": "more", "overflow_menu": SDict{"items": Slice{SDict{"label": "Edit", "custom_id": "edit"}}}},
	)
	if err != nil {
		t.Fatal(err)
	}

	got := messageJSON(t, builder)
	for _, want := range []string{`"type":25`, `"type":26`, `"templates-kick"`, `"templates-ban"`, `"templates-edit"`, `"templates-warn"`, `"label":"Moderation"`, `"style":2`, `"style":3`, `"url":"https://example.com"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %s in %s", want, got)
		}
	}
	if strings.Contains(got, "ignored") {
		t.Errorf("link item kept its custom_id: %s", got)
	}

	msg, err := builder.ToComplexMessage()
	if err != nil {
		t.Fatal(err)
	}
	row := msg.Components[1].(*discordgo.ActionsRow)
	if len(row.Components) != 2 {
		t.Errorf("expected the button and overflow menu to share a row, got %d components", len(row.Components))
	}

	nineItems := Slice{}
	for range 9 {
		nineItems = append(nineItems, SDict{"label": "x", "custom_id": "x"})
	}
	invalid := []SDict{
		{"items": nineItems},
		{"items": Slice{}},
		{"items": SDict{"label": "No url", "style": "link"}},
		{"items": SDict{"label": "Url without link style", "url": "https://example.com"}},
		{"items": SDict{"custom_id": "nolabel"}},
		{"items": SDict{"label": "x"}, "groups": Slice{SDict{"items": SDict{"label": "y"}}}},
		{"label": "menus have no label"},
	}
	for _, values := range invalid {
		if _, err := CreateOverflowMenu(values); err == nil {
			t.Errorf("%v: expected an error", values)
		}
	}
}

func TestCollapsible(t *testing.T) {
	builder, err := CreateComponentBuilder(
		"container", SDict{"components": SDict{
			"collapsible": SDict{"items": Slice{
				SDict{"label": "New Content", "expanded": true, "components": SDict{"text": "Two new heroes"}},
				SDict{"label": "Fixes", "description": "bugs", "components": SDict{
					"text":    "Cows can't stack",
					"buttons": SDict{"label": "Details", "custom_id": "details"},
				}},
			}},
		}},
	)
	if err != nil {
		t.Fatal(err)
	}

	got := messageJSON(t, builder)
	for _, want := range []string{`"type":24`, `"label":"New Content"`, `"expanded":true`, `"description":"bugs"`, `"templates-details"`, "Cows can't stack"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %s in %s", want, got)
		}
	}

	nested := SDict{"items": SDict{"label": "outer", "components": SDict{
		"collapsible": SDict{"items": SDict{"label": "inner", "components": SDict{"text": "x"}}},
	}}}
	if _, err := CreateCollapsible(nil, nested); err == nil {
		t.Error("expected an error nesting a collapsible")
	}
	inContainer := SDict{"items": SDict{"label": "outer", "components": SDict{"container": SDict{"components": SDict{"text": "x"}}}}}
	if _, err := CreateCollapsible(nil, inContainer); err == nil {
		t.Error("expected an error putting a container in a collapsible")
	}
	for _, invalid := range []SDict{
		{"items": Slice{}},
		{"items": SDict{"components": SDict{"text": "x"}}},
		{"items": SDict{"label": "empty"}},
		{"items": SDict{"label": "x", "components": SDict{"text": "x"}, "color": 1}},
	} {
		if _, err := CreateCollapsible(nil, invalid); err == nil {
			t.Errorf("%v: expected an error", invalid)
		}
	}
}

func newDec2026Builder(t *testing.T) *ComponentBuilder {
	t.Helper()
	builder, err := CreateComponentBuilder(
		"interactive_components", Slice{mustOverflowMenu(t, "items", Slice{
			SDict{"label": "Kick", "custom_id": "kick"},
			SDict{"label": "Ban", "custom_id": "ban"},
		})},
		"collapsible", SDict{"items": Slice{
			SDict{"label": "One", "components": SDict{"text": "one", "buttons": SDict{"label": "A", "custom_id": "a"}}},
			SDict{"label": "Two", "components": SDict{"text": "two"}},
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return builder
}

func TestNewComponentsFromMessage(t *testing.T) {
	sent, err := newDec2026Builder(t).ToComplexMessage()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(sent.Components)
	if err != nil {
		t.Fatal(err)
	}

	var msg discordgo.Message
	if err := json.Unmarshal([]byte(`{"flags":32768,"components":`+string(encoded)+`}`), &msg); err != nil {
		t.Fatal(err)
	}
	builder, err := componentBuilderFromMessage(&msg)
	if err != nil {
		t.Fatal(err)
	}

	resent, err := builder.ToComplexMessage()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(resent.Components)
	if string(got) != string(encoded) {
		t.Errorf("message conversion changed components\nexpected: %s\ngot:      %s", encoded, got)
	}
}

func TestNewComponentsSetDel(t *testing.T) {
	for name, builder := range map[string]func(t *testing.T) *ComponentBuilder{
		"built": newDec2026Builder,
		"from message": func(t *testing.T) *ComponentBuilder {
			sent, err := newDec2026Builder(t).ToComplexMessage()
			if err != nil {
				t.Fatal(err)
			}
			b, err := componentBuilderFromMessage(&discordgo.Message{Flags: sent.Flags, Components: sent.Components})
			if err != nil {
				t.Fatal(err)
			}
			return b
		},
	} {
		b := builder(t)
		if _, err := b.Set("kick", SDict{"label": "Timeout", "custom_id": "timeout"}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := b.Del("ban"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := b.Del("a"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		got := messageJSON(t, b)
		if !strings.Contains(got, `"templates-timeout"`) || !strings.Contains(got, `"label":"One"`) {
			t.Errorf("%s: edits missing from %s", name, got)
		}
		for _, unwanted := range []string{`"templates-kick"`, `"templates-ban"`, `"templates-a"`} {
			if strings.Contains(got, unwanted) {
				t.Errorf("%s: did not expect %s in %s", name, unwanted, got)
			}
		}
	}
}

func TestColorPicker(t *testing.T) {
	picker, err := CreateColorPicker("custom_id", "accent", "default", "#5865F2", "required", false)
	if err != nil {
		t.Fatal(err)
	}
	if picker.CustomID != "templates-accent" || *picker.Default != 0x5865F2 || *picker.Required {
		t.Errorf("unexpected picker %+v", picker)
	}

	for _, color := range []any{"0x5865F2", 5793266, "5793266"} {
		p, err := CreateColorPicker("custom_id", "c", "default", color)
		if err != nil || *p.Default != 0x5865F2 {
			t.Errorf("default %v: got %v, %v", color, p, err)
		}
	}

	label, err := CreateLabel("label", "Accent color", "component", picker)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(label)
	for _, want := range []string{`"type":28`, `"default":5793266`, `"required":false`, `"custom_id":"templates-accent"`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("expected %s in %s", want, encoded)
		}
	}

	for _, invalid := range []SDict{
		{"default": "#123"},
		{"custom_id": "c", "default": "#GGGGGG"},
		{"custom_id": "c", "default": 0x1000000},
		{"custom_id": "c", "placeholder": "x"},
	} {
		if _, err := CreateColorPicker(invalid); err == nil {
			t.Errorf("%v: expected an error", invalid)
		}
	}
	if _, err := CreateLabel("label", "x", "component", mustOverflowMenu(t, "items", SDict{"label": "y", "custom_id": "y"})); err == nil {
		t.Error("expected an error putting an overflow menu in a label")
	}
}

func TestDelEmptiesCollapsible(t *testing.T) {
	row := func(id string) []discordgo.TopLevelComponent {
		return []discordgo.TopLevelComponent{&discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{mustButton(t, id, id)}}}
	}
	builder := &ComponentBuilder{
		Components: []string{"text", "collapsible"},
		Values: []any{"hi", &discordgo.Collapsible{Items: []discordgo.CollapsibleItem{
			{Label: "One", Components: row("a")},
			{Label: "Two", Components: row("b")},
		}}},
	}

	if _, err := builder.Del("a"); err != nil {
		t.Fatal(err)
	}
	if got := builder.Values[1].(*discordgo.Collapsible).Items; len(got) != 1 || got[0].Label != "Two" {
		t.Errorf("expected only item Two to remain, got %+v", got)
	}

	if _, err := builder.Del("b"); err != nil {
		t.Fatal(err)
	}
	if len(builder.Components) != 1 {
		t.Errorf("expected the emptied collapsible to be removed, got %v", builder.Components)
	}
}
