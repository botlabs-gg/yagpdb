package templates

import (
	"reflect"
	"strings"
	"testing"
	"time"

	commonmodels "github.com/botlabs-gg/yagpdb/v2/common/models"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

func TestTemplatesCannotMutateSharedData(t *testing.T) {
	msg := &discordgo.Message{ID: 1, ChannelID: 2, Content: "original"}

	ctx := NewContext(nil, nil, nil)
	ctx.Msg = msg
	ctx.Data["Message"] = msg

	_, err := ctx.Execute("{{.Message.UnmarshalJSON (toByte `{\"id\":\"5\",\"channel_id\":\"6\",\"content\":\"changed\"}`)}}")
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected UnmarshalJSON to be refused, got %v", err)
	}
	if msg.ID != 1 || msg.ChannelID != 2 || msg.Content != "original" {
		t.Fatalf("the message was changed: %+v", msg)
	}
}

func TestTemplateMethodsStillCallable(t *testing.T) {
	ctx := NewContext(nil, nil, nil)
	ctx.Msg = &discordgo.Message{}
	ctx.Data["User"] = &discordgo.User{ID: 3, Username: "u"}
	ctx.Data["When"] = time.Unix(0, 0).UTC()

	out, err := ctx.Execute(`{{.User.Mention}} {{(.When.Add 3600000000000).Hour}} {{$d := sdict}}{{$d.Set "a" 1}}{{$s := cslice}}{{$s = $s.Append 2}}{{$d.a}}{{index $s 0}}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "<@3> 1 12" {
		t.Fatalf("unexpected output %q", out)
	}
}

func TestMethodCheckTargetsOnlyDangerousMethods(t *testing.T) {
	model := reflect.ValueOf(&commonmodels.ExecutedCommand{})
	for _, name := range []string{"UpdateG", "DeleteG", "InsertG", "ReloadG"} {
		if err := checkTemplateMethod(model, name); err == nil {
			t.Errorf("expected %s to be refused", name)
		}
	}
	if err := checkTemplateMethod(reflect.ValueOf(time.Time{}), "Add"); err != nil {
		t.Errorf("time.Add was refused: %v", err)
	}
	if err := checkTemplateMethod(reflect.ValueOf(&discordgo.Message{}), "UnmarshalJSON"); err == nil {
		t.Error("expected UnmarshalJSON to be refused")
	}
	if err := checkTemplateMethod(reflect.ValueOf(&CustomCommandInteraction{}), "UnmarshalJSON"); err == nil {
		t.Error("expected UnmarshalJSON on the interaction to be refused")
	}
	if err := checkTemplateMethod(reflect.ValueOf(&discordgo.MessageEmbed{}), "MarshalNil"); err == nil {
		t.Error("expected MarshalNil to be refused")
	}
	if err := checkTemplateMethod(reflect.ValueOf(SDict{}), "Set"); err != nil {
		t.Errorf("sdict Set was refused: %v", err)
	}
	if err := checkTemplateMethod(reflect.ValueOf(&discordgo.MessageEdit{}), "SetContent"); err != nil {
		t.Errorf("SetContent was refused: %v", err)
	}
}
