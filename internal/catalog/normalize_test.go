package catalog

import "testing"

func TestNormalizeProviderListings(t *testing.T) {
	greenhouse := []byte(`{"jobs":[{"id":12,"title":" Engineer ","location":{"name":"London"},"content":"Build"}]}`)
	jobs, err := Normalize("greenhouse", greenhouse)
	if err != nil || len(jobs) != 1 || jobs[0].Title != "Engineer" || jobs[0].SourceID != "12" {
		t.Fatalf("jobs=%+v error=%v", jobs, err)
	}
	ashby := []byte(`{"jobs":[{"jobUrl":"https://example.invalid/1","title":"Engineer","isListed":true},{"jobUrl":"https://example.invalid/2","title":"Private","isListed":false}]}`)
	jobs, err = Normalize("ashby", ashby)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%+v error=%v", jobs, err)
	}
	for _, raw := range []string{`{"jobs":null}`, `{"jobs":[{"title":"x","id":0}]}`, `{"jobs":[{"id":1,"title":"x"},{"id":1,"title":"x"}]}`} {
		if _, err = Normalize("greenhouse", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err = Normalize("ashby", []byte(`{"jobs":[{"jobUrl":"x","title":"x"}]}`)); err == nil {
		t.Fatal("accepted unknown listing state")
	}
}
