package base62

import "testing"

func TestRoundTrip(t *testing.T) {
	ids := []uint64{1, 2, 3, 42, 999, 1_000_000, keyspace - 1}
	seen := map[string]uint64{}
	for _, id := range ids {
		code := Encode(id)
		if len(code) == 0 || len(code) > 7 {
			t.Fatalf("Encode(%d) = %q: bad length", id, code)
		}
		got, err := Decode(code)
		if err != nil || got != id {
			t.Fatalf("Decode(Encode(%d)) = %d, %v", id, got, err)
		}
		if prev, dup := seen[code]; dup {
			t.Fatalf("collision: ids %d and %d both encode to %q", prev, id, code)
		}
		seen[code] = id
	}
}

func TestSequentialIDsAreNotSequentialCodes(t *testing.T) {
	if Encode(1) == "1" || Encode(2) == "2" {
		t.Fatal("codes leak raw sequential IDs")
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "has space", "toolong99", "emoji🎉"} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("Decode(%q) should fail", bad)
		}
	}
}
