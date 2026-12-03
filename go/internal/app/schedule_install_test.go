package app

import "testing"

func TestParseTimesInTZ(t *testing.T) {
	times, err := ParseTimesInTZ("13:00,20:00", "Africa/Algiers")
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 2 {
		t.Fatalf("len=%d", len(times))
	}
}
