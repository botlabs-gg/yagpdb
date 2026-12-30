package moderation

import (
	"database/sql"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/bot"
	"github.com/botlabs-gg/yagpdb/v2/bot/eventsystem"
	"github.com/botlabs-gg/yagpdb/v2/commands"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/featureflags"
	"github.com/botlabs-gg/yagpdb/v2/common/pubsub"
	"github.com/botlabs-gg/yagpdb/v2/common/scheduledevents2"
	seventsmodels "github.com/botlabs-gg/yagpdb/v2/common/scheduledevents2/models"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dshardorchestrator"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/botlabs-gg/yagpdb/v2/moderation/models"
	"github.com/karlseguin/ccache"
	"github.com/mediocregopher/radix/v3"
	"github.com/sirupsen/logrus"
	"golang.org/x/time/rate"
)

var (
	ErrFailedPerms = errors.New("Failed retrieving perms")
)

type ContextKey int

const (
	ContextKeyConfig ContextKey = iota
)

const MuteDeniedChannelPerms = discordgo.PermissionSendMessages | discordgo.PermissionVoiceSpeak | discordgo.PermissionUsePublicThreads | discordgo.PermissionUsePrivateThreads | discordgo.PermissionSendMessagesInThreads

var _ commands.CommandProvider = (*Plugin)(nil)
var _ bot.BotInitHandler = (*Plugin)(nil)
var _ bot.ShardMigrationReceiver = (*Plugin)(nil)

var warningsLegacyNames = map[string][]string{
	"Edit":   {"editwarning"},
	"Delete": {"delwarning", "dw", "delwarn", "deletewarning"},
	"Clear":  {"clearwarnings", "clw"},
	"Top":    {"topwarnings", "topwarns"},
}

func (p *Plugin) AddCommands() {
	container, _ := commands.CommandSystem.Root.Sub("warnings", "warns")
	container.Description = "Inspect and manage warnings"

	for _, cmd := range ModerationCommands {
		legacy, isWarningSubcommand := warningsLegacyNames[cmd.Name]
		if !isWarningSubcommand && cmd.Name != "List" {
			commands.AddRootCommands(p, cmd)
			continue
		}

		cmd.SlashCommandEnabled = false
		commands.AddContainerCommand(container, cmd)

		if isWarningSubcommand {
			commands.AddRootAliases(p, cmd, legacy...)
		}
	}

	commands.RegisterSlashCommandsContainer(container, false, func(gs *dstate.GuildSet) ([]int64, error) {
		return nil, nil
	})
}

func (p *Plugin) BotInit() {
	scheduledevents2.RegisterHandler("moderation_unmute", ScheduledUnmuteData{}, handleScheduledUnmute)
	scheduledevents2.RegisterHandler("moderation_unban", ScheduledUnbanData{}, handleScheduledUnban)
	scheduledevents2.RegisterHandler(banAppealFiledEvent, BanAppealFiledData{}, handleBanAppealFiled)
	scheduledevents2.RegisterLegacyMigrater("unmute", handleMigrateScheduledUnmute)
	scheduledevents2.RegisterLegacyMigrater("mod_unban", handleMigrateScheduledUnban)

	eventsystem.AddHandlerAsyncLast(p, LockMemberMuteMW(HandleMemberJoin), eventsystem.EventGuildMemberAdd)
	eventsystem.AddHandlerAsyncLast(p, LockMemberMuteMW(HandleGuildMemberUpdate), eventsystem.EventGuildMemberUpdate)

	eventsystem.AddHandlerAsyncLast(p, HandleGuildAuditLogEntryCreate, eventsystem.EventGuildAuditLogEntryCreate)
	eventsystem.AddHandlerAsyncLast(p, handleGuildBanRemoveCloseAppeal, eventsystem.EventGuildBanRemove)
	bot.RegisterDMInteractionHandler(banAppealButtonCustomIDPrefix, handleBanAppealDMInteraction)
	eventsystem.AddHandlerAsyncLast(p, handleBanAppealReviewInteraction, eventsystem.EventInteractionCreate)

	eventsystem.AddHandlerAsyncLastLegacy(p, HandleGuildCreate, eventsystem.EventGuildCreate)
	eventsystem.AddHandlerAsyncLast(p, HandleChannelCreateUpdate, eventsystem.EventChannelCreate, eventsystem.EventChannelUpdate)

	pubsub.AddHandler("invalidate_moderation_config_cache", handleInvalidateConfigCache, nil)
	pubsub.AddHandler("mod_refresh_mute_override", HandleRefreshMuteOverrides, nil)
	pubsub.AddHandler("mod_refresh_mute_override_create_role", HandleRefreshMuteOverridesCreateRole, nil)
	pubsub.AddHandler(dmTestEvent, handleDMTest, DMTest{})

	initMuteRefreshQueueKey()
	go muteRefreshWorker()
}

func BotCachedGetConfigIfNotSet(guildID int64, config *Config) (*Config, error) {
	if config == nil {
		var err error
		config, err = BotCachedGetConfig(guildID)
		if err != nil {
			return nil, err
		}
	}

	return config, nil
}

var configCache = ccache.New(ccache.Configure().MaxSize(15000))

func BotCachedGetConfig(guildID int64) (*Config, error) {
	const cacheDuration = 10 * time.Minute

	item, err := configCache.Fetch(cacheKey(guildID), cacheDuration, func() (any, error) {
		return FetchConfig(guildID)
	})
	if err != nil {
		return nil, err
	}
	return item.Value().(*Config), nil
}

func handleInvalidateConfigCache(evt *pubsub.Event) {
	configCache.Delete(cacheKey(evt.TargetGuildInt))
}

func cacheKey(guildID int64) string {
	return discordgo.StrID(guildID)
}

type ScheduledUnmuteData struct {
	UserID int64 `json:"user_id"`
}

type ScheduledUnbanData struct {
	UserID int64 `json:"user_id"`
}

func (p *Plugin) ShardMigrationReceive(evt dshardorchestrator.EventType, data any) {
	if evt == bot.EvtMember {
		ms := data.(*dstate.MemberState)
		if ms.User.ID == common.BotUser.ID {
			go func(gID int64) {
				// relieve startup preasure, sleep for up to 60 minutes
				sleep := time.Second * time.Duration(100+rand.Intn(60*180))
				time.Sleep(sleep)

				RefreshMuteOverrides(gID, false)
			}(ms.GuildID)
		}
	}
}

func HandleRefreshMuteOverrides(evt *pubsub.Event) {
	RefreshMuteOverrides(evt.TargetGuildInt, false)
}

func HandleRefreshMuteOverridesCreateRole(evt *pubsub.Event) {
	RefreshMuteOverrides(evt.TargetGuildInt, true)
}

const muteRefreshQueueKeyPrefix = "moderation:mute_refresh:host:"

var (
	muteRefreshLocalQueueKey string
	muteRefreshLimiter       = rate.NewLimiter(rate.Every(2*time.Second), 1)
)

func initMuteRefreshQueueKey() {
	host := common.NodeID
	if host == "" {
		if h, err := os.Hostname(); err == nil {
			host = h
		}
	}
	if host == "" {
		host = "unknown"
	}
	muteRefreshLocalQueueKey = muteRefreshQueueKeyPrefix + host
}

func enqueueMuteRefresh(gid int64) {
	score := strconv.FormatInt(time.Now().UnixNano(), 10)
	err := common.RedisPool.Do(radix.Cmd(nil, "ZADD", muteRefreshLocalQueueKey, "NX", score, strconv.FormatInt(gid, 10)))
	if err != nil {
		logger.WithError(err).WithField("guild", gid).Error("failed enqueueing mute refresh")
	}
}

func popMuteRefresh() (int64, bool) {
	var resp []string
	err := common.RedisPool.Do(radix.Cmd(&resp, "ZPOPMIN", muteRefreshLocalQueueKey, "1"))
	if err != nil {
		logger.WithError(err).Error("failed popping mute refresh")
		return 0, false
	}
	if len(resp) < 1 {
		return 0, false
	}
	gid, err := strconv.ParseInt(resp[0], 10, 64)
	if err != nil {
		logger.WithError(err).WithField("v", resp[0]).Error("invalid mute refresh queue entry")
		return 0, false
	}
	return gid, true
}

func muteRefreshWorker() {
	for {
		gid, ok := popMuteRefresh()
		if !ok {
			time.Sleep(time.Second)
			continue
		}
		if delay := muteRefreshLimiter.Reserve().Delay(); delay > 0 {
			time.Sleep(delay)
		}
		RefreshMuteOverrides(gid, false)
	}
}

func HandleGuildCreate(evt *eventsystem.EventData) {
	if !evt.HasFeatureFlag(featureFlagMuteRoleManaged) {
		return
	}
	enqueueMuteRefresh(evt.GuildCreate().ID)
}

// Refreshes the mute override on the channel, currently it only adds it.
func RefreshMuteOverrides(guildID int64, createRole bool) {
	if !createRole && !featureflags.GuildHasFlagOrLogError(guildID, featureFlagMuteRoleManaged) {
		return // nothing to do
	}

	config, err := BotCachedGetConfig(guildID)
	if err != nil {
		return
	}

	if !config.MuteEnabled {
		return
	}

	if !config.MuteManageRole {
		return
	}

	if config.MuteRole == 0 {
		if createRole {
			_, err := createMuteRole(config, guildID)
			if err != nil {
				logger.WithError(err).Error("failed creating mute role")
			}
		}

		// this will trigger a new pubsub event to refresh mute override if it was successfull in creating the role
		// so theres no need to continue here
		return
	}

	guild := bot.State.GetGuild(guildID)
	if guild == nil {
		return // Still starting up and haven't received the guild yet
	}

	if guild.GetRole(config.MuteRole) == nil {
		return
	}

	for _, v := range guild.Channels {
		RefreshMuteOverrideForChannel(config, v)
		time.Sleep(1 * time.Second)
	}
}

func createMuteRole(config *Config, guildID int64) (int64, error) {
	guild := bot.State.GetGuild(guildID)
	if guild == nil {
		return 0, errors.New("failed finding guild")
	}

	r, err := common.BotSession.GuildRoleCreateComplex(guildID, discordgo.RoleCreate{
		Name:        "Muted - (by yagpdb)",
		Permissions: 0,
		Mentionable: false,
		Color:       0,
		Hoist:       false,
	})
	if err != nil {
		return 0, err
	}

	config.MuteRole = r.ID
	err = SaveConfig(config)
	if err != nil {
		// failed saving config, attempt to delete the role
		common.BotSession.GuildRoleDelete(guildID, r.ID)
		return 0, err
	}

	return r.ID, nil
}

func HandleChannelCreateUpdate(evt *eventsystem.EventData) (retry bool, err error) {
	if !evt.HasFeatureFlag(featureFlagMuteRoleManaged) {
		return false, nil
	}

	var channel *discordgo.Channel
	if evt.Type == eventsystem.EventChannelCreate {
		channel = evt.ChannelCreate().Channel
	} else {
		channel = evt.ChannelUpdate().Channel
	}

	if channel.GuildID == 0 {
		return false, nil
	}

	config, err := BotCachedGetConfig(channel.GuildID)
	if err != nil {
		return true, errors.WithStackIf(err)
	}

	if config.MuteRole == 0 || !config.MuteManageRole {
		return false, nil
	}

	if evt.GS.GetRole(config.MuteRole) == nil {
		return false, nil
	}

	RefreshMuteOverrideForChannel(config, dstate.ChannelStateFromDgo(channel))

	return false, nil
}

// editableOverwritePerms returns which of the wanted permissions discord lets the bot change in the channel's overwrites
func editableOverwritePerms(gs *dstate.GuildSet, channel dstate.ChannelState, wanted int64) int64 {
	// channels the bot cannot view are not in state
	if gs.GetChannel(channel.ID) == nil {
		return 0
	}

	ms, err := bot.GetMember(gs.ID, common.BotUser.ID)
	if err != nil {
		return 0
	}

	botID, roles := ms.User.ID, ms.Member.Roles
	serverPerms := dstate.CalculateBasePermissions(gs.ID, gs.OwnerID, gs.Roles, botID, roles)
	if serverPerms == dstate.AllPermissions {
		return wanted
	}

	perms := dstate.ApplyChannelPermissions(serverPerms, gs.ID, channel.PermissionOverwrites, botID, roles)
	perms = dstate.ApplyChannelManageRoles(perms, gs.ID, channel.PermissionOverwrites, botID, roles)

	required := discordgo.PermissionManageRoles | discordgo.PermissionViewChannel
	if channel.Type == discordgo.ChannelTypeGuildVoice || channel.Type == discordgo.ChannelTypeGuildStageVoice {
		// missing connect implicitly denies managing voice channels
		required |= discordgo.PermissionVoiceConnect
	}

	if perms&required != required {
		return 0
	}

	// only permissions the bot has in the channel can be changed, unless an overwrite in the channel grants it Manage Roles
	if dstate.ApplyChannelManageRoles(0, gs.ID, channel.PermissionOverwrites, botID, roles) != 0 {
		return wanted
	}

	return wanted & perms
}

func RefreshMuteOverrideForChannel(config *Config, channel dstate.ChannelState) {
	// Ignore the channel
	if slices.Contains(config.MuteIgnoreChannels, channel.ID) {
		return
	}

	gs := bot.State.GetGuild(channel.GuildID)
	if gs == nil {
		return
	}

	var override *discordgo.PermissionOverwrite

	// Check for existing override
	for _, v := range channel.PermissionOverwrites {
		if v.Type == discordgo.PermissionOverwriteTypeRole && v.ID == config.MuteRole {
			override = &v
			break
		}
	}

	MuteDeniedChannelPermsFinal := MuteDeniedChannelPerms
	if config.MuteDisallowReactionAdd {
		MuteDeniedChannelPermsFinal = MuteDeniedChannelPermsFinal | discordgo.PermissionAddReactions
	}

	MuteDeniedChannelPermsFinal = editableOverwritePerms(gs, channel, MuteDeniedChannelPermsFinal)
	if MuteDeniedChannelPermsFinal == 0 {
		return
	}

	allows := int64(0)
	denies := MuteDeniedChannelPermsFinal
	changed := true

	if override != nil {
		allows = override.Allow
		denies = override.Deny
		changed = false

		if (allows & MuteDeniedChannelPermsFinal) != 0 {
			// One of the mute permissions was in the allows, remove it
			allows &= ^MuteDeniedChannelPermsFinal
			changed = true
		}

		if (denies & MuteDeniedChannelPermsFinal) != MuteDeniedChannelPermsFinal {
			// Missing one of the mute permissions
			denies |= MuteDeniedChannelPermsFinal
			changed = true
		}
	}

	if changed {
		err := common.BotSession.ChannelPermissionSet(channel.ID, config.MuteRole, discordgo.PermissionOverwriteTypeRole, allows, denies)
		if err != nil {
			logMuteOverwriteError(err, gs, channel, override, allows, denies)
		}
	}
}

func logMuteOverwriteError(err error, gs *dstate.GuildSet, channel dstate.ChannelState, previous *discordgo.PermissionOverwrite, allows, denies int64) {
	if previous == nil {
		previous = &discordgo.PermissionOverwrite{}
	}

	serverPerms, _ := bot.BotPermissions(gs, 0)
	channelPerms, _ := bot.BotPermissions(gs, channel.ID)

	logger.WithError(err).WithFields(logrus.Fields{
		"guild":         gs.ID,
		"channel":       channel.ID,
		"channel_type":  channel.Type,
		"allow":         allows,
		"deny":          denies,
		"prev_allow":    previous.Allow,
		"prev_deny":     previous.Deny,
		"server_perms":  serverPerms,
		"channel_perms": channelPerms,
	}).Warn("failed updating mute role overwrite")
}

func HandleGuildAuditLogEntryCreate(evt *eventsystem.EventData) (retry bool, err error) {
	data := evt.GuildAuditLogEntryCreate()

	if data.UserID == 0 || data.TargetID == 0 {
		return false, nil
	}

	config, err := BotCachedGetConfig(data.GuildID)
	if err != nil {
		return true, errors.WithStackIf(err)
	}

	if config.ActionChannel == 0 {
		return false, nil
	}

	if data.UserID == common.BotUser.ID {
		// we performed the action, do not duplicate
		return false, nil
	}

	var action ModlogAction
	// setup done, now we get to the actions.
	switch {
	case config.LogTimeouts && *data.ActionType == discordgo.AuditLogActionMemberUpdate:
		isTimeout := slices.ContainsFunc(data.Changes, func(c *discordgo.AuditLogChange) bool {
			return *c.Key == discordgo.AuditLogChangeKeyCommunicationDisabledUntil && c.NewValue != nil
		})
		if !isTimeout {
			return false, nil
		}
		action = MATimeoutAdded
	case config.LogKicks && *data.ActionType == discordgo.AuditLogActionMemberKick:
		action = MAKick
	case config.LogBans && *data.ActionType == discordgo.AuditLogActionMemberBanAdd:
		action = MABanned
	case config.LogUnbans && *data.ActionType == discordgo.AuditLogActionMemberBanRemove:
		action = MAUnbanned
	default:
		return false, nil
	}

	author, err := bot.GetMember(data.GuildID, data.UserID)
	if err != nil {
		return false, errors.WithStackIf(err)
	}
	target, err := common.BotSession.User(data.TargetID)
	if err != nil {
		// TargetID may not be a user ID, 404s are expected
		if bot.CheckDiscordErrRetry(err) {
			return true, errors.WithStackIf(err)
		}
		return false, err
	}
	err = CreateModlogEmbed(config, &author.User, action, target, data.Reason, "")
	if err != nil {
		logger.WithError(err).WithField("guild", data.GuildID).Error("Failed sending mod log entry.")
		return false, err
	}
	return false, nil
}

// Since updating mutes are now a complex operation with removing roles and whatnot,
// to avoid weird bugs from happening we lock it so it can only be updated one place per user
func LockMemberMuteMW(next eventsystem.HandlerFunc) eventsystem.HandlerFunc {
	return func(evt *eventsystem.EventData) (retry bool, err error) {
		if !evt.HasFeatureFlag(featureFlagMuteEnabled) {
			return false, nil
		}

		var userID int64
		// TODO: add utility functions to the eventdata struct for fetching things like these?
		switch evt.Type {
		case eventsystem.EventGuildMemberAdd:
			userID = evt.GuildMemberAdd().User.ID
		case eventsystem.EventGuildMemberUpdate:
			userID = evt.GuildMemberUpdate().User.ID
		default:
			panic("Unknown event in lock memebr mute middleware")
		}

		LockMute(userID)
		defer UnlockMute(userID)

		guildID := evt.GS.ID

		currentMute, err := models.MutedUsers(
			models.MutedUserWhere.UserID.EQ(userID),
			models.MutedUserWhere.GuildID.EQ(guildID),
		).OneG(evt.Context())
		if err != nil {
			if err == sql.ErrNoRows {
				return false, nil
			}

			return false, errors.WithStackIf(err)
		}

		// Don't bother doing anything if this mute is almost up
		if !currentMute.ExpiresAt.Time.IsZero() && time.Until(currentMute.ExpiresAt.Time) < 5*time.Second {
			return false, nil
		}

		return next(evt)
	}
}

func HandleMemberJoin(evt *eventsystem.EventData) (retry bool, err error) {
	c := evt.GuildMemberAdd()

	config, err := BotCachedGetConfig(c.GuildID)
	if err != nil {
		return true, errors.WithStackIf(err)
	}

	if config.MuteRole == 0 {
		return false, nil
	}

	err = common.BotSession.GuildMemberRoleAdd(c.GuildID, c.User.ID, config.MuteRole)
	if err != nil {
		return bot.CheckDiscordErrRetry(err), errors.WithStackIf(err)
	}

	return false, nil
}

func HandleGuildMemberUpdate(evt *eventsystem.EventData) (retry bool, err error) {
	c := evt.GuildMemberUpdate()
	member := c.Member
	// ignore timedout users
	if member.CommunicationDisabledUntil != nil && member.CommunicationDisabledUntil.After(time.Now()) {
		return false, nil
	}

	config, err := BotCachedGetConfig(c.GuildID)
	if err != nil {
		return true, errors.WithStackIf(err)
	}

	if config.MuteRole == 0 {
		return false, nil
	}

	if !config.MuteEnabled {
		return false, nil
	}

	guild := evt.GS

	role := guild.GetRole(config.MuteRole)
	if role == nil {
		return false, nil // Probably deleted the mute role, do nothing then
	}

	removedRoles, err := AddMemberMuteRole(config, c.Member.User.ID, c.Member.Roles)
	if err != nil {
		return bot.CheckDiscordErrRetry(err), errors.WithStackIf(err)
	}

	if len(removedRoles) < 1 {
		return false, nil
	}

	tx, err := common.PQ.Begin()
	if err != nil {
		return true, errors.WithStackIf(err)
	}

	// Append the removed roles to the removed_roles array column, if they don't already exist in it
	const queryStr = "UPDATE muted_users SET removed_roles = array_append(removed_roles, $3 ) WHERE user_id=$2 AND guild_id=$1 AND NOT ($3 = ANY(removed_roles));"
	for _, v := range removedRoles {
		_, err := tx.Exec(queryStr, c.GuildID, c.Member.User.ID, v)
		if err != nil {
			tx.Rollback()
			return true, errors.WithStackIf(err)
		}
	}

	err = tx.Commit()
	if err != nil {
		return true, errors.WithStackIf(err)
	}

	return false, nil
}

func FindAuditLogEntry(guildID int64, typ discordgo.AuditLogAction, targetUser int64, within time.Duration) (author *discordgo.User, entry *discordgo.AuditLogEntry) {
	auditlog, err := common.BotSession.GuildAuditLog(guildID, 0, 0, typ, 10)
	if err != nil {
		return nil, nil
	}

	for _, entry := range auditlog.AuditLogEntries {
		if entry.TargetID == targetUser {

			if within != -1 {
				t := bot.SnowflakeToTime(entry.ID)
				if time.Since(t) > within {
					return nil, nil
				}
			}

			// Find the user details from the id
			for _, v := range auditlog.Users {
				if v.ID == entry.UserID {
					return v, entry
				}
			}

			break
		}
	}

	return nil, nil
}

func handleMigrateScheduledUnmute(t time.Time, data string) error {
	split := strings.Split(data, ":")
	if len(split) < 2 {
		logger.Error("invalid unmute event", data)
		return nil
	}

	guildID, _ := strconv.ParseInt(split[0], 10, 64)
	userID, _ := strconv.ParseInt(split[1], 10, 64)

	return scheduledevents2.ScheduleEvent("moderation_unmute", guildID, t, &ScheduledUnmuteData{
		UserID: userID,
	})
}

func handleMigrateScheduledUnban(t time.Time, data string) error {
	split := strings.Split(data, ":")
	if len(split) < 2 {
		logger.Error("Invalid unban event", data)
		return nil // Can't re-schedule an invalid event..
	}

	guildID, _ := strconv.ParseInt(split[0], 10, 64)
	userID, _ := strconv.ParseInt(split[1], 10, 64)

	return scheduledevents2.ScheduleEvent("moderation_unban", guildID, t, &ScheduledUnbanData{
		UserID: userID,
	})
}

func handleScheduledUnmute(evt *seventsmodels.ScheduledEvent, data any) (retry bool, err error) {
	unmuteData := data.(*ScheduledUnmuteData)

	member, err := bot.GetMember(evt.GuildID, unmuteData.UserID)
	if err != nil {
		return scheduledevents2.CheckDiscordErrRetry(err), err
	}

	err = MuteUnmuteUser(nil, false, evt.GuildID, nil, nil, common.BotUser, "Mute Duration Expired", member, 0, false)
	if errors.Cause(err) != ErrNoMuteRole {
		return scheduledevents2.CheckDiscordErrRetry(err), err
	}

	return false, nil
}

const (
	scheduledUnbanReason = "Timed ban expired"
)

func handleScheduledUnban(evt *seventsmodels.ScheduledEvent, data any) (retry bool, err error) {
	unbanData := data.(*ScheduledUnbanData)

	guildID := evt.GuildID
	userID := unbanData.UserID

	g := bot.State.GetGuild(guildID)
	if g == nil {
		logger.WithField("guild", guildID).Error("Unban scheduled for guild not in state")
		return false, nil
	}

	config, err := FetchConfig(guildID)
	if err != nil {
		return false, err
	}

	user := &discordgo.User{
		Username:      "unknown",
		Discriminator: "????",
		ID:            userID,
	}

	_, err = UnbanUser(config, guildID, common.BotUser, scheduledUnbanReason, user)
	if err != nil {
		logger.WithField("guild", guildID).WithError(err).Error("failed unbanning user")
		return scheduledevents2.CheckDiscordErrRetry(err), err
	}

	return false, nil
}
