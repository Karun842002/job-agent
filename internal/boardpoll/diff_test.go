package boardpoll

import (
	"encoding/json"
	"testing"
)

func TestShadowDiffComparesListings(t *testing.T) {
	previous := []byte(`{"jobs":[{"id":1,"title":"One"},{"id":2,"title":"Old"},{"id":3,"title":"Gone"}]}`)
	current := []byte(`{"jobs":[{"title":"One","id":1},{"id":2,"title":"New"},{"id":4,"title":"Added"}]}`)
	data, err := shadowDiff(1, "greenhouse", "cached", previous, current)
	if err != nil {
		t.Fatal(err)
	}
	var diff struct {
		Baseline bool `json:"has_live_baseline"`
		Added    int  `json:"observed_added"`
		Changed  int  `json:"observed_changed"`
		Removed  int  `json:"observed_removed"`
	}
	if err = json.Unmarshal(data, &diff); err != nil || !diff.Baseline || diff.Added != 1 || diff.Changed != 1 || diff.Removed != 1 {
		t.Fatalf("diff=%s error=%v", data, err)
	}
	if _, err = shadowDiff(1, "ashby", "mock", nil, []byte(`{"jobs":[{"jobUrl":"a"},{"jobUrl":"a"}]}`)); err == nil {
		t.Fatal("duplicate identities accepted")
	}
	if _, err = shadowDiff(1, "ashby", "mock", nil, []byte(`{"jobs":[{"title":"Unlisted","isListed":false}]}`)); err != nil {
		t.Fatalf("unlisted job: %v", err)
	}
}
