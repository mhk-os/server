package proto

import (
	"fmt"
	"math"

	"github.com/mhk-os/server/internal/wire"
)

// Limits shared by lobby and race messages (docs/protocol.md, phase 3).
const (
	MaxItemOdds   = 64
	itemOddsMinSz = 1 + 4
	// MaxCosmetics is how many cosmetics one racer sends (one per slot, with room for more slots).
	MaxCosmetics    = 8
	cosmeticMinSize = 1 + 4
)

// ItemOdds is one entry of custom item odds (RoomSettings.itemOdds, RaceSetup.itemOdds): a powerup and its share in
// percent. An empty list means the game's default odds.
type ItemOdds struct {
	PowerupID string
	Percent   float32
}

// EncodeItemOdds writes list<(powerupId: string ≤ 96, percent: f32)>.
func EncodeItemOdds(w *wire.Writer, odds []ItemOdds) {
	w.Count(len(odds))
	for _, o := range odds {
		w.String(o.PowerupID)
		w.F32(o.Percent)
	}
}

// DecodeItemOdds reads list<(powerupId, percent)>; percents must be finite and within 0–100.
func DecodeItemOdds(r *wire.Reader) []ItemOdds {
	n := r.Count(MaxItemOdds, itemOddsMinSz)
	if n == 0 {
		return nil
	}
	odds := make([]ItemOdds, n)
	for i := range odds {
		odds[i].PowerupID = r.String(MaxContentID)
		odds[i].Percent = r.FiniteF32()
		if r.Err() == nil && (odds[i].Percent < 0 || odds[i].Percent > 100 || math.IsNaN(float64(odds[i].Percent))) {
			r.Fail(fmt.Errorf("%w: item odds percent %v outside 0-100", wire.ErrInvalid, odds[i].Percent))
		}
	}
	return odds
}

// Cosmetic is a purely visual item a racer wears, a content id with its colour (r, g, b, a). Cosmetics are no lobby
// content, so the server passes them on without checking them against the manifests (clients skip ids they lack).
type Cosmetic struct {
	ID    string
	Color [4]uint8
}

// EncodeCosmetics writes list<(id: string ≤ 96, color: u8 × 4)>.
func EncodeCosmetics(w *wire.Writer, cosmetics []Cosmetic) {
	w.Count(len(cosmetics))
	for _, c := range cosmetics {
		w.String(c.ID)
		for _, b := range c.Color {
			w.U8(b)
		}
	}
}

// DecodeCosmetics reads list<(id, color)> of at most MaxCosmetics entries.
func DecodeCosmetics(r *wire.Reader) []Cosmetic {
	n := r.Count(MaxCosmetics, cosmeticMinSize)
	if n == 0 {
		return nil
	}
	cosmetics := make([]Cosmetic, n)
	for i := range cosmetics {
		cosmetics[i].ID = r.String(MaxContentID)
		for j := range cosmetics[i].Color {
			cosmetics[i].Color[j] = r.U8()
		}
	}
	return cosmetics
}

// ValidCosmetics returns the cosmetics whose ids are content ids (the ones clients can resolve), nil for none.
func ValidCosmetics(cosmetics []Cosmetic) []Cosmetic {
	var valid []Cosmetic
	for _, c := range cosmetics {
		if ValidID(c.ID, MaxContentID) {
			valid = append(valid, c)
		}
	}
	return valid
}
