package autorole

import (
	"slices"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

var configCache = common.CacheSet.RegisterSlot("autorole_config", func(key any) (any, error) {
	config, err := GetAutoroleConfig(key.(int64))
	return config, err
}, int64(0))

var logger = common.GetPluginLogger(&Plugin{})

func KeyGeneral(guildID int64) string { return "autorole:" + discordgo.StrID(guildID) + ":general" }
func KeyProcessing(guildID int64) string {
	return "autorole:" + discordgo.StrID(guildID) + ":processing"
}

type Plugin struct{}

func (p *Plugin) PluginInfo() *common.PluginInfo {
	return &common.PluginInfo{
		Name:     "Autorole",
		SysName:  "autorole",
		Category: common.PluginCategoryMisc,
	}
}

func RegisterPlugin() {
	p := &Plugin{}
	common.RegisterPlugin(p)
}

type AutoroleConfig struct {
	Role             int64   `json:",string" valid:"role,true" grantable:"true"`
	AdditionalRoles  []int64 `valid:"role,true" grantable:"true"`
	RequiredDuration int     `valid:"0,"`

	RequiredRoles            []int64 `valid:"role,true"`
	IgnoreRoles              []int64 `valid:"role,true"`
	OnlyOnJoin               bool
	AssignRoleAfterScreening bool
	IgnoreBots               bool

	// Configs saved before multiple autoroles have an unused "role" array, which would otherwise match
	// Role case-insensitively and fail to decode.
	LegacyRoles []int64 `json:"role,omitempty" schema:"-"`
}

const MaxAutorolesPremium = 5

func (conf *AutoroleConfig) AllRoles() []int64 {
	if conf.Role == 0 {
		return nil
	}

	roles := []int64{conf.Role}
	for _, r := range conf.AdditionalRoles {
		if r != 0 && !slices.Contains(roles, r) {
			roles = append(roles, r)
		}
	}
	return roles
}

func (conf *AutoroleConfig) MissingRoles(currentRoles []int64) []int64 {
	var missing []int64
	for _, r := range conf.AllRoles() {
		if !slices.Contains(currentRoles, r) {
			missing = append(missing, r)
		}
	}
	return missing
}

const (
	FullScanStarted int = iota + 1
	FullScanIterating
	FullScanIterationDone
	FullScanAssigningRole
	FullScanCancelled
)

func GetAutoroleConfig(guildID int64) (*AutoroleConfig, error) {
	conf := &AutoroleConfig{}
	err := common.GetRedisJson(KeyGeneral(guildID), conf)
	if err != nil {
		logger.WithError(err).WithField("guild", guildID).Error("failed retreiving autorole config")
	}
	conf.LegacyRoles = nil
	return conf, err
}
