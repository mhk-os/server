package race

import (
	"slices"
	"testing"
	"time"

	"github.com/mhk-os/server/internal/proto"
)

func finish(rs *raceState, slot int, ms int32, laps int, at time.Time) {
	lapMs := make([]int32, laps)
	for i := range lapMs {
		lapMs[i] = ms / int32(laps)
	}
	rs.onFinished(rs.seats[slot], &proto.Finished{FinishMs: ms, LapMs: lapMs, Slot: proto.OwnSlot}, at)
}

// The race goes on for the room's finish wait after the first finisher, 30 s when the spec leaves it 0.
func TestFinishWait(t *testing.T) {
	for _, c := range []struct {
		wait uint16
		want time.Duration
	}{{0, 30 * time.Second}, {10, 10 * time.Second}, {300, 300 * time.Second}} {
		rs, env, _ := newTestRace(3, Spec{FinishWait: c.wait})
		goAt := startRace(t, rs)
		at := goAt.Add(60 * time.Second)
		finish(rs, 0, 60000, 3, at)
		rs.tick(at.Add(c.want - time.Millisecond))
		if env.finishedN != 0 {
			t.Fatalf("finish wait %d: ended before %v", c.wait, c.want)
		}
		rs.tick(at.Add(c.want))
		if env.finishedN != 1 {
			t.Fatalf("finish wait %d: not ended after %v", c.wait, c.want)
		}
	}
}

// With endAtLine, once a kart finished the others finish with fewer laps at the line. Finishers rank by laps, then
// time, lapped finishers carry lapsDown, and the race ends once every kart still racing finished.
func TestEndAtLine(t *testing.T) {
	rs, env, _ := newTestRace(5, Spec{EndAtLine: true, Anticheat: true})
	goAt := startRace(t, rs)
	setState(rs, rs.seats[4], proto.KartState{Lap: 2, RaceDistance: 500})
	// Before anybody finished, fewer laps are implausible as always.
	finish(rs, 3, 50000, 2, goAt.Add(50*time.Second))
	if !rs.seats[3].finished || rs.seats[3].finishLaps != 3 || len(rs.seats[3].strikes) != 1 {
		t.Fatalf("short finish before the first one: laps %d strikes %d", rs.seats[3].finishLaps,
			len(rs.seats[3].strikes))
	}
	rs, env, _ = newTestRace(5, Spec{EndAtLine: true, Anticheat: true})
	goAt = startRace(t, rs)
	setState(rs, rs.seats[4], proto.KartState{Lap: 2, RaceDistance: 500})
	finish(rs, 0, 60000, 3, goAt.Add(60*time.Second))
	finish(rs, 2, 62000, 2, goAt.Add(62*time.Second))
	finish(rs, 3, 63000, 1, goAt.Add(63*time.Second))
	finish(rs, 1, 65000, 3, goAt.Add(65*time.Second))
	if len(rs.seats[2].strikes) != 0 || len(rs.seats[3].strikes) != 0 || rs.seats[2].finishLaps != 2 {
		t.Fatalf("finishes at the line struck or miscounted: laps %d", rs.seats[2].finishLaps)
	}
	if env.finishedN != 0 {
		t.Fatal("ended with a kart still racing")
	}
	rs.leave(rs.seats[4], OutcomeLeft, "", goAt.Add(66*time.Second))
	if env.finishedN != 1 {
		t.Fatal("not ended once every kart still racing finished")
	}
	want := []Placement{
		{Slot: 0, AccountID: acc(0), Username: "r", Position: 1, FinishMs: 60000, Outcome: OutcomeFinished},
		{Slot: 1, AccountID: acc(1), Username: "r", Position: 2, FinishMs: 65000, Outcome: OutcomeFinished},
		{Slot: 2, AccountID: acc(2), Username: "r", Position: 3, FinishMs: 62000, Outcome: OutcomeFinished, LapsDown: 1},
		{Slot: 3, AccountID: acc(3), Username: "r", Position: 4, FinishMs: 63000, Outcome: OutcomeFinished, LapsDown: 2},
		{Slot: 4, AccountID: acc(4), Username: "r", Position: 5, Outcome: OutcomeLeft},
	}
	if !slices.Equal(env.placements, want) {
		t.Fatalf("placements\n%+v\nwant\n%+v", env.placements, want)
	}

	// The finish wait still ends it, karts still out on the track are DNF without lapsDown.
	rs, env, _ = newTestRace(3, Spec{EndAtLine: true, FinishWait: 10})
	goAt = startRace(t, rs)
	finish(rs, 1, 60000, 3, goAt.Add(60*time.Second))
	finish(rs, 0, 61000, 2, goAt.Add(61*time.Second))
	rs.tick(goAt.Add(70 * time.Second))
	if env.finishedN != 1 || env.placements[1].LapsDown != 1 || env.placements[2].Outcome != OutcomeDNF ||
		env.placements[2].LapsDown != 0 {
		t.Fatalf("finish wait with endAtLine: %+v", env.placements)
	}

	// Without endAtLine a short finish after the first one stays a strike and counts as the full race.
	rs, _, _ = newTestRace(3, Spec{Anticheat: true})
	goAt = startRace(t, rs)
	finish(rs, 1, 60000, 3, goAt.Add(60*time.Second))
	finish(rs, 0, 61000, 2, goAt.Add(61*time.Second))
	if len(rs.seats[0].strikes) != 1 || rs.seats[0].finishLaps != 3 {
		t.Fatalf("short finish without endAtLine: strikes %d laps %d", len(rs.seats[0].strikes),
			rs.seats[0].finishLaps)
	}
}

// Last Man Standing knocks out the kart furthest behind once every kart still in but one completed the lap, ends
// with one kart left and ranks the karts still in first, then the knocked-out ones last out first.
func TestLastManStanding(t *testing.T) {
	rs, env, _ := newTestRace(4, Spec{Mode: ModeLastManStanding, Laps: 3})
	goAt := startRace(t, rs)
	lap := func(slot int, lap uint8, dist float32) {
		setState(rs, rs.seats[slot], proto.KartState{Lap: lap, RaceDistance: dist})
	}
	lap(0, 2, 1100)
	lap(1, 2, 1050)
	lap(2, 1, 990)
	lap(3, 1, 900)
	rs.tick(goAt.Add(60 * time.Second))
	if rs.elimCount != 0 {
		t.Fatal("knocked out before all but one completed lap 1")
	}
	lap(2, 2, 1010)
	rs.tick(goAt.Add(61 * time.Second))
	e := env.of(0, proto.PushEliminated)
	if !rs.seats[3].eliminated || len(e) != 4 || e[0].(*proto.Eliminated).Slot != 3 ||
		e[0].(*proto.Eliminated).AttackerSlot != proto.NoSlot {
		t.Fatalf("lap 1 knockout: %v", e)
	}
	// A ghost's finish is ignored, it no longer races.
	finish(rs, 3, 62000, 3, goAt.Add(62*time.Second))
	if rs.seats[3].finished {
		t.Fatal("ghost finished")
	}
	lap(0, 3, 2100)
	lap(1, 3, 2050)
	lap(2, 2, 1900)
	rs.tick(goAt.Add(120 * time.Second))
	if !rs.seats[2].eliminated || rs.seats[2].elimOrder != 2 || env.finishedN != 0 {
		t.Fatal("lap 2 knockout")
	}
	// Clients send no Finished in Last Man Standing, the finished flag of the state completes the last lap.
	setState(rs, rs.seats[0], proto.KartState{Lap: 3, RaceDistance: 3000, Flags: proto.KartFinished})
	if env.finishedN != 0 {
		t.Fatal("ended before the last knockout")
	}
	rs.tick(goAt.Add(181 * time.Second))
	if !rs.seats[1].eliminated || env.finishedN != 1 {
		t.Fatal("the last lap's knockout did not end the race")
	}
	want := []Placement{
		{Slot: 0, AccountID: acc(0), Username: "r", Position: 1, FinishMs: 181000, Outcome: OutcomeFinished},
		{Slot: 1, AccountID: acc(1), Username: "r", Position: 2, FinishMs: 181000, Outcome: OutcomeFinished},
		{Slot: 2, AccountID: acc(2), Username: "r", Position: 3, FinishMs: 120000, Outcome: OutcomeFinished},
		{Slot: 3, AccountID: acc(3), Username: "r", Position: 4, FinishMs: 61000, Outcome: OutcomeFinished},
	}
	if !slices.Equal(env.placements, want) {
		t.Fatalf("placements\n%+v\nwant\n%+v", env.placements, want)
	}

	// Laps decided in the same step knock out one kart each, two here.
	rs, env, _ = newTestRace(4, Spec{Mode: ModeLastManStanding})
	goAt = startRace(t, rs)
	lap(0, 3, 2100)
	lap(1, 3, 2000)
	lap(2, 3, 1900)
	lap(3, 2, 1500)
	rs.tick(goAt.Add(100 * time.Second))
	if !rs.seats[3].eliminated || !rs.seats[2].eliminated || rs.seats[1].eliminated || env.finishedN != 0 {
		t.Fatal("knockouts of two laps decided in one step")
	}

	// The race ends once no human is in any more, ghosts do not count.
	rs, env, _ = newAIRace(2, 1, Spec{Mode: ModeLastManStanding})
	goAt = startRace(t, rs)
	for slot, st := range []proto.KartState{{Lap: 2, RaceDistance: 1200}, {Lap: 2, RaceDistance: 1100}} {
		rs.seats[slot].state, rs.seats[slot].hasState = st, true
	}
	lap(2, 1, 800)
	rs.tick(goAt.Add(70 * time.Second))
	if !rs.seats[2].eliminated || env.finishedN != 1 || env.placements[2].Slot != 2 {
		t.Fatalf("human knocked out: %+v", env.placements)
	}

	// And at the race time limit, karts still in rank by distance.
	rs, env, _ = newTestRace(3, Spec{Mode: ModeLastManStanding})
	goAt = startRace(t, rs)
	lap(0, 1, 100)
	lap(1, 1, 300)
	rs.tick(goAt.Add(raceTimeLimit))
	if env.finishedN != 1 || env.placements[0].Slot != 1 || env.placements[1].Slot != 0 ||
		env.placements[0].FinishMs != int32(raceTimeLimit.Milliseconds()) {
		t.Fatalf("time limit: %+v", env.placements)
	}
}

func ghostLoaded() *proto.RaceLoaded {
	l := testLoaded()
	for i := range l.Boxes {
		l.Boxes[i].RespawnTenths = 300
	}
	l.Pool = append(l.Pool,
		proto.PoolEntry{PowerupID: "mhk2.turbo_can", Charges: 1, BattleCharges: 2},
		proto.PoolEntry{PowerupID: "mhkt.oil", Charges: 1, BattleCharges: 1}) // outside the lobby's packs
	return l
}

func ghostBattle(t *testing.T, spec Spec) (*raceState, *fakeEnv, time.Time) {
	t.Helper()
	spec.Mode, spec.Items = ModeBattle, true
	rs, env, _ := newTestRace(4, spec)
	for _, s := range rs.seats {
		rs.onLoaded(s, ghostLoaded(), t0)
	}
	if rs.phase != phaseRacing {
		t.Fatalf("phase %d after loading", rs.phase)
	}
	now := rs.goAt.Add(time.Second)
	for _, s := range rs.seats {
		setState(rs, s, proto.KartState{Pos: proto.Vec3{0, 0, 0}, Health: 100})
	}
	rs.eliminate(rs.seats[0], 1, 60, now)
	env.reset()
	return rs, env, now
}

// Ghosts take boxes only with ghost items, then from the light pool of the lobby's packs. Without ghost items the box
// stays for the others. Ghosts use their items, are immune to other karts' hits, and score nothing.
func TestGhostItems(t *testing.T) {
	rs, env, now := ghostBattle(t, Spec{GhostItems: true})
	ghost := rs.seats[0]
	for _, box := range []uint16{0, 1} {
		ghost.held, ghost.charges = "", 0
		setState(rs, ghost, proto.KartState{Pos: rs.agreed.Boxes[box].Pos, Health: 0})
		rs.onPickup(ghost, &proto.ItemPickup{BoxID: box, Slot: proto.OwnSlot}, now)
		g := env.of(acc(0), proto.PushItemGranted)
		if len(g) != 1 || g[0].(*proto.ItemGranted).PowerupID != "mhk2.turbo_can" || g[0].(*proto.ItemGranted).Charges != 2 {
			t.Fatalf("box %d: ghost grant %v", box, g)
		}
		env.reset()
	}
	// The ghost uses its item.
	ghost.usableAt = now
	rs.onUse(ghost, &proto.ItemUse{UseID: 1<<24 | 1, TargetSlot: proto.NoSlot, Slot: proto.OwnSlot}, now)
	if u := env.of(acc(1), proto.PushItemUsed); len(u) != 1 || len(env.of(0, proto.PushItemUseRejected)) != 0 {
		t.Fatalf("ghost use %v", u)
	}
	env.reset()
	// Other karts' hits on the ghost are denied, its own hazards are relayed.
	rs.onHitTaken(ghost, &proto.HitTaken{AttackerSlot: 2, UseID: 3<<24 | 1, EffectID: "hit", Slot: proto.OwnSlot}, now)
	if len(env.of(0, proto.PushHitApplied)) != 0 {
		t.Fatal("hit on a ghost relayed")
	}
	rs.onHitTaken(ghost, &proto.HitTaken{AttackerSlot: proto.NoSlot, EffectID: "hazard", Slot: proto.OwnSlot}, now)
	if len(env.of(0, proto.PushHitApplied)) != 3 {
		t.Fatal("hazard on a ghost not relayed")
	}
	rs.uses[2<<24|1] = &use{owner: 1, powerupID: "mhk2.rocket"}
	rs.onHitSeen(rs.seats[2], &proto.HitSeen{VictimSlot: 0, AttackerSlot: 1, UseID: 2<<24 | 1}, now)
	if len(rs.claims) != 0 {
		t.Fatal("hit claim about a ghost counted")
	}
	// An elimination the ghost caused names no attacker.
	env.reset()
	rs.onEliminatedSelf(rs.seats[3], &proto.EliminatedSelf{AttackerSlot: 0, Slot: proto.OwnSlot}, now)
	if e := env.of(acc(1), proto.PushEliminated); len(e) != 1 || e[0].(*proto.Eliminated).AttackerSlot != proto.NoSlot {
		t.Fatalf("elimination by a ghost %v", e)
	}

	// Without ghost items the ghost drives through and the box stays for the karts still in.
	rs, env, now = ghostBattle(t, Spec{})
	rs.onPickup(rs.seats[0], &proto.ItemPickup{BoxID: 0, Slot: proto.OwnSlot}, now)
	if d := env.of(acc(0), proto.PushItemDenied); len(d) != 1 || d[0].(*proto.ItemDenied).Reason != proto.DenyCannotReceive {
		t.Fatalf("ghost pickup without ghost items %v", d)
	}
	rs.onPickup(rs.seats[1], &proto.ItemPickup{BoxID: 0, Slot: proto.OwnSlot}, now)
	if g := env.of(acc(1), proto.PushItemGranted); len(g) != 1 || g[0].(*proto.ItemGranted).PowerupID != "mhk2.rocket" {
		t.Fatalf("box consumed by a ghost: %v", g)
	}

	// Custom odds that leave the light powerups out leave a ghost nothing.
	rs, env, now = ghostBattle(t, Spec{GhostItems: true, ItemOdds: []proto.ItemOdds{{PowerupID: "mhk2.rocket", Percent: 100}}})
	rs.onPickup(rs.seats[0], &proto.ItemPickup{BoxID: 0, Slot: proto.OwnSlot}, now)
	d := env.of(acc(0), proto.PushItemDenied)
	if len(env.of(acc(0), proto.PushItemGranted)) != 0 || len(d) != 1 || d[0].(*proto.ItemDenied).Reason != proto.DenyCannotReceive {
		t.Fatal("ghost drew a powerup the odds switch off")
	}
}
