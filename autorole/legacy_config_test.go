package autorole

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConfigWithLegacyRoleArrayDecodes(t *testing.T) {
	saved := `{"Role":"123","role":[456,789],"AdditionalRoles":[321],"RequiredDuration":5}`

	var conf AutoroleConfig
	if err := json.Unmarshal([]byte(saved), &conf); err != nil {
		t.Fatalf("legacy config failed to decode: %v", err)
	}
	if conf.Role != 123 || len(conf.AdditionalRoles) != 1 || conf.RequiredDuration != 5 {
		t.Fatalf("legacy config decoded wrong: %+v", conf)
	}

	conf.LegacyRoles = nil
	out, _ := json.Marshal(conf)
	if strings.Contains(string(out), `"role"`) {
		t.Fatalf("legacy key written back: %s", out)
	}
}
