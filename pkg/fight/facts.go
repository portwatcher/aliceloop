// Package fight decides one fight from facts about the game, for any game:
// which facts a game shows, what the game does itself (selecting a target,
// facing it, closing in, a rotation of its own) and which keys are pressed
// are a profile, data of the recipe. The engine reads no pixels and knows
// no game: an adapter gives it the facts (the recipe's state, pkg/state),
// and a runner sends what it decides. See docs/combat.md.
package fight

import (
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// The roles a fight reads. A profile lists the ones its game declares; a
// behaviour that needs a role the game lacks is not used.
const (
	// RoleTarget: a target is selected.
	RoleTarget = "target.present"
	// RoleWanted and RoleForbidden: the target is one to fight; one never
	// to fight, even when something hits the character (a trap, a quest
	// object). Undeclared, every target is wanted and none forbidden.
	RoleWanted    = "target.wanted"
	RoleForbidden = "target.forbidden"
	// RoleTargetChanged: the selected target became another one just now
	// (its name changed). A game that selects the next enemy by itself
	// leaves no moment without a target between two of them.
	RoleTargetChanged = "target.changed"
	// RoleTargetHP is the target's health as a share, 0 to 1: falling says
	// the hits land, near nothing before the target goes is a kill.
	RoleTargetHP = "target.hp"
	// RoleDistance is how far the target is, in the game's own unit.
	RoleDistance = "target.distance"
	// RoleBearing is where the target shows on the screen (Facts.Bearing).
	RoleBearing = "target.bearing"
	// RoleSelfHP is the character's health as a share; RoleHit: something
	// hit the character lately.
	RoleSelfHP = "self.hp"
	RoleHit    = "self.hit"
	// RoleDanger: an attack to evade is coming (a cast's name, a zone on
	// the ground, a flash).
	RoleDanger = "threat.danger"
	// RoleKill and RoleLoot: the game said lately that an enemy died; that
	// an item was taken.
	RoleKill = "log.kill"
	RoleLoot = "log.loot"
	// RoleFoes: an enemy is still in sight (a name, a health bar), which
	// keeps a fight open after its target is gone.
	RoleFoes = "foes.visible"
	// RoleExit: the recipe wants the character back at once (a dialogue, a
	// death's choices). RoleFrozen: the HUD is gone (a cutscene); nothing
	// is pressed and the fight's clock stands still.
	RoleExit   = "fight.exit"
	RoleFrozen = "fight.frozen"
	// The game refused the last input: the target is out of range; there
	// is nothing to loot.
	RoleRejectRange = "reject.range"
	RoleRejectLoot  = "reject.no_loot"
	// RoleRotationOn: the game's own auto-battle is switched on (a
	// rotation of kind toggle).
	RoleRotationOn = "rotation.on"
)

// SlotRole is the role of a key's slot: True when the key is ready, False
// while it cools down, Unknown when the slot cannot be read. WhenRole is
// the role of a key's own condition.
func SlotRole(key string) string { return "slot." + key }
func WhenRole(key string) string { return "when." + key }

// Facts are what the game shows at the moment of a tick. Unknown is a fact
// not read or gone stale; it never lets the engine press anything.
type Facts interface {
	// Holds judges a role.
	Holds(role string) state.Tri
	// Number is a role's value and when it was read.
	Number(role string) (v float64, at time.Time, ok bool)
	// Bearing is the target's place on the screen as degrees off its
	// centre: yaw to the right, pitch below the line the target should
	// sit on, on the frame captured at at.
	Bearing() (yaw, pitch float64, at time.Time, ok bool)
}

// Foe is an enemy a frame shows, selected or not, by its mark (a name
// plate): how far right of the screen's centre it is, in degrees, and how
// tall the mark is as a share of the frame's height, which grows as the
// enemy nears (0 when the mark's size says nothing).
type Foe struct {
	Yaw  float64
	Size float64
	// Pitch is how far below the line the camera holds a target's mark at
	// the enemy's own mark would show (the bar under its plate), degrees:
	// at 0 the crosshair is on the enemy. HasPitch when the facts know
	// that line.
	Pitch    float64
	HasPitch bool
}

// Sighted are facts that also say where the enemies in view are: with
// them the fight looks at an enemy before it selects one, and stops
// looking round as soon as one shows. Facts without them select blind.
type Sighted interface {
	// Foes are the enemies on the newest frame measured, when it was
	// captured, and whether one was measured recently.
	Foes() (foes []Foe, at time.Time, ok bool)
}
