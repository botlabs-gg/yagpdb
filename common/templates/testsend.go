package templates

import (
	"github.com/botlabs-gg/yagpdb/v2/bot/botrest"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/mediocregopher/radix/v3"
)

const TestCooldownSeconds = 10

// ClaimTestSlot reports whether the guild may send a template test for this feature now, tests post real messages
// and some call outside APIs, so they're limited to one per TestCooldownSeconds
func ClaimTestSlot(guildID int64, feature string) (bool, error) {
	var resp string
	key := "template_test_cooldown:" + feature + ":" + discordgo.StrID(guildID)
	err := common.RedisPool.Do(radix.FlatCmd(&resp, "SET", key, true, "EX", TestCooldownSeconds, "NX"))
	return resp == "OK", err
}

// TestChannelError returns why the bot can't post a test in the channel, empty when it can
func TestChannelError(guild *dstate.GuildSet, channelID int64) (string, error) {
	cs := guild.GetChannel(channelID)
	if cs == nil {
		return "The test channel no longer exists, pick another channel", nil
	}

	perms, err := botrest.GetChannelPermissions(guild.ID, channelID)
	if err != nil {
		return "Couldn't check YAGPDB's permissions in #" + cs.Name + ", try again", err
	}

	const needed = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages
	if perms&discordgo.PermissionAdministrator == 0 && perms&needed != needed {
		return "YAGPDB can't send messages in #" + cs.Name + ", give it the View Channel and Send Messages permissions there", nil
	}
	return "", nil
}

// SendTestOutput posts what a template test produced, mentioning roles and everyone the way announcements do,
// what names the template being tested
func SendTestOutput(channelID int64, what, content string) {
	if content == "" {
		return
	}

	err := sendTestMessage(channelID, common.CutStringShort(content, 2000), discordgo.AllowedMentions{
		Parse: []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeRoles, discordgo.AllowedMentionTypeEveryone},
	})
	if err != nil {
		SendTestFailure(channelID, what, err)
	}
}

// SendTestFailure tells the channel a template test failed and why, what names the template being tested
func SendTestFailure(channelID int64, what string, testErr error) {
	content := common.CutStringShort("An error caused the test of the "+what+" to stop:\n`"+testErr.Error()+"`", 2000)
	err := sendTestMessage(channelID, content, discordgo.AllowedMentions{Parse: []discordgo.AllowedMentionType{}})
	if err != nil {
		logger.WithError(err).WithField("channel_id", channelID).Info("Failed sending template test failure")
	}
}

func sendTestMessage(channelID int64, content string, mentions discordgo.AllowedMentions) error {
	_, err := common.BotSession.ChannelMessageSendComplex(channelID, &discordgo.MessageSend{
		Content:         content,
		AllowedMentions: mentions,
	})
	return err
}

// TestSentMessage is the control panel notice shown once a test was handed to the bot
func TestSentMessage(guild *dstate.GuildSet, channelID int64) string {
	channel := "the channel"
	if cs := guild.GetChannel(channelID); cs != nil {
		channel = "#" + cs.Name
	}
	return "Test sent to " + channel
}

const TestSentToDMsMessage = "Test sent to your DMs"
