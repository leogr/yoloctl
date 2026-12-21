package msgref

import "testing"

func TestRoundTrip(t *testing.T) {
	id := "a3a1c3ff-6ac3-4b06-a6ad-2c1fac3a50b4"
	ref, ok := Encode(id)
	if !ok || len(ref) != Len {
		t.Fatalf("Encode(%q) = %q, %v", id, ref, ok)
	}
	back, ok := Decode(ref)
	if !ok || back != id {
		t.Fatalf("Decode(%q) = %q, %v; want %q", ref, back, ok, id)
	}
	if !Valid(ref) {
		t.Fatalf("Valid(%q) = false", ref)
	}
}

func TestStrict(t *testing.T) {
	for _, ref := range []string{
		"",
		"m:",
		"m:o6HD_2rDSwamrSwfrDpQtA=", // padding
		"m:o6HD_2rDSwamrSwfrDpQt",   // short
		"m:o6HD_2rDSwamrSwfrDpQtAx", // long
		"m:o6HD/2rDSwamrSwfrDpQtA",  // other alphabet
		"m:o6HD_2rDSwamrSwfrDpQtB",  // nonzero unused bits
		"M:o6HD_2rDSwamrSwfrDpQtA",  // prefix case
		" m:o6HD_2rDSwamrSwfrDpQtA", // padded
	} {
		if Valid(ref) {
			t.Errorf("Valid(%q) = true", ref)
		}
	}
	for _, id := range []string{"A3A1C3FF-6AC3-4B06-A6AD-2C1FAC3A50B4", "a3a1c3ff6ac34b06a6ad2c1fac3a50b4", "a3a1c3ff-6ac3-4b06-a6ad-2c1fac3a50b"} {
		if _, ok := Encode(id); ok {
			t.Errorf("Encode(%q) accepted", id)
		}
	}
}
