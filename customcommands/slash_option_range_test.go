package customcommands

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

func ptr(v float64) *float64 { return &v }

func TestSlashOptionBoundsMustFitDiscordRange(t *testing.T) {
	base := SlashCommandOption{Name: "amount", Description: "amount", Type: int(discordgo.ApplicationCommandOptionInteger)}

	cases := []struct {
		name     string
		min, max *float64
		ok       bool
	}{
		{"in range", ptr(-10), ptr(1e15), true},
		{"max too large", nil, ptr(1e19), false},
		{"min too small", ptr(-1e19), nil, false},
		{"not a number", nil, ptr(math.NaN()), false},
		{"infinite", nil, ptr(math.Inf(1)), false},
		{"fractional bound on integer", ptr(1.5), nil, false},
	}
	for _, c := range cases {
		opt := base
		opt.MinValue, opt.MaxValue = c.min, c.max
		if ok, msg := validateSlashOptionList([]SlashCommandOption{opt}); ok != c.ok {
			t.Errorf("%s: got ok=%v (%s), want %v", c.name, ok, msg, c.ok)
		}
	}

	choices := base
	choices.Choices = []string{"1", "99999999999999999"}
	if ok, _ := validateSlashOptionList([]SlashCommandOption{choices}); ok {
		t.Error("an integer choice above Discord's range was accepted")
	}
}

func TestBuildOptionListClampsStoredOutOfRangeValues(t *testing.T) {
	opts := buildOptionList([]SlashCommandOption{
		{Name: "a", Description: "a", Type: int(discordgo.ApplicationCommandOptionInteger), MinValue: ptr(-1e19), MaxValue: ptr(1e19)},
		{Name: "b", Description: "b", Type: int(discordgo.ApplicationCommandOptionNumber), MaxValue: ptr(math.NaN())},
		{Name: "c", Description: "c", Type: int(discordgo.ApplicationCommandOptionInteger), Choices: []string{"1", "99999999999999999"}},
	})

	if *opts[0].MinValue != -MaxSlashOptionValue || *opts[0].MaxValue != MaxSlashOptionValue {
		t.Errorf("bounds not clamped: min %v max %v", *opts[0].MinValue, *opts[0].MaxValue)
	}
	if opts[1].MaxValue != nil {
		t.Errorf("NaN bound should be dropped, got %v", *opts[1].MaxValue)
	}
	if len(opts[2].Choices) != 1 || !strings.EqualFold(opts[2].Choices[0].Name, "1") {
		t.Errorf("out of range choice should be skipped, got %d choices", len(opts[2].Choices))
	}
}

func intPtr(v int) *int { return &v }

func TestSlashOptionFieldsMustMatchType(t *testing.T) {
	opt := func(typ discordgo.ApplicationCommandOptionType, mutate func(*SlashCommandOption)) SlashCommandOption {
		o := SlashCommandOption{Name: "opt", Description: "opt", Type: int(typ)}
		mutate(&o)
		return o
	}

	cases := []struct {
		name string
		opt  SlashCommandOption
		ok   bool
	}{
		{"choices on boolean", opt(discordgo.ApplicationCommandOptionBoolean, func(o *SlashCommandOption) { o.Choices = []string{"a"} }), false},
		{"min value on string", opt(discordgo.ApplicationCommandOptionString, func(o *SlashCommandOption) { o.MinValue = ptr(1) }), false},
		{"max length on integer", opt(discordgo.ApplicationCommandOptionInteger, func(o *SlashCommandOption) { o.MaxLength = intPtr(5) }), false},
		{"channel types on role", opt(discordgo.ApplicationCommandOptionRole, func(o *SlashCommandOption) { o.ChannelTypes = []int{0} }), false},
		{"dm channel type", opt(discordgo.ApplicationCommandOptionChannel, func(o *SlashCommandOption) { o.ChannelTypes = []int{int(discordgo.ChannelTypeDM)} }), false},
		{"max length zero", opt(discordgo.ApplicationCommandOptionString, func(o *SlashCommandOption) { o.MaxLength = intPtr(0) }), false},
		{"min length too large", opt(discordgo.ApplicationCommandOptionString, func(o *SlashCommandOption) { o.MinLength = intPtr(6001) }), false},
		{"valid string lengths", opt(discordgo.ApplicationCommandOptionString, func(o *SlashCommandOption) { o.MinLength, o.MaxLength = intPtr(0), intPtr(6000) }), true},
		{"valid channel types", opt(discordgo.ApplicationCommandOptionChannel, func(o *SlashCommandOption) { o.ChannelTypes = []int{0, 2} }), true},
	}
	for _, c := range cases {
		if ok, msg := validateSlashOptionList([]SlashCommandOption{c.opt}); ok != c.ok {
			t.Errorf("%s: got ok=%v (%s), want %v", c.name, ok, msg, c.ok)
		}
	}
}

func TestBuildOptionListDropsFieldsForOtherTypes(t *testing.T) {
	opts := buildOptionList([]SlashCommandOption{
		{Name: "flag", Description: "d", Type: int(discordgo.ApplicationCommandOptionBoolean), Choices: []string{"a"}, MinValue: ptr(1), MinLength: intPtr(1), ChannelTypes: []int{0}},
		{Name: "text", Description: "d", Type: int(discordgo.ApplicationCommandOptionString), MinLength: intPtr(-5), MaxLength: intPtr(0), MaxValue: ptr(3)},
		{Name: "chan", Description: "d", Type: int(discordgo.ApplicationCommandOptionChannel), ChannelTypes: []int{0, int(discordgo.ChannelTypeDM)}},
		{Name: "num", Description: "d", Type: int(discordgo.ApplicationCommandOptionInteger), MaxValue: ptr(0), Choices: []string{"1", "x"}},
	})

	flag := opts[0]
	if flag.Choices != nil || flag.MinValue != nil || flag.MinLength != nil || flag.ChannelTypes != nil {
		t.Errorf("boolean option kept fields for other types: %+v", flag)
	}
	text := opts[1]
	if *text.MinLength != 0 || *text.MaxLength != 1 || text.MaxValue != nil {
		t.Errorf("string option not cleaned: min %v max %v maxValue %v", *text.MinLength, *text.MaxLength, text.MaxValue)
	}
	if len(opts[2].ChannelTypes) != 1 {
		t.Errorf("invalid channel type kept: %v", opts[2].ChannelTypes)
	}
	num := opts[3]
	if num.MaxValue == nil || *num.MaxValue != 0 {
		t.Error("a max value of 0 must still be sent")
	}
	if len(num.Choices) != 1 {
		t.Errorf("unparsable integer choice kept: %d choices", len(num.Choices))
	}
}

func TestSlashCommandTotalLength(t *testing.T) {
	long := strings.Repeat("a", 100)
	var options []SlashCommandOption
	for i := range 25 {
		o := SlashCommandOption{Name: fmt.Sprintf("opt%d", i), Description: long, Type: int(discordgo.ApplicationCommandOptionString)}
		for range 25 {
			o.Choices = append(o.Choices, long)
		}
		options = append(options, o)
	}
	data := slashCommandData{Description: "d", Options: options}
	if n := slashCommandTextLength(buildSlashCommandRequestFromData("cmd", data)); n <= MaxSlashCommandTotalLength {
		t.Fatalf("expected the test command to exceed the limit, got %d", n)
	}
	if ok, _ := validateSlashOptionList(options); !ok {
		t.Fatal("each option on its own should be valid")
	}
}
