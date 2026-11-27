package race

import (
	"io"
	"log/slog"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/mhk-os/server/internal/proto"
	"github.com/mhk-os/server/internal/wire"
)

// aiStates feeds an AiStates payload from s at t0.
func aiStates(rs *raceState, s *seat, entries ...proto.AiStateEntry) {
	aiStatesAt(rs, s, t0, entries...)
}

// aiStatesAt feeds an AiStates payload from s at now.
func aiStatesAt(rs *raceState, s *seat, now time.Time, entries ...proto.AiStateEntry) {
	w := wire.NewWriter(64)
	(&proto.UDPAiStatesPayload{Entries: entries}).Encode(w)
	rs.onAiStates(s, w.Bytes(), now)
}

// ownState feeds an empty State of s's own kart at now: its states arrive, so it can take the AI karts over.
func ownState(rs *raceState, s *seat, now time.Time) {
	w := wire.NewWriter(64)
	(&proto.UDPStatePayload{}).Encode(w)
	rs.onState(s, w.Bytes(), now)
}

// aiState is the AiStates entry of AI slot slot.
func aiState(slot uint8, st proto.KartState) proto.AiStateEntry {
	return proto.AiStateEntry{Slot: slot, State: st}
}

func TestAIHostElection(t *testing.T) {
	rs, env, _ := newAIRace(3, 3, Spec{})
	if rs.aiHost != rs.seats[3] || rs.aiHostSlot() != 3 {
		t.Fatalf("host %v", rs.aiHostSlot())
	}
	// Loading counts only humans: AI karts never send RaceLoaded.
	startRace(t, rs)
	// Leaving hands the AI karts to the next human; everybody still in hears it, AI karts get nothing.
	rs.leave(rs.seats[3], OutcomeLeft, "", t0)
	hosts := env.of(0, proto.PushAiHost)
	if len(hosts) != 2 || hosts[0].(*proto.AiHost).Slot != 4 || rs.aiHost != rs.seats[4] ||
		len(env.of(acc(4), proto.PushAiHost)) != 1 || len(env.of(acc(5), proto.PushAiHost)) != 1 {
		t.Fatalf("AiHost pushes %v", hosts)
	}
	for _, p := range env.pushes {
		if p.acc < 100 {
			t.Fatalf("push %d to account %d (an AI kart)", p.typ, p.acc)
		}
	}
	env.reset()
	// A non-host leaving changes nothing; finishing does not end hosting.
	rs.leave(rs.seats[5], OutcomeLeft, "", t0)
	if len(env.of(0, proto.PushAiHost)) != 0 || rs.aiHost != rs.seats[4] {
		t.Fatal("non-host leave re-elected")
	}
	// AI karts never leave and are never struck, kicked or eligible.
	rs.leave(rs.seats[0], OutcomeLeft, "", t0)
	rs.strike(rs.seats[0], "x", t0)
	rs.kickCheater(rs.seats[0], "x", "y", t0)
	if rs.seats[0].out || len(rs.seats[0].strikes) != 0 || len(env.kicks) != 0 || rs.eligible(rs.seats[0]) {
		t.Fatal("AI seat left, struck, kicked or eligible")
	}
	if rs.seatOf(0) != nil {
		t.Fatal("account 0 resolved to an AI seat")
	}
	// The last human leaving ends the race: AI alone does not race.
	rs.leave(rs.seats[4], OutcomeLeft, "", t0)
	if env.finishedN != 1 || rs.aiHost != nil {
		t.Fatalf("no human left: finished %d", env.finishedN)
	}

	// Re-election during loading is pushed too, and loading completes over the remaining humans.
	rs, env, _ = newAIRace(2, 2, Spec{})
	rs.onLoaded(rs.seats[3], testLoaded(), t0)
	rs.leave(rs.seats[2], OutcomeLeft, "", t0)
	if h := env.of(acc(3), proto.PushAiHost); len(h) != 1 || h[0].(*proto.AiHost).Slot != 3 || rs.phase != phaseRacing {
		t.Fatalf("loading re-election %v phase %d", h, rs.phase)
	}

	// Without AI nobody hosts.
	rs, _, _ = newTestRace(3, Spec{})
	if rs.aiHost != nil || rs.aiHostSlot() != proto.NoSlot {
		t.Fatal("host without AI")
	}
}

// A host whose AiStates stop for 2 s after GO hands the AI karts to the lowest human whose own states still arrive;
// the new host gets the same grace, and without such a human the silent host stays. A host elected at setup is not
// silent at GO: its silence counts from GO.
func TestAIHostSilence(t *testing.T) {
	rs, env, _ := newAIRace(2, 3, Spec{})
	goAt := startRace(t, rs)
	host, next := rs.seats[2], rs.seats[4]
	ownState(rs, next, goAt)
	rs.tick(goAt.Add(time.Millisecond))
	if rs.aiHost != host || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("host replaced at GO for the countdown before it")
	}
	w := wire.NewWriter(64)
	(&proto.UDPAiStatesPayload{Entries: []proto.AiStateEntry{aiState(0, proto.KartState{Tick: 60})}}).Encode(w)
	heard := goAt.Add(time.Second)
	rs.onAiStates(host, w.Bytes(), heard)
	// Slot 3's states stopped long ago, slot 4's still arrive.
	ownState(rs, rs.seats[3], t0)
	ownState(rs, next, heard.Add(aiHostSilence))
	rs.tick(heard.Add(aiHostSilence - time.Millisecond))
	if rs.aiHost != host || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("host replaced before its silence")
	}
	rs.tick(heard.Add(aiHostSilence))
	h := env.of(0, proto.PushAiHost)
	if rs.aiHost != next || len(h) != 3 || h[0].(*proto.AiHost).Slot != 4 {
		t.Fatalf("silent host: AiHost pushes %v, host %d", h, rs.aiHostSlot())
	}
	env.reset()
	rs.tick(heard.Add(2*aiHostSilence - time.Millisecond))
	if rs.aiHost != next || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("new host replaced within its grace")
	}
	rs.tick(heard.Add(10 * aiHostSilence))
	if rs.aiHost != next || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("silent host replaced by a human whose states stopped too")
	}
}

func TestAIPickup(t *testing.T) {
	rs, env, _ := newAIRace(2, 2, Spec{Items: true, Anticheat: true})
	goAt := startRace(t, rs)
	host, other := rs.seats[2], rs.seats[3]
	now := goAt.Add(time.Second)
	// No position check for AI karts: the host has no state near the box.
	rs.onPickup(host, &proto.ItemPickup{BoxID: 0, Tick: 60, Slot: 0}, now)
	g := env.of(0, proto.PushItemGranted)
	if len(g) != 2 || len(env.of(acc(2), proto.PushItemGranted)) != 1 || len(env.of(acc(3), proto.PushItemGranted)) != 1 {
		t.Fatalf("AI grant not sent to every human: %v", g)
	}
	if gr := g[0].(*proto.ItemGranted); gr.Slot != 0 || gr.PowerupID != "mhk2.rocket" || gr.Tick != 60 {
		t.Fatalf("grant %+v", gr)
	}
	if len(env.of(0, proto.PushItemBoxTaken)) != 0 || rs.seats[0].held != "mhk2.rocket" {
		t.Fatal("AI grant sent ItemBoxTaken or did not hold")
	}
	env.reset()
	// Held item: denied to the host only, with the AI slot; no strikes.
	rs.onPickup(host, &proto.ItemPickup{BoxID: 2, Slot: 0}, now)
	d := env.of(0, proto.PushItemDenied)
	if len(d) != 1 || len(env.of(acc(2), proto.PushItemDenied)) != 1 || d[0].(*proto.ItemDenied).Slot != 0 ||
		d[0].(*proto.ItemDenied).Reason != proto.DenyCannotReceive {
		t.Fatalf("AI deny %v", d)
	}
	// The box is taken for humans too.
	env.reset()
	setState(rs, other, proto.KartState{})
	rs.onPickup(other, &proto.ItemPickup{BoxID: 0, Slot: proto.OwnSlot}, now)
	if d := env.of(acc(3), proto.PushItemDenied); len(d) != 1 || d[0].(*proto.ItemDenied).Slot != 3 ||
		d[0].(*proto.ItemDenied).Reason != proto.DenyNotAvailable {
		t.Fatalf("taken by AI: %v", d)
	}
	env.reset()
	// Notifies about AI karts from a non-host, and about a human's slot from the host, are ignored.
	rs.onPickup(other, &proto.ItemPickup{BoxID: 1, Slot: 1}, now)
	rs.onPickup(host, &proto.ItemPickup{BoxID: 1, Slot: 3}, now)
	rs.onPickup(host, &proto.ItemPickup{BoxID: 1, Slot: 2}, now) // its own slot number, not OwnSlot
	rs.onPickup(host, &proto.ItemPickup{BoxID: 1, Slot: 9}, now)
	if len(env.pushes) != 0 || rs.seats[1].held != "" {
		t.Fatalf("ignored pickups pushed %v", env.pushes)
	}
	// Special boxes grant the AI slot's special.
	rs.agreed.Specials = append(rs.agreed.Specials, proto.Special{Slot: 1, PowerupID: "mhk2.aisuper"})
	rs.onPickup(host, &proto.ItemPickup{BoxID: 1, Slot: 1}, now)
	if g := env.of(acc(3), proto.PushItemGranted); len(g) != 1 || g[0].(*proto.ItemGranted).PowerupID != "mhk2.aisuper" {
		t.Fatalf("AI special %v", g)
	}
	for _, s := range rs.seats {
		if len(s.strikes) != 0 {
			t.Fatalf("slot %d struck", s.slot)
		}
	}
}

func TestAIUseHitsAndProjectiles(t *testing.T) {
	rs, env, _ := newAIRace(2, 3, Spec{Items: true, Anticheat: true})
	goAt := startRace(t, rs)
	host := rs.seats[2]
	now := goAt.Add(5 * time.Second)
	ai := rs.seats[1]
	ai.held, ai.charges = "mhk2.egg", 2
	useItem := func(from *seat, id uint32, slot uint8) uint8 {
		env.reset()
		rs.onUse(from, &proto.ItemUse{UseID: id, Tick: 9, TargetSlot: proto.NoSlot, Slot: slot}, now)
		if r := env.of(from.racer.AccountID, proto.PushItemUseRejected); len(r) == 1 {
			return r[0].(*proto.ItemUseRejected).Reason
		}
		return 0
	}
	// The use id must carry the AI slot; a wrong one is rejected to the host without a strike.
	if r := useItem(host, 3<<24|1, 1); r != proto.RejectNotHeld || len(host.strikes) != 0 {
		t.Fatalf("host-slot use id for AI: %d strikes %d", r, len(host.strikes))
	}
	if r := useItem(host, 2<<24|1, 1); r != 0 {
		t.Fatalf("AI use rejected: %d", r)
	}
	u := env.of(0, proto.PushItemUsed)
	if len(u) != 2 || len(env.of(acc(2), proto.PushItemUsed)) != 0 || u[0].(*proto.ItemUsed).Slot != 1 ||
		u[0].(*proto.ItemUsed).PowerupID != "mhk2.egg" || ai.charges != 1 {
		t.Fatalf("AI ItemUsed %v", u)
	}
	if r := useItem(rs.seats[3], 2<<24|2, 1); r != 0 || len(env.pushes) != 0 || ai.charges != 1 {
		t.Fatal("non-host AI use not ignored")
	}

	// ProjectileGone from the host ends tracking of the AI's use (the host counts as its owner).
	if rs.live[2<<24|1] == nil {
		t.Fatal("AI use not tracked")
	}
	for _, s := range rs.seats[3:] {
		setState(rs, s, proto.KartState{}, proto.ProjectileReport{UseID: 2<<24 | 1})
	}
	rs.onProjectileGone(rs.seats[4], &proto.ProjectileGone{UseID: 2<<24 | 1}, now)
	if rs.live[2<<24|1] == nil {
		t.Fatal("a non-owner ended tracking alone")
	}
	rs.onProjectileGone(host, &proto.ProjectileGone{UseID: 2<<24 | 1}, now)
	if rs.live[2<<24|1] != nil || rs.uses[2<<24|1].proj != nil {
		t.Fatal("host's ProjectileGone did not end the AI use")
	}

	// HitTaken about an AI kart from the host: HitApplied to everyone but the host, once per use.
	env.reset()
	rs.onHitTaken(host, &proto.HitTaken{AttackerSlot: 3, UseID: 4<<24 | 1, EffectID: "hit", Slot: 0}, now)
	rs.onHitTaken(host, &proto.HitTaken{AttackerSlot: 3, UseID: 4<<24 | 1, EffectID: "hit", Slot: 0}, now)
	h := env.of(0, proto.PushHitApplied)
	if len(h) != 2 || len(env.of(acc(2), proto.PushHitApplied)) != 0 || h[0].(*proto.HitApplied).VictimSlot != 0 {
		t.Fatalf("AI HitApplied %v", h)
	}
	env.reset()
	rs.onHitTaken(rs.seats[3], &proto.HitTaken{UseID: 4<<24 | 2, Slot: 0}, now)
	if len(env.pushes) != 0 {
		t.Fatal("non-host AI hit relayed")
	}
	// Hit claims and unknown-content reports about AI karts are ignored (cheat reports: TestAICheatReports).
	rs.uses[4<<24|3] = &use{owner: 3}
	rs.onHitSeen(rs.seats[3], &proto.HitSeen{VictimSlot: 0, AttackerSlot: 3, UseID: 4<<24 | 3}, now)
	rs.onHitSeen(rs.seats[4], &proto.HitSeen{VictimSlot: 0, AttackerSlot: 3, UseID: 4<<24 | 3}, now)
	rs.onUnknownContent(rs.seats[3], &proto.UnknownContent{Slot: 0, Kind: 2, ID: "x.y"}, now)
	rs.onUnknownContent(rs.seats[4], &proto.UnknownContent{Slot: 0, Kind: 2, ID: "x.y"}, now)
	rs.tickHits(now.Add(time.Second))
	if len(rs.claims) != 0 || len(env.reports) != 0 || len(rs.unknown) != 0 || len(env.pushes) != 0 {
		t.Fatalf("claims %d reports %d unknown %d pushes %d", len(rs.claims), len(env.reports), len(rs.unknown),
			len(env.pushes))
	}
}

func TestAIStatesRankingAndPlacements(t *testing.T) {
	rs, env, _ := newAIRace(2, 2, Spec{Items: true})
	goAt := startRace(t, rs)
	host, other := rs.seats[2], rs.seats[3]
	setState(rs, host, proto.KartState{RaceDistance: 500})
	setState(rs, other, proto.KartState{RaceDistance: 100})
	aiStates(rs, host, aiState(0, proto.KartState{Lap: 2, RaceDistance: 900, Health: 50}),
		aiState(1, proto.KartState{Lap: 1, RaceDistance: 300}), aiState(3, proto.KartState{RaceDistance: 9999}),
		aiState(40, proto.KartState{RaceDistance: 1}))
	if rs.seats[0].state.RaceDistance != 900 || rs.seats[0].state.Lap != 2 || rs.seats[0].state.Health != 50 ||
		other.state.RaceDistance != 100 || !rs.seats[0].hasState {
		t.Fatal("AiStates not applied to AI seats only")
	}
	// Ranking: AI 0 (900), host (500), AI 1 (300), other (100).
	for slot, want := range []float64{0, 2.0 / 3, 1.0 / 3, 1} {
		if got := rs.positionFraction(rs.seats[slot]); got != want {
			t.Fatalf("slot %d fraction %v, want %v", slot, got, want)
		}
	}
	// States from anybody but the host are ignored.
	aiStates(rs, other, aiState(1, proto.KartState{RaceDistance: 2000}))
	if rs.seats[1].state.RaceDistance != 300 {
		t.Fatal("non-host AiStates applied")
	}
	// An AI finish the server cannot believe is taken at its clock, without a strike; everybody hears it.
	at := goAt.Add(60 * time.Second)
	rs.onFinished(host, &proto.Finished{FinishMs: 10_000, LapMs: []int32{1, 1, 1}, Slot: 1}, at)
	pf := env.of(0, proto.PushPlayerFinished)
	if len(pf) != 2 || pf[0].(*proto.PlayerFinished).Slot != 1 || pf[0].(*proto.PlayerFinished).FinishMs != 60_000 ||
		!rs.seats[1].finished || len(host.strikes) != 0 {
		t.Fatalf("AI finish %v", pf)
	}
	// The first finisher (an AI kart) starts the default 30 s finish wait. The rest are DNF by distance.
	rs.tick(at.Add(proto.DefaultFinishWait*time.Second - time.Millisecond))
	if env.finishedN != 0 {
		t.Fatal("ended early")
	}
	rs.tick(at.Add(proto.DefaultFinishWait * time.Second))
	want := []Placement{
		{Slot: 1, Position: 1, FinishMs: 60_000, Outcome: OutcomeFinished, AI: true, CharacterID: "mhk2.char1"},
		{Slot: 0, Position: 2, Outcome: OutcomeDNF, AI: true, CharacterID: "mhk2.char0"},
		{Slot: 2, AccountID: acc(2), Username: "r", Position: 3, Outcome: OutcomeDNF},
		{Slot: 3, AccountID: acc(3), Username: "r", Position: 4, Outcome: OutcomeDNF},
	}
	if env.finishedN != 1 || !slices.Equal(env.placements, want) {
		t.Fatalf("placements\n%+v\nwant\n%+v", env.placements, want)
	}

	// Every kart finished: the race ends at once.
	rs, env, _ = newAIRace(1, 1, Spec{})
	goAt = startRace(t, rs)
	laps := []int32{1, 1, 1}
	rs.onFinished(rs.seats[1], &proto.Finished{FinishMs: 61_000, LapMs: laps, Slot: proto.OwnSlot}, goAt.Add(61*time.Second))
	if env.finishedN != 0 {
		t.Fatal("ended with the AI kart still driving")
	}
	rs.onFinished(rs.seats[1], &proto.Finished{FinishMs: 62_000, LapMs: laps, Slot: 0}, goAt.Add(62*time.Second))
	if env.finishedN != 1 || env.placements[1].Slot != 0 || !env.placements[1].AI {
		t.Fatalf("all finished %+v", env.placements)
	}
}

func TestAIBattle(t *testing.T) {
	rs, env, _ := newAIRace(2, 2, Spec{Mode: ModeBattle})
	goAt := startRace(t, rs)
	host := rs.seats[2]
	aiStates(rs, host, aiState(0, proto.KartState{Health: 3}), aiState(1, proto.KartState{Health: 7}))
	setState(rs, host, proto.KartState{Health: 5})
	// AI karts never get the silent-zero-health treatment (their host reports their eliminations).
	rs.tick(goAt.Add(time.Second))
	rs.tick(goAt.Add(4 * time.Second))
	if rs.seats[0].eliminated || rs.seats[1].eliminated {
		t.Fatal("AI kart eliminated without a report")
	}
	rs.onEliminatedSelf(rs.seats[3], &proto.EliminatedSelf{AttackerSlot: 1, Tick: 300, Slot: 0}, goAt.Add(5*time.Second))
	if rs.seats[0].eliminated {
		t.Fatal("non-host AI elimination accepted")
	}
	rs.onEliminatedSelf(host, &proto.EliminatedSelf{AttackerSlot: 1, Tick: 300, Slot: 0}, goAt.Add(5*time.Second))
	if e := env.of(0, proto.PushEliminated); len(e) != 2 || e[0].(*proto.Eliminated).Slot != 0 {
		t.Fatalf("AI Eliminated %v", e)
	}
	// No human alive ends the battle while an AI kart still drives; survivors rank by health (AI from AiStates).
	rs.onEliminatedSelf(rs.seats[3], &proto.EliminatedSelf{AttackerSlot: 1, Slot: proto.OwnSlot}, goAt.Add(6*time.Second))
	if env.finishedN != 0 {
		t.Fatal("ended with a human alive")
	}
	rs.onEliminatedSelf(host, &proto.EliminatedSelf{AttackerSlot: 1, Slot: proto.OwnSlot}, goAt.Add(7*time.Second))
	if env.finishedN != 1 {
		t.Fatal("battle without a live human did not end")
	}
	var slots []uint8
	for _, p := range env.placements {
		slots = append(slots, p.Slot)
	}
	if !slices.Equal(slots, []uint8{1, 2, 3, 0}) || !env.placements[0].AI {
		t.Fatalf("battle placements %+v", env.placements)
	}

	// The last kart alive being an AI kart ends it too.
	rs, env, _ = newAIRace(1, 1, Spec{Mode: ModeBattle})
	goAt = startRace(t, rs)
	rs.onEliminatedSelf(rs.seats[1], &proto.EliminatedSelf{AttackerSlot: 0, Slot: proto.OwnSlot}, goAt.Add(time.Second))
	if env.finishedN != 1 || env.placements[0].Slot != 0 {
		t.Fatalf("AI survivor %+v", env.placements)
	}
}

// fiftyKarts fills a race of humans + ai = 50 with typical states (3 effects) and addresses.
func fiftyKarts(t testing.TB, ai int) (*raceState, *fakeEnv) {
	rs, env, _ := newAIRace(ai, proto.MaxRacers-ai, Spec{})
	for _, s := range rs.seats {
		if !s.ai {
			rs.onLoaded(s, testLoaded(), t0)
		}
	}
	if rs.phase != phaseRacing {
		t.Fatalf("phase %d", rs.phase)
	}
	for _, s := range rs.seats {
		if s.ai {
			continue
		}
		setState(rs, s, proto.KartState{Tick: 100, Pos: proto.Vec3{float32(s.slot), 1, 2}, Lap: 1,
			RaceDistance: float32(s.slot), Health: 100, Effects: []uint16{1, 2, 3}})
		addr := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), 1000+uint16(s.slot))
		s.addr.Store(&addr)
	}
	if ai > 0 {
		entries := make([]proto.AiStateEntry, ai)
		for i := range entries {
			entries[i] = aiState(uint8(i), proto.KartState{Tick: 100, Pos: proto.Vec3{float32(i), 1, 2}, Lap: 1,
				RaceDistance: float32(i), Health: 100, Effects: []uint16{1, 2, 3}})
		}
		aiStatesAt(rs, rs.aiHost, rs.goAt.Add(2*time.Second), entries...) // tick 100 is 1.7 s after GO
	}
	return rs, env
}

// TestWorldFiftyRacers: with 50 humans every World datagram fits 1200 bytes and each racer gets all 49 others; with
// 48 AI karts the AI host gets the other human's state and the other human gets the host's and every AI kart's.
func TestWorldFiftyRacers(t *testing.T) {
	for _, ai := range []int{0, 48} {
		rs, env := fiftyKarts(t, ai)
		env.keepUDP = true
		rs.world(t0.Add(time.Second))
		got := map[uint16]map[uint8]bool{} // receiver port → slots
		for i, d := range env.datagrams {
			if len(d) > proto.UDPMaxDatagram {
				t.Fatalf("datagram of %d bytes", len(d))
			}
			h, payload, ok := proto.ParseUDP(d)
			to := rs.seats[env.udpTo[i]-1000]
			if !ok || h.Type != proto.UDPWorld || h.Token != to.token || !proto.NewUDPMac(to.key).Verify(d) {
				t.Fatalf("bad datagram %+v to slot %d", h, to.slot)
			}
			var w proto.UDPWorldPayload
			if err := w.Decode(wire.NewReader(payload)); err != nil {
				t.Fatal(err)
			}
			if got[env.udpTo[i]] == nil {
				got[env.udpTo[i]] = map[uint8]bool{}
			}
			for _, e := range w.Entries {
				if (rs.seats[e.Slot].ai && to == rs.aiHost) || e.Slot == to.slot || got[env.udpTo[i]][e.Slot] {
					t.Fatalf("entry for slot %d to slot %d", e.Slot, to.slot)
				}
				if e.State.Tick != 100 || len(e.State.Effects) != 3 {
					t.Fatalf("entry for slot %d: %+v", e.Slot, e.State)
				}
				got[env.udpTo[i]][e.Slot] = true
			}
		}
		humans := proto.MaxRacers - ai
		if len(got) != humans {
			t.Fatalf("%d AI: %d receivers", ai, len(got))
		}
		for port, slots := range got {
			want := proto.MaxRacers - 1
			if rs.seats[port-1000] == rs.aiHost {
				want = humans - 1
			}
			if len(slots) != want {
				t.Fatalf("%d AI: receiver %d got %d states, want %d", ai, port-1000, len(slots), want)
			}
		}
		t.Logf("%d AI: %d datagrams per World tick", ai, len(env.datagrams))
	}
}

// BenchmarkTick measures one 30 Hz race tick (World for every human plus the rule timers) of a full grid.
func BenchmarkTick(b *testing.B) {
	for _, c := range []struct {
		name string
		ai   int
	}{{"50humans", 0}, {"2humans48ai", 48}} {
		b.Run(c.name, func(b *testing.B) {
			rs, _ := fiftyKarts(b, c.ai)
			// Plain Info logging as in production: the per-tick paths must not pay for debug arguments.
			rs.log = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
			now := rs.goAt.Add(time.Second)
			b.ReportAllocs()
			for b.Loop() {
				rs.tick(now)
			}
		})
	}
}

// An AI kart's projectile: far reports are corrected, never struck.
func TestAIProjectileOutliersNotStruck(t *testing.T) {
	rs, env, _ := newAIRace(1, 4, Spec{Items: true, Anticheat: true})
	goAt := startRace(t, rs)
	ai := rs.seats[0]
	ai.held, ai.charges = "mhk2.rocket", 1
	id := uint32(1<<24 | 1)
	rs.onUse(rs.aiHost, &proto.ItemUse{UseID: id, TargetSlot: proto.NoSlot, Slot: 0}, goAt.Add(2*time.Second))
	for round := range 2 {
		for i, x := range []float32{10, 10.4, 9.8, 50} {
			setState(rs, rs.seats[1+i], proto.KartState{}, proto.ProjectileReport{UseID: id, Tick: 120,
				Pos: proto.Vec3{x, 0, 0}})
		}
		env.reset()
		rs.tickProjectiles(goAt.Add(time.Duration(3+round) * time.Second))
		if c := env.of(0, proto.PushProjectileCorrect); len(c) != 4 {
			t.Fatalf("round %d: %d corrections", round, len(c))
		}
	}
	for _, s := range rs.seats[1:] {
		if len(s.strikes) != 0 {
			t.Fatalf("slot %d struck over an AI projectile", s.slot)
		}
	}
}

// relayedAI returns the state of AI slot slot in the World the race sends human to now (ok false: none).
func relayedAI(t *testing.T, rs *raceState, env *fakeEnv, to *seat, slot uint8) (st proto.KartState, ok bool) {
	t.Helper()
	addr := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), 1000+uint16(to.slot))
	to.addr.Store(&addr)
	env.keepUDP, env.datagrams, env.udpTo = true, nil, nil
	rs.world(t0)
	for i, d := range env.datagrams {
		if env.udpTo[i] != addr.Port() {
			continue
		}
		_, payload, _ := proto.ParseUDP(d)
		var w proto.UDPWorldPayload
		if err := w.Decode(wire.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
		for _, e := range w.Entries {
			if e.Slot == slot {
				return e.State, true
			}
		}
	}
	return st, false
}

// The AI host's states are judged against each AI kart's previous one: implausible ones are neither taken nor
// relayed, stale ones are dropped silently, cuts may move a kart anywhere, height never counts.
func TestAIStatesPlausibility(t *testing.T) {
	rs, env, _ := newAIRace(1, 2, Spec{Anticheat: true})
	goAt := startRace(t, rs)
	host, other, ai := rs.seats[1], rs.seats[2], rs.seats[0]
	now := goAt.Add(10 * time.Second) // race tick 600
	base := proto.KartState{Tick: 300, Pos: proto.Vec3{0, 0, 0}, Lap: 1, RaceDistance: 100}
	feed := func(st proto.KartState) { aiStatesAt(rs, host, now, aiState(0, st)) }
	feed(base) // the first state is a snap
	at := func(tick uint32, f func(*proto.KartState)) proto.KartState {
		st := base
		st.Tick = tick
		f(&st)
		return st
	}
	steps := []struct {
		name   string
		st     proto.KartState
		taken  bool
		reject bool // counted as implausible (not just stale)
	}{
		// 0.5 s: 75 m at aiMaxSpeed + 10 m slack.
		{"fast but plausible", at(330, func(s *proto.KartState) { s.Pos = proto.Vec3{60, 0, 50}; s.RaceDistance = 180 }), true, false},
		{"fall", at(332, func(s *proto.KartState) { s.Pos = proto.Vec3{60, -900, 50} }), true, false},
		{"launch", at(334, func(s *proto.KartState) { s.Pos = proto.Vec3{60, 400, 50} }), true, false},
		{"stale tick", at(320, func(s *proto.KartState) { s.Pos = proto.Vec3{900, 0, 0} }), false, false},
		{"repeated tick", at(334, func(s *proto.KartState) { s.Pos = proto.Vec3{900, 0, 0} }), false, false},
		{"teleport", at(336, func(s *proto.KartState) { s.Pos = proto.Vec3{90, 400, 50} }), false, true},
		{"respawn cut", at(338, func(s *proto.KartState) { s.Pos = proto.Vec3{-500, 3, 0}; s.Flags = proto.KartCut }), true, false},
		{"race distance leap", at(340, func(s *proto.KartState) {
			s.Pos = proto.Vec3{-500, 3, 0}
			s.RaceDistance = 300
			s.Flags = proto.KartCut
		}), false, true},
		{"lap skipped", at(342, func(s *proto.KartState) { s.Pos = proto.Vec3{-500, 3, 0}; s.Lap = 3 }), false, true},
		{"lap back without cut", at(344, func(s *proto.KartState) { s.Pos = proto.Vec3{-500, 3, 0}; s.Lap = 0 }), false, true},
		{"lap back with cut", at(346, func(s *proto.KartState) { s.Pos = proto.Vec3{-500, 3, 0}; s.Lap = 0; s.Flags = proto.KartCut }), true, false},
		{"tick ahead of the clock", at(600+aiTickLead+1, func(s *proto.KartState) { s.Pos = proto.Vec3{-500, 3, 0}; s.Lap = 0 }), false, true},
		{"next lap", at(352, func(s *proto.KartState) { s.Pos = proto.Vec3{-500, 3, 0}; s.Lap = 1 }), true, false},
	}
	rejects := 0
	for _, c := range steps {
		before := ai.state
		feed(c.st)
		if c.reject {
			rejects++
		}
		got, ok := relayedAI(t, rs, env, other, 0)
		switch {
		case c.taken && (ai.state.Tick != c.st.Tick || ai.state.Pos != c.st.Pos || !ok || got.Pos != c.st.Pos):
			t.Fatalf("%s: not taken or not relayed (state %+v, relayed %+v)", c.name, ai.state, got)
		case !c.taken && (ai.state.Tick != before.Tick || ai.state.Pos != before.Pos || got.Pos != before.Pos):
			t.Fatalf("%s: taken (state %+v, relayed %+v)", c.name, ai.state, got)
		case rs.aiRejects != rejects:
			t.Fatalf("%s: %d rejections counted, want %d", c.name, rs.aiRejects, rejects)
		}
	}
	if rs.aiHost != host || len(host.strikes) != 0 || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("a few implausible states replaced or struck the host")
	}
}

// aiTeleports feeds n implausible AiStates (a 10 km jump each, without a cut) of AI slot 0 from s at now, after a
// plausible first one when s has none yet.
func aiTeleports(rs *raceState, s *seat, n int, now time.Time) {
	tick := uint32(now.Sub(rs.goAt) * ticksPerSecond / time.Second)
	if rs.seats[0].stateFrom != s {
		aiStatesAt(rs, s, now, aiState(0, proto.KartState{Tick: tick - 100}))
	}
	for i := range n {
		aiStatesAt(rs, s, now, aiState(0, proto.KartState{Tick: tick - 99 + uint32(i), Pos: proto.Vec3{10_000, 0, 0}}))
	}
}

// aiRejectsToHandOver implausible states within aiRejectWindow hand the AI karts to the lowest eligible human whose
// states arrive, strike the old host, which never gets them back from a validation; the new host's first state is a
// snap. Rejections further apart do not add up.
func TestAIHostImplausibleHandOver(t *testing.T) {
	rs, env, _ := newAIRace(1, 4, Spec{Anticheat: true})
	goAt := startRace(t, rs)
	host := rs.seats[1]
	now := goAt.Add(10 * time.Second)
	rs.seats[2].rttUs.Store(300_000) // not eligible: skipped
	for _, s := range rs.seats[1:] {
		ownState(rs, s, now)
	}
	aiTeleports(rs, host, aiRejectsToHandOver-1, now)
	aiTeleports(rs, host, aiRejectsToHandOver-1, now.Add(aiRejectWindow+time.Second))
	if rs.aiHost != host || len(host.strikes) != 0 || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("rejections in two windows added up")
	}
	now = now.Add(aiRejectWindow + time.Second)
	for _, s := range rs.seats[1:] {
		ownState(rs, s, now)
	}
	aiTeleports(rs, host, 1, now)
	h := env.of(0, proto.PushAiHost)
	if rs.aiHost != rs.seats[3] || len(h) != 4 || h[0].(*proto.AiHost).Slot != 3 {
		t.Fatalf("implausible host not replaced: host %d, pushes %v", rs.aiHostSlot(), h)
	}
	if len(host.strikes) != 1 || host.strikeWhy[0] != "implausible AI states" || !host.aiFlagged || host.out {
		t.Fatalf("old host strikes %v, flagged %v", host.strikeWhy, host.aiFlagged)
	}
	if rs.aiRejects != 0 {
		t.Fatal("the new host inherited rejections")
	}
	// The old host's datagrams are ignored now; the new host's first state is a snap.
	aiTeleports(rs, host, 1, now)
	if rs.seats[0].state.Pos[0] != 0 {
		t.Fatal("old host's state taken")
	}
	snap := proto.KartState{Tick: rs.seats[0].state.Tick + 2, Pos: proto.Vec3{-3000, 0, 0}, Lap: 2, RaceDistance: 900}
	aiStatesAt(rs, rs.seats[3], now, aiState(0, snap))
	if rs.seats[0].state.Pos != snap.Pos || rs.aiRejects != 0 {
		t.Fatal("new host's first state not taken as a snap")
	}
	// The next failure skips the flagged old host (lower slot, fresh states) for slot 4.
	env.reset()
	aiTeleports(rs, rs.seats[3], aiRejectsToHandOver, now.Add(time.Second))
	if rs.aiHost != rs.seats[4] || len(rs.seats[3].strikes) != 1 {
		t.Fatalf("second implausible host: host %d", rs.aiHostSlot())
	}
}

// Without anybody to take over, an implausible host stays and is struck once per window; once somebody can, the next
// rejection hands over without another strike.
func TestAIHostImplausibleNobodyToTakeOver(t *testing.T) {
	rs, env, _ := newAIRace(1, 2, Spec{Anticheat: true})
	goAt := startRace(t, rs)
	host, other := rs.seats[1], rs.seats[2]
	now := goAt.Add(10 * time.Second)
	ownState(rs, other, now.Add(-2*aiHostFresh)) // its states stopped
	aiTeleports(rs, host, 3*aiRejectsToHandOver, now)
	if rs.aiHost != host || len(env.of(0, proto.PushAiHost)) != 0 || len(host.strikes) != 1 || !host.aiFlagged {
		t.Fatalf("host %d, strikes %d in one window", rs.aiHostSlot(), len(host.strikes))
	}
	later := now.Add(aiRejectWindow + time.Second)
	aiTeleports(rs, host, aiRejectsToHandOver, later)
	if rs.aiHost != host || len(host.strikes) != 2 {
		t.Fatalf("next window: host %d, strikes %d", rs.aiHostSlot(), len(host.strikes))
	}
	ownState(rs, other, later)
	aiTeleports(rs, host, 1, later)
	if rs.aiHost != other || len(host.strikes) != 2 || len(env.of(0, proto.PushAiHost)) != 2 {
		t.Fatalf("hand-over once possible: host %d, strikes %d", rs.aiHostSlot(), len(host.strikes))
	}
}

// Cheat reports about AI karts are votes against the AI host: stored with the host as suspect, reports about any AI
// kart add up, the host's own are dropped, the threshold is that of a kick over the humans but the host; reaching it
// hands over and strikes the host (kept, struck, when nobody can take over). Votes reset when the host changes.
func TestAICheatReports(t *testing.T) {
	report := func(rs *raceState, from, about int, at time.Time) {
		rs.onCheatReport(rs.seats[from], &proto.CheatReport{SuspectSlot: uint8(about), Reason: proto.FlagTeleport,
			Detail: "moved"}, at)
	}
	rs, env, _ := newAIRace(2, 4, Spec{Anticheat: true})
	goAt := startRace(t, rs)
	host := rs.seats[2]
	now := goAt.Add(10 * time.Second)
	for _, s := range rs.seats[2:] {
		ownState(rs, s, now)
	}
	report(rs, 3, 0, now)
	report(rs, 2, 1, now) // the host about its own AI kart: dropped
	if rs.aiHost != host || len(host.strikes) != 0 || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatal("one report replaced or struck the host")
	}
	if r := env.reports; len(r) != 1 || r[0].SuspectID != acc(2) || r[0].ReporterID != acc(3) ||
		r[0].Detail != "AI kart slot 0: moved" || !r[0].Counted || r[0].Reason != "Teleport" {
		t.Fatalf("stored reports %+v", r)
	}
	// Eligible observers of the host: 3, 4, 5 → max(2, 2) = 2; a report about the other AI kart completes it.
	report(rs, 4, 1, now)
	h := env.of(0, proto.PushAiHost)
	if rs.aiHost != rs.seats[3] || len(h) != 4 || h[0].(*proto.AiHost).Slot != 3 {
		t.Fatalf("reported host not replaced: host %d", rs.aiHostSlot())
	}
	if len(host.strikes) != 1 || host.strikeWhy[0] != "AI cheat reports: Teleport" || host.out || len(env.kicks) != 0 {
		t.Fatalf("old host strikes %v kicks %v", host.strikeWhy, env.kicks)
	}
	if len(rs.seats[0].strikes) != 0 || rs.seats[0].out {
		t.Fatal("AI kart struck")
	}

	// Votes reset on a host change: 5's vote against host 3 does not count against host 4.
	env.reset()
	report(rs, 5, 0, now)
	rs.leave(rs.seats[3], OutcomeLeft, "", now)
	if rs.aiHost != rs.seats[4] {
		t.Fatalf("host %d after leave", rs.aiHostSlot())
	}
	report(rs, 2, 0, now)
	if rs.aiHost != rs.seats[4] || len(rs.seats[4].strikes) != 0 {
		t.Fatal("a vote against the previous host counted")
	}
	report(rs, 5, 1, now)
	if rs.aiHost == rs.seats[4] || len(rs.seats[4].strikes) != 1 {
		t.Fatal("two votes against the current host did not count")
	}

	// Nobody to take over: the host stays, struck; the votes start over.
	rs, env, _ = newAIRace(1, 3, Spec{Anticheat: true})
	goAt = startRace(t, rs)
	now = goAt.Add(10 * time.Second)
	host = rs.seats[1]
	report(rs, 2, 0, now)
	report(rs, 3, 0, now)
	if rs.aiHost != host || len(host.strikes) != 1 || len(env.of(0, proto.PushAiHost)) != 0 {
		t.Fatalf("nobody to take over: host %d strikes %d", rs.aiHostSlot(), len(host.strikes))
	}
	report(rs, 2, 0, now)
	if len(host.strikes) != 1 {
		t.Fatal("votes did not start over")
	}

	// Anticheat off: stored, never counted.
	rs, env, _ = newAIRace(1, 3, Spec{})
	goAt = startRace(t, rs)
	report(rs, 2, 0, goAt)
	report(rs, 3, 0, goAt)
	if len(env.reports) != 2 || env.reports[0].Counted || len(rs.aiVotes) != 0 {
		t.Fatalf("anticheat off: %+v", env.reports)
	}
}
