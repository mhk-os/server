package proto

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"

	"github.com/mhk-os/server/internal/wire"
)

// TestSetLoadoutCosmetics pins the cosmetics after driver and kart (the C# codec tests assert the same hex) and reads
// the body of clients that send none.
func TestSetLoadoutCosmetics(t *testing.T) {
	m := SetLoadout{CharacterID: "c", KartID: "k", Cosmetics: []Cosmetic{{ID: "a", Color: [4]uint8{1, 2, 3, 4}}}}
	pinHex(t, &m, "0163"+"016b"+"01"+"0161"+"01020304")
	var old SetLoadout
	if err := old.Decode(wire.NewReader([]byte{1, 'c', 1, 'k'})); err != nil || old.CharacterID != "c" || old.KartID != "k" || old.Cosmetics != nil {
		t.Fatalf("body without cosmetics: %+v (%v)", old, err)
	}
	var tooMany SetLoadout
	body := append([]byte{1, 'c', 1, 'k', MaxCosmetics + 1}, bytes.Repeat([]byte{0, 0, 0, 0, 0}, MaxCosmetics+1)...)
	if err := tooMany.Decode(wire.NewReader(body)); err == nil {
		t.Fatal("more than MaxCosmetics accepted")
	}
}

// TestRaceSetupCosmetics pins the trailing cosmetics lists (the C# codec tests assert the same hex) and reads the
// setup of servers that send none.
func TestRaceSetupCosmetics(t *testing.T) {
	setup := RaceSetup{TrackID: "t", AIHost: NoSlot, UDPKey: bytes.Repeat([]byte{7}, UDPKeySize),
		Grid: []RaceSlot{{Slot: 0, CharacterID: "c", KartID: "k", AI: true},
			{Slot: 1, AccountID: 9, Username: "u", CharacterID: "c", KartID: "k",
				Cosmetics: []Cosmetic{{ID: "a", Color: [4]uint8{1, 2, 3, 4}}}}}}
	b := Encode(&setup)
	trailer := "02" + "00" + "01" + "0161" + "01020304"
	if got := hex.EncodeToString(b); got[len(got)-len(trailer):] != trailer {
		t.Fatalf("trailer of %s, want %s", got, trailer)
	}
	var back RaceSetup
	if err := back.Decode(wire.NewReader(b)); err != nil || !reflect.DeepEqual(back, setup) {
		t.Fatalf("decoded %+v (%v)", back, err)
	}
	var old RaceSetup
	if err := old.Decode(wire.NewReader(b[:len(b)-len(trailer)/2])); err != nil || old.Grid[1].Cosmetics != nil {
		t.Fatalf("setup without cosmetics: %+v (%v)", old.Grid, err)
	}
}

func TestValidCosmetics(t *testing.T) {
	in := []Cosmetic{{ID: "game.cosmetic.cape"}, {ID: ""}, {ID: "bad id"}, {ID: "mod.hat", Color: [4]uint8{9, 9, 9, 9}}}
	want := []Cosmetic{{ID: "game.cosmetic.cape"}, {ID: "mod.hat", Color: [4]uint8{9, 9, 9, 9}}}
	if got := ValidCosmetics(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("ValidCosmetics = %+v, want %+v", got, want)
	}
	if ValidCosmetics(nil) != nil {
		t.Fatal("no cosmetics should stay nil")
	}
}
