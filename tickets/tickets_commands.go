package tickets

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/analytics"
	"github.com/botlabs-gg/yagpdb/v2/commands"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/dcmd"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/botlabs-gg/yagpdb/v2/tickets/models"
	"github.com/botlabs-gg/yagpdb/v2/web"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

const InTicketPerms = discordgo.PermissionReadMessageHistory | discordgo.PermissionViewChannel | discordgo.PermissionSendMessages | discordgo.PermissionEmbedLinks | discordgo.PermissionAttachFiles
const ThreadedTicketPerms = InTicketPerms | discordgo.PermissionManageThreads | discordgo.PermissionUsePrivateThreads

var _ commands.CommandProvider = (*Plugin)(nil)

func createTicketsDisabledError(guildID int64) string {
	return fmt.Sprintf("**The tickets system is disabled for this server.** Enable it at: <%s/tickets>.", web.ManageServerURL(guildID))
}

func (p *Plugin) AddCommands() {

	categoryTickets := &dcmd.Category{
		Name:        "Tickets",
		Description: "Ticket commands",
		HelpEmoji:   "🎫",
		EmbedColor:  0x42b9f4,
	}

	cmdOpenTicket := &commands.YAGCommand{
		CmdCategory:  categoryTickets,
		Name:         "Open",
		Aliases:      []string{"create", "new", "make"},
		Description:  "Opens a new ticket",
		RequiredArgs: 1,
		Arguments: []*dcmd.ArgDef{
			{Name: "subject", Type: dcmd.String},
		},
		RunFunc: func(parsed *dcmd.Data) (any, error) {
			if parsed.Context().Value(commands.CtxKeyExecutedByNestedCommandTemplate) == true {
				return nil, errors.New("cannot nest exec/execAdmin calls")
			}

			conf := parsed.Context().Value(CtxKeyConfig).(*models.TicketConfig)
			if !conf.Enabled {
				return createTicketsDisabledError(parsed.GuildData.GS.ID), nil
			}

			return openTicket(parsed.Context(), parsed.GuildData.GS, parsed.GuildData.MS, conf, parsed.Args[0].Str())
		},
	}

	cmdAddParticipant := &commands.YAGCommand{
		CmdCategory:  categoryTickets,
		Name:         "AddUser",
		Description:  "Adds a user to the ticket in this channel",
		RequiredArgs: 1,
		Arguments: []*dcmd.ArgDef{
			{Name: "target", Type: &commands.MemberArg{}},
		},

		RunFunc: func(parsed *dcmd.Data) (any, error) {
			target := parsed.Args[0].Value.(*dstate.MemberState)

			currentTicket := parsed.Context().Value(CtxKeyCurrentTicket).(*Ticket)
			cs := parsed.GuildData.CS
			isThreadedTicket := cs.Type == discordgo.ChannelTypeGuildPrivateThread
			if isThreadedTicket {
				err := common.BotSession.ThreadMemberAdd(currentTicket.Ticket.ChannelID, discordgo.StrID(target.User.ID))
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Added %s to the ticket", target.User.String()), nil
			}

		OUTER:
			for _, v := range parsed.GuildData.CS.PermissionOverwrites {
				if v.Type == discordgo.PermissionOverwriteTypeMember && v.ID == target.User.ID {
					if (v.Allow & InTicketPerms) == InTicketPerms {
						return "User is already part of the ticket", nil
					}

					break OUTER
				}
			}

			err := common.BotSession.ChannelPermissionSet(currentTicket.Ticket.ChannelID, target.User.ID, discordgo.PermissionOverwriteTypeMember, InTicketPerms, 0)
			if err != nil {
				return nil, err
			}

			return fmt.Sprintf("Added %s to the ticket", target.User.String()), nil
		},
	}

	cmdRemoveParticipant := &commands.YAGCommand{
		CmdCategory:  categoryTickets,
		Name:         "RemoveUser",
		Description:  "Removes a user from the ticket",
		RequiredArgs: 1,
		Arguments: []*dcmd.ArgDef{
			{Name: "target", Type: &commands.MemberArg{}},
		},

		RunFunc: func(parsed *dcmd.Data) (any, error) {
			target := parsed.Args[0].Value.(*dstate.MemberState)

			currentTicket := parsed.Context().Value(CtxKeyCurrentTicket).(*Ticket)

			foundUser := false
			cs := parsed.GuildData.CS
			isThreadedTicket := cs.Type == discordgo.ChannelTypeGuildPrivateThread
			if isThreadedTicket {
				err := common.BotSession.ThreadMemberRemove(currentTicket.Ticket.ChannelID, discordgo.StrID(target.User.ID))
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Removed %s from the ticket", target.User.String()), nil
			}

		OUTER:
			for _, v := range cs.PermissionOverwrites {
				if v.Type == discordgo.PermissionOverwriteTypeMember && v.ID == target.User.ID {
					if (v.Allow & InTicketPerms) == InTicketPerms {
						foundUser = true
					}

					break OUTER
				}
			}

			if !foundUser {
				return fmt.Sprintf("%s is already not (explicitly) part of this ticket", target.User.String()), nil
			}

			err := common.BotSession.ChannelPermissionDelete(currentTicket.Ticket.ChannelID, target.User.ID)
			if err != nil {
				return nil, err
			}

			return fmt.Sprintf("Removed %s from the ticket", target.User.String()), nil
		},
	}

	cmdRenameTicket := &commands.YAGCommand{
		CmdCategory:  categoryTickets,
		Name:         "Rename",
		Description:  "Renames the ticket",
		RequiredArgs: 1,
		Arguments: []*dcmd.ArgDef{
			{Name: "new-name", Type: dcmd.String},
		},
		RunFunc: func(parsed *dcmd.Data) (any, error) {
			currentTicket := parsed.Context().Value(CtxKeyCurrentTicket).(*Ticket)

			newName := parsed.Args[0].Str()

			oldName := currentTicket.Ticket.Title
			currentTicket.Ticket.Title = newName
			_, err := currentTicket.Ticket.UpdateG(parsed.Context(), boil.Whitelist("title"))
			if err != nil {
				return nil, err
			}

			_, err = common.BotSession.ChannelEdit(currentTicket.Ticket.ChannelID, fmt.Sprintf("#%d-%s", currentTicket.Ticket.LocalID, newName))
			if err != nil {
				return nil, err
			}

			conf := parsed.Context().Value(CtxKeyConfig).(*models.TicketConfig)
			TicketLog(conf, parsed.GuildData.GS.ID, parsed.Author, &discordgo.MessageEmbed{
				Title:       fmt.Sprintf("Ticket #%d renamed", currentTicket.Ticket.LocalID),
				Description: fmt.Sprintf("From '%s' to '%s'", oldName, newName),
				Color:       0x5394fc,
			})

			return "Renamed ticket to " + newName, nil
		},
	}

	cmdCloseTicket := &commands.YAGCommand{
		CmdCategory: categoryTickets,
		Name:        "Close",
		Aliases:     []string{"end", "delete"},
		Description: "Closes the ticket",
		Arguments: []*dcmd.ArgDef{
			{Name: "reason", Type: dcmd.String, Default: "none"},
		},
		RunFunc: func(parsed *dcmd.Data) (any, error) {
			conf := parsed.Context().Value(CtxKeyConfig).(*models.TicketConfig)
			currentTicket := parsed.Context().Value(CtxKeyCurrentTicket).(*Ticket)
			return closeTicket(parsed.GuildData.GS, currentTicket, parsed.GuildData.CS, conf, parsed.Author, parsed.Args[0].Str(), parsed.Context())
		},
	}

	cmdAdminsOnly := &commands.YAGCommand{
		CmdCategory: categoryTickets,
		Name:        "AdminsOnly",
		Aliases:     []string{"adminonly", "ao"},
		Description: "Toggle admins only mode for this ticket",
		RunFunc: func(parsed *dcmd.Data) (any, error) {
			conf := parsed.Context().Value(CtxKeyConfig).(*models.TicketConfig)
			currentTicket := parsed.Context().Value(CtxKeyCurrentTicket).(*Ticket)
			if len(conf.ModRoles) == 0 {
				return "No mod roles set to add or remove from ticket", nil
			}

			isAdminsOnlyCurrently := isTicketAdminOnly(conf, currentTicket, parsed.GuildData.CS)
			if !isAdminsOnlyCurrently {
				resp, err := setTicketAdminOnly(conf, currentTicket, parsed.GuildData.CS)
				if err != nil {
					return "Failed to make ticket admin only", err
				}
				currentTicket.Ticket.IsAdminOnly = true
				_, err = currentTicket.Ticket.UpdateG(context.Background(), boil.Whitelist("is_admin_only"))
				if err != nil {
					return "Failed to update ticket admin only", err
				}
				return resp, nil
			}

			resp, err := unsetTicketAdminOnly(conf, parsed.GuildData.CS)
			if err != nil {
				return "Failed to remove admin only from tickets", err
			}
			currentTicket.Ticket.IsAdminOnly = false
			_, err = currentTicket.Ticket.UpdateG(context.Background(), boil.Whitelist("is_admin_only"))
			if err != nil {
				return "Failed to update ticket admin only", err
			}
			return resp, nil
		},
	}

	const emojiRegex = `\A\s*((<a?:[\w~]{2,32}:\d{17,19}>)|[\x{1f1e6}-\x{1f1ff}]{2}|\p{So}\x{fe0f}?[\x{1f3fb}-\x{1f3ff}]?(\x{200D}\p{So}\x{fe0f}?[\x{1f3fb}-\x{1f3ff}]?)*|[#\d*]\x{FE0F}?\x{20E3})`

	cmdMenuCreate := &commands.YAGCommand{
		CmdCategory:         categoryTickets,
		Name:                "MenuCreate",
		Aliases:             []string{"mc"},
		Description:         "Creates a menu with buttons to open tickets.",
		LongDescription:     "Creates and sends a message with buttons allowing users to open tickets, optionally with predefined reasons.\n\nInstead of creating a new message, attach it to another message the bot has sent with `-message bot-message-id-here`. This __must__ be a message the bot has sent.\nCreate buttons with up to 9 predefined reasons with `-button-1 \"Reason for button 1\"`, `-button-2 \"Reason for button 2\"`, etc.\nIf using predefined reason buttons, you may optionally disable the custom reason button with `-disable-custom`.",
		RequireDiscordPerms: []int64{discordgo.PermissionManageGuild},
		ArgSwitches: []*dcmd.ArgDef{
			{Name: "message", Help: "ID to attach menu to", Type: dcmd.BigInt},
			{Name: "disable-custom", Help: "Disable Custom Reason button", Default: false},
			{Name: "button-1", Help: "Predefined reason for button 1", Type: dcmd.String},
			{Name: "button-2", Help: "Predefined reason for button 2", Type: dcmd.String},
			{Name: "button-3", Help: "Predefined reason for button 3", Type: dcmd.String},
			{Name: "button-4", Help: "Predefined reason for button 4", Type: dcmd.String},
			{Name: "button-5", Help: "Predefined reason for button 5", Type: dcmd.String},
			{Name: "button-6", Help: "Predefined reason for button 6", Type: dcmd.String},
			{Name: "button-7", Help: "Predefined reason for button 7", Type: dcmd.String},
			{Name: "button-8", Help: "Predefined reason for button 8", Type: dcmd.String},
			{Name: "button-9", Help: "Predefined reason for button 9", Type: dcmd.String},
		},
		RunFunc: func(parsed *dcmd.Data) (any, error) {
			var components []discordgo.InteractiveComponent
			var usedReasons []string
			for i := 1; i < 10; i++ {
				arg := parsed.Switches["button-"+strconv.Itoa(i)]
				if arg.Value == nil {
					continue
				}

				reason := arg.Str()
				emoji := &discordgo.ComponentEmoji{}
				reason = regexp.MustCompile(emojiRegex).ReplaceAllStringFunc(reason, func(match string) string {
					// <:ye:733037741532643428>
					customEmojiParts := strings.Split(match, ":")
					// []string{"<", "ye", "733037741532643428>"}
					if len(customEmojiParts) == 1 {
						// not a custom emoji, should be unicode
						emoji.Name = match
						return ""
					}
					lastPart := customEmojiParts[len(customEmojiParts)-1]
					// "733037741532643428>"
					customEmojiID := lastPart[:len(lastPart)-1] // trim off ">"
					var err error
					emoji.ID, err = strconv.ParseInt(customEmojiID, 10, 64)
					if err != nil {
						// this might not be an emoji after all, leave it untouched
						return match
					}
					return ""
				})
				reason = strings.TrimSpace(reason)

				if slices.Contains(usedReasons, reason) {
					return "You may not use the exact same reason on multiple buttons", nil
				}
				label := reason
				if len(label) > 80 {
					label = label[:80]
				}
				button := discordgo.Button{
					Label:    label,
					CustomID: "tickets-open-" + reason,
				}

				if emoji.ID != 0 || emoji.Name != "" {
					button.Emoji = emoji
				}
				components = append(components, button)
				usedReasons = append(usedReasons, reason)
			}

			if len(components) == 0 || !parsed.Switches["disable-custom"].Bool() {
				label := "Create a Ticket"
				if len(components) > 0 {
					label = "Custom Reason"
				}
				customButton := discordgo.Button{
					Label:    label,
					CustomID: "tickets-open-",
					Style:    discordgo.SecondaryButton,
				}
				components = append([]discordgo.InteractiveComponent{customButton}, components...)
			}

			var actionsRows []discordgo.TopLevelComponent
			if len(components) > 5 {
				actionsRows = append(actionsRows, discordgo.ActionsRow{Components: components[:5]})
				components = components[5:]
			}
			actionsRows = append(actionsRows, discordgo.ActionsRow{Components: components})

			var err error
			if parsed.Switches["message"].Int64() != 0 {
				message, err := common.BotSession.ChannelMessage(parsed.ChannelID, parsed.Switches["message"].Int64())
				if err != nil {
					return nil, err
				}
				if message.Author.ID != common.BotUser.ID {
					return "You must select a message that YAGPDB has sent.", nil
				}

				_, err = common.BotSession.ChannelMessageEditComplex(&discordgo.MessageEdit{
					Content:    &message.Content,
					Components: actionsRows,
					Embeds:     message.Embeds,
					ID:         message.ID,
					Channel:    parsed.ChannelID,
				})
			} else {
				_, err = common.BotSession.ChannelMessageSendComplex(parsed.ChannelID, &discordgo.MessageSend{
					Content:    "Click below to create a new ticket.",
					Components: actionsRows,
				})
			}
			return nil, err
		},
	}

	container, _ := commands.CommandSystem.Root.Sub("tickets", "ticket")
	container.Description = "Command to manage the ticket system"
	container.NotFound = commands.CommonContainerNotFoundHandler(container, "")
	container.AddMiddlewares(
		func(inner dcmd.RunFunc) dcmd.RunFunc {
			return func(data *dcmd.Data) (any, error) {

				conf, err := models.FindTicketConfigG(data.Context(), data.GuildData.GS.ID)
				if err != nil {
					if err != sql.ErrNoRows {
						return nil, err
					}

					conf = &models.TicketConfig{}
				}

				if conf.Enabled {
					go analytics.RecordActiveUnit(data.GuildData.GS.ID, &Plugin{}, "cmd_used")
				}

				activeTicket, err := models.Tickets(qm.Where("channel_id = ? AND guild_id = ?", data.GuildData.CS.ID, data.GuildData.GS.ID)).OneG(data.Context())
				if err != nil && err != sql.ErrNoRows {
					return nil, err
				}

				// no ticket commands have any effect then
				if activeTicket == nil && !conf.Enabled {
					return createTicketsDisabledError(data.GuildData.GS.ID), nil
				}

				ctx := context.WithValue(data.Context(), CtxKeyConfig, conf)

				if activeTicket != nil {
					participants, _ := models.TicketParticipants(qm.Where("ticket_guild_id = ? AND ticket_local_id = ?", activeTicket.GuildID, activeTicket.LocalID)).AllG(ctx)
					ctx = context.WithValue(ctx, CtxKeyCurrentTicket, &Ticket{
						Ticket:       activeTicket,
						Participants: participants,
					})
				}

				return inner(data.WithContext(ctx))
			}
		})

	container.AddCommand(cmdOpenTicket, cmdOpenTicket.GetTrigger())
	container.AddCommand(cmdAddParticipant, cmdAddParticipant.GetTrigger().SetMiddlewares(RequireActiveTicketMW, RequireTicketStaffMW))
	container.AddCommand(cmdRemoveParticipant, cmdRemoveParticipant.GetTrigger().SetMiddlewares(RequireActiveTicketMW, RequireTicketStaffMW))
	container.AddCommand(cmdRenameTicket, cmdRenameTicket.GetTrigger().SetMiddlewares(RequireActiveTicketMW, RequireTicketStaffMW))
	container.AddCommand(cmdCloseTicket, cmdCloseTicket.GetTrigger().SetMiddlewares(RequireActiveTicketMW, RequireTicketStaffOrAuthorMW))
	container.AddCommand(cmdAdminsOnly, cmdAdminsOnly.GetTrigger().SetMiddlewares(RequireActiveTicketMW, RequireTicketAdminMW))
	container.AddCommand(cmdMenuCreate, cmdMenuCreate.GetTrigger().SetMiddlewares(ProhibitActiveTicketMW))

	commands.RegisterSlashCommandsContainer(container, false, TicketCommandsRolesRunFuncfunc)
}

func TicketCommandsRolesRunFuncfunc(gs *dstate.GuildSet) ([]int64, error) {
	conf, err := models.FindTicketConfigG(context.Background(), gs.ID)
	if err != nil {
		if err != sql.ErrNoRows {
			return nil, err
		}

		conf = &models.TicketConfig{}
	}

	if !conf.Enabled {
		return nil, nil
	}

	// use the everyone role to signify that everyone can use the commands
	return []int64{gs.ID}, nil
}

func RequireActiveTicketMW(inner dcmd.RunFunc) dcmd.RunFunc {
	return func(data *dcmd.Data) (any, error) {
		if data.Context().Value(CtxKeyCurrentTicket) == nil {
			return "This command can only be run in a active ticket", nil
		}

		return inner(data)
	}
}

const (
	errNotTicketStaff         = "Only ticket staff (ticket mod or admin roles, or the Manage Channels permission) can use this command."
	errNotTicketStaffOrAuthor = "Only the ticket author or ticket staff (ticket mod or admin roles, or the Manage Channels permission) can close this ticket."
	errNotTicketAdmin         = "Only ticket admins (ticket admin roles, or the Manage Server or Administrator permission) can use this command."
)

func isTicketStaff(conf *models.TicketConfig, roles []int64, guildPerms int64) bool {
	if common.ContainsInt64SliceOneOf(roles, conf.ModRoles) || isTicketAdmin(conf, roles, guildPerms) {
		return true
	}
	return guildPerms&discordgo.PermissionManageChannels != 0
}

func isTicketAdmin(conf *models.TicketConfig, roles []int64, guildPerms int64) bool {
	if common.ContainsInt64SliceOneOf(roles, conf.AdminRoles) {
		return true
	}
	return guildPerms&(discordgo.PermissionAdministrator|discordgo.PermissionManageGuild) != 0
}

func memberRolesAndGuildPerms(data *dcmd.Data) ([]int64, int64, error) {
	ms := data.GuildData.MS
	if ms == nil || ms.Member == nil {
		return nil, 0, nil
	}
	perms, err := data.GuildData.GS.GetMemberPermissions(0, ms.User.ID, ms.Member.Roles)
	return ms.Member.Roles, perms, err
}

func ticketPermMW(allowed func(data *dcmd.Data, conf *models.TicketConfig, roles []int64, perms int64) bool, denied string) func(dcmd.RunFunc) dcmd.RunFunc {
	return func(inner dcmd.RunFunc) dcmd.RunFunc {
		return func(data *dcmd.Data) (any, error) {
			conf := data.Context().Value(CtxKeyConfig).(*models.TicketConfig)
			roles, perms, err := memberRolesAndGuildPerms(data)
			if err != nil {
				return nil, err
			}
			if !allowed(data, conf, roles, perms) {
				return denied, nil
			}
			return inner(data)
		}
	}
}

var RequireTicketStaffMW = ticketPermMW(func(_ *dcmd.Data, conf *models.TicketConfig, roles []int64, perms int64) bool {
	return isTicketStaff(conf, roles, perms)
}, errNotTicketStaff)

var RequireTicketAdminMW = ticketPermMW(func(_ *dcmd.Data, conf *models.TicketConfig, roles []int64, perms int64) bool {
	return isTicketAdmin(conf, roles, perms)
}, errNotTicketAdmin)

var RequireTicketStaffOrAuthorMW = ticketPermMW(func(data *dcmd.Data, conf *models.TicketConfig, roles []int64, perms int64) bool {
	currentTicket := data.Context().Value(CtxKeyCurrentTicket).(*Ticket)
	return currentTicket.Ticket.AuthorID == data.Author.ID || isTicketStaff(conf, roles, perms)
}, errNotTicketStaffOrAuthor)

func ProhibitActiveTicketMW(inner dcmd.RunFunc) dcmd.RunFunc {
	return func(data *dcmd.Data) (any, error) {
		if data.Context().Value(CtxKeyCurrentTicket) != nil {
			return "This command cannot be run in a active ticket", nil
		}

		return inner(data)
	}
}

type CtxKey int

const (
	CtxKeyConfig        CtxKey = iota
	CtxKeyCurrentTicket CtxKey = iota
)

type Ticket struct {
	Ticket       *models.Ticket
	Participants []*models.TicketParticipant
}

func createLogs(gs *dstate.GuildSet, conf *models.TicketConfig, ticket *models.Ticket, adminOnly bool) error {

	if !conf.TicketsUseTXTTranscripts && !conf.DownloadAttachments {
		return nil // nothing to do here
	}

	channelID := ticket.ChannelID

	attachments := make([][]*discordgo.MessageAttachment, 0)

	msgs := make([]*discordgo.Message, 0, 100)
	before := int64(0)

	totalAttachmentSize := 0
	for {
		m, err := common.BotSession.ChannelMessages(channelID, 100, int64(before), 0, 0)
		if err != nil {
			return err
		}

		for _, msg := range m {
			// download attachments
		OUTER:
			for _, att := range msg.GetMessageAttachments() {
				msg.Content += fmt.Sprintf("(attachment: %s)", att.Filename)

				totalAttachmentSize += att.Size
				if totalAttachmentSize > 100000000 {
					// above 100MB, ignore...
					break
				}

				// group them up
				for i, ag := range attachments {
					combinedSize := 0
					for _, a := range ag {
						combinedSize += a.Size
					}

					if att.Size+combinedSize > 8000000 {
						continue
					}

					// room left in this zip file
					attachments[i] = append(ag, att)
					continue OUTER
				}

				// we didn't find a grouping
				attachments = append(attachments, []*discordgo.MessageAttachment{att})
			}
		}

		// either continue fetching more or append to messages slice
		if conf.TicketsUseTXTTranscripts {
			msgs = append(msgs, m...)
		}

		if len(msgs) > 100000 {
			break // hard limit at 100k
		}

		if len(m) == 100 {
			// More...
			before = m[len(m)-1].ID
		} else {
			break
		}
	}

	if conf.TicketsUseTXTTranscripts && gs.GetChannel(transcriptChannel(conf, adminOnly)) != nil {
		formattedTranscript := createTXTTranscript(ticket, msgs)

		channel := transcriptChannel(conf, adminOnly)
		_, err := common.BotSession.ChannelFileSendWithMessage(channel, fmt.Sprintf("transcript-%d-%s.txt", ticket.LocalID, ticket.Title), fmt.Sprintf("transcript-%d-%s.txt", ticket.LocalID, ticket.Title), formattedTranscript)
		if err != nil {
			return err
		}
	}

	// compress and send the attachments
	if conf.DownloadAttachments && gs.GetChannel(transcriptChannel(conf, adminOnly)) != nil {
		archiveAttachments(conf, ticket, attachments, adminOnly)
	}

	return nil
}

const (
	maxAttachmentArchiveSize = 8000000
	maxAttachmentsTotalSize  = 100000000
)

var errAttachmentTooLarge = errors.New("attachment too large")

var attachmentHTTPClient = &http.Client{Timeout: 30 * time.Second}

func downloadAttachment(url string, limit int64) ([]byte, error) {
	resp, err := attachmentHTTPClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errAttachmentTooLarge
	}
	return data, nil
}

func archiveAttachments(conf *models.TicketConfig, ticket *models.Ticket, groups [][]*discordgo.MessageAttachment, adminOnly bool) {
	channel := transcriptChannel(conf, adminOnly)
	var skipped []string
	totalDownloaded := 0

	download := func(att *discordgo.MessageAttachment, limit int) []byte {
		remaining := maxAttachmentsTotalSize - totalDownloaded
		if limit > remaining {
			limit = remaining
		}
		if limit <= 0 {
			skipped = append(skipped, att.Filename)
			return nil
		}
		data, err := downloadAttachment(att.URL, int64(limit))
		if err != nil {
			skipped = append(skipped, att.Filename)
			return nil
		}
		totalDownloaded += len(data)
		return data
	}

	for _, ag := range groups {
		if len(ag) == 1 {
			data := download(ag[0], maxAttachmentArchiveSize)
			if data == nil {
				continue
			}

			fName := fmt.Sprintf("attachments-%d-%s-%s", ticket.LocalID, ticket.Title, ag[0].Filename)
			_, _ = common.BotSession.ChannelFileSendWithMessage(channel, fName, fName, bytes.NewReader(data))
			continue
		}

		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		archived := 0
		groupSize := 0
		for _, v := range ag {
			data := download(v, maxAttachmentArchiveSize-groupSize)
			if data == nil {
				continue
			}

			f, err := zw.Create(v.Filename)
			if err != nil {
				logger.WithError(err).Info("failed creating zip file")
				continue
			}

			if _, err = f.Write(data); err != nil {
				continue
			}
			groupSize += len(data)
			archived++
		}

		zw.Close()
		if archived == 0 {
			continue
		}

		fname := fmt.Sprintf("attachments-%d-%s.zip", ticket.LocalID, ticket.Title)
		_, err := common.BotSession.ChannelFileSendWithMessage(channel, fname, fname, &buf)
		if err != nil {
			logger.WithError(err).WithField("guild", ticket.GuildID).WithField("ticket", ticket.LocalID).Error("[tickets] failed archiving batch of attachments")
		}
	}

	if len(skipped) > 0 {
		msg := fmt.Sprintf("Skipped %d attachment(s) from ticket #%d that failed to download or exceeded the size limit: %s", len(skipped), ticket.LocalID, strings.Join(skipped, ", "))
		_, _ = common.BotSession.ChannelMessageSendComplex(channel, &discordgo.MessageSend{
			Content:         common.CutStringShort(msg, 2000),
			AllowedMentions: discordgo.AllowedMentions{},
		})
	}
}

const TicketTXTDateFormat = "2006 Jan 02 15:04:05"

func createTXTTranscript(ticket *models.Ticket, msgs []*discordgo.Message) *bytes.Buffer {
	var buf bytes.Buffer

	// Add UTF-8 BOM at the beginning
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	fmt.Fprintf(&buf, "Transcript of ticket #%d - %s, opened by %s at %s, closed at %s.\n\n",
		ticket.LocalID, ticket.Title, ticket.AuthorUsernameDiscrim, ticket.CreatedAt.UTC().Format(TicketTXTDateFormat), ticket.ClosedAt.Time.UTC().Format(TicketTXTDateFormat))

	// traverse reverse for correct order (they come in with new-old order, we want old-new)
	for _, m := range slices.Backward(msgs) {

		// serialize message content
		ts, _ := m.Timestamp.Parse()

		forward := ""
		if len(m.MessageSnapshots) >= 1 {
			// space is necessary here to retain nice formatting
			forward = " FORWARDED"
		}

		fmt.Fprintf(&buf, "[%s] %s (%d)%s: ", ts.UTC().Format(TicketTXTDateFormat), m.Author.String(), m.Author.ID, forward)
		contents := m.GetMessageContents()
		if len(contents) > 0 {
			for _, c := range contents {
				if c != "" {
					buf.WriteString(c)
				}
			}
			if len(m.GetMessageEmbeds()) > 0 {
				buf.WriteString(", ")
			}
		}

		// serialize embeds
		for _, v := range m.GetMessageEmbeds() {
			marshalled, err := json.Marshal(v)
			if err != nil {
				continue
			}

			buf.Write(marshalled)
		}

		buf.WriteRune('\n')
	}

	return &buf
}

func setTicketAdminOnly(conf *models.TicketConfig, currentTicket *Ticket, cs *dstate.ChannelState) (string, error) {
	isThreadedTicket := cs.Type == discordgo.ChannelTypeGuildPrivateThread
	if !isThreadedTicket {
		modOverwrites := make([]discordgo.PermissionOverwrite, 0)
		for _, ow := range cs.PermissionOverwrites {
			if ow.Type == discordgo.PermissionOverwriteTypeRole && slices.Contains(conf.ModRoles, ow.ID) {
				modOverwrites = append(modOverwrites, ow)
			}
		}
		for _, v := range modOverwrites {
			var err error
			// remove the mods from this ticket
			if (v.Allow & InTicketPerms) == InTicketPerms {
				// remove it from allows
				newAllows := v.Allow & (^InTicketPerms)
				err = common.BotSession.ChannelPermissionSet(cs.ID, v.ID, discordgo.PermissionOverwriteTypeRole, newAllows, v.Deny)
			}
			if err != nil {
				logger.WithError(err).WithField("guild", cs.GuildID).Error("[tickets] failed to remove channel overwrite")
				return "", err
			}
		}
		return "All mods roles removed, ticket is now admin only.", nil
	}
	lastMemberID := ""
	memberList := make([]*discordgo.ThreadMember, 0)
	endReached := false
	for !endReached {
		nextMemberlist, err := common.BotSession.ThreadMembers(cs.ID, 100, true, lastMemberID)
		if err != nil {
			return "", err
		}
		memberList = append(memberList, nextMemberlist...)
		if len(nextMemberlist) < 100 {
			endReached = true
		}
		lastMemberID = discordgo.StrID(nextMemberlist[len(nextMemberlist)-1].ID)
	}

	for _, v := range memberList {
		isAuthor := v.UserID == currentTicket.Ticket.AuthorID
		isBot := v.UserID == common.BotUser.ID
		isAdmin := common.ContainsInt64SliceOneOf(v.Member.Roles, conf.AdminRoles)
		isMod := common.ContainsInt64SliceOneOf(v.Member.Roles, conf.ModRoles)
		if isAuthor || isBot || isAdmin || !isMod {
			continue
		}
		err := common.BotSession.ThreadMemberRemove(cs.ID, discordgo.StrID(v.UserID))
		if err != nil {
			logger.WithError(err).WithField("guild", cs.GuildID).Error("[tickets] failed to remove thread member")
			return "", err
		}
	}

	return "All mods removed, ticket is now admin only.", nil
}

func unsetTicketAdminOnly(conf *models.TicketConfig, cs *dstate.ChannelState) (string, error) {
	isThreadedTicket := cs.Type == discordgo.ChannelTypeGuildPrivateThread
	if isThreadedTicket {
		var mentions strings.Builder
		mentions.WriteString("Adding the mod roles back to the ticket: ")
		for _, roleID := range conf.ModRoles {
			mentions.WriteString(" <@&" + strconv.FormatInt(roleID, 10) + ">")
		}
		message := &discordgo.MessageSend{
			Content: mentions.String(),
			AllowedMentions: discordgo.AllowedMentions{
				Roles: discordgo.IDSlice(conf.ModRoles),
			},
		}
		_, err := common.BotSession.ChannelMessageSendComplex(cs.ID, message)
		if err != nil {
			logger.WithError(err).WithField("guild", cs.GuildID).Error("[tickets] failed to send message to thread")
			return "", err
		}
	} else {
		modOverwrites := make([]discordgo.PermissionOverwrite, 0)
		for _, ow := range cs.PermissionOverwrites {
			if ow.Type == discordgo.PermissionOverwriteTypeRole && slices.Contains(conf.ModRoles, ow.ID) {
				modOverwrites = append(modOverwrites, ow)
			}
		}

		// update existing overwrites
		for _, v := range modOverwrites {
			var err error
			// add back the mods to this ticket
			if (v.Allow & InTicketPerms) != InTicketPerms {
				// add it back to allows, remove from denies
				newAllows := v.Allow | InTicketPerms
				newDenies := v.Deny & (^InTicketPerms)
				err = common.BotSession.ChannelPermissionSet(cs.ID, v.ID, discordgo.PermissionOverwriteTypeRole, newAllows, newDenies)
			}

			if err != nil {
				logger.WithError(err).WithField("guild", cs.GuildID).Error("[tickets] failed to add channel overwrite")
				return "", err
			}

		}
	}

	return "Added all mod roles back to the ticket.", nil
}

func isTicketAdminOnly(conf *models.TicketConfig, currentTicket *Ticket, cs *dstate.ChannelState) bool {
	isThreadedTicket := cs.Type == discordgo.ChannelTypeGuildPrivateThread
	if isThreadedTicket || currentTicket.Ticket.IsAdminOnly {
		return currentTicket.Ticket.IsAdminOnly
	}

	//legacy check
	isAdminsOnlyCurrently := true
	for _, ow := range cs.PermissionOverwrites {
		if ow.Type == discordgo.PermissionOverwriteTypeRole && slices.Contains(conf.ModRoles, ow.ID) {
			if (ow.Allow & InTicketPerms) == InTicketPerms {
				// one of the mod roles has ticket perms, this is not a admin ticket currently
				isAdminsOnlyCurrently = false
			}
		}
	}

	return isAdminsOnlyCurrently
}

func transcriptChannel(conf *models.TicketConfig, adminOnly bool) int64 {
	if adminOnly && conf.TicketsTranscriptsChannelAdminOnly != 0 {
		return conf.TicketsTranscriptsChannelAdminOnly
	}

	return conf.TicketsTranscriptsChannel
}

func createTicketThread(conf *models.TicketConfig, gs *dstate.GuildSet, authorID int64, subject string) (int64, *discordgo.Channel, error) {
	if gs.GetChannel(conf.TicketsThreadChannelID) == nil {
		return 0, nil, errors.New("the configured ticket thread channel is not in this server")
	}

	id, err := common.GenLocalIncrID(gs.ID, "ticket")
	if err != nil {
		return 0, nil, err
	}

	threadName := fmt.Sprintf("%d-%s", id, subject)
	channel, err := common.BotSession.ThreadStartComplex(conf.TicketsThreadChannelID, &discordgo.ThreadStart{
		Name:                threadName,
		Type:                discordgo.ChannelTypeGuildPrivateThread,
		AutoArchiveDuration: 10080,
		Invitable:           false,
	})

	if err != nil {
		return 0, nil, err
	}

	err = common.BotSession.ThreadMemberAdd(channel.ID, discordgo.StrID(authorID))
	if err != nil {
		logger.WithError(err).Error("Failed adding user to thread")
	}

	// add all the mod and admin roles
	var modMention strings.Builder
	modMention.WriteString("Added the following mod roles to the ticket: ")
	for _, v := range conf.ModRoles {
		modMention.WriteString(" <@&" + strconv.FormatInt(v, 10) + ">")
	}
	message := &discordgo.MessageSend{
		Content: modMention.String(),
		AllowedMentions: discordgo.AllowedMentions{
			Roles: discordgo.IDSlice(conf.ModRoles),
		},
	}
	_, err = common.BotSession.ChannelMessageSendComplex(channel.ID, message)
	if err != nil {
		logger.WithError(err).WithField("guild", gs.ID).Error("[tickets] failed to send message to thread")
		return 0, nil, err
	}

	// add admin roles
	var adminMention strings.Builder
	adminMention.WriteString("Added the following admin roles to the ticket: ")
	for _, v := range conf.AdminRoles {
		adminMention.WriteString(" <@&" + strconv.FormatInt(v, 10) + ">")
	}

	message = &discordgo.MessageSend{
		Content: adminMention.String(),
		AllowedMentions: discordgo.AllowedMentions{
			Roles: discordgo.IDSlice(conf.AdminRoles),
		},
	}

	_, err = common.BotSession.ChannelMessageSendComplex(channel.ID, message)
	if err != nil {
		logger.WithError(err).WithField("guild", gs.ID).Error("[tickets] failed to send message to thread")
		return 0, nil, err
	}

	return id, channel, nil
}

func createTicketChannel(conf *models.TicketConfig, gs *dstate.GuildSet, authorID int64, subject string) (int64, *discordgo.Channel, error) {
	// assemble the permission overwrites for the channel were about to create
	overwrites := []*discordgo.PermissionOverwrite{
		{
			Type:  discordgo.PermissionOverwriteTypeMember,
			ID:    authorID,
			Allow: InTicketPerms,
		},
		{
			Type: discordgo.PermissionOverwriteTypeRole,
			ID:   gs.ID,
			Deny: InTicketPerms,
		},
		{
			Type:  discordgo.PermissionOverwriteTypeMember,
			ID:    common.BotUser.ID,
			Allow: InTicketPerms | discordgo.PermissionManageChannels,
		},
	}

	// add all the mod and admin roles
OUTER:
	for _, v := range conf.ModRoles {
		for _, po := range overwrites {
			if po.Type == discordgo.PermissionOverwriteTypeRole && po.ID == v {
				po.Allow |= InTicketPerms
				continue OUTER
			}
		}

		// not found in existing
		overwrites = append(overwrites, &discordgo.PermissionOverwrite{
			Type:  discordgo.PermissionOverwriteTypeRole,
			ID:    v,
			Allow: InTicketPerms,
		})
	}

	// add admin roles
OUTER2:
	for _, v := range conf.AdminRoles {
		for _, po := range overwrites {
			if po.Type == discordgo.PermissionOverwriteTypeRole && po.ID == v {
				po.Allow |= InTicketPerms
				continue OUTER2
			}
		}

		// not found in existing
		overwrites = append(overwrites, &discordgo.PermissionOverwrite{
			Type:  discordgo.PermissionOverwriteTypeRole,
			ID:    v,
			Allow: InTicketPerms,
		})
	}

	// inherit settings from category
	// TODO: disabled because of a issue with discord recently pushed change that disallows bots from creating channels with permissions they don't have
	// TODO: automatically filter those out
	// overwrites = applyChannelParentSettings(gs, conf.TicketsChannelCategory, overwrites)

	// generate the ID for this ticket
	id, err := common.GenLocalIncrID(gs.ID, "ticket")
	if err != nil {
		return 0, nil, err
	}

	channel, err := common.BotSession.GuildChannelCreateWithOverwrites(gs.ID, fmt.Sprintf("%d-%s", id, subject), discordgo.ChannelTypeGuildText, conf.TicketsChannelCategory, overwrites)
	if err != nil {
		return 0, nil, err
	}

	return id, channel, nil
}

func applyChannelParentSettings(gs *dstate.GuildSet, parentCategoryID int64, overwrites []*discordgo.PermissionOverwrite) []*discordgo.PermissionOverwrite {
	cs := gs.GetChannel(parentCategoryID)
	if cs == nil {
		return overwrites
	}

	channel_overwrites := make([]*discordgo.PermissionOverwrite, len(cs.PermissionOverwrites))
	for i := range overwrites {
		channel_overwrites[i] = &cs.PermissionOverwrites[i]
	}

	return applyChannelParentSettingsOverwrites(channel_overwrites, overwrites)
}

func applyChannelParentSettingsOverwrites(parentOverwrites []*discordgo.PermissionOverwrite, newChannelOverwrites []*discordgo.PermissionOverwrite) []*discordgo.PermissionOverwrite {
OUTER:
	for _, v := range parentOverwrites {
		for _, nov := range newChannelOverwrites {
			if nov.Type == v.Type && nov.ID == v.ID {

				nov.Deny |= v.Deny
				nov.Allow |= v.Allow

				// 0 the overlapping bits on the denies
				nov.Deny ^= (nov.Deny & nov.Allow)

				continue OUTER
			}
		}

		// did not find existing overwrite, make a new one
		cop := *v
		newChannelOverwrites = append(newChannelOverwrites, &cop)
	}

	return newChannelOverwrites
}
