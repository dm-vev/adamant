package entity

func (m *Mount) Baby() bool     { return m.b().ageTicks < 0 }
func (f *Fox) Baby() bool       { return f.b().age < 0 }
func (g *Goat) Baby() bool      { return g.behaviour().age < 0 }
func (p *Panda) Baby() bool     { return p.b().age < 0 }
func (p *PolarBear) Baby() bool { return p.b().age < 0 }
func (r *Rabbit) Baby() bool    { return r.behaviour().age < 0 }
func (s *sniffer) Baby() bool   { return s.behaviour().age < 0 }
func (a *Armadillo) Baby() bool { return a.behaviour().age < 0 }
func (m *Mooshroom) Baby() bool { return m.behaviour().age < 0 }
func (w *Wolf) Baby() bool      { return w.behaviour().ageTicks < 0 }
func (p *Pig) Baby() bool       { return p.behaviour().Baby() }
func (c *Cat) Baby() bool       { return c.b().Baby() }
