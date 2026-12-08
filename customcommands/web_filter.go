package customcommands

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

const (
	ccFilterDateLayout        = "2006-01-02"
	ccFilterDisplayDateLayout = "02/01/2006"
	ccFilterMaxQueryLength    = 100

	ccFilterStatusEnabled  = "enabled"
	ccFilterStatusDisabled = "disabled"
)

type ccListFilter struct {
	Query         string
	Types         []string
	Status        string
	LastRunAfter  time.Time
	LastRunBefore time.Time
}

type ccFilterParam struct {
	Name  string
	Value string
}

type ccFilterChip struct {
	Label     string
	RemoveURL string
}

type ccFilterTypeOption struct {
	Key      string
	Name     string
	Selected bool
}

type ccFilterTypeCategory struct {
	Name    string
	Options []ccFilterTypeOption
}

type ccFilterType struct {
	Key     string
	Name    string
	Trigger CommandTriggerType
	// Extra narrows Trigger further, for trigger types the dashboard shows as several kinds.
	Extra string
}

const (
	ccFilterTypeIntervalHours   = "interval_hours"
	ccFilterTypeIntervalMinutes = "interval_minutes"
)

func ccFilterTriggerType(t CommandTriggerType) ccFilterType {
	return ccFilterType{Key: strconv.Itoa(int(t)), Name: triggerStrings[t], Trigger: t}
}

// Hourly and minute intervals are both stored in minutes, matching tmplGetCCIntervalTriggerType.
var ccFilterTypeCategories = []struct {
	Name   string
	Column int
	Types  []ccFilterType
}{
	{"Message Content", 0, []ccFilterType{
		ccFilterTriggerType(CommandTriggerCommand), ccFilterTriggerType(CommandTriggerStartsWith), ccFilterTriggerType(CommandTriggerContains),
		ccFilterTriggerType(CommandTriggerRegex), ccFilterTriggerType(CommandTriggerExact), ccFilterTriggerType(CommandTriggerReaction),
	}},
	{"None", 0, []ccFilterType{ccFilterTriggerType(CommandTriggerNone)}},
	{"Role", 0, []ccFilterType{ccFilterTriggerType(CommandTriggerRole)}},
	{"Timed", 1, []ccFilterType{
		{Key: ccFilterTypeIntervalHours, Name: "Hourly interval", Trigger: CommandTriggerInterval, Extra: "time_trigger_interval % 60 = 0"},
		{Key: ccFilterTypeIntervalMinutes, Name: "Minute interval", Trigger: CommandTriggerInterval, Extra: "time_trigger_interval % 60 <> 0"},
		ccFilterTriggerType(CommandTriggerCron),
	}},
	{"Interactions", 1, []ccFilterType{
		ccFilterTriggerType(CommandTriggerSlash), ccFilterTriggerType(CommandTriggerUserContextMenu), ccFilterTriggerType(CommandTriggerMessageContextMenu),
		ccFilterTriggerType(CommandTriggerComponent), ccFilterTriggerType(CommandTriggerModal),
	}},
}

func ccFilterTypeByKey(key string) (ccFilterType, bool) {
	for _, c := range ccFilterTypeCategories {
		for _, t := range c.Types {
			if t.Key == key {
				return t, true
			}
		}
	}
	return ccFilterType{}, false
}

func parseCCListFilter(r *http.Request) ccListFilter {
	_ = r.ParseForm()
	return ccListFilterFromValues(r.Form)
}

func ccListFilterFromValues(v url.Values) ccListFilter {
	var f ccListFilter

	f.Query = strings.TrimSpace(v.Get("q"))
	if len(f.Query) > ccFilterMaxQueryLength {
		f.Query = f.Query[:ccFilterMaxQueryLength]
	}

	requested := make(map[string]bool)
	for _, key := range v["type"] {
		requested[key] = true
	}
	for _, c := range ccFilterTypeCategories {
		for _, t := range c.Types {
			if requested[t.Key] {
				f.Types = append(f.Types, t.Key)
			}
		}
	}

	switch s := v.Get("status"); s {
	case ccFilterStatusEnabled, ccFilterStatusDisabled:
		f.Status = s
	}

	f.LastRunAfter = parseCCFilterDate(v.Get("last_run_after"))
	f.LastRunBefore = parseCCFilterDate(v.Get("last_run_before"))
	return f
}

func parseCCFilterDate(s string) time.Time {
	t, err := time.ParseInLocation(ccFilterDateLayout, strings.TrimSpace(s), time.UTC)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (f ccListFilter) Active() bool {
	return f.Query != "" || len(f.Types) > 0 || f.Status != "" || !f.LastRunAfter.IsZero() || !f.LastRunBefore.IsZero()
}

// ModalCount counts the filters set from the filter modal, the search box is visible on its own.
func (f ccListFilter) ModalCount() int {
	n := len(f.Types)
	if f.Status != "" {
		n++
	}
	if !f.LastRunAfter.IsZero() {
		n++
	}
	if !f.LastRunBefore.IsZero() {
		n++
	}
	return n
}

func (f ccListFilter) HasType(t string) bool {
	for _, v := range f.Types {
		if v == t {
			return true
		}
	}
	return false
}

func (f ccListFilter) LastRunAfterStr() string {
	return formatCCFilterDate(f.LastRunAfter, ccFilterDateLayout)
}
func (f ccListFilter) LastRunBeforeStr() string {
	return formatCCFilterDate(f.LastRunBefore, ccFilterDateLayout)
}

func (f ccListFilter) LastRunAfterDisplay() string {
	return formatCCFilterDate(f.LastRunAfter, ccFilterDisplayDateLayout)
}

func (f ccListFilter) LastRunBeforeDisplay() string {
	return formatCCFilterDate(f.LastRunBefore, ccFilterDisplayDateLayout)
}

func formatCCFilterDate(t time.Time, layout string) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(layout)
}

func (f ccListFilter) Params() []ccFilterParam {
	var params []ccFilterParam
	if f.Query != "" {
		params = append(params, ccFilterParam{"q", f.Query})
	}
	for _, t := range f.Types {
		params = append(params, ccFilterParam{"type", t})
	}
	if f.Status != "" {
		params = append(params, ccFilterParam{"status", f.Status})
	}
	if !f.LastRunAfter.IsZero() {
		params = append(params, ccFilterParam{"last_run_after", f.LastRunAfterStr()})
	}
	if !f.LastRunBefore.IsZero() {
		params = append(params, ccFilterParam{"last_run_before", f.LastRunBeforeStr()})
	}
	return params
}

func (f ccListFilter) url(basePath string) string {
	v := url.Values{}
	for _, p := range f.Params() {
		v.Add(p.Name, p.Value)
	}
	if len(v) == 0 {
		return basePath
	}
	return basePath + "?" + v.Encode()
}

func (f ccListFilter) Chips(basePath string) []ccFilterChip {
	var chips []ccFilterChip
	if f.Query != "" {
		without := f
		without.Query = ""
		chips = append(chips, ccFilterChip{`Search: "` + f.Query + `"`, without.url(basePath)})
	}
	for _, t := range f.Types {
		without := f
		without.Types = nil
		for _, other := range f.Types {
			if other != t {
				without.Types = append(without.Types, other)
			}
		}
		def, _ := ccFilterTypeByKey(t)
		chips = append(chips, ccFilterChip{"Type: " + def.Name, without.url(basePath)})
	}
	if f.Status != "" {
		without := f
		without.Status = ""
		label := "Enabled only"
		if f.Status == ccFilterStatusDisabled {
			label = "Disabled only"
		}
		chips = append(chips, ccFilterChip{label, without.url(basePath)})
	}
	if !f.LastRunAfter.IsZero() {
		without := f
		without.LastRunAfter = time.Time{}
		chips = append(chips, ccFilterChip{"Last run on or after " + f.LastRunAfterDisplay(), without.url(basePath)})
	}
	if !f.LastRunBefore.IsZero() {
		without := f
		without.LastRunBefore = time.Time{}
		chips = append(chips, ccFilterChip{"Last run before " + f.LastRunBeforeDisplay(), without.url(basePath)})
	}
	return chips
}

func (f ccListFilter) queryMods(guildID int64) []qm.QueryMod {
	mods := []qm.QueryMod{qm.Where("guild_id = ?", guildID)}

	if f.Query != "" {
		pattern := "%" + escapeLikePattern(f.Query) + "%"
		mods = append(mods, qm.Where(
			"(text_trigger ILIKE ? OR name ILIKE ? OR slash_command_options->>'description' ILIKE ?)",
			pattern, pattern, pattern))
	}
	if len(f.Types) > 0 {
		var plain []string
		var clauses []string
		var args []interface{}
		for _, key := range f.Types {
			t, _ := ccFilterTypeByKey(key)
			if t.Extra == "" {
				plain = append(plain, "?")
				args = append(args, int(t.Trigger))
			}
		}
		if len(plain) > 0 {
			clauses = append(clauses, "trigger_type IN ("+strings.Join(plain, ",")+")")
		}
		for _, key := range f.Types {
			t, _ := ccFilterTypeByKey(key)
			if t.Extra != "" {
				clauses = append(clauses, "(trigger_type = ? AND "+t.Extra+")")
				args = append(args, int(t.Trigger))
			}
		}
		mods = append(mods, qm.Where("("+strings.Join(clauses, " OR ")+")", args...))
	}
	switch f.Status {
	case ccFilterStatusEnabled:
		mods = append(mods, qm.Where("disabled = false"))
	case ccFilterStatusDisabled:
		mods = append(mods, qm.Where("disabled = true"))
	}
	if !f.LastRunAfter.IsZero() {
		mods = append(mods, qm.Where("last_run >= ?", f.LastRunAfter))
	}
	if !f.LastRunBefore.IsZero() {
		mods = append(mods, qm.Where("last_run < ?", f.LastRunBefore))
	}

	return append(mods, qm.OrderBy("group_id ASC NULLS FIRST, local_id ASC"))
}

func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func ccFilterTypeColumns(f ccListFilter) [][]ccFilterTypeCategory {
	columns := make([][]ccFilterTypeCategory, 2)
	for _, c := range ccFilterTypeCategories {
		category := ccFilterTypeCategory{Name: c.Name}
		for _, t := range c.Types {
			category.Options = append(category.Options, ccFilterTypeOption{Key: t.Key, Name: t.Name, Selected: f.HasType(t.Key)})
		}
		columns[c.Column] = append(columns[c.Column], category)
	}
	return columns
}
