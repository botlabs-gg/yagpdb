package pubsub

import (
	"slices"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

func TestProbePathsFollowBlockedAreas(t *testing.T) {
	defer resetProbePaths()

	addProbePath(discordgo.EndpointWebhookToken(204255083083333633, "secret-token"))
	addProbePath(discordgo.EndpointInteractionCallback(1, ""))
	addProbePath(discordgo.EndpointChannelMessages(2))
	addProbePath("not a url: at all")

	paths := currentProbePaths()
	slices.Sort(paths)
	want := []string{"channels/0", "gateway", "interactions/0", "webhooks/0"}
	if !slices.Equal(paths, want) {
		t.Fatalf("got probe paths %v, want %v", paths, want)
	}

	resetProbePaths()
	if paths := currentProbePaths(); !slices.Equal(paths, []string{"gateway"}) {
		t.Fatalf("probe paths not reset, got %v", paths)
	}
}
