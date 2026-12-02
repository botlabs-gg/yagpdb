package feeds

import (
	"strings"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

// Mentions renders a feed's mention settings the way announcements post them
func Mentions(everyone bool, roles []int64) string {
	if everyone {
		return "@everyone"
	}

	mentions := make([]string, 0, len(roles))
	for _, roleID := range roles {
		mentions = append(mentions, "<@&"+discordgo.StrID(roleID)+">")
	}
	return strings.Join(mentions, " ")
}
