package state_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// The boundary clips of docs/state-design.md §10.3, played as readings
// through the Aion 2 recipe's own state block and its decisions'
// conditions: what the dispatch would do at each step.

type aionRecipe struct {
	Nodes []struct {
		Name        string `json:"name"`
		Recognition struct {
			Type  string        `json:"type"`
			State *state.Params `json:"state"`
		} `json:"recognition"`
	} `json:"nodes"`
	State state.Spec `json:"state"`
	// the fights' roles (pkg/fight.Spec), conditions on the same state
	Combat struct {
		Roles map[string]state.Cond `json:"roles"`
	} `json:"combat"`
}

type scene struct {
	t       *testing.T
	r       aionRecipe
	s       *state.Store
	at      time.Time
	key     uint64
	byRead  map[string]string // reading name -> node
	readNow map[string]node.Observation
}

func loadAion(t *testing.T) *scene {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "aion2_main_quest", "recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r aionRecipe
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if err := r.State.Validate(nil); err != nil {
		t.Fatal(err)
	}
	sc := &scene{t: t, r: r, s: state.NewStore(r.State), at: time.Unix(5000, 0), byRead: map[string]string{}}
	for _, rd := range r.State.Readings {
		sc.byRead[rd.Name] = rd.Node
	}
	return sc
}

// world is a frame of the world: the HUD up, with the given readings (by
// the state's reading names: "tname" is the target bar's text).
func (sc *scene) world(dt time.Duration, readings map[string]string) {
	sc.t.Helper()
	obs := map[string]node.Observation{sc.byRead["hud"]: {Hit: true, Boxes: []node.Box{{Text: "767/767"}}}}
	if _, ok := readings["hp"]; !ok {
		readings["hp"] = "767/767"
	}
	for name, text := range readings {
		n, ok := sc.byRead[name]
		if !ok {
			sc.t.Fatalf("no reading %s", name)
		}
		switch text {
		case "hit":
			obs[n] = node.Observation{Hit: true, Count: 900}
		case "":
			obs[n] = node.Observation{}
		default:
			obs[n] = node.Observation{Hit: true, Boxes: []node.Box{{Text: text}}}
		}
	}
	sc.at = sc.at.Add(dt)
	sc.key++
	sc.s.Update(sc.at, sc.key, fake(obs))
}

type fake map[string]node.Observation

func (f fake) Observe(name string) (node.Observation, error) { return f[name], nil }

// holds says what the node's AliceState condition is now, or the combat
// block's role of that name (target.forbidden, self.hit).
func (sc *scene) holds(name string) state.Tri {
	sc.t.Helper()
	for _, n := range sc.r.Nodes {
		if n.Name == name && n.Recognition.State != nil {
			return sc.s.Eval(n.Recognition.State.When, sc.at)
		}
	}
	if c, ok := sc.r.Combat.Roles[name]; ok {
		return sc.s.Eval(c, sc.at)
	}
	sc.t.Fatalf("no AliceState node or combat role %s", name)
	return state.Unknown
}

func (sc *scene) want(name string, want state.Tri) {
	sc.t.Helper()
	if got := sc.holds(name); got != want {
		sc.t.Fatalf("%s at +%v: %s, want %s; state %v", name, sc.at.Sub(time.Unix(5000, 0)), got, want, sc.s.Values(sc.at))
	}
}

const ms = time.Millisecond

func enemy(name, dist string) map[string]string {
	return map[string]string{"tbar": "hit", "tyellow": "hit", "tname": "5" + name + " " + dist, "tdist": dist,
		"track": "Defeat the group of Drakan (3/11)", "trackdist": "the... 12m", "place": "Lacrima Cliff"}
}

// The target changes from an enemy to an object (Tab, or the enemy died
// beside a chest): the old distance is forgotten and the object is never
// fought.
func TestAionTargetTurnsIntoAnObject(t *testing.T) {
	sc := loadAion(t)
	for range 3 {
		sc.world(300*ms, enemy("Drakan Tracker", "8m"))
	}
	sc.want("MQ.Fight", state.True)
	chest := map[string]string{"tbar": "hit", "tname": "Rohin's Supply Chest 3m", "tdist": "3m", "track": "Defeat the group of Drakan (3/11)", "trackdist": "the... 12m"}
	sc.world(300*ms, chest)
	sc.want("target.forbidden", state.True)
	sc.want("MQ.Fight", state.False)
	sc.want("target.wanted", state.False)
}

// Something hits the character while the quest object is selected: the
// defence starts, and the object stays forbidden.
func TestAionHitWhileAnObjectIsSelected(t *testing.T) {
	sc := loadAion(t)
	chest := func(hp string) map[string]string {
		return map[string]string{"tbar": "hit", "tname": "Rohin's Supply Chest 3m", "tdist": "3m", "hp": hp,
			"track": "Find Rohin's supplies (2/5)", "place": "Ugaros Thieves Campsite"}
	}
	sc.world(300*ms, chest("767/767"))
	// the HP is read every 500 ms (a frame's OCR cost, 2026-11-17)
	sc.world(600*ms, chest("700/767"))
	sc.want("MQ.Defend", state.True)
	sc.want("target.forbidden", state.True)
	sc.want("self.hit", state.True)
}

// One hit, then two seconds without another (a slow enemy): the evidence
// of the hit still stands, so the defence answers at once.
func TestAionOneHitThenQuiet(t *testing.T) {
	sc := loadAion(t)
	sc.world(300*ms, map[string]string{"hp": "767/767(+425)", "track": "Go to Lacrima Cliff", "trackdist": "the... 40m"})
	sc.world(300*ms, map[string]string{"hp": "767/767(+300)", "track": "Go to Lacrima Cliff", "trackdist": "the... 40m"})
	for range 6 {
		sc.world(300*ms, map[string]string{"hp": "767/767(+300)", "track": "Go to Lacrima Cliff", "trackdist": "the... 40m"})
	}
	sc.want("self.hit", state.True)
	sc.want("MQ.Defend", state.True)
	sc.world(1500*ms, map[string]string{"hp": "767/767(+300)", "track": "Go to Lacrima Cliff", "trackdist": "the... 40m"})
	sc.want("MQ.Defend", state.False)
}

// A Tab target whose distance OCR reads "m" or nothing (a Baby Forest
// Slink, live 2026-11-17: the fight gave it up as unknown after 2 s) is
// wanted all the same; one read beyond the 25 m chase is not.
func TestAionWantsAnEnemyWhoseDistanceGoesUnread(t *testing.T) {
	sc := loadAion(t)
	slink := enemy("Baby Forest Slink", "m")
	for range 3 {
		sc.world(300*ms, slink)
	}
	sc.want("target.wanted", state.True)
	far := enemy("Baby Forest Slink", "30m")
	for range 3 {
		sc.world(300*ms, far)
	}
	sc.want("target.wanted", state.False)
}

// The distance reads nothing: a short loss keeps the last reading, a long
// one leaves it unknown, and an unknown distance starts no fight.
func TestAionDistanceReadsNothing(t *testing.T) {
	sc := loadAion(t)
	for range 3 {
		sc.world(300*ms, enemy("Drakan Tracker", "14m"))
	}
	sc.want("MQ.Fight", state.True)
	lost := enemy("Drakan Tracker", "")
	lost["tname"] = "5Drakan Tracker"
	sc.world(400*ms, lost)
	sc.want("MQ.Fight", state.True)
	for range 6 {
		sc.world(400*ms, lost)
	}
	sc.want("MQ.Fight", state.Unknown)
}

// The fight is over and the objective is a walk: the loop goes back to
// Alt+1.
func TestAionWalkOnAfterTheFight(t *testing.T) {
	sc := loadAion(t)
	for range 3 {
		sc.world(300*ms, enemy("Drakan Tracker", "4m"))
	}
	sc.want("MQ.Fight", state.True)
	for range 3 {
		sc.world(300*ms, map[string]string{"tbar": "", "track": "Go to Lacrima Cliff", "trackdist": "the... 120m", "place": "Lacrima Cliff"})
	}
	sc.want("MQ.Fight", state.False)
	sc.want("MQ.Go", state.True)
}

// In the dungeon a frame reads the place name empty (the skill window just
// closed, video 2 63.0 s at 5 fps): the dungeon holds, and the world's
// Alt+1 is not pressed.
func TestAionDungeonHoldsOnAnEmptyPlaceName(t *testing.T) {
	sc := loadAion(t)
	dungeon := func() map[string]string {
		return map[string]string{"tbar": "", "track": "Investigate the cave", "trackdist": "the... 40m", "place": "Clione Lake Cave"}
	}
	for range 3 {
		sc.world(400*ms, dungeon())
	}
	sc.want("MQ.Go", state.False)
	blank := dungeon()
	blank["place"] = ""
	for range 2 {
		sc.world(400*ms, blank)
		sc.want("MQ.Go", state.False)
	}
	if v := sc.s.Values(sc.at)["place.kind"]; v != "dungeon" {
		t.Fatalf("place.kind %q", v)
	}
}

// Auto-move against a wall: the tracker's objective varies with OCR and the
// distance stays; after the stall period the task is stalled, which a
// higher kill count then ends.
func TestAionAutoMoveAgainstAWallStalls(t *testing.T) {
	sc := loadAion(t)
	noisy := []string{"Defeat the group of Drakan (3/11)", "! .. Defeat the group of Drakan (3/11)", "Defeat the group ofDrakan (3/11)", "Defeat tlie group of Drakan (3/11)"}
	walk := func(i int) map[string]string {
		return map[string]string{"tbar": "", "track": noisy[i%len(noisy)], "trackdist": "the... 40m", "place": "Lacrima Cliff"}
	}
	stalled := func(want bool) {
		t.Helper()
		if got := sc.s.Values(sc.at)["agent.stalled"]; got != map[bool]string{true: "true", false: "false"}[want] {
			t.Fatalf("agent.stalled %s at +%v, want %v; state %v", got, sc.at.Sub(time.Unix(5000, 0)), want, sc.s.Values(sc.at))
		}
	}
	for i := range 60 {
		sc.world(3*time.Second, walk(i))
	}
	stalled(false)
	if v := sc.s.Values(sc.at)["task.count"]; v != "3/11" {
		t.Fatalf("task.count %q", v)
	}
	sc.world(3*time.Second, walk(0))
	stalled(true)
	// a kill: the count rises, read twice
	kill := walk(0)
	kill["track"] = "Defeat the group of Drakan (4/11)"
	sc.world(500*ms, kill)
	sc.world(500*ms, kill)
	stalled(false)
}
