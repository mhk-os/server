package lobby

import (
	"slices"
	"testing"

	"github.com/mhk-os/server/internal/proto"
	"github.com/mhk-os/server/internal/race"
)

// Rooms accept engine classes up to 250cc, up to 100 laps and finish waits of 10-300 s (0 takes 30 s). The race spec
// carries the room's finish rules and ghost items. Public lobbies wait 30 s with ghost items on.
func TestRoomRaceSettings(t *testing.T) {
	e := newEnv(t)
	p := e.player(1)
	s := room()
	st := e.ok(e.m.CreateRoom(p, s))
	if st.Settings.FinishWait != proto.DefaultFinishWait || st.Settings.EndAtLine || st.Settings.GhostItems {
		t.Fatalf("defaults %+v", st.Settings)
	}
	s.EngineClass, s.Laps, s.FinishWait, s.EndAtLine, s.GhostItems = 4, 100, 300, true, true
	must(t, e.m.UpdateRoom(p, s))
	must(t, e.m.SetLoadout(p, "game.huhn", "game.kart"))
	must(t, e.m.StartRace(p, "mhk2.rome", ""))
	spec := e.races.last().spec
	if spec.EngineClass != 4 || spec.Laps != 100 || spec.FinishWait != 300 || !spec.EndAtLine || !spec.GhostItems ||
		spec.Mode != race.ModeRace {
		t.Fatalf("spec %+v", spec)
	}

	pub := e.ok(e.m.QuickJoin(e.player(2), 1))
	if pub.Settings.FinishWait != proto.DefaultFinishWait || !pub.Settings.GhostItems || pub.Settings.EndAtLine ||
		pub.Settings.EngineClass != 2 {
		t.Fatalf("public settings %+v", pub.Settings)
	}
}

// A Last Man Standing room races race tracks with one lap less than karts, ignores its laps setting, starts no cups
// and passes lapsDown and positions on to the results.
func TestLastManStandingRoom(t *testing.T) {
	e := newEnv(t)
	p := e.player(1)
	s := room()
	s.Mode, s.Laps = proto.RoomLastManStanding, 5
	st := e.ok(e.m.CreateRoom(p, s))
	if st.Settings.Laps != 0 || st.Summary.Mode != proto.RoomLastManStanding {
		t.Fatalf("settings %+v", st.Settings)
	}
	must(t, e.m.SetLoadout(p, "game.huhn", "game.kart"))
	wantStatus(t, e.m.StartRace(p, "mhk2.arena", ""), proto.StatusBadRequest, "not a track")
	wantStatus(t, e.m.StartCup(p, "mhk2.cup", []string{"mhk2.rome"}), proto.StatusBadRequest, "Cups")
	must(t, e.m.StartRace(p, "mhk2.rome", ""))
	call := e.races.last()
	if call.spec.Mode != race.ModeLastManStanding || len(call.racers) != 4 || call.spec.Laps != 3 {
		t.Fatalf("spec %+v with %d karts", call.spec, len(call.racers))
	}
	l := e.lobbyOf(1)
	finish(t, e, l, call, []race.Placement{{Slot: 3, AccountID: 1, Username: "p1", Position: 1},
		{Slot: 0, Position: 2, AI: true}, {Slot: 1, Position: 3, AI: true, LapsDown: 2}}, proto.PhaseResults)
	res := e.push.of(1, proto.PushRaceResults)[0].(*proto.RaceResults)
	if res.Rows[0].Points != 15 || res.Rows[1].Points != 12 || res.Rows[2].LapsDown != 2 {
		t.Fatalf("results %+v", res.Rows)
	}

	// Alone with one kart the race still has a lap.
	e.clock.Advance(DefaultTiming.Results)
	s.MaxAI = 0
	must(t, e.m.UpdateRoom(p, s))
	must(t, e.m.StartRace(p, "mhk2.rome", ""))
	if call := e.races.last(); call.spec.Laps != 1 || len(call.racers) != 1 {
		t.Fatalf("lone kart spec %+v", call.spec)
	}
}

// A raceable arena counts as a race track and as an arena. Every room mode and custom championships take it, by name
// or as the random pick.
func TestRaceableArenas(t *testing.T) {
	e := newEnv(t)
	p := Player{AccountID: 1, Username: "p1"}
	e.cat.announce(1, testRulesVersion, append(slices.Clone(allPacks), "tincan")...)
	s := room()
	s.Packs, s.ItemOdds, s.MaxAI = []string{"tincan"}, nil, 0
	for _, mode := range []uint8{proto.RoomRaceSet, proto.RoomBattleSet, proto.RoomLastManStanding} {
		for _, track := range []string{"", "tincan.ring"} {
			s.Mode = mode
			e.ok(e.m.CreateRoom(p, s))
			must(t, e.m.SetLoadout(p, "game.huhn", "game.kart"))
			must(t, e.m.StartRace(p, track, ""))
			if call := e.races.last(); call.spec.TrackID != "tincan.ring" {
				t.Fatalf("mode %d, track %q: raced %q", mode, track, call.spec.TrackID)
			}
		}
	}
	s.Mode, s.TrackIDs = proto.RoomChampionship, []string{"tincan.ring", "tincan.ring"}
	if st := e.ok(e.m.CreateRoom(p, s)); st.Settings.RacesPerSet != 2 {
		t.Fatalf("championship of raceable arenas %+v", st.Settings)
	}
}
