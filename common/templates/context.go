package templates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/prefix"
	"github.com/botlabs-gg/yagpdb/v2/common/scheduledevents2"
	"github.com/botlabs-gg/yagpdb/v2/lib/confusables"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/botlabs-gg/yagpdb/v2/lib/template"
	"github.com/botlabs-gg/yagpdb/v2/web/discorddata"
	"github.com/sirupsen/logrus"
	"github.com/vmihailenco/msgpack"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

var (
	titleCaser = cases.Title(language.Und)

	StandardFuncMap = map[string]any{
		// conversion functions
		"str":        ToString,
		"toString":   ToString, // don't ask why we have 2 of these, update: the answer is always "deprecated but not removed"
		"toInt":      tmplToInt,
		"toInt64":    ToInt64,
		"toFloat":    ToFloat64,
		"toDuration": ToDuration,
		"toRune":     ToRune,
		"toByte":     ToByte,

		// string manipulation
		"hasPrefix":    strings.HasPrefix,
		"hasSuffix":    strings.HasSuffix,
		"joinStr":      joinStrings,
		"lower":        strings.ToLower,
		"slice":        slice,
		"split":        strings.Split,
		"title":        titleCaser.String,
		"trimSpace":    strings.TrimSpace,
		"upper":        strings.ToUpper,
		"urlescape":    url.PathEscape,
		"urlunescape":  url.PathUnescape,
		"print":        withOutputLimit(fmt.Sprint, MaxStringLength),
		"println":      withOutputLimit(fmt.Sprintln, MaxStringLength),
		"printf":       withOutputLimitF(fmt.Sprintf, MaxStringLength),
		"html":         withOutputLimit(template.HTMLEscaper, MaxStringLength),
		"js":           withOutputLimit(template.JSEscaper, MaxStringLength),
		"urlquery":     withOutputLimit(template.URLQueryEscaper, MaxStringLength),
		"sanitizeText": confusables.SanitizeText,

		// regexp
		"reQuoteMeta": regexp.QuoteMeta,

		// bitwise ops
		"bitwiseAnd":        tmplBitwiseAnd,
		"bitwiseOr":         tmplBitwiseOr,
		"bitwiseXor":        tmplBitwiseXor,
		"bitwiseNot":        tmplBitwiseNot,
		"bitwiseAndNot":     tmplBitwiseAndNot,
		"bitwiseLeftShift":  tmplBitwiseLeftShift,
		"bitwiseRightShift": tmplBitwiseRightShift,

		// message component builders
		"componentBuilder": CreateComponentBuilder,
		"modalBuilder":     CreateModalBuilder,
		"cbutton":          CreateButton,
		"cmenu":            CreateSelectMenu,
		"cmodal":           CreateModal,
		"clabel":           CreateLabel,
		"ctextInput":       CreateTextInput,
		"ctextDisplay":     CreateTextDisplay,
		"cradioGroup":      CreateRadioGroup,
		"ccheckboxGroup":   CreateCheckboxGroup,
		"ccheckbox":        CreateCheckbox,
		"coverflowMenu":    CreateOverflowMenu,
		"ccolorPicker":     CreateColorPicker,

		// message builders
		"cembed":             CreateEmbed,
		"complexMessage":     CreateComplexMessage,
		"complexMessageEdit": CreateComplexMessage,

		// misc
		"humanizeThousands": tmplHumanizeThousands,
		"dict":              Dictionary,
		"sdict":             StringKeyDictionary,
		"structToSdict":     StructToSdict,

		"cslice": CreateSlice,

		"kindOf": KindOf,

		"adjective":   common.RandomAdjective,
		"in":          in,
		"inFold":      inFold,
		"json":        tmplJson,
		"jsonToSdict": tmplJSONToSDict,
		"noun":        common.RandomNoun,
		"randInt":     randInt,
		"randNorm":    randNorm,
		"roleAbove":   roleIsAbove,
		"seq":         sequence,

		"shuffle": shuffle,
		"verb":    common.RandomVerb,

		// time functions
		"currentTime":     tmplCurrentTime,
		"parseTime":       tmplParseTime,
		"formatTime":      tmplFormatTime,
		"loadLocation":    time.LoadLocation,
		"newDate":         tmplNewDate,
		"snowflakeToTime": tmplSnowflakeToTime,
		"timestampToTime": tmplTimestampToTime,
		"weekNumber":      tmplWeekNumber,

		"humanizeDurationHours":   tmplHumanizeDurationHours,
		"humanizeDurationMinutes": tmplHumanizeDurationMinutes,
		"humanizeDurationSeconds": tmplHumanizeDurationSeconds,
		"humanizeTimeSinceDays":   tmplHumanizeTimeSinceDays,
	}

	contextSetupFuncs = []ContextSetupFunc{}
)

var logger = common.GetFixedPrefixLogger("templates")

type ContextSetupFunc func(ctx *Context)

func RegisterSetupFunc(f ContextSetupFunc) {
	contextSetupFuncs = append(contextSetupFuncs, f)
}

type TemplateCooldowns struct {
	sync.RWMutex
	cooldowns map[string]time.Time
}

func (tc *TemplateCooldowns) Set(key string, duration time.Duration) bool {
	tc.Lock()
	defer tc.Unlock()
	t, ok := tc.cooldowns[key]
	if !ok || time.Now().After(t) {
		tc.cooldowns[key] = time.Now().Add(duration)
		return false
	}
	return true
}

func (tc *TemplateCooldowns) gc(d time.Duration) {
	ticker := time.NewTicker(d)
	for range ticker.C {
		tc.Tick()
	}
}

func (tc *TemplateCooldowns) Tick() {
	tc.Lock()
	defer tc.Unlock()
	var deleteCounter int
	for k, v := range tc.cooldowns {
		if time.Now().After(v) {
			delete(tc.cooldowns, k)
			deleteCounter++
		}
	}
	if deleteCounter > 0 {
		logger.Infof("deleted %d template cooldowns", deleteCounter)
	}
}

var templateCooldownTracker *TemplateCooldowns

func InitCooldownTracker() {
	templateCooldownTracker = &TemplateCooldowns{cooldowns: make(map[string]time.Time)}
	go templateCooldownTracker.gc(time.Minute)
}

func init() {
	InitCooldownTracker()
	RegisterSetupFunc(baseContextFuncs)
	RegisterSetupFunc(interactionContextFuncs)

	msgpack.RegisterExt(1, (*SDict)(nil))
	msgpack.RegisterExt(2, (*Dict)(nil))
	msgpack.RegisterExt(3, (*Slice)(nil))
	msgpack.RegisterExt(4, (*ComponentBuilder)(nil))
	msgpack.RegisterExt(5, (*storedComponent)(nil))
}

// set by the premium package to return wether this guild is premium or not
var GuildPremiumFunc func(guildID int64) (bool, error)

// Defines where a template was executed from to enable certain restrictions
type ExecutedFromType int

const (
	ExecutedFromStandard              ExecutedFromType = 0
	ExecutedFromJoin                  ExecutedFromType = 1
	ExecutedFromLeave                 ExecutedFromType = 2
	ExecutedFromEvalCC                ExecutedFromType = 3
	ExecutedFromCommandTemplate       ExecutedFromType = 4
	ExecutedFromNestedCommandTemplate ExecutedFromType = 5
)

type Context struct {
	Name string

	GS      *dstate.GuildSet
	MS      *dstate.MemberState
	Msg     *discordgo.Message
	BotUser *discordgo.User

	DisabledContextFuncs []string
	ContextFuncs         map[string]any
	Data                 map[string]any
	Counters             map[string]int

	FixedOutput  string
	secondsSlept int

	IsPremium bool

	RegexCache       map[string]*regexp.Regexp
	regexProgramSize int

	CurrentFrame *ContextFrame

	ExecutedFrom ExecutedFromType

	// RunningCCs are the custom commands already executing in this synchronous execCC chain, whose locks are held.
	RunningCCs []int64

	// execUsage is shared by nested template executions so they draw from the parent's budget.
	execUsage *template.Usage

	contextFuncsAdded bool
}

type ContextFrame struct {
	CS *dstate.ChannelState `json:"cs"`

	MentionEveryone bool    `json:"mention_everyone"`
	MentionHere     bool    `json:"mention_here"`
	MentionRoles    []int64 `json:"mention_roles"`

	DelResponse       bool `json:"del_response"`
	PublishResponse   bool `json:"publish_response"`
	EphemeralResponse bool `json:"ephemeral_response"`

	DelResponseDelay         int                           `json:"del_response_delay"`
	EmbedsToSend             []*discordgo.MessageEmbed     `json:"embeds_to_send"`
	ComponentsToSend         []discordgo.TopLevelComponent `json:"components_to_send"`
	AddResponseReactionNames []string                      `json:"add_response_reaction_names"`

	IsNestedTemplate bool `json:"is_nested_template"`
	parsedTemplate   *template.Template
	SendResponseInDM bool `json:"send_response_in_dm"`

	Interaction *CustomCommandInteraction `json:"interaction"`
}

type CustomCommandInteraction struct {
	*discordgo.Interaction `json:"interaction"`
	RespondedTo            bool `json:"responded_to"`
	Deferred               bool `json:"deferred"`
}

func (c *CustomCommandInteraction) UnmarshalJSON(data []byte) error {
	var aux struct {
		Interaction *discordgo.Interaction `json:"interaction"`
		RespondedTo bool                   `json:"responded_to"`
		Deferred    bool                   `json:"deferred"`
	}

	err := json.Unmarshal(data, &aux)
	if err != nil {
		return err
	}

	c.Interaction = aux.Interaction
	c.RespondedTo = aux.RespondedTo
	c.Deferred = aux.Deferred

	return nil
}

func NewContext(gs *dstate.GuildSet, cs *dstate.ChannelState, ms *dstate.MemberState) *Context {
	ctx := &Context{
		GS: gs,
		MS: ms,

		BotUser: common.BotUser,

		ContextFuncs: make(map[string]any),
		Data:         make(map[string]any),
		Counters:     make(map[string]int),

		CurrentFrame: &ContextFrame{
			CS: cs,
		},
	}

	if gs != nil && GuildPremiumFunc != nil {
		ctx.IsPremium, _ = GuildPremiumFunc(gs.ID)
	}

	return ctx
}

var AllFuncNames = sync.OnceValue(func() []string {
	c := NewContext(nil, nil, nil)
	c.setupContextFuncs()
	names := slices.Concat(slices.Collect(maps.Keys(StandardFuncMap)), slices.Collect(maps.Keys(c.ContextFuncs)))
	slices.Sort(names)
	return slices.Compact(names)
})

func (c *Context) setupContextFuncs() {
	for _, f := range contextSetupFuncs {
		f(c)
	}

	// setup funcs from other packages assign ContextFuncs directly
	for _, name := range c.DisabledContextFuncs {
		delete(c.ContextFuncs, name)
	}

	c.contextFuncsAdded = true
}

func (c *Context) setupBaseData() {

	if c.GS != nil {
		c.Data["Guild"] = c.GS
		c.Data["Server"] = c.GS
		c.Data["server"] = c.GS
		c.Data["ServerPrefix"] = prefix.GetPrefixIgnoreError(c.GS.ID)
	}

	if c.CurrentFrame.CS != nil {
		channel := CtxChannelFromCS(c.CurrentFrame.CS)
		c.Data["Channel"] = channel
		c.Data["channel"] = channel

		parentID := common.ChannelOrThreadParentID(c.CurrentFrame.CS)
		if parentID != c.CurrentFrame.CS.ID && c.GS != nil {
			// the parent may be missing from state, in which case this is nil
			c.Data["ChannelOrThreadParent"] = CtxChannelFromCS(c.GS.GetChannelOrThread(parentID))
		} else {
			c.Data["ChannelOrThreadParent"] = channel
		}
	}

	c.Data["BotUser"] = common.BotUser
	if c.MS != nil {
		c.Data["Member"] = c.MS.DgoMember()
		c.Data["User"] = &c.MS.User
		c.Data["user"] = c.Data["User"]
	}

	c.Data["DiscordEpoch"] = time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
	c.Data["DomainRegex"] = common.DomainFinderRegex.String()
	c.Data["IsPremium"] = c.IsPremium
	c.Data["LinkRegex"] = common.LinkRegex.String()
	c.Data["TimeHour"] = time.Hour
	c.Data["TimeMinute"] = time.Minute
	c.Data["TimeSecond"] = time.Second
	c.Data["UnixEpoch"] = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

	permNameToBit := make(map[string]int64)
	for _, p := range discordgo.AllPermissions {
		permNameToBit[discordgo.PermissionName(p)] = p
	}

	// for backward compatibility with previous versions
	permNameToBit["ReadMessages"] = discordgo.PermissionViewChannel
	permNameToBit["ManageEmojis"] = discordgo.PermissionManageGuildExpressions
	permNameToBit["ManageServer"] = discordgo.PermissionManageGuild
	permNameToBit["ViewAuditLogs"] = discordgo.PermissionViewAuditLog

	c.Data["Permissions"] = permNameToBit
}

// StandardFuncMap is the same for every execution, so convert it once instead
// of rebuilding the reflect values and copying the map on every parse.
var sharedStandardFuncs = sync.OnceValue(func() *template.SharedFuncMap {
	return template.NewSharedFuncMap(template.FuncMap(StandardFuncMap))
})

func (c *Context) Parse(source string) (*template.Template, error) {
	if !c.contextFuncsAdded {
		c.setupContextFuncs()
	}

	tmpl := template.New(c.Name)
	tmpl.SharedFuncs(sharedStandardFuncs())
	tmpl.Funcs(c.ContextFuncs)

	parsed, err := tmpl.Parse(source)
	if err != nil {
		return nil, err
	}

	return parsed, nil
}

const (
	MaxOpsNormal      = 1000000
	MaxOpsPremium     = 2500000
	MaxOpsEvalNormal  = 200000
	MaxOpsEvalPremium = 500000
	MaxSliceLength    = 10000

	MaxAllocNormal      = 200 << 20
	MaxAllocPremium     = 500 << 20
	MaxAllocEvalNormal  = 40 << 20
	MaxAllocEvalPremium = 100 << 20

	// Runs allocating more than this are logged so the caps above can be tightened from real usage.
	LogAllocAbove = 25 << 20
)

func (c *Context) Execute(source string) (out string, err error) {
	// The template engine re-panics runtime errors, and templates run from goroutines that don't
	// recover, where a panic would take down every shard on the node.
	defer func() {
		if r := recover(); r != nil {
			fields := logrus.Fields{"executed_from": c.ExecutedFrom, "stack": string(debug.Stack())}
			if c.GS != nil {
				fields["guild_id"] = c.GS.ID
			}
			logger.WithFields(fields).Errorf("recovered panic executing template: %v", r)
			out, err = "", errors.New("internal error executing template")
		}
	}()

	if c.Msg == nil {
		// Construct a fake message
		c.Msg = new(discordgo.Message)
		c.Msg.Author = c.BotUser
		if c.CurrentFrame.CS != nil {
			c.Msg.ChannelID = c.CurrentFrame.CS.ID
		} else {
			// This may fail in some cases
			c.Msg.ChannelID = c.GS.ID
		}
		if c.GS != nil {
			c.Msg.GuildID = c.GS.ID
			if bot.State != nil {
				member, err := bot.GetMember(c.GS.ID, c.BotUser.ID)
				if err != nil {
					return "", errors.WithMessage(err, "ctx.Execute")
				}
				c.Msg.Member = member.DgoMember()
			} else {
				member, err := discorddata.GetMember(c.GS.ID, c.BotUser.ID)
				if err != nil {
					return "", errors.WithMessage(err, "ctx.Execute")
				}
				c.Msg.Member = member
			}
		}
	}

	c.setupBaseData()

	parsed, err := c.Parse(source)
	if err != nil {
		return "", errors.WithMessage(err, "Failed parsing template")
	}
	c.CurrentFrame.parsedTemplate = parsed

	return c.executeParsed()
}

// Output buffers start empty and double as the template writes, so a single
// large response costs several reallocations. Reusing them keeps that to one.
var outputBufferPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

const maxPooledOutputBuffer = 1 << 16

func getOutputBuffer() *bytes.Buffer {
	buf := outputBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putOutputBuffer(buf *bytes.Buffer) {
	if buf.Cap() > maxPooledOutputBuffer {
		return
	}
	outputBufferPool.Put(buf)
}

const maxOutputLength = 25000

var errOutputTooBig = errors.New("response grew too big (>25k)")

func checkPrintSize(v any) error {
	if exceedsSerializedSize(sizeModeFormat, maxOutputLength, v) {
		return errOutputTooBig
	}
	return nil
}

func (c *Context) executeParsed() (string, error) {
	parsed := c.CurrentFrame.parsedTemplate

	if c.IsPremium {
		parsed = parsed.MaxOps(MaxOpsPremium).MaxAllocBytes(MaxAllocPremium)
		if c.ExecutedFrom == ExecutedFromEvalCC {
			parsed = parsed.MaxOps(MaxOpsEvalPremium).MaxAllocBytes(MaxAllocEvalPremium)
		}
	} else {
		parsed = parsed.MaxOps(MaxOpsNormal).MaxAllocBytes(MaxAllocNormal)
		if c.ExecutedFrom == ExecutedFromEvalCC {
			parsed = parsed.MaxOps(MaxOpsEvalNormal).MaxAllocBytes(MaxAllocEvalNormal)
		}
	}
	parsed = parsed.PrintCheck(checkPrintSize).MethodCheck(checkTemplateMethod).MethodCost(templateMethodCost)

	buf := getOutputBuffer()
	defer putOutputBuffer(buf)
	w := LimitWriter(buf, maxOutputLength)

	started := time.Now()

	// log only if execution takes longer than 10 seconds. The fields are copied first, the timer runs on its own
	// goroutine and c.Data is written while the template executes, a concurrent map access is a fatal error.
	slowFields := logrus.Fields{
		"executed_from": c.ExecutedFrom,
		"cc_id":         c.Data["CCID"],
	}
	if c.GS != nil {
		slowFields["guild_id"] = c.GS.ID
	}
	timer := time.AfterFunc(10*time.Second, func() {
		logger.WithFields(slowFields).Warn("Template execution is taking longer than 10 seconds")
	})

	var err error

	// registered before Execute so a panicking template still stops the timer
	defer func() {
		timer.Stop()
		dur := time.Since(started)
		if dur > 10*time.Second {
			logger.WithFields(logrus.Fields{
				"guild_id":      c.GS.ID,
				"executed_from": c.ExecutedFrom,
				"cc_id":         c.Data["CCID"],
				"success":       err == nil,
				"duration":      dur,
			}).Warn("Long template execution finished")
		}
	}()

	nested := c.execUsage != nil
	if !nested {
		c.execUsage = &template.Usage{}
		defer func() { c.execUsage = nil }()
	}

	err = parsed.ExecuteWithUsage(w, c.Data, c.execUsage)
	if allocated := c.execUsage.AllocatedBytes; !nested && allocated > LogAllocAbove {
		fields := logrus.Fields{
			"executed_from": c.ExecutedFrom,
			"cc_id":         c.Data["CCID"],
			"allocated_mb":  allocated >> 20,
			"success":       err == nil,
		}
		if c.GS != nil {
			fields["guild_id"] = c.GS.ID
		}
		logger.WithFields(fields).Warn("Template allocated a lot of memory")
	}

	if c.FixedOutput != "" {
		return c.FixedOutput, nil
	}

	result := buf.String()
	if err != nil {
		if err == io.ErrShortWrite {
			err = errOutputTooBig
		}

		return result, errors.WithMessage(err, "Failed executing template")
	}

	return result, nil
}

// creates a new context frame and returns the old one
func (c *Context) newContextFrame(cs *dstate.ChannelState) *ContextFrame {
	old := c.CurrentFrame
	c.CurrentFrame = &ContextFrame{
		CS:               cs,
		IsNestedTemplate: true,
	}

	return old
}

func (c *Context) ExecuteAndSendWithErrors(source string, channelID int64) error {
	out, err := c.Execute(source)

	// trim whitespace for accurate character count
	out = strings.TrimSpace(out)

	if utf8.RuneCountInString(out) > 2000 {
		out = "Template output for " + c.Name + " was longer than 2k (contact an admin on the server...)"
	}

	// deal with the results
	if err != nil {
		logger.WithField("guild", c.GS.ID).WithError(err).Error("Error executing template: " + c.Name)
		out += "\nAn error caused the execution of the custom command template to stop:\n"
		out += "`" + err.Error() + "`"
	}

	c.SendResponse(out)

	return nil
}

func (c *Context) MessageSend(content string) *discordgo.MessageSend {
	parse := []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers}
	if c.CurrentFrame.MentionEveryone || c.CurrentFrame.MentionHere {
		parse = append(parse, discordgo.AllowedMentionTypeEveryone)
	}

	return &discordgo.MessageSend{
		Content: content,
		AllowedMentions: discordgo.AllowedMentions{
			Parse: parse,
			Roles: c.CurrentFrame.MentionRoles,
		},
	}
}

// SendResponse sends the response and handles reactions and the like
func (c *Context) SendResponse(content string) (m *discordgo.Message, err error) {
	channelID := int64(0)

	sendType := sendMessageGuildChannel
	if c.CurrentFrame.Interaction != nil {
		if c.CurrentFrame.Interaction.RespondedTo {
			sendType = sendMessageInteractionFollowup
			if c.CurrentFrame.Interaction.Deferred {
				sendType = sendMessageInteractionDeferred
			}
		} else {
			sendType = sendMessageInteractionResponse
		}
	} else if c.CurrentFrame.SendResponseInDM || (c.CurrentFrame.CS != nil && c.CurrentFrame.CS.IsPrivate()) {
		sendType = sendMessageDM
		if c.CurrentFrame.CS != nil && c.CurrentFrame.CS.Type == discordgo.ChannelTypeDM {
			channelID = c.CurrentFrame.CS.ID
		} else {
			privChannel, err := common.BotSession.UserChannelCreate(c.MS.User.ID)
			if err != nil {
				return nil, err
			}
			channelID = privChannel.ID
		}
	} else {
		if c.CurrentFrame.CS == nil {
			return nil, nil
		}

		if hasPerms, _ := bot.BotHasPermissionGS(c.GS, c.CurrentFrame.CS.ID, discordgo.PermissionSendMessages); !hasPerms {
			// don't bother sending the response if we dont have perms
			return nil, nil
		}

		channelID = c.CurrentFrame.CS.ID
	}

	msgSend := c.MessageSend("")
	var embeds []*discordgo.MessageEmbed
	embeds = append(embeds, c.CurrentFrame.EmbedsToSend...)
	msgSend.Embeds = embeds
	msgSend.Content = content
	if len(c.CurrentFrame.ComponentsToSend) > 0 {
		msgSend.Components = append(msgSend.Components, c.CurrentFrame.ComponentsToSend...)
		if len(msgSend.Components) > 5 {
			msgSend.Components = msgSend.Components[:5]
		}
	}
	if (len(msgSend.Embeds) == 0 && strings.TrimSpace(content) == "" && len(msgSend.Components) == 0) || (c.CurrentFrame.DelResponse && c.CurrentFrame.DelResponseDelay < 1) {
		// no point in sending the response if it gets deleted immedietely
		return nil, nil
	}
	if sendType == sendMessageDM {
		if err := bot.ValidateDMComponents(msgSend.Components); err != nil {
			return nil, err
		}
		msgSend.Components = bot.DMComponents(c.GS.ID, msgSend.Components, msgSend.Flags)
	}

	if c.CurrentFrame.EphemeralResponse {
		msgSend.Flags |= discordgo.MessageFlagsEphemeral
	}

	var getErr error

	switch sendType {
	case sendMessageInteractionResponse:
		err = common.BotSession.CreateInteractionResponse(c.CurrentFrame.Interaction.ID, c.CurrentFrame.Interaction.Token, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Content:         msgSend.Content,
				Embeds:          msgSend.Embeds,
				AllowedMentions: &msgSend.AllowedMentions,
				Flags:           msgSend.Flags,
			},
		})
		if err == nil {
			c.CurrentFrame.Interaction.RespondedTo = true
			m, getErr = common.BotSession.GetOriginalInteractionResponse(common.BotApplication.ID, c.CurrentFrame.Interaction.Token)
		}
	case sendMessageInteractionFollowup:
		m, err = common.BotSession.CreateFollowupMessage(common.BotApplication.ID, c.CurrentFrame.Interaction.Token, &discordgo.WebhookParams{
			Content:         msgSend.Content,
			Embeds:          msgSend.Embeds,
			AllowedMentions: &msgSend.AllowedMentions,
			Flags:           msgSend.Flags,
		})
	case sendMessageInteractionDeferred:
		m, err = common.BotSession.EditOriginalInteractionResponse(common.BotApplication.ID, c.CurrentFrame.Interaction.Token, &discordgo.WebhookParams{
			Content:         msgSend.Content,
			Embeds:          msgSend.Embeds,
			AllowedMentions: &msgSend.AllowedMentions,
			Flags:           msgSend.Flags,
		})
		if err == nil {
			c.CurrentFrame.Interaction.Deferred = false
		}
	default:
		m, err = common.BotSession.ChannelMessageSendComplex(channelID, msgSend)
	}

	if err != nil {
		logger.WithError(err).Error("Failed sending message")
	} else if getErr != nil {
		logger.WithError(getErr).Error("Failed getting interaction response")
	} else {
		if c.CurrentFrame.DelResponse {
			var maybeToken string
			if c.CurrentFrame.Interaction != nil {
				maybeToken = c.CurrentFrame.Interaction.Token
			}
			MaybeScheduledDeleteMessage(c.GS.ID, channelID, m.ID, c.CurrentFrame.DelResponseDelay, maybeToken)
		}
		if !c.CurrentFrame.EphemeralResponse {
			if len(c.CurrentFrame.AddResponseReactionNames) > 0 {
				go func(names []string) {
					for _, v := range names {
						common.BotSession.MessageReactionAdd(m.ChannelID, m.ID, v)
					}
				}(slices.Clone(c.CurrentFrame.AddResponseReactionNames))
			}

			if c.CurrentFrame.PublishResponse && c.CurrentFrame.CS.Type == discordgo.ChannelTypeGuildNews {
				common.BotSession.ChannelMessageCrosspost(m.ChannelID, m.ID)
			}
		}
	}

	return
}

type sendMessageType uint

const (
	sendMessageGuildChannel sendMessageType = iota
	sendMessageDM
	sendMessageInteractionResponse
	sendMessageInteractionFollowup
	sendMessageInteractionDeferred
)

// SetCooldown Sets a cooldown for a key, returns true if the key is already on cooldown
func (c *Context) SetCooldown(key string, duration time.Duration) bool {
	return templateCooldownTracker.Set(key, duration)
}

// IncreaseCheckCallCounter Returns true if key is above the limit
func (c *Context) IncreaseCheckCallCounter(key string, limit int) bool {
	current, ok := c.Counters[key]
	if !ok {
		current = 0
	}
	current++

	c.Counters[key] = current

	return current > limit
}

// IncreaseCheckCallCounter Returns true if key is above the limit
func (c *Context) IncreaseCheckCallCounterPremium(key string, normalLimit, premiumLimit int) bool {
	current, ok := c.Counters[key]
	if !ok {
		current = 0
	}
	current++

	c.Counters[key] = current

	if c.IsPremium {
		return current > premiumLimit
	}

	return current > normalLimit
}

func (c *Context) IncreaseCheckGenericAPICall() bool {
	if c.ExecutedFrom == ExecutedFromEvalCC {
		return c.IncreaseCheckCallCounter("api_call", 20)
	}
	return c.IncreaseCheckCallCounter("api_call", 100)
}

func (c *Context) LogEntry() *logrus.Entry {
	f := logger.WithFields(logrus.Fields{
		"guild": c.GS.ID,
		"name":  c.Name,
	})

	if c.MS != nil {
		f = f.WithField("user", c.MS.User.ID)
	}

	if c.CurrentFrame.CS != nil {
		f = f.WithField("channel", c.CurrentFrame.CS.ID)
	}

	return f
}

func (c *Context) addContextFunc(name string, f any) {
	if !slices.Contains(c.DisabledContextFuncs, name) {
		c.ContextFuncs[name] = f
	}
}

func baseContextFuncs(c *Context) {
	// Message functions
	c.addContextFunc("deleteMessage", c.tmplDelMessage)
	c.addContextFunc("deleteResponse", c.tmplDelResponse)
	c.addContextFunc("deleteTrigger", c.tmplDelTrigger)

	c.addContextFunc("editMessage", c.tmplEditMessage(true))
	c.addContextFunc("editMessageNoEscape", c.tmplEditMessage(false))
	c.addContextFunc("getMessage", c.tmplGetMessage)
	c.addContextFunc("pinMessage", c.tmplPinMessage(false))
	c.addContextFunc("publishMessage", c.tmplPublishMessage)
	c.addContextFunc("publishResponse", c.tmplPublishResponse)
	c.addContextFunc("unpinMessage", c.tmplPinMessage(true))

	// Message send functions
	c.addContextFunc("sendDM", c.tmplSendDM)

	c.addContextFunc("sendMessage", c.tmplSendMessage(true, false))
	c.addContextFunc("sendMessageNoEscape", c.tmplSendMessage(false, false))
	c.addContextFunc("sendMessageNoEscapeRetID", c.tmplSendMessage(false, true))
	c.addContextFunc("sendMessageRetID", c.tmplSendMessage(true, true))

	c.addContextFunc("sendTemplate", c.tmplSendTemplate)
	c.addContextFunc("sendTemplateDM", c.tmplSendTemplateDM)

	// Reaction functions
	c.addContextFunc("addMessageReactions", c.tmplAddMessageReactions)
	c.addContextFunc("addReactions", c.tmplAddReactions)
	c.addContextFunc("addResponseReactions", c.tmplAddResponseReactions)

	c.addContextFunc("deleteAllMessageReactions", c.tmplDelAllMessageReactions)
	c.addContextFunc("deleteMessageReaction", c.tmplDelMessageReaction)

	// Mention functions
	c.addContextFunc("mentionEveryone", c.tmplMentionEveryone)
	c.addContextFunc("mentionHere", c.tmplMentionHere)
	c.addContextFunc("mentionRole", c.tmplMentionRole)
	c.addContextFunc("mentionRoleName", c.tmplMentionRoleName)
	c.addContextFunc("mentionRoleID", c.tmplMentionRoleID)

	// Role functions
	c.addContextFunc("getRole", c.tmplGetRole)
	c.addContextFunc("getRoleID", c.tmplGetRoleID)
	c.addContextFunc("getRoleName", c.tmplGetRoleName)

	c.addContextFunc("hasRole", c.tmplHasRole)
	c.addContextFunc("hasRoleID", c.tmplHasRoleID)
	c.addContextFunc("hasRoleName", c.tmplHasRoleName)

	c.addContextFunc("targetHasRole", c.tmplTargetHasRole)
	c.addContextFunc("targetHasRoleID", c.tmplTargetHasRoleID)
	c.addContextFunc("targetHasRoleName", c.tmplTargetHasRoleName)

	c.addContextFunc("giveRole", c.tmplGiveRole)
	c.addContextFunc("giveRoleID", c.tmplGiveRoleID)
	c.addContextFunc("giveRoleName", c.tmplGiveRoleName)

	c.addContextFunc("addRole", c.tmplAddRole)
	c.addContextFunc("addRoleID", c.tmplAddRoleID)
	c.addContextFunc("addRoleName", c.tmplAddRoleName)

	c.addContextFunc("takeRole", c.tmplTakeRole)
	c.addContextFunc("takeRoleID", c.tmplTakeRoleID)
	c.addContextFunc("takeRoleName", c.tmplTakeRoleName)

	c.addContextFunc("removeRole", c.tmplRemoveRole)
	c.addContextFunc("removeRoleID", c.tmplRemoveRoleID)
	c.addContextFunc("removeRoleName", c.tmplRemoveRoleName)

	c.addContextFunc("setRoles", c.tmplSetRoles)

	// Permission functions
	c.addContextFunc("hasPermissions", c.tmplHasPermissions)
	c.addContextFunc("hasAnyPermissions", c.tmplHasAnyPermissions)
	c.addContextFunc("targetHasPermissions", c.tmplTargetHasPermissions)
	c.addContextFunc("targetHasAnyPermissions", c.tmplTargetHasAnyPermissions)
	c.addContextFunc("getTargetPermissionsIn", c.tmplGetTargetPermissionsIn)

	// Channel functions
	c.addContextFunc("editChannelName", c.tmplEditChannelName)
	c.addContextFunc("editChannelTopic", c.tmplEditChannelTopic)
	c.addContextFunc("setVoiceStatus", c.tmplSetVoiceStatus)

	c.addContextFunc("getChannel", c.tmplGetChannel)
	c.addContextFunc("getChannelPins", c.tmplGetChannelPins(false))
	c.addContextFunc("getChannelOrThread", c.tmplGetChannelOrThread)
	c.addContextFunc("getPinCount", c.tmplGetChannelPins(true))

	// Member functions
	c.addContextFunc("getMember", c.tmplGetMember)
	c.addContextFunc("getMemberVoiceState", c.tmplGetMemberVoiceState)
	c.addContextFunc("editNickname", c.tmplEditNickname)
	c.addContextFunc("memberAbove", c.tmplMemberAbove)
	c.addContextFunc("memberAboveRole", c.tmplMemberAboveRole)

	// Thread functions
	c.addContextFunc("addThreadMember", c.tmplThreadMemberAdd)
	c.addContextFunc("lockThread", c.tmplLockThread)
	c.addContextFunc("closeThread", c.tmplCloseThread)
	c.addContextFunc("createThread", c.tmplCreateThread)
	c.addContextFunc("deleteThread", c.tmplDeleteThread)
	c.addContextFunc("editThread", c.tmplEditThread)
	c.addContextFunc("getThread", c.tmplGetThread)
	c.addContextFunc("openThread", c.tmplOpenThread)
	c.addContextFunc("removeThreadMember", c.tmplThreadMemberRemove)

	// Forum functions
	c.addContextFunc("createForumPost", c.tmplCreateForumPost)
	c.addContextFunc("deleteForumPost", c.tmplDeleteThread)
	c.addContextFunc("pinForumPost", c.tmplPinForumPost(false))
	c.addContextFunc("unpinForumPost", c.tmplPinForumPost(true))

	// User functions
	c.addContextFunc("currentUserAgeHuman", c.tmplCurrentUserAgeHuman)
	c.addContextFunc("currentUserAgeMinutes", c.tmplCurrentUserAgeMinutes)
	c.addContextFunc("currentUserCreated", c.tmplCurrentUserCreated)

	// RegEx functions
	c.addContextFunc("reFind", c.reFind)
	c.addContextFunc("reFindAll", c.reFindAll)
	c.addContextFunc("reFindAllSubmatches", c.reFindAllSubmatches)
	c.addContextFunc("reReplace", c.reReplace)
	c.addContextFunc("reSplit", c.reSplit)

	// Miscellaneous functions
	c.addContextFunc("onlineCount", c.tmplOnlineCount)
	c.addContextFunc("onlineCountBots", c.tmplOnlineCountBots)

	c.addContextFunc("sleep", c.tmplSleep)
	c.addContextFunc("sort", c.tmplSort)
	c.addContextFunc("hash", c.tmplSha256)
	c.addContextFunc("decodeBase64", c.tmplDecodeBase64)
	c.addContextFunc("encodeBase64", c.tmplEncodeBase64)
}

type limitedWriter struct {
	W io.Writer
	N int64
	i int64
}

func (l *limitedWriter) Write(p []byte) (n int, err error) {
	noLeadingWhitespace := trimLeftSpace(p)
	if l.N == l.i {
		if len(noLeadingWhitespace) < 1 {
			return 0, nil
		} else {
			p = noLeadingWhitespace
		}
	}

	if l.N <= 0 {
		swErr := io.ErrShortWrite
		if len(noLeadingWhitespace) < 1 {
			swErr = nil
		}
		return 0, swErr
	}
	if int64(len(p)) > l.N {
		var cut []byte
		p, cut = p[0:l.N], p[l.N:]
		if len(bytes.TrimSpace(cut)) > 0 {
			err = io.ErrShortWrite
		}
	}
	n, er := l.W.Write(p)
	if er != nil {
		err = er
	}
	l.N -= int64(n)
	return n, err
}

var asciiSpace = [256]uint8{'\t': 1, '\n': 1, '\v': 1, '\f': 1, '\r': 1, ' ': 1}

func trimLeftSpace(s []byte) []byte {
	// Fast path for ASCII: look for the first ASCII non-space byte
	start := 0
	for ; start < len(s); start++ {
		c := s[start]
		if c >= utf8.RuneSelf {
			// If we run into a non-ASCII byte, fall back to the
			// slower unicode-aware method on the remaining bytes
			return bytes.TrimLeftFunc(s[start:], unicode.IsSpace)
		}
		if asciiSpace[c] == 0 {
			break
		}
	}

	return s[start:]
}

// LimitWriter works like io.LimitReader. It writes at most n bytes
// to the underlying Writer. It returns io.ErrShortWrite if more than n
// bytes are attempted to be written, unless those bytes are exclusively
// whitespace, in which case it will not write them and return without error.
// It will not write leading whitespace.
func LimitWriter(w io.Writer, n int64) io.Writer {
	return &limitedWriter{W: w, N: n, i: n}
}

func MaybeScheduledDeleteMessage(guildID, channelID, messageID int64, delaySeconds int, token string) {
	if delaySeconds > 10 && token == "" {
		err := scheduledevents2.ScheduleDeleteMessages(guildID, channelID, scheduledevents2.After(int64(delaySeconds), time.Second), messageID)
		if err != nil {
			logger.WithError(err).Error("failed scheduling message deletion")
		}
	} else {
		if delaySeconds > 10 {
			delaySeconds = 10
		}
		go func() {
			if delaySeconds > 0 {
				time.Sleep(time.Duration(delaySeconds) * time.Second)
			}

			if token != "" {
				if messageID != 0 {
					common.BotSession.DeleteFollowupMessage(common.BotApplication.ID, token, messageID)
				} else {
					common.BotSession.DeleteInteractionResponse(common.BotApplication.ID, token)
				}
				return
			}
			bot.MessageDeleteQueue.DeleteMessages(guildID, channelID, messageID)
		}()
	}
}

func isContainer(v any) bool {
	if _, ok := v.(*ComponentBuilder); ok {
		return true
	}
	rv, _ := indirect(reflect.ValueOf(v))
	switch rv.Kind() {
	case reflect.Array, reflect.Slice, reflect.Map:
		return true
	default:
		return false
	}
}

// cycleTarget is the container a value is being inserted into. Inserting creates a cycle exactly when
// the inserted value can reach the container again: the same map or builder, or a slice over the same
// backing array that covers one of the written slots, since appending into spare capacity writes into
// every slice sharing that array.
type cycleTarget struct {
	mapPtr  uintptr
	builder *ComponentBuilder
	arrPtr  uintptr
	minIdx  int
}

func mapTarget(m any) cycleTarget {
	return cycleTarget{mapPtr: reflect.ValueOf(m).Pointer()}
}

func sliceTarget(s reflect.Value, firstWritten int) cycleTarget {
	return cycleTarget{arrPtr: s.Pointer(), minIdx: firstWritten}
}

func builderTarget(b *ComponentBuilder, firstWritten int) cycleTarget {
	return cycleTarget{builder: b, arrPtr: reflect.ValueOf(b.Values).Pointer(), minIdx: firstWritten}
}

// insertCycleChecker walks inserted values once each, remembering every container it has walked so a
// heavily aliased value stays linear. Values that were already in the receiver aren't walked again, so
// building a large slice or dict one element at a time costs only the elements added.
type insertCycleChecker struct {
	target   *cycleTarget
	done     map[any]struct{}
	steps    int
	maxSteps int
}

var (
	errCycle        = errors.New("encountered a cycle: a value can't contain itself")
	errTooManySteps = errors.New("value is too large to check")
)

func canHoldContainer(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Interface, reflect.Map, reflect.Slice, reflect.Array, reflect.Pointer:
		return true
	}
	return false
}

func (c *insertCycleChecker) walk(v reflect.Value) error {
	c.steps++
	if c.maxSteps > 0 && c.steps > c.maxSteps {
		return errTooManySteps
	}

	if v.IsValid() && v.CanInterface() {
		if builder, ok := v.Interface().(*ComponentBuilder); ok && builder != nil {
			if c.target != nil && c.target.builder == builder {
				return errCycle
			}
			return c.once(builder, func() error {
				return c.walk(reflect.ValueOf(builder.Values))
			})
		}
	}

	v, _ = indirect(v)
	switch v.Kind() {
	case reflect.Map:
		if c.target != nil && c.target.mapPtr != 0 && v.Pointer() == c.target.mapPtr {
			return errCycle
		}
		checkKeys := canHoldContainer(v.Type().Key())
		if v.Len() == 0 || !checkKeys && !canHoldContainer(v.Type().Elem()) {
			return nil
		}
		return c.once(v.Pointer(), func() error {
			it := v.MapRange()
			for it.Next() {
				if checkKeys {
					if err := c.walk(it.Key()); err != nil {
						return err
					}
				}
				if err := c.walk(it.Value()); err != nil {
					return err
				}
			}
			return nil
		})
	case reflect.Slice:
		if c.target != nil && c.target.arrPtr != 0 && v.Len() > 0 && v.Pointer() == c.target.arrPtr && v.Len() > c.target.minIdx {
			return errCycle
		}
		if v.Len() == 0 || !canHoldContainer(v.Type().Elem()) {
			return nil
		}
		return c.once(sliceIdentity{v.Pointer(), v.Len()}, func() error {
			return c.walkElems(v)
		})
	case reflect.Array:
		if !canHoldContainer(v.Type().Elem()) {
			return nil
		}
		return c.walkElems(v)
	}
	return nil
}

type sliceIdentity struct {
	ptr uintptr
	len int
}

func (c *insertCycleChecker) walkElems(v reflect.Value) error {
	for i := 0; i < v.Len(); i++ {
		if err := c.walk(v.Index(i)); err != nil {
			return err
		}
	}
	return nil
}

func (c *insertCycleChecker) once(key any, walk func() error) error {
	if _, ok := c.done[key]; ok {
		return nil
	}
	c.done[key] = struct{}{}
	return walk()
}

// checkInsertCycle reports whether inserting values into target would make it contain itself.
func checkInsertCycle(target cycleTarget, values ...any) error {
	c := &insertCycleChecker{target: &target, done: make(map[any]struct{})}
	for _, v := range values {
		if !isContainer(v) {
			continue
		}
		if err := c.walk(reflect.ValueOf(v)); err != nil {
			return template.UncatchableError(err)
		}
	}
	return nil
}

// countWalkSteps is the work checkInsertCycle does for values, stopping at limit.
func countWalkSteps(limit int, values ...reflect.Value) int {
	c := &insertCycleChecker{done: make(map[any]struct{}), maxSteps: limit}
	for _, v := range values {
		if c.walk(v) != nil {
			break
		}
	}
	return c.steps
}

// detectCyclicValue walks all of v looking for a container that contains itself. Only needed where an
// edit can land anywhere inside a value, so the inserted value can't be checked against one receiver.
func detectCyclicValue(v any) error {
	inProgress := make(map[any]struct{})
	done := make(map[any]struct{})

	var check func(v reflect.Value) error
	visit := func(key any, walk func() error) error {
		if _, ok := done[key]; ok {
			return nil
		}
		if _, ok := inProgress[key]; ok {
			return errCycle
		}
		inProgress[key] = struct{}{}
		err := walk()
		delete(inProgress, key)
		if err == nil {
			done[key] = struct{}{}
		}
		return err
	}
	elems := func(v reflect.Value) error {
		for i := 0; i < v.Len(); i++ {
			if err := check(v.Index(i)); err != nil {
				return err
			}
		}
		return nil
	}
	check = func(v reflect.Value) error {
		if v.IsValid() && v.CanInterface() {
			if builder, ok := v.Interface().(*ComponentBuilder); ok && builder != nil {
				return visit(builder, func() error { return check(reflect.ValueOf(builder.Values)) })
			}
		}
		v, _ = indirect(v)
		switch v.Kind() {
		case reflect.Map:
			checkKeys := canHoldContainer(v.Type().Key())
			if v.Len() == 0 || !checkKeys && !canHoldContainer(v.Type().Elem()) {
				return nil
			}
			return visit(v.Pointer(), func() error {
				it := v.MapRange()
				for it.Next() {
					if checkKeys {
						if err := check(it.Key()); err != nil {
							return err
						}
					}
					if err := check(it.Value()); err != nil {
						return err
					}
				}
				return nil
			})
		case reflect.Slice:
			if v.Len() == 0 || !canHoldContainer(v.Type().Elem()) {
				return nil
			}
			return visit(sliceIdentity{v.Pointer(), v.Len()}, func() error { return elems(v) })
		case reflect.Array:
			if !canHoldContainer(v.Type().Elem()) {
				return nil
			}
			return elems(v)
		}
		return nil
	}
	return check(reflect.ValueOf(v))
}

type Dict map[any]any

func (d Dict) Set(key any, value any) (string, error) {
	if key == nil {
		return "", errors.New("key cannot be nil")
	}
	d[key] = value
	if err := checkInsertCycle(mapTarget(d), key, value); err != nil {
		delete(d, key)
		return "", err
	}
	return "", nil
}

func (d Dict) Merge(d2 Dict) (string, error) {
	target := mapTarget(d)
	for k, v := range d2 {
		if err := checkInsertCycle(target, k, v); err != nil {
			return "", err
		}
	}
	maps.Copy(d, d2)
	return "", nil
}

func (d Dict) Get(key any) any {
	out, ok := d[key]
	if !ok {
		switch key.(type) {
		case int:
			out = d[ToInt64(key)]
		case int64:
			out = d[tmplToInt(key)]
		}
	}
	return out
}

func (d Dict) Del(key any) string {
	delete(d, key)
	return ""
}

func (d Dict) HasKey(k any) (ok bool) {
	_, ok = d[k]
	return
}

func (d Dict) MarshalJSON() ([]byte, error) {
	md := make(map[string]any)

	for k, v := range d {
		if k == nil {
			return nil, errors.New("key is nil, cannot parse to json")
		}
		krv := reflect.ValueOf(k)
		switch krv.Kind() {
		case reflect.String:
			md[krv.String()] = v
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			md[strconv.FormatInt(krv.Int(), 10)] = v
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			md[strconv.FormatUint(krv.Uint(), 10)] = v
		default:
			return nil, fmt.Errorf("cannot encode dict with key type %s; only string and integer keys are supported", krv.Type())
		}
	}
	return json.Marshal(md)
}

type SDict map[string]any

func (d SDict) Set(key string, value any) (string, error) {
	if err := checkInsertCycle(mapTarget(d), value); err != nil {
		return "", err
	}
	d[key] = value
	return "", nil
}

func (d SDict) Get(key string) any {
	return d[key]
}

func (d SDict) Del(key string) string {
	delete(d, key)
	return ""
}

func (d SDict) Merge(d2 SDict) (string, error) {
	target := mapTarget(d)
	for _, v := range d2 {
		if err := checkInsertCycle(target, v); err != nil {
			return "", err
		}
	}
	maps.Copy(d, d2)
	return "", nil
}

func (d SDict) HasKey(k string) (ok bool) {
	_, ok = d[k]
	return
}

type Slice []any

func (s Slice) Append(item any) (any, error) {
	if len(s)+1 > MaxSliceLength {
		return nil, errors.New("resulting slice exceeds slice size limit")
	}

	var result reflect.Value
	if item == nil {
		result = reflect.Append(reflect.ValueOf(&s).Elem(), reflect.Zero(reflect.TypeFor[any]()))
	} else {
		result = reflect.Append(reflect.ValueOf(&s).Elem(), reflect.ValueOf(item))
	}

	if err := checkInsertCycle(sliceTarget(result, len(s)), item); err != nil {
		return "", err
	}
	return result.Interface(), nil
}

func (s Slice) Set(index int, item any) (string, error) {
	if index >= len(s) {
		return "", errors.New("Index out of bounds")
	}

	previous := s[index]
	s[index] = item
	if err := checkInsertCycle(sliceTarget(reflect.ValueOf(s), index), item); err != nil {
		s[index] = previous
		return "", err
	}
	return "", nil
}

func (s Slice) AppendSlice(slice any) (any, error) {
	val, _ := indirect(reflect.ValueOf(slice))
	switch val.Kind() {
	case reflect.Slice, reflect.Array:
	// this is valid
	default:
		return nil, errors.New("value passed is not an array or slice")
	}

	if len(s)+val.Len() > MaxSliceLength {
		return nil, errors.New("resulting slice exceeds slice size limit")
	}

	result := reflect.ValueOf(&s).Elem()
	added := make([]any, 0, val.Len())
	for i := 0; i < val.Len(); i++ {
		elem := val.Index(i).Interface()
		if elem == nil {
			result = reflect.Append(result, reflect.Zero(reflect.TypeFor[any]()))
		} else {
			result = reflect.Append(result, reflect.ValueOf(elem))
			added = append(added, elem)
		}
	}
	if err := checkInsertCycle(sliceTarget(result, len(s)), added...); err != nil {
		return "", err
	}
	return result.Interface(), nil
}

func (s Slice) StringSlice(flag ...bool) any {
	strict := false
	if len(flag) > 0 {
		strict = flag[0]
	}

	StringSlice := make([]string, 0, len(s))

	for _, Sliceval := range s {
		switch t := Sliceval.(type) {
		case string:
			StringSlice = append(StringSlice, t)

		case fmt.Stringer:
			if strict {
				return nil
			}
			StringSlice = append(StringSlice, t.String())

		default:
			if strict {
				return nil
			}
		}
	}

	return StringSlice
}

type ModalBuilder struct {
	Title      string
	CustomID   string
	Components []discordgo.TopLevelComponent
}

func (s *ModalBuilder) Set(key string, value any) (*ModalBuilder, error) {
	switch key {
	case "title":
		s.Title = ToString(value)
	case "custom_id":
		cID, err := validateCustomID(ToString(value), nil)
		if err != nil {
			return nil, err
		}
		s.CustomID = cID
	case "components":
		val, _ := indirect(reflect.ValueOf(value))
		s.Components = make([]discordgo.TopLevelComponent, 0)
		if val.Kind() == reflect.Slice {
			for i := 0; i < val.Len(); i++ {
				_, err := s.addComponent(val.Index(i).Interface())
				if err != nil {
					return nil, err
				}
			}
		} else {
			return nil, errors.New("components must be a slice of Labels or TextFields")
		}
	default:
		return nil, errors.New("invalid key, accepted keys are: title, custom_id, components")
	}
	return s, nil
}

func (s *ModalBuilder) addComponent(comp any) (*ModalBuilder, error) {
	if len(s.Components) == 5 {
		return nil, errors.New("modal builder can only have maximum 5 top level components")
	}

	if comp, ok := comp.(discordgo.TopLevelComponent); ok {
		if !comp.IsModalSupported() {
			return nil, errors.New("invalid top level component passed to modal builder")
		}
		s.Components = append(s.Components, comp)
	} else {
		return nil, errors.New("invalid top level component passed to modal builder")
	}

	return s, nil
}

func (s *ModalBuilder) AddComponents(comps ...any) (*ModalBuilder, error) {
	for _, comp := range comps {
		val, _ := indirect(reflect.ValueOf(comp))
		if val.Kind() == reflect.Slice {
			for i := 0; i < val.Len(); i++ {
				_, err := s.addComponent(val.Index(i).Interface())
				if err != nil {
					return nil, err
				}
			}
		} else {
			_, err := s.addComponent(comp)
			if err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

func (s *ModalBuilder) toModal() (*discordgo.InteractionResponse, error) {
	return &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseModal,
		Data: &discordgo.InteractionResponseData{
			Title:      s.Title,
			CustomID:   s.CustomID,
			Components: s.Components,
		},
	}, nil
}

type ComponentBuilder struct {
	Components []string
	Values     []any
}

func (s *ComponentBuilder) Add(key string, value any) (any, error) {
	if len(s.Components)+1 > MaxSliceLength {
		return nil, errors.New("resulting slice exceeds slice size limit")
	}

	s.Components = append(s.Components, key)
	s.Values = append(s.Values, value)

	if err := checkInsertCycle(builderTarget(s, len(s.Values)-1), value); err != nil {
		s.Components = s.Components[:len(s.Components)-1]
		s.Values = s.Values[:len(s.Values)-1]
		return "", err
	}
	return "", nil
}

func (s *ComponentBuilder) AddSlice(key string, slice any) (any, error) {
	val, _ := indirect(reflect.ValueOf(slice))
	switch val.Kind() {
	case reflect.Slice, reflect.Array:
	// this is valid

	default:
		return nil, errors.New("value passed is not an array or slice")
	}

	if len(s.Components)+val.Len() > MaxSliceLength {
		return nil, errors.New("resulting slice exceeds slice size limit")
	}

	firstNew := len(s.Values)
	result := reflect.ValueOf(&s.Values).Elem()
	added := make([]any, 0, val.Len())
	for i := 0; i < val.Len(); i++ {
		s.Components = append(s.Components, key)
		elem := val.Index(i).Interface()
		if elem == nil {
			result = reflect.Append(result, reflect.Zero(reflect.TypeFor[any]()))
		} else {
			result = reflect.Append(result, reflect.ValueOf(elem))
			added = append(added, elem)
		}
	}
	s.Values = result.Interface().([]any)

	if err := checkInsertCycle(builderTarget(s, firstNew), added...); err != nil {
		s.Components = s.Components[:firstNew]
		s.Values = s.Values[:firstNew]
		return "", err
	}

	return "", nil
}

func (s *ComponentBuilder) Merge(toMerge *ComponentBuilder) (any, error) {
	if len(s.Components)+len(toMerge.Components) > MaxSliceLength {
		return nil, errors.New("resulting slice exceeds slice size limit")
	}

	components, values := toMerge.Components, toMerge.Values
	for i, k := range components {
		if _, err := s.Add(k, values[i]); err != nil {
			return "", err
		}
	}

	return "", nil
}

func (s *ComponentBuilder) Get(key string) (result []any) {
	for i, k := range s.Components {
		if k == key {
			result = append(result, s.Values[i])
		}
	}
	return
}

func (s *ComponentBuilder) Set(customID string, component any) (string, error) {
	if component == nil {
		return "", errors.New("no component provided")
	}

	if err := s.editByCustomID(customID, &componentEdit{replacement: component}); err != nil {
		return "", err
	}

	if isContainer(component) {
		if err := detectCyclicValue(s.Values); err != nil {
			return "", template.UncatchableError(err)
		}
	}
	return "", nil
}

func (s *ComponentBuilder) Del(customID string) (string, error) {
	return "", s.editByCustomID(customID, &componentEdit{})
}

func (s *ComponentBuilder) ToComplexMessage() (*discordgo.MessageSend, error) {
	msg := &discordgo.MessageSend{
		AllowedMentions: discordgo.AllowedMentions{
			Parse: []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers},
		},
		Flags: discordgo.MessageFlagsIsComponentsV2,
	}

	componentArgs := &ComponentBuilder{}
	for i, key := range s.Components {
		val := s.Values[i]

		switch strings.ToLower(key) {
		case "allowed_mentions":
			if val == nil {
				msg.AllowedMentions = discordgo.AllowedMentions{}
				continue
			}
			parsed, err := parseAllowedMentions(val)
			if err != nil {
				return nil, err
			}
			msg.AllowedMentions = *parsed
		case "reply":
			msgID := ToInt64(val)
			if msgID <= 0 {
				return nil, errors.New(fmt.Sprintf("invalid message id '%s' provided to reply.", ToString(val)))
			}
			msg.Reference = &discordgo.MessageReference{
				MessageID: msgID,
			}
		case "silent":
			if val == nil || val == false {
				continue
			}
			msg.Flags |= discordgo.MessageFlagsSuppressNotifications
		case "ephemeral":
			if val == nil || val == false {
				continue
			}
			msg.Flags |= discordgo.MessageFlagsEphemeral
		case "suppress_embeds":
			if val == nil || val == false {
				continue
			}
			msg.Flags |= discordgo.MessageFlagsSuppressEmbeds
		default:
			componentArgs.Add(key, val)
		}
	}

	if len(componentArgs.Components) > 0 {
		components, err := CreateComponentArray(&msg.Files, componentArgs)
		if err != nil {
			return nil, err
		}

		err = validateTopLevelComponentsCustomIDs(components, nil)
		if err != nil {
			return nil, err
		}

		msg.Components = components
	}
	return msg, nil
}

func withOutputLimit(f func(...any) string, limit int) func(...any) (string, error) {
	return func(args ...any) (string, error) {
		if exceedsSerializedSize(sizeModeFormat, limit, args...) {
			return "", fmt.Errorf("string grew too long (max %d)", limit)
		}
		out := f(args...)
		if len(out) > limit {
			return "", fmt.Errorf("string grew too long: length %d (max %d)", len(out), limit)
		}
		return out, nil
	}
}

// formatPadding sums the widths and precisions in a printf format, which fmt pads the output to
// however small the arguments are.
func formatPadding(format string, args []any) int {
	starValue := 0
	for _, arg := range args {
		rv := reflect.ValueOf(arg)
		var n int64
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n = rv.Int()
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			n = int64(min(rv.Uint(), math.MaxInt32))
		default:
			continue
		}
		if n < 0 {
			n = -n
		}
		starValue = max(starValue, int(min(n, math.MaxInt32)))
	}

	skipArgIndex := func(i int) int {
		if i < len(format) && format[i] == '[' {
			if end := strings.IndexByte(format[i:], ']'); end >= 0 {
				return i + end + 1
			}
		}
		return i
	}
	readNumber := func(i int) (int, int) {
		n := 0
		for ; i < len(format) && format[i] >= '0' && format[i] <= '9'; i++ {
			n = min(n*10+int(format[i]-'0'), math.MaxInt32)
		}
		return n, i
	}

	total := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		for i < len(format) && strings.IndexByte("+-# 0", format[i]) >= 0 {
			i++
		}

		for part := 0; part < 2; part++ {
			i = skipArgIndex(i)
			if i < len(format) && format[i] == '*' {
				total += starValue
				i++
			} else {
				var n int
				n, i = readNumber(i)
				total += n
			}
			i = skipArgIndex(i)
			if part == 1 || i >= len(format) || format[i] != '.' {
				break
			}
			i++
		}
	}
	return total
}

func withOutputLimitF(f func(string, ...any) string, limit int) func(string, ...any) (string, error) {
	return func(format string, args ...any) (string, error) {
		budget := limit - len(format)
		if padding := formatPadding(format, args); padding > 0 {
			budget -= padding * formatLeaves(budget/padding, args...)
		}
		if budget < 0 || exceedsSerializedSize(sizeModeFormat, budget, args...) {
			return "", fmt.Errorf("string grew too long (max %d)", limit)
		}
		out := f(format, args...)
		if len(out) > limit {
			return "", fmt.Errorf("string grew too long: length %d (max %d)", len(out), limit)
		}
		return out, nil
	}
}
