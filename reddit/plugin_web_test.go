package reddit

import (
	"context"
	"fmt"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/premium"
	"github.com/botlabs-gg/yagpdb/v2/reddit/models"
	"github.com/volatiletech/sqlboiler/v4/types"
)

func terms(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return out
}

func TestFeedFiltersApply(t *testing.T) {
	premiumCtx := context.WithValue(context.Background(), premium.CtxKeyIsPremium, true)

	feed := &models.RedditFeed{}
	filters := FeedFilters{Flairs: []string{"News"}, ExcludedFlairs: []string{"Meme"}, Keywords: []string{"patch notes"}, ExcludedKeywords: []string{"leak"}}
	if err := filters.apply(premiumCtx, feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.FilterFlairs) != 1 || len(feed.FilterExcludedFlairs) != 1 || feed.FilterKeywords[0] != "patch notes" || feed.FilterExcludedKeywords[0] != "leak" {
		t.Errorf("unexpected filters %+v", feed)
	}

	if err := (FeedFilters{Flairs: terms("in", 6), ExcludedFlairs: terms("out", 5)}).apply(premiumCtx, &models.RedditFeed{}); err == nil {
		t.Error("expected more than 10 flairs across both lists to be rejected")
	}
	if err := (FeedFilters{Flairs: terms("in", 5), ExcludedFlairs: terms("out", 5)}).apply(premiumCtx, &models.RedditFeed{}); err != nil {
		t.Errorf("expected 10 flairs to be allowed: %v", err)
	}
	if err := (FeedFilters{ExcludedKeywords: terms("w", 21)}).apply(premiumCtx, &models.RedditFeed{}); err == nil {
		t.Error("expected more than 20 phrases in a list to be rejected")
	}

	existing := &models.RedditFeed{FilterFlairs: types.StringArray{"Kept"}}
	if err := (FeedFilters{Flairs: []string{"News"}}).apply(context.Background(), existing); err != nil || existing.FilterFlairs[0] != "Kept" {
		t.Error("expected filters from a server without premium to be ignored")
	}
}
