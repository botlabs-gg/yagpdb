package bot

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"emperror.dev/errors"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/bwmarrin/snowflake"
	"github.com/mediocregopher/radix/v3"
	"github.com/patrickmn/go-cache"
)

var (
	Cache = cache.New(time.Minute, time.Minute)
)

func init() {
	// Discord epoch
	snowflake.Epoch = 1420070400000

	pubsub.FilterFunc = func(guildID int64) (handle bool) {
		if guildID == -1 || ReadyTracker.IsGuildShardReady(guildID) {
			return true
		}

		return false
	}

	discordgo.RoleMemberCountFetcher = RoleMemberCount
}

func ContextSession(ctx context.Context) *discordgo.Session {
	return ctx.Value(common.ContextKeyDiscordSession).(*discordgo.Session)
}

func SendDM(user int64, msg string) error {
	if strings.TrimSpace(msg) == "" {
		return nil
	}

	channel, err := common.BotSession.UserChannelCreate(user)
	if err != nil {
		return err
	}

	_, err = common.BotSession.ChannelMessageSend(channel.ID, msg)
	return err
}

func SendDMEmbed(user int64, embed *discordgo.MessageEmbed) error {
	channel, err := common.BotSession.UserChannelCreate(user)
	if err != nil {
		return err
	}

	_, err = common.BotSession.ChannelMessageSendEmbed(channel.ID, embed)
	return err
}

func SendDMEmbedList(user int64, embeds []*discordgo.MessageEmbed) error {
	channel, err := common.BotSession.UserChannelCreate(user)
	if err != nil {
		return err
	}
	_, err = common.BotSession.ChannelMessageSendEmbedList(channel.ID, embeds)
	return err
}

func SendDMComplexMessage(user int64, msg *discordgo.MessageSend) error {
	channel, err := common.BotSession.UserChannelCreate(user)
	if err != nil {
		return err
	}
	_, err = common.BotSession.ChannelMessageSendComplex(channel.ID, msg)
	return err
}

var (
	ErrStartingUp      = errors.New("Starting up, caches are being filled...")
	ErrGuildNotFound   = errors.New("Guild not found")
	ErrChannelNotFound = errors.New("Channel not found")
)

// AdminOrPerm is the same as AdminOrPermMS but only required a member ID
func AdminOrPerm(guildID int64, channelID int64, userID int64, needed int64) (bool, error) {
	// Ensure the member is in state
	ms, err := GetMember(guildID, userID)
	if err != nil {
		return false, err
	}

	return AdminOrPermMS(guildID, channelID, ms, needed)
}

// AdminOrPermMS checks if the provided member has all of the needed permissions or is a admin
func AdminOrPermMS(guildID int64, channelID int64, ms *dstate.MemberState, needed int64) (bool, error) {
	guild := State.GetGuild(guildID)
	if guild == nil {
		return false, ErrGuildNotFound
	}

	perms, err := guild.GetMemberPermissions(channelID, ms.User.ID, ms.Member.Roles)
	if err != nil {
		return false, err
	}

	return isAdminOrHasPerms(perms, needed), nil
}

// AdminOrPermInteraction is the same as AdminOrPermMS but for the member that triggered the interaction,
// which also works in channels the bot cannot view
func AdminOrPermInteraction(interaction *discordgo.Interaction, needed int64) (bool, error) {
	guild := State.GetGuild(interaction.GuildID)
	if guild == nil {
		return false, ErrGuildNotFound
	}

	member := interaction.Member
	if guild.GetChannelOrThread(interaction.ChannelID) != nil {
		return AdminOrPermMS(guild.ID, interaction.ChannelID, dstate.MemberStateFromMember(member), needed)
	}

	serverPerms := dstate.CalculateBasePermissions(guild.ID, guild.OwnerID, guild.Roles, member.User.ID, member.Roles)
	return isAdminOrHasPerms(dstate.InteractionPermissions(member.Permissions, serverPerms), needed), nil
}

func isAdminOrHasPerms(perms int64, needed int64) bool {
	if needed != 0 && perms&needed == needed {
		return true
	}

	return perms&(discordgo.PermissionManageGuild|discordgo.PermissionAdministrator) != 0
}

// RoleMemberCount returns the number of members with the role, the counts of all roles in a guild are cached together for a minute
func RoleMemberCount(guildID, roleID int64) (int, error) {
	// discord leaves the everyone role out of the counts
	if roleID == guildID {
		gs := State.GetGuild(guildID)
		if gs == nil {
			return 0, ErrGuildNotFound
		}

		return int(gs.MemberCount), nil
	}

	key := "role_member_counts:" + discordgo.StrID(guildID)
	if counts, ok := Cache.Get(key); ok {
		return counts.(map[int64]int)[roleID], nil
	}

	counts, err := common.BotSession.GuildRoleMemberCounts(guildID)
	if err != nil {
		return 0, err
	}

	Cache.Set(key, counts, time.Minute)
	return counts[roleID], nil
}

func SnowflakeToTime(i int64) time.Time {
	flake := snowflake.ID(i)
	t := time.Unix(flake.Time()/1000, 0)
	return t
}

func SetStatus(activityType, statusType, statusText, streamingUrl string) {
	if statusText == "" {
		statusText = common.VERSION + " :)"
	}
	err1 := common.RedisPool.Do(radix.Cmd(nil, "SET", "status_activity_type", activityType))
	err2 := common.RedisPool.Do(radix.Cmd(nil, "SET", "status_type", statusType))
	err3 := common.RedisPool.Do(radix.Cmd(nil, "SET", "status_text", statusText))
	err4 := common.RedisPool.Do(radix.Cmd(nil, "SET", "status_streaming_url", streamingUrl))

	if err1 != nil {
		logger.WithError(err1).Error("failed setting bot status in redis")
	}

	if err2 != nil {
		logger.WithError(err2).Error("failed setting bot status in redis")
	}

	if err3 != nil {
		logger.WithError(err3).Error("failed setting bot status in redis")
	}

	if err4 != nil {
		logger.WithError(err4).Error("failed setting bot status in redis")
	}

	pubsub.Publish("bot_status_changed", -1, nil)
}

func updateAllShardStatuses() {
	for _, v := range ShardManager.Sessions {
		RefreshStatus(v)
	}

}

// BotProbablyHasPermission returns true if its possible that the bot has the following permission,
// it also returns true if the bot member could not be found or if the guild is not in state (hence, probably)
func BotHasPermission(guildID int64, channelID int64, permission int64) (bool, error) {
	gs := State.GetGuild(guildID)
	if gs == nil {
		return false, ErrGuildNotFound
	}

	return BotHasPermissionGS(gs, channelID, permission)
}

// BotProbablyHasPermissionGS is the same as BotProbablyHasPermission but with a guildstate instead of guildid
func BotHasPermissionGS(gs *dstate.GuildSet, channelID int64, permission int64) (bool, error) {
	ms, err := GetMember(gs.ID, common.BotUser.ID)
	if err != nil {
		logger.WithError(err).WithField("guild", gs.ID).Error("bot isnt a member of a guild?")
		return false, err
	}

	perms, err := gs.GetMemberPermissions(channelID, ms.User.ID, ms.Member.Roles)
	if err != nil {
		if is, _ := dstate.IsChannelNotFound(err); is {
			// we silently ignore unknown channels
			err = nil
		} else {
			logger.WithError(err).WithField("guild", gs.ID).Error("Failed checking perms")
			return false, err
		}
	}

	if perms&int64(permission) == int64(permission) {
		return true, err
	}

	if perms&discordgo.PermissionAdministrator == discordgo.PermissionAdministrator {
		return true, err
	}

	return false, err
}

func BotPermissions(gs *dstate.GuildSet, channelID int64) (int64, error) {
	ms, err := GetMember(gs.ID, common.BotUser.ID)
	if err != nil {
		return 0, err
	}

	perms, err := gs.GetMemberPermissions(channelID, ms.User.ID, ms.Member.Roles)
	if err != nil {
		return 0, err
	}

	return int64(perms), nil
}

const (
	// DMServerInfoCustomIDPrefix is a prefix of the others, so it is matched last.
	DMServerInfoCustomIDPrefix  = "DM_"
	DMReportCustomIDPrefix      = "DM_REPORT_"
	DMDeleteCustomIDPrefix      = "DM_DELETE_"
	DMReportModalCustomIDPrefix = "DM_REPORT_MODAL_"
)

// dmButtonRow is the row appended to every dm the bot sends on a server's
// behalf. It is always last and always present, so a recipient can always see
// where a dm came from, and report it when reporting is configured.
func dmButtonRow(guildID int64, extraButtons ...discordgo.InteractiveComponent) discordgo.ActionsRow {
	buttons := []discordgo.InteractiveComponent{
		discordgo.Button{
			Style:    discordgo.SecondaryButton,
			Emoji:    &discordgo.ComponentEmoji{Name: "ℹ️"},
			CustomID: fmt.Sprintf("%s%d", DMServerInfoCustomIDPrefix, guildID),
		},
		discordgo.Button{
			Style:    discordgo.DangerButton,
			Emoji:    &discordgo.ComponentEmoji{Name: "🗑️"},
			CustomID: fmt.Sprintf("%s%d", DMDeleteCustomIDPrefix, guildID),
		},
	}

	if confDMReportChannel.GetInt() != 0 {
		buttons = append(buttons, discordgo.Button{
			Style:    discordgo.SecondaryButton,
			Emoji:    &discordgo.ComponentEmoji{Name: "⚠️"},
			CustomID: fmt.Sprintf("%s%d", DMReportCustomIDPrefix, guildID),
		})
	}

	return discordgo.ActionsRow{Components: append(buttons, extraButtons...)}
}

// GenerateDMButtons returns just the dm button row, for callers that build a
// message with no components of their own.
func GenerateDMButtons(guildID int64) []discordgo.TopLevelComponent {
	return []discordgo.TopLevelComponent{dmButtonRow(guildID)}
}

const (
	// Action row limit without the components v2 flag.
	MaxLegacyTopLevelComponents = 5

	// With that flag there is no top level limit, only a total.
	MaxComponentsV2Total = 40
)

// ErrInteractiveComponentsInDM is returned when a dm is built with something a
// recipient could interact with. A dm carries no server context for a component
// to act in, so besides link buttons the bot's own row must be the only thing to press.
var ErrInteractiveComponentsInDM = errors.New("only link buttons can be sent in a DM, other buttons, select menus and interactive components cannot")

// ValidateDMComponents rejects components carrying anything interactive other
// than link buttons, including rows nested in a container and the accessory on a section.
func ValidateDMComponents(components []discordgo.TopLevelComponent) error {
	if hasInteractiveComponents(components) {
		return ErrInteractiveComponentsInDM
	}

	return nil
}

// Adds Info, Delete and Report to a sent DM from the bot, always as the last
// action row. When there is no room, the message's own action rows are clipped
// from the end to make some. Extra buttons are the bot's own, so they are
// exempt from ValidateDMComponents.
func DMComponents(guildID int64, components []discordgo.TopLevelComponent, flags discordgo.MessageFlags, extraButtons ...discordgo.InteractiveComponent) []discordgo.TopLevelComponent {
	row := dmButtonRow(guildID, extraButtons...)

	if flags&discordgo.MessageFlagsIsComponentsV2 != 0 {
		// The body is carried in components too, so action rows go before it does.
		rowSize := countComponents([]discordgo.TopLevelComponent{row})
		for len(components) > 0 && countComponents(components)+rowSize > MaxComponentsV2Total {
			if i := lastActionRowIndex(components); i != -1 {
				components = slices.Delete(slices.Clone(components), i, i+1)
			} else {
				components = components[:len(components)-1]
			}
		}

		return append(components, row)
	}

	if len(components) >= MaxLegacyTopLevelComponents {
		components = components[:MaxLegacyTopLevelComponents-1]
	}

	return append(components, row)
}

func lastActionRowIndex(components []discordgo.TopLevelComponent) int {
	for i, component := range slices.Backward(components) {
		if component.Type() == discordgo.ActionsRowComponent {
			return i
		}
	}

	return -1
}

// countComponents totals the tree the way discord does, nested ones included.
func countComponents(components []discordgo.TopLevelComponent) int {
	total := 0

	for _, component := range components {
		total++

		switch v := derefComponent(component).(type) {
		case discordgo.ActionsRow:
			total += len(v.Components)
			for _, inner := range v.Components {
				total += overflowMenuItemCount(inner)
			}
		case discordgo.Container:
			total += countComponents(v.Components)
		case discordgo.Collapsible:
			for _, item := range v.Items {
				total += countComponents(item.Components)
			}
		case discordgo.Section:
			total += len(v.Components)
			if v.Accessory != nil {
				total += 1 + overflowMenuItemCount(v.Accessory)
			}
		}
	}

	return total
}

func overflowMenuItemCount(component discordgo.MessageComponent) int {
	menu, ok := derefComponent(component).(discordgo.OverflowMenu)
	if !ok {
		return 0
	}

	count := 0
	for _, group := range menu.Groups {
		count += len(group.Components)
	}
	return count
}

// derefComponent returns layout components and overflow menus by value. Templates build components
// as pointers, everything else as values.
func derefComponent(component discordgo.MessageComponent) discordgo.MessageComponent {
	switch v := component.(type) {
	case *discordgo.ActionsRow:
		return *v
	case *discordgo.Container:
		return *v
	case *discordgo.Section:
		return *v
	case *discordgo.Collapsible:
		return *v
	case *discordgo.OverflowMenu:
		return *v
	}
	return component
}

func hasInteractiveComponents(components []discordgo.TopLevelComponent) bool {
	for _, component := range components {
		switch v := derefComponent(component).(type) {
		case discordgo.ActionsRow:
			for _, inner := range v.Components {
				if !isLinkButton(inner) {
					return true
				}
			}

		case discordgo.Container:
			if hasInteractiveComponents(v.Components) {
				return true
			}

		case discordgo.Collapsible:
			for _, item := range v.Items {
				if hasInteractiveComponents(item.Components) {
					return true
				}
			}

		case discordgo.Section:
			if v.Accessory != nil && v.Accessory.Type() != discordgo.ThumbnailComponent && !isLinkButton(v.Accessory) {
				return true
			}

		default:
			switch component.Type() {
			case discordgo.TextDisplayComponent, discordgo.MediaGalleryComponent,
				discordgo.FileComponent, discordgo.SeparatorComponent, discordgo.ThumbnailComponent:
			default:
				return true
			}
		}
	}

	return false
}

// isLinkButton reports whether the component only opens a url, which needs no
// server context and so is fine in a dm. An overflow menu counts when all its items are links.
func isLinkButton(component discordgo.MessageComponent) bool {
	switch button := component.(type) {
	case discordgo.Button:
		return button.Style == discordgo.LinkButton
	case *discordgo.Button:
		return button.Style == discordgo.LinkButton
	}

	menu, ok := derefComponent(component).(discordgo.OverflowMenu)
	if !ok {
		return false
	}
	for _, group := range menu.Groups {
		for _, item := range group.Components {
			if item.Style != discordgo.MenuActionItemStyleLink {
				return false
			}
		}
	}
	return true
}

func SendMessage(guildID int64, channelID int64, msg string) (permsOK bool, resp *discordgo.Message, err error) {
	hasPerms, err := BotHasPermission(guildID, channelID, discordgo.PermissionSendMessages|discordgo.PermissionViewChannel)
	if !hasPerms {
		return false, nil, err
	}

	resp, err = common.BotSession.ChannelMessageSend(channelID, msg)
	permsOK = true
	return
}

func SendMessageGS(gs *dstate.GuildSet, channelID int64, msg string) (permsOK bool, resp *discordgo.Message, err error) {
	hasPerms, err := BotHasPermissionGS(gs, channelID, discordgo.PermissionSendMessages|discordgo.PermissionViewChannel)
	if !hasPerms {
		return false, nil, err
	}

	resp, err = common.BotSession.ChannelMessageSend(channelID, msg)
	return true, resp, err
}

func SendMessageEmbed(guildID int64, channelID int64, embed *discordgo.MessageEmbed) (permsOK bool, resp *discordgo.Message, err error) {
	hasPerms, err := BotHasPermission(guildID, channelID, discordgo.PermissionSendMessages|discordgo.PermissionViewChannel|discordgo.PermissionEmbedLinks)
	if !hasPerms {
		return false, nil, err
	}

	resp, err = common.BotSession.ChannelMessageSendEmbed(channelID, embed)
	permsOK = true
	return
}

func SendMessageEmbedList(guildID int64, channelID int64, embeds []*discordgo.MessageEmbed) (permsOK bool, resp *discordgo.Message, err error) {
	hasPerms, err := BotHasPermission(guildID, channelID, discordgo.PermissionSendMessages|discordgo.PermissionViewChannel|discordgo.PermissionEmbedLinks)
	if !hasPerms {
		return false, nil, err
	}

	resp, err = common.BotSession.ChannelMessageSendEmbedList(channelID, embeds)
	permsOK = true
	return
}

// GuildShardID returns the shard id for the provided guild id
func guildShardID(guildID int64) int {
	return GuildShardID(getTotalShards(), guildID)
}

// GuildShardID returns the shard id for the provided guild id
func GuildShardID(totalShards, guildID int64) int {
	shardID := int((guildID >> 22) % totalShards)
	return shardID
}

func getTotalShards() int64 {
	return int64(totalShardCount)
}

// NodeID returns this node's ID if using the orchestrator system
func NodeID() string {
	if !UsingOrchestrator || NodeConn == nil {
		return "none"
	}

	return NodeConn.GetIDLock()
}

// ParseActivityType parses the activity type from a string
func ParseActivityType(activityType string) (discordgo.ActivityType, error) {
	switch strings.ToLower(activityType) {
	case "playing":
		return discordgo.ActivityTypePlaying, nil
	case "streaming":
		return discordgo.ActivityTypeStreaming, nil
	case "listening":
		return discordgo.ActivityTypeListening, nil
	case "watching":
		return discordgo.ActivityTypeWatching, nil
	case "custom":
		return discordgo.ActivityTypeCustom, nil
	case "competing":
		return discordgo.ActivityTypeCompeting, nil
	default:
		return 0, errors.New("Invalid activity type")
	}
}

// RefreshStatus updates the provided sessions status according to the current status set
func RefreshStatus(session *discordgo.Session) {
	var activityTypeStr, statusTypeStr, statusText, streamingUrl string
	//var activityType discordgo.ActivityType
	var statusType discordgo.Status
	err1 := common.RedisPool.Do(radix.Cmd(&activityTypeStr, "GET", "status_activity_type"))
	err2 := common.RedisPool.Do(radix.Cmd(&statusTypeStr, "GET", "status_type"))
	err3 := common.RedisPool.Do(radix.Cmd(&statusText, "GET", "status_text"))
	err4 := common.RedisPool.Do(radix.Cmd(&streamingUrl, "GET", "status_streaming_url"))

	if err1 != nil {
		logger.WithError(err1).Error("failed retrieving bot activity type")
	}
	if err2 != nil {
		logger.WithError(err2).Error("failed retrieving bot status type")
	}
	if err3 != nil {
		logger.WithError(err3).Error("failed retrieving bot status text")
	}
	if err4 != nil {
		logger.WithError(err4).Error("failed retrieving bot streaming url")
	}
	switch statusTypeStr {
	case "online":
		statusType = discordgo.StatusOnline
	case "idle":
		statusType = discordgo.StatusIdle
	case "dnd":
		statusType = discordgo.StatusDoNotDisturb
	case "offline":
		statusType = discordgo.StatusInvisible
	default:
		statusType = discordgo.StatusOnline
	}
	activityType, err5 := ParseActivityType(activityTypeStr)
	if err5 != nil {
		logger.WithError(err5).Error("failed parsing activity type, exiting RefreshStatus")
		return
	}
	session.UpdateStatus(activityType, statusType, statusText, streamingUrl)
}

// IsMemberAbove returns whether ms1 is above ms2 in terms of roles (e.g the highest role of ms1 is higher than the highest role of ms2)
// assumes gs is locked, otherwise race conditions will occur
func IsMemberAbove(gs *dstate.GuildSet, ms1 *dstate.MemberState, ms2 *dstate.MemberState) bool {
	if ms1.User.ID == gs.OwnerID {
		return true
	} else if ms2.User.ID == gs.OwnerID {
		return false
	}

	highestMS1 := MemberHighestRole(gs, ms1)
	highestMS2 := MemberHighestRole(gs, ms2)

	if highestMS1 == nil && highestMS2 == nil {
		// none of them has any roles
		return false
	} else if highestMS1 == nil && highestMS2 != nil {
		// ms1 has no role but ms2 does
		return false
	} else if highestMS1 != nil && highestMS2 == nil {
		// ms1 has a role but not ms2
		return true
	}

	return common.IsRoleAbove(highestMS1, highestMS2)
}

// IsMemberAboveRole returns wether ms is above role
// assumes gs is locked, otherwise race conditions will occur
func IsMemberAboveRole(gs *dstate.GuildSet, ms1 *dstate.MemberState, role *discordgo.Role) bool {
	if ms1.User.ID == gs.OwnerID {
		return true
	}

	highestMSRole := MemberHighestRole(gs, ms1)
	if highestMSRole == nil {
		// can't be above the target role when we have no roles
		return false
	}

	return common.IsRoleAbove(highestMSRole, role)
}

// MemberHighestRole returns the highest role for ms, assumes gs is rlocked, otherwise race conditions will occur
func MemberHighestRole(gs *dstate.GuildSet, ms *dstate.MemberState) *discordgo.Role {
	var highest *discordgo.Role
	for _, rID := range ms.Member.Roles {
		for _, r := range gs.Roles {
			if r.ID != rID {
				continue
			}

			if highest == nil || common.IsRoleAbove(&r, highest) {
				highest = &r
			}

			break
		}
	}

	return highest
}

func GetUsers(guildID int64, ids ...int64) []*discordgo.User {
	resp := make([]*discordgo.User, 0, len(ids))
	for _, id := range ids {
		m := State.GetMember(guildID, id)
		if m != nil {
			resp = append(resp, &m.User)
			continue
		}

		user, err := common.BotSession.User(id)

		if err != nil {
			logger.WithError(err).WithField("guild", guildID).Error("failed retrieving user from api")
			resp = append(resp, &discordgo.User{
				Discriminator: "0",
				ID:            id,
				Username:      "Unknown (" + strconv.FormatInt(id, 10) + ")",
			})
			continue
		}

		resp = append(resp, user)
	}

	return resp
}

type GSCacheKey string

func CheckDiscordErrRetry(err error) bool {
	if err == nil {
		return false
	}

	err = errors.Cause(err)

	if cast, ok := err.(*discordgo.RESTError); ok {
		if cast.Message != nil && cast.Message.Code != 0 {
			// proper discord response, don't retry
			return false
		}
	}

	if err == ErrGuildNotFound {
		return false
	}

	// an unknown error unrelated to the discord api occured (503's for example) attempt a retry
	return true
}

// verifies message author is a human user
func IsUserMessage(msg *discordgo.Message) bool {
	if msg.Author == nil || msg.Author.ID == common.BotUser.ID || msg.WebhookID != 0 || msg.Author.Discriminator == "0000" || (msg.Member == nil && msg.GuildID != 0) {
		// message edits can have a nil author, those are embed edits
		// check against a discrim of 0000 to avoid some cases on webhook messages where webhook_id is 0, even tough its a webhook
		// discrim is in those 0000 which is a invalid user discrim. (atleast when i was testing)
		return false
	}

	return true
}

// similar to IsUserMessage, additionally checks that the message is either
// Default, Reply, or Thread Opening type
func IsNormalUserMessage(msg *discordgo.Message) bool {
	switch msg.Type {
	case discordgo.MessageTypeDefault, discordgo.MessageTypeReply, discordgo.MessageTypeThreadStarterMessage:
		return IsUserMessage(msg)
	default:
		return false
	}
}

func ChannelInGuild(guildID, channelID int64) bool {
	gs := State.GetGuild(guildID)
	return gs == nil || gs.GetChannelOrThread(channelID) != nil
}
