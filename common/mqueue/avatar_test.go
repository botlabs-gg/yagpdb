package mqueue

import "testing"

func TestMessageAvatarURL(t *testing.T) {
	cases := map[string]string{
		"data:image/png;base64,iVBORw0KGgo=": "",
		"":                                   "",
		"https://cdn.example.com/avatar.png": "https://cdn.example.com/avatar.png",
	}
	for avatar, want := range cases {
		if got := messageAvatarURL(avatar); got != want {
			t.Errorf("messageAvatarURL(%q) = %q, want %q", avatar, got, want)
		}
	}
}
