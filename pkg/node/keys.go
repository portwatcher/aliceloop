package node

// Keys are the key names a navigation leg may press, so a recipe check
// can look each up in the platform's key table: a typo fails there, not
// mid-leg.
func (p NavigateParams) Keys() []string {
	c := p.Controls
	out := []string{c.Forward, c.Back, c.StrafeLeft, c.StrafeRight, c.Jump, c.RollLeft, c.RollRight, c.Sprint}
	out = append(append(out, c.Descend...), c.Ascend...)
	if m := p.Target.Marker; m != nil {
		out = append(out, m.TakeOff)
	}
	if f := p.Follow; f != nil {
		out = append(out, f.TakeOff)
	}
	return nonEmpty(out)
}

// Keys are the key names a fight may press: its movement keys and every
// skill's.
func (p CombatParams) Keys() []string {
	k := p.Params()
	out := []string{k.Forward, k.Back, k.Select, k.Jump, k.StrafeLeft, k.StrafeRight, k.Evade}
	for _, s := range p.Spec.Skills {
		out = append(out, s.Key)
	}
	return nonEmpty(out)
}

func nonEmpty(names []string) []string {
	out := names[:0]
	for _, n := range names {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}
