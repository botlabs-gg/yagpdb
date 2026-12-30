package dstate

import "slices"

import "github.com/botlabs-gg/yagpdb/v2/lib/discordgo"

const AllPermissions int64 = discordgo.PermissionAll

// Apply this mask to channel permissions to filter them out
// discord performs no server side validation so this is needed
// as to not run into some really weird situations
const ChannelPermsMask = ^(discordgo.PermissionAdministrator |
	discordgo.PermissionManageGuild |
	discordgo.PermissionChangeNickname |
	discordgo.PermissionManageRoles |
	discordgo.PermissionKickMembers |
	discordgo.PermissionBanMembers)

// InteractionPermissions merges the channel permissions discord sends in interactions with the member's server permissions,
// as server wide actions such as assigning roles are not affected by channel overwrites
func InteractionPermissions(channelPerms int64, serverPerms int64) int64 {
	return channelPerms&ChannelPermsMask | serverPerms&^ChannelPermsMask
}

// CalculatePermissions calculates the full permissions of a user
func CalculatePermissions(g *GuildState, guildRoles []discordgo.Role, overwrites []discordgo.PermissionOverwrite, memberID int64, roles []int64) (perms int64) {
	perms = CalculateBasePermissions(g.ID, g.OwnerID, guildRoles, memberID, roles)
	perms = ApplyChannelPermissions(perms, g.ID, overwrites, memberID, roles)
	return perms
}

// CalculateBasePermissions calculates the guild scope permissions, excluding channel overwrites
func CalculateBasePermissions(guildID int64, ownerID int64, guildRoles []discordgo.Role, memberID int64, roles []int64) (perms int64) {
	if ownerID == memberID {
		return AllPermissions
	}

	// everyone role first
	for _, role := range guildRoles {
		if role.ID == guildID {
			perms |= int64(role.Permissions)
			break
		}
	}

	// member roles
	for _, role := range guildRoles {
		if slices.Contains(roles, role.ID) {
			perms |= int64(role.Permissions)
		}
	}

	// Administrator bypasses channel overrides
	if perms&discordgo.PermissionAdministrator == discordgo.PermissionAdministrator {
		return AllPermissions
	}

	return perms
}

// ApplyChannelPermissions applies the channel permission overwrites to the input perms
func ApplyChannelPermissions(perms int64, guildID int64, overwrites []discordgo.PermissionOverwrite, memberID int64, roles []int64) int64 {
	return applyOverwrites(perms, guildID, overwrites, memberID, roles, ChannelPermsMask)
}

// ApplyChannelManageRoles applies only the Manage Roles overwrites to the input perms,
// which in a channel decide if its overwrites can be edited rather than if roles can be assigned
func ApplyChannelManageRoles(perms int64, guildID int64, overwrites []discordgo.PermissionOverwrite, memberID int64, roles []int64) int64 {
	return applyOverwrites(perms, guildID, overwrites, memberID, roles, discordgo.PermissionManageRoles)
}

func applyOverwrites(perms int64, guildID int64, overwrites []discordgo.PermissionOverwrite, memberID int64, roles []int64, mask int64) int64 {
	if len(overwrites) == 0 {
		return perms
	}

	// If user is admin or owner, overrides dont apply
	if perms == AllPermissions {
		return perms
	}

	// Apply chanel overwrites

	// Apply @everyone overrides from the channel.
	for _, overwrite := range overwrites {
		if guildID == overwrite.ID {
			perms &= ^int64(overwrite.Deny & mask)
			perms |= int64(overwrite.Allow & mask)
			break
		}
	}

	denies := int64(0)
	allows := int64(0)

	// Member overwrites can override role overrides, so do two passes with roles first
	for _, overwrite := range overwrites {
		for _, roleID := range roles {
			if overwrite.Type == discordgo.PermissionOverwriteTypeRole && roleID == overwrite.ID {
				denies |= int64(overwrite.Deny & mask)
				allows |= int64(overwrite.Allow & mask)
				break
			}
		}
	}

	perms &= ^int64(denies)
	perms |= int64(allows)

	for _, overwrite := range overwrites {
		if overwrite.Type == discordgo.PermissionOverwriteTypeMember && overwrite.ID == memberID {
			perms &= ^int64(overwrite.Deny & mask)
			perms |= int64(overwrite.Allow & mask)
			break
		}
	}

	return perms
}
