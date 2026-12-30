package automod

import (
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/automod/models"
	"github.com/botlabs-gg/yagpdb/v2/web"
)

func TestTooManyPartsAreRejected(t *testing.T) {
	parts := make([]*models.AutomodRuleDatum, MaxRuleParts+1)
	for i := range parts {
		parts[i] = &models.AutomodRuleDatum{TypeID: 300}
	}

	kept, ok, err := CheckLimits(nil, &models.AutomodRule{}, web.TemplateData{}, parts)
	if err != nil {
		t.Fatal(err)
	}
	if ok || len(kept) != len(parts) {
		t.Fatalf("expected the rule to be rejected without dropping parts, got ok=%v with %d parts", ok, len(kept))
	}
}
