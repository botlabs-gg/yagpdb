package customcommands

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/customcommands/models"
	"github.com/volatiletech/sqlboiler/v4/queries"
)

func TestCCListFilterFromValues(t *testing.T) {
	v := url.Values{
		"q":               {"  hello  "},
		"type":            {"12", "0", "12", "99", "abc"},
		"status":          {"disabled"},
		"last_run_after":  {"2026-11-01"},
		"last_run_before": {"not-a-date"},
	}
	f := ccListFilterFromValues(v)

	if f.Query != "hello" {
		t.Errorf("Query = %q", f.Query)
	}
	if !reflect.DeepEqual(f.Types, []int{0, 12}) {
		t.Errorf("Types = %v", f.Types)
	}
	if f.Status != ccFilterStatusDisabled {
		t.Errorf("Status = %q", f.Status)
	}
	if !f.LastRunAfter.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("LastRunAfter = %v", f.LastRunAfter)
	}
	if !f.LastRunBefore.IsZero() {
		t.Errorf("LastRunBefore = %v, want zero", f.LastRunBefore)
	}
	if !f.Active() || f.ModalCount() != 4 {
		t.Errorf("Active = %v, ModalCount = %d", f.Active(), f.ModalCount())
	}
}

func TestCCListFilterIgnoresInvalidValues(t *testing.T) {
	f := ccListFilterFromValues(url.Values{"status": {"bogus"}, "q": {"   "}, "type": {"-1"}})
	if f.Active() {
		t.Errorf("expected inactive filter, got %+v", f)
	}

	long := ccListFilterFromValues(url.Values{"q": {strings.Repeat("a", 500)}})
	if len(long.Query) != ccFilterMaxQueryLength {
		t.Errorf("query length = %d", len(long.Query))
	}
}

func TestCCListFilterChipsRemoveOnlyTheirOwnFilter(t *testing.T) {
	f := ccListFilterFromValues(url.Values{"q": {"a b"}, "type": {"0", "3"}, "status": {"enabled"}})
	chips := f.Chips("/base/")
	if len(chips) != 4 {
		t.Fatalf("got %d chips: %+v", len(chips), chips)
	}

	want := map[string]string{
		`Search: "a b"`: "/base/?status=enabled&type=0&type=3",
		"Type: Command": "/base/?q=a+b&status=enabled&type=3",
		"Type: Regex":   "/base/?q=a+b&status=enabled&type=0",
		"Enabled only":  "/base/?q=a+b&type=0&type=3",
	}
	for _, c := range chips {
		if want[c.Label] != c.RemoveURL {
			t.Errorf("chip %q removes to %q, want %q", c.Label, c.RemoveURL, want[c.Label])
		}
	}

	single := ccListFilterFromValues(url.Values{"status": {"enabled"}}).Chips("/base/")
	if single[0].RemoveURL != "/base/" {
		t.Errorf("last chip removes to %q", single[0].RemoveURL)
	}
}

func TestCCListFilterQueryMods(t *testing.T) {
	f := ccListFilterFromValues(url.Values{
		"q":               {"50%_off"},
		"type":            {"1", "2"},
		"status":          {"enabled"},
		"last_run_after":  {"2026-01-01"},
		"last_run_before": {"2026-02-01"},
	})

	sql, args := queries.BuildQuery(models.CustomCommands(f.queryMods(5)...).Query)

	for _, part := range []string{
		"guild_id = $1",
		"text_trigger ILIKE $2 OR name ILIKE $3 OR slash_command_options->>'description' ILIKE $4",
		`"trigger_type" IN ($5,$6)`,
		"disabled = false",
		"last_run >= $7",
		"last_run < $8",
		"ORDER BY group_id ASC NULLS FIRST, local_id ASC",
	} {
		if !strings.Contains(sql, part) {
			t.Errorf("query %q missing %q", sql, part)
		}
	}
	if args[1] != `%50\%\_off%` {
		t.Errorf("search pattern = %v", args[1])
	}
}
