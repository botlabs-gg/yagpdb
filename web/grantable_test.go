package web

import (
	"context"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
)

type grantableForm struct {
	Inner struct {
		Role int64 `grantable:"true"`
	}
	Roles []int64 `grantable:"true"`
}

type savedRolesForm struct {
	grantableForm
	saved []int64
}

func (f *savedRolesForm) SavedRoles(ctx context.Context, guildID int64) ([]int64, error) {
	return f.saved, nil
}

func TestGrantableRolesMustBeBelowEditor(t *testing.T) {
	g := &dstate.GuildSet{
		GuildState: dstate.GuildState{ID: 1, OwnerID: 99},
		Roles: []discordgo.Role{
			{ID: 10, Position: 1},
			{ID: 20, Position: 5},
			{ID: 30, Position: 9},
		},
	}
	member := &discordgo.Member{User: &discordgo.User{ID: 2}, Roles: []int64{20}}
	ctx := context.WithValue(context.Background(), common.ContextKeyUserMember, member)

	below := &grantableForm{Roles: []int64{10}}
	below.Inner.Role = 10
	if !validateGrantableRoles(ctx, g, TemplateData{}, below) {
		t.Error("a role below the editor was refused")
	}

	above := &grantableForm{}
	above.Inner.Role = 30
	if validateGrantableRoles(ctx, g, TemplateData{}, above) {
		t.Error("a role above the editor was accepted through a nested struct")
	}

	inSlice := &grantableForm{Roles: []int64{10, 30}}
	if validateGrantableRoles(ctx, g, TemplateData{}, inSlice) {
		t.Error("a role above the editor was accepted in a list")
	}

	resaved := &savedRolesForm{saved: []int64{30}}
	resaved.Roles = []int64{10, 30}
	if !validateGrantableRoles(ctx, g, TemplateData{}, resaved) {
		t.Error("re-saving a role that was already saved was refused")
	}

	added := &savedRolesForm{saved: []int64{10}}
	added.Roles = []int64{30}
	if validateGrantableRoles(ctx, g, TemplateData{}, added) {
		t.Error("adding a role above the editor was accepted because another role was saved")
	}
}
