package lobby

import (
	"reflect"
	"testing"

	"github.com/mhk-os/server/internal/proto"
)

// A member's cosmetics reach the race unchecked against the manifests, without the entries that are no content ids.
func TestCosmeticsReachTheRace(t *testing.T) {
	e := newEnv(t)
	e.ok(e.m.QuickJoin(e.player(1), 11))
	p := Player{AccountID: 1}
	must(t, e.m.SetLoadout(p, "game.huhn", "game.kart"))
	e.m.SetCosmetics(p, []proto.Cosmetic{{ID: "nomod.cape", Color: [4]uint8{220, 38, 38, 255}}, {ID: "no id"}})
	must(t, e.m.Vote(p, "mhk2.rome", ""))
	racers := e.races.last().racers
	human := racers[len(racers)-1]
	want := []proto.Cosmetic{{ID: "nomod.cape", Color: [4]uint8{220, 38, 38, 255}}}
	if human.AccountID != 1 || !reflect.DeepEqual(human.Cosmetics, want) {
		t.Fatalf("human racer %+v, want cosmetics %+v", human, want)
	}
	for _, r := range aiOf(racers) {
		if r.Cosmetics != nil {
			t.Fatalf("AI driver with cosmetics %+v", r)
		}
	}
}

// Outside a lobby there is nobody to dress.
func TestCosmeticsOutsideALobby(t *testing.T) {
	e := newEnv(t)
	e.m.SetCosmetics(e.player(1), []proto.Cosmetic{{ID: "game.cosmetic.cape"}})
	if e.lobbyOf(1) != nil {
		t.Fatal("cosmetics joined a lobby")
	}
}
