package youtube

import (
	"context"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/testutils"
	"github.com/botlabs-gg/yagpdb/v2/youtube/models"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/sqlboiler/v4/boil"
)

func TestDisableChannelFeedsLogsReason(t *testing.T) {
	conn, err := testutils.InitPQ(
		[]string{"youtube_channel_subscriptions", "panel_logs", "local_incr_ids"},
		[]string{DBSchemas[0], cplogs.DBSchema, `CREATE TABLE local_incr_ids (guild_id BIGINT NOT NULL, key TEXT NOT NULL, last BIGINT NOT NULL, last_updated TIMESTAMP WITH TIME ZONE NOT NULL, PRIMARY KEY(guild_id, key))`},
	)
	if err != nil {
		t.Skip("no test postgres database: ", err)
	}
	common.PQ = conn
	common.SQLX = sqlx.NewDb(conn, "postgres")
	boil.SetDB(conn)

	ctx := context.Background()
	add := func(channelID string, enabled bool) {
		sub := &models.YoutubeChannelSubscription{GuildID: "1", ChannelID: channelID, YoutubeChannelID: "yt", YoutubeChannelName: "yt", Enabled: enabled}
		if err := sub.InsertG(ctx, boil.Infer()); err != nil {
			t.Fatal(err)
		}
	}
	add("5", true)
	add("5", true)
	add("5", false)
	add("6", true)

	p := &Plugin{}
	if err := p.DisableChannelFeeds(1, 5, "the channel was deleted"); err != nil {
		t.Fatal(err)
	}

	enabled, err := models.YoutubeChannelSubscriptions(models.YoutubeChannelSubscriptionWhere.Enabled.EQ(true)).AllG(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].ChannelID != "6" {
		t.Fatalf("expected only the feed in another channel to stay enabled, got %d enabled", len(enabled))
	}

	var entries []*cplogs.LogEntry
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(entries) == 0; time.Sleep(50 * time.Millisecond) {
		entries, _ = cplogs.GetEntries(1, 10, 0)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 panel log entry, got %d", len(entries))
	}
	if got, want := entries[0].Action.String(), "Disabled YouTube feeds posting in channel 5, because the channel was deleted"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	if err := p.DisableChannelFeeds(1, 5, "the channel was deleted"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if entries, _ = cplogs.GetEntries(1, 10, 0); len(entries) != 1 {
		t.Errorf("disabling a channel with no enabled feeds must not add an entry, got %d entries", len(entries))
	}
}
