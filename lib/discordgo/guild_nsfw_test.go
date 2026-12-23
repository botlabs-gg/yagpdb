package discordgo

import (
	"encoding/json"
	"testing"
)

func TestGuildAgeRestricted(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"nsfw":true,"nsfw_level":0}`:  true,
		`{"nsfw":false,"nsfw_level":3}`: true,
		`{"nsfw":false,"nsfw_level":1}`: false,
	} {
		var g Guild
		if err := json.Unmarshal([]byte(raw), &g); err != nil {
			t.Fatal(err)
		}
		if g.AgeRestricted() != want {
			t.Errorf("%s: expected %v", raw, want)
		}
	}
}
