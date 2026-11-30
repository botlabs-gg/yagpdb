package discordgo

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMessageWithUnknownComponentsRoundTrips(t *testing.T) {
	raw := `{"id":"1","channel_id":"2","content":"","components":[
		{"type":16,"id":5,"content_inventory_entry":{"id":"9"}},
		{"type":17,"components":[
			{"type":99,"foo":"bar"},
			{"type":9,"components":[{"type":10,"content":"hi"}],"accessory":{"type":98}}
		]}
	]}`

	var msg Message
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatalf("decoding a message with unknown components failed: %v", err)
	}

	first, ok := msg.Components[0].(*UnknownComponent)
	if !ok || first.Type() != ActivityContentComponent {
		t.Fatalf("expected the type 16 component to decode as unknown, got %#v", msg.Components[0])
	}

	out, err := json.Marshal(&msg)
	if err != nil {
		t.Fatalf("marshaling a message with unknown components failed: %v", err)
	}

	for _, want := range []string{`"content_inventory_entry":{"id":"9"}`, `"foo":"bar"`, `"type":98`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("expected %s to survive the round trip, got %s", want, out)
		}
	}
}

func TestZeroUnknownComponentMarshals(t *testing.T) {
	out, err := json.Marshal(UnknownComponent{ComponentType: 42})
	if err != nil || string(out) != `{"type":42}` {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestLabelDecoding(t *testing.T) {
	var l Label
	if err := json.Unmarshal([]byte(`{"type":18,"label":"x","component":{"type":99}}`), &l); err != nil {
		t.Fatalf("a label holding an unknown component failed to decode: %v", err)
	}
	if l.Component.Type() != 99 {
		t.Errorf("expected the unknown component to be kept, got %#v", l.Component)
	}

	if err := json.Unmarshal([]byte(`{"type":18,"label":"x"}`), &Label{}); err == nil {
		t.Error("expected an error for a label without a component")
	}
}
