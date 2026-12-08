package customcommands

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

const (
	ccFilterDateLayout     = "2006-01-02"
	ccFilterMaxQueryLength = 100

	ccFilterStatusEnabled  = "enabled"
	ccFilterStatusDisabled = "disabled"
)

type ccListFilter struct {
	Query         string
	Types         []int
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
	ID       int
	Name     string
	Selected bool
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

	seen := make(map[int]bool)
	for _, raw := range v["type"] {
		t, err := strconv.Atoi(raw)
		if err != nil || seen[t] {
			continue
		}
		if _, ok := triggerStrings[CommandTriggerType(t)]; !ok {
			continue
		}
		seen[t] = true
		f.Types = append(f.Types, t)
	}
	sort.Ints(f.Types)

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

func (f ccListFilter) HasType(t int) bool {
	for _, v := range f.Types {
		if v == t {
			return true
		}
	}
	return false
}

func (f ccListFilter) LastRunAfterStr() string  { return formatCCFilterDate(f.LastRunAfter) }
func (f ccListFilter) LastRunBeforeStr() string { return formatCCFilterDate(f.LastRunBefore) }

func formatCCFilterDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(ccFilterDateLayout)
}

func (f ccListFilter) Params() []ccFilterParam {
	var params []ccFilterParam
	if f.Query != "" {
		params = append(params, ccFilterParam{"q", f.Query})
	}
	for _, t := range f.Types {
		params = append(params, ccFilterParam{"type", strconv.Itoa(t)})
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
		chips = append(chips, ccFilterChip{"Type: " + triggerStrings[CommandTriggerType(t)], without.url(basePath)})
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
		chips = append(chips, ccFilterChip{"Last run on or after " + f.LastRunAfterStr(), without.url(basePath)})
	}
	if !f.LastRunBefore.IsZero() {
		without := f
		without.LastRunBefore = time.Time{}
		chips = append(chips, ccFilterChip{"Last run before " + f.LastRunBeforeStr(), without.url(basePath)})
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
		types := make([]interface{}, len(f.Types))
		for i, t := range f.Types {
			types[i] = t
		}
		mods = append(mods, qm.WhereIn("trigger_type IN ?", types...))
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

func ccFilterTypeOptions(f ccListFilter) []ccFilterTypeOption {
	options := make([]ccFilterTypeOption, 0, len(triggerStrings))
	for t, name := range triggerStrings {
		options = append(options, ccFilterTypeOption{ID: int(t), Name: name, Selected: f.HasType(int(t))})
	}
	sort.Slice(options, func(i, j int) bool { return options[i].Name < options[j].Name })
	return options
}
