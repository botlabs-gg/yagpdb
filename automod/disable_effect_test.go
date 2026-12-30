package automod

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/automod/models"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cplogs"
	"github.com/botlabs-gg/yagpdb/v2/common/testutils"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/sqlboiler/v4/boil"
)

type countingTransport struct {
	requests atomic.Int32
	status   int
	body     string
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.requests.Add(1)
	return &http.Response{
		StatusCode: c.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(c.body)),
		Request:    req,
	}, nil
}

func useFakeDiscord(t *testing.T, status int, body string) *countingTransport {
	s, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	transport := &countingTransport{status: status, body: body}
	s.Client = &http.Client{Transport: transport}
	s.MaxRestRetries = 1

	old := common.BotSession
	common.BotSession = s
	t.Cleanup(func() { common.BotSession = old })
	return transport
}

func discordErr(code int) error {
	return &discordgo.RESTError{Message: &discordgo.APIErrorMessage{Code: code}}
}

func TestRoleAndChannelErrorsThatDisable(t *testing.T) {
	gs := &dstate.GuildSet{GuildState: dstate.GuildState{ID: 1}}
	role := func(err error) string { return roleErrorDisableReason(gs, 5, err) }
	channel := func(err error) string { return channelErrorDisableReason(gs, 5, err) }
	triggeredChannel := func(err error) string { return channelErrorDisableReason(gs, 0, err) }

	cases := []struct {
		name   string
		reason func(error) string
		err    error
		want   bool
	}{
		{"role, missing permissions", role, discordErr(discordgo.ErrCodeMissingPermissions), true},
		{"role, deleted", role, discordErr(discordgo.ErrCodeUnknownRole), true},
		{"role, member left", role, discordErr(discordgo.ErrCodeUnknownMember), false},
		{"role, outage", role, discordErr(0), false},
		{"role, connection lost", role, io.ErrUnexpectedEOF, false},
		{"role, bot token rejected", role, discordgo.ErrTokenInvalid, false},
		{"channel, missing permissions", channel, discordErr(discordgo.ErrCodeMissingPermissions), true},
		{"channel, missing access", channel, discordErr(discordgo.ErrCodeMissingAccess), true},
		{"channel, deleted", channel, discordErr(discordgo.ErrCodeUnknownChannel), true},
		{"channel, outage", channel, discordErr(0), false},
		{"channel, connection lost", channel, io.ErrUnexpectedEOF, false},
		{"triggered channel, missing permissions", triggeredChannel, discordErr(discordgo.ErrCodeMissingPermissions), false},
	}
	for _, c := range cases {
		if got := c.reason(c.err); (got != "") != c.want {
			t.Errorf("%s: got reason %q, want disabled %v", c.name, got, c.want)
		}
	}
}

func TestMissingPermissionReason(t *testing.T) {
	guild := func(botPerms int64) *dstate.GuildSet {
		return &dstate.GuildSet{GuildState: dstate.GuildState{ID: 1}, Roles: []discordgo.Role{{ID: 1}, {ID: 10, Permissions: botPerms}}}
	}
	botMember := &dstate.MemberState{User: discordgo.User{ID: 2}, Member: &dstate.MemberFields{Roles: []int64{10}}}

	cases := []struct {
		name string
		gs   *dstate.GuildSet
		want bool
	}{
		{"missing", guild(0), true},
		{"has it", guild(discordgo.PermissionKickMembers), false},
		{"administrator", guild(discordgo.PermissionAdministrator), false},
		{"no guild in state", nil, false},
		{"roles not loaded", &dstate.GuildSet{GuildState: dstate.GuildState{ID: 1}}, false},
	}
	for _, c := range cases {
		if got := missingPermissionReason(c.gs, botMember, discordgo.PermissionKickMembers, "Kick Members"); (got != "") != c.want {
			t.Errorf("%s: got reason %q, want disabled %v", c.name, got, c.want)
		}
	}
}

func TestMuteRoleDisableReason(t *testing.T) {
	gs := &dstate.GuildSet{GuildState: dstate.GuildState{ID: 1}, Roles: []discordgo.Role{{ID: 1}, {ID: 10, Position: 5}, {ID: 20, Position: 2}, {ID: 30, Position: 9}}}
	botMember := &dstate.MemberState{User: discordgo.User{ID: 2}, Member: &dstate.MemberFields{Roles: []int64{10}}}
	forbidden := discordErr(discordgo.ErrCodeMissingPermissions)

	cases := []struct {
		name string
		role int64
		err  error
		want bool
	}{
		{"above the bot", 30, forbidden, true},
		{"deleted", 40, forbidden, true},
		{"manageable, so something else failed", 20, forbidden, false},
		{"outage", 30, io.ErrUnexpectedEOF, false},
		{"not set", 0, forbidden, false},
	}
	for _, c := range cases {
		if got := muteRoleDisableReason(gs, botMember, c.role, c.err); (got != "") != c.want {
			t.Errorf("%s: got reason %q, want disabled %v", c.name, got, c.want)
		}
	}
}

func TestMissingPermissionsDisablesRoleEffect(t *testing.T) {
	conn, err := testutils.InitPQ(
		[]string{"automod_triggered_rules", "automod_violations", "automod_ruleset_conditions", "automod_rule_data", "automod_rules", "automod_rulesets", "panel_logs", "local_incr_ids"},
		append([]string{cplogs.DBSchema, `CREATE TABLE local_incr_ids (guild_id BIGINT NOT NULL, key TEXT NOT NULL, last BIGINT NOT NULL, last_updated TIMESTAMP WITH TIME ZONE NOT NULL, PRIMARY KEY(guild_id, key))`}, DBSchemas...),
	)
	if err != nil {
		t.Skip("no test postgres database: ", err)
	}
	common.PQ = conn
	common.SQLX = sqlx.NewDb(conn, "postgres")
	boil.SetDB(conn)
	transport := useFakeDiscord(t, http.StatusForbidden, `{"code":50013,"message":"Missing Permissions"}`)

	ctx := context.Background()
	ruleset := &models.AutomodRuleset{GuildID: 1, Name: "rs", Enabled: true}
	if err := ruleset.InsertG(ctx, boil.Infer()); err != nil {
		t.Fatal(err)
	}
	rule := &models.AutomodRule{GuildID: 1, RulesetID: ruleset.ID, Name: "rule", Enabled: true}
	if err := rule.InsertG(ctx, boil.Infer()); err != nil {
		t.Fatal(err)
	}
	data := &models.AutomodRuleDatum{GuildID: 1, RuleID: rule.ID, Kind: int(RulePartEffect), TypeID: 309, Settings: []byte(`{"Duration":0,"Role":5}`)}
	if err := data.InsertG(ctx, boil.Infer()); err != nil {
		t.Fatal(err)
	}

	rule.R = rule.R.NewStruct()
	rule.R.RuleAutomodRuleData = models.AutomodRuleDatumSlice{data}
	parsed, err := ParseRuleData(rule)
	if err != nil {
		t.Fatal(err)
	}
	effect := parsed.Effects[0]

	gs := &dstate.GuildSet{GuildState: dstate.GuildState{ID: 1}}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			ms := &dstate.MemberState{GuildID: 1, User: discordgo.User{ID: int64(100 + i)}, Member: &dstate.MemberFields{}}
			if err := effect.applyEffect(&TriggeredRuleData{GS: gs, MS: ms}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if got := transport.requests.Load(); got != 1 {
		t.Errorf("expected the waiting role changes to stop after the first failure, got %d requests", got)
	}

	if err := data.ReloadG(ctx); err != nil {
		t.Fatal(err)
	}
	var saved GiveRoleEffectData
	if err := json.Unmarshal(data.Settings, &saved); err != nil {
		t.Fatal(err)
	}
	reason := effectDisabledReason(data.Settings)
	if reason == "" || saved.Role != 5 {
		t.Errorf("unexpected saved settings: %s", data.Settings)
	}

	var entries []*cplogs.LogEntry
	for deadline := time.Now().Add(5 * time.Second); len(entries) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if entries, err = cplogs.GetEntries(1, 10, 0); err != nil {
			t.Fatal(err)
		}
	}
	want := `Disabled the automod effect "Give role" in the rule "rule", because ` + reason
	if len(entries) != 1 || entries[0].Action.String() != want {
		t.Errorf("expected one panel log entry saying %q, got %d entries", want, len(entries))
	}

	reparsed, err := ParseRuleData(rule)
	if err != nil {
		t.Fatal(err)
	}
	if !reparsed.Effects[0].disabled.Load() {
		t.Error("the effect must stay disabled after being loaded again")
	}
}
