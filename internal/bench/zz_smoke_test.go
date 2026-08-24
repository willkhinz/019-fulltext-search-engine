package bench

import "testing"

func TestCranfieldSmoke(t *testing.T) {
	rep, err := RunRelevance("../../third_party/cranfield", 42)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.String())
}
