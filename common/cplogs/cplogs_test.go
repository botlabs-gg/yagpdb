package cplogs

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/testutils"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/jmoiron/sqlx"
)

const testLocalIDsSchema = `
CREATE TABLE IF NOT EXISTS local_incr_ids (
	guild_id BIGINT NOT NULL,
	key TEXT NOT NULL,
	last BIGINT NOT NULL,
	last_updated TIMESTAMP WITH TIME ZONE NOT NULL,
	PRIMARY KEY(guild_id, key)
)`

func TestMain(m *testing.M) {
	conn, err := testutils.InitPQ([]string{"panel_logs", "local_incr_ids"}, []string{DBSchema, testLocalIDsSchema})
	if err != nil {
		fmt.Println("Failed connecting to postgres database, not running tests: ", err)
		return
	}

	common.PQ = conn
	common.SQLX = sqlx.NewDb(conn, "postgres")
	os.Exit(m.Run())
}

func TestAddBotEntry(t *testing.T) {
	oldBotUser := common.BotUser
	common.BotUser = &discordgo.User{ID: 204255221017214977, Username: "YAGPDB.xyz"}
	t.Cleanup(func() { common.BotUser = oldBotUser })

	key := RegisterActionFormat(&ActionFormat{Key: "test_disabled_channel_feeds", FormatString: "Disabled feeds posting in channel %d, because %s"})
	AddBotEntry(1, key, IntParam(5), StringParam("the channel was deleted"))

	var entries []*LogEntry
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var err error
		entries, err = GetEntries(1, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) > 0 {
			break
		}
	}

	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if e.AuthorID != 204255221017214977 || e.AuthorUsername != "YAGPDB.xyz" {
		t.Errorf("expected the bot as author, got %s (%d)", e.AuthorUsername, e.AuthorID)
	}
	if got, want := e.Action.String(), "Disabled feeds posting in channel 5, because the channel was deleted"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
